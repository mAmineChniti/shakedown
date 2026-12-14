// Package runner applies migration files one at a time against an engine
// and collects observed evidence: duration, errors, rows affected, and the
// lock modes held (sampled from the engine's lock catalog while each
// migration runs).
package runner

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mAmineChniti/shakedown/internal/checks"
	"github.com/mAmineChniti/shakedown/internal/engine"
	"github.com/mAmineChniti/shakedown/internal/schema"
)

// LockObservation is one lock mode observed on a relation while a
// migration was executing.
type LockObservation struct {
	Relation string `json:"relation"`
	Mode     string `json:"mode"`
	Granted  bool   `json:"granted"`

	// WaitSeconds is how long this lock was observed in its waiting
	// (ungranted) state, when measurable. For SQLite's write-lock probe
	// it is how long the migration session held the database write lock.
	WaitSeconds float64 `json:"wait_seconds,omitempty"`
}

// StatementResult records what happened for one statement within a
// migration file, so multi-statement files get per-statement attribution
// instead of only a summed total.
type StatementResult struct {
	Index        int           `json:"index"` // 1-based
	Preview      string        `json:"preview"`
	RowsAffected int64         `json:"rows_affected"`
	Duration     time.Duration `json:"duration"`
	Err          string        `json:"error,omitempty"`
}

// MigrationResult records what was observed for a single migration file.
type MigrationResult struct {
	File         string            `json:"file"`
	Duration     time.Duration     `json:"duration"`
	Err          string            `json:"error,omitempty"`
	RowsAffected int64             `json:"rows_affected"`
	Statements   []StatementResult `json:"statements,omitempty"`
	Locks        []LockObservation `json:"locks,omitempty"`
	// LockSamples is how many times the lock sampler polled while this
	// migration ran — the sampling density behind the lock observations.
	LockSamples int              `json:"lock_samples,omitempty"`
	Findings    []checks.Finding `json:"findings,omitempty"`

	// DownFile is the detected down-migration path, if any.
	DownFile string `json:"down_file,omitempty"`
	// Rollback records the outcome of down-migration verification.
	Rollback []checks.Finding `json:"rollback,omitempty"`
	// Load summarizes the opt-in concurrent workload that ran while
	// this migration executed; nil when the mode is off.
	Load *LoadStats `json:"load,omitempty"`
}

// Runner applies migrations sequentially.
type Runner struct {
	eng             engine.Engine
	dialect         engine.Dialect
	pre             []checks.PreCheck
	post            []checks.PostCheck
	checksum        bool
	requireRollback bool
	loadReaders     int
	loadWriters     int
	restoreDrill    bool
}

// Option configures a Runner.
type Option func(*Runner)

// WithChecksum enables content fingerprinting: before each migration the
// runner hashes every table's rows, and after the paired down migration it
// verifies the hash matches again — proving row values (not just counts)
// were restored.
func WithChecksum(enabled bool) Option {
	return func(r *Runner) { r.checksum = enabled }
}

// autoChecksumMaxRows caps the total pre-migration row count at which
// content fingerprinting enables itself even without --checksum: on
// rehearsal-sized scratch databases the full scan is cheap, so values
// are verified by default; opt out on huge ones by size alone (there is
// no negative flag — the scan is skipped only above the cap).
var autoChecksumMaxRows int64 = 100_000

func totalRows(tables map[string]schema.TableInfo) int64 {
	var n int64
	for _, t := range tables {
		n += t.RowCount
	}
	return n
}

// WithRequireRollback makes a missing down migration a critical finding
// instead of an informational one, for teams that mandate reversible
// migrations.
func WithRequireRollback(required bool) Option {
	return func(r *Runner) { r.requireRollback = required }
}

// WithConcurrentLoad enables an opt-in background workload during each
// migration: readers run SELECT COUNT(*) loops and writers run minimal
// self-assign UPDATE transactions against the pre-migration tables, so
// lock waits under contention become visible in per-migration results.
// Zero values (the default) keep rehearsal deterministic and idle.
func WithConcurrentLoad(readers, writers int) Option {
	return func(r *Runner) {
		r.loadReaders = readers
		r.loadWriters = writers
	}
}

// WithRestoreDrill enables the snapshot/restore drill: before any
// migration runs, the initial state is dumped with engine-native
// tooling (pg_dump, mysqldump, VACUUM INTO); after the migrations, the
// dump is restored into a side database and verified against the
// pre-migration snapshot. Engines without side-by-side restore get an
// informational skip finding instead of failing the run.
func WithRestoreDrill(enabled bool) Option {
	return func(r *Runner) { r.restoreDrill = enabled }
}

func New(eng engine.Engine, opts ...Option) *Runner {
	d := eng.Dialect()
	pre, post := checks.ForDialect(d)
	r := &Runner{eng: eng, dialect: d, pre: pre, post: post}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// LoadMigrations reads .sql files from paths (files or directories),
// sorted by name for deterministic order.
func LoadMigrations(paths []string) ([]string, error) {
	var files []string
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			if isUpMigration(p) {
				files = append(files, p)
			}
			continue
		}
		err = filepath.WalkDir(p, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			if isUpMigration(d.Name()) {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(files)
	if len(files) == 0 {
		return nil, fmt.Errorf("no .sql migration files found in %v", paths)
	}
	return files, nil
}

func isUpMigration(name string) bool {
	return strings.HasSuffix(name, ".sql") && !strings.HasSuffix(name, ".down.sql")
}

// Run applies each migration file and returns per-file results.
// Execution stops at the first failing migration. If all ups succeed,
// down migrations are applied in reverse order for rollback verification.
func (r *Runner) Run(ctx context.Context, files []string) ([]MigrationResult, error) {
	db, err := r.eng.Connect(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()

	// Pin the migration pool to ONE connection: database/sql would
	// otherwise hand each ExecContext a different backend, breaking
	// explicit BEGIN/COMMIT in migration files and invalidating the
	// backend-id lock filter.
	db.SetMaxOpenConns(1)

	if err := verifyServerDialect(ctx, db, r.dialect); err != nil {
		return nil, err
	}

	samplerDB, err := r.eng.Connect(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = samplerDB.Close() }()
	samplerDB.SetMaxOpenConns(1)

	// Identify the migration session so the sampler can watch exactly the
	// locks this runner's statements acquire.
	migID, err := backendID(ctx, db, r.dialect)
	if err != nil {
		return nil, err
	}

	// Opt-in concurrent workload: a separate pool sized to the worker
	// count so each background goroutine gets its own connection (each
	// SetMaxOpenConns(1) pool above stays pinned as before).
	var loadDB *sql.DB
	if r.loadReaders+r.loadWriters > 0 {
		loadDB, err = r.eng.Connect(ctx)
		if err != nil {
			return nil, err
		}
		defer func() { _ = loadDB.Close() }()
		loadDB.SetMaxOpenConns(r.loadReaders + r.loadWriters)
		if r.dialect == engine.SQLite {
			// SQLite has one write lock: load writers would otherwise
			// make the migration's own writes fail with SQLITE_BUSY
			// instead of waiting out a (short) writer transaction.
			// The pool above is pinned to a single connection, so
			// this pragma lands on the connection that runs the
			// migration.
			if _, err := db.ExecContext(ctx, "PRAGMA busy_timeout = 5000"); err != nil {
				return nil, fmt.Errorf("set migration busy_timeout: %w", err)
			}
		}
	}

	// Opt-in restore drill: dump the initial state before anything
	// mutates it. Setup problems degrade to a skip finding, never a
	// failed run.
	var drill *restoreDrill
	if r.restoreDrill {
		drill = setupRestoreDrill(ctx, r.eng, db, r.dialect)
	}

	results := make([]MigrationResult, 0, len(files))
	befores := make([]map[string]schema.TableInfo, 0, len(files))
	beforeFPs := make([]map[string]string, 0, len(files))
	checksumUsed := make([]bool, 0, len(files))
	var loopErr error
	for _, f := range files {
		res, before, fp, used, err := r.applyMigration(ctx, db, samplerDB, loadDB, migID, f)
		results = append(results, res)
		befores = append(befores, before)
		beforeFPs = append(beforeFPs, fp)
		checksumUsed = append(checksumUsed, used)
		if err != nil {
			loopErr = err
			break
		}
	}

	if drill != nil {
		if len(results) == 0 {
			results = append(results, MigrationResult{File: "(restore drill)"})
		}
		results[0].Findings = append(results[0].Findings, drill.restoreAndCompare(ctx)...)
	}
	if loopErr != nil {
		return results, loopErr
	}

	r.verifyAllRollbacks(ctx, db, files, befores, beforeFPs, checksumUsed, results)

	return results, nil
}

// applyMigration reads one migration file, snapshots the pre-state, runs
// it through the one-connection runner, and returns the result plus the
// pre-state snapshot for rollback verification. When checksum mode is on it
// also returns content fingerprints of the pre-state.
func (r *Runner) applyMigration(ctx context.Context, db, samplerDB, loadDB *sql.DB, migID int64, file string) (MigrationResult, map[string]schema.TableInfo, map[string]string, bool, error) {
	sqlText, err := os.ReadFile(file)
	if err != nil {
		return MigrationResult{}, nil, nil, false, err
	}
	before, err := schema.Snapshot(ctx, db, r.dialect)
	if err != nil {
		return MigrationResult{}, nil, nil, false, fmt.Errorf("pre-migration snapshot for %s: %w", file, err)
	}
	// Content verification is on when requested, or automatically when
	// the scratch database is small enough that the full scan is cheap.
	useChecksum := r.checksum || totalRows(before) <= autoChecksumMaxRows
	var fp map[string]string
	var fpErrs map[string]error
	if useChecksum {
		fp, fpErrs = schema.Fingerprints(ctx, db, r.dialect, before)
	}
	res := r.runOne(ctx, db, samplerDB, loadDB, migID, before, file, string(sqlText))
	if useChecksum {
		keys := make([]string, 0, len(fpErrs))
		for k := range fpErrs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			res.Findings = append(res.Findings, checks.Finding{
				Check: "rollback-data", Severity: checks.Info,
				Message:  "content checksum skipped for table " + k,
				Evidence: fpErrs[k].Error(),
			})
		}
	}
	if res.Err != "" {
		return res, before, fp, useChecksum, fmt.Errorf("migration %s failed: %s", file, res.Err)
	}
	return res, before, fp, useChecksum, nil
}

// verifyAllRollbacks applies down migrations in reverse order and diffs
// each against its pre-migration snapshot. Stops at the first migration
// without a down file, since the database can no longer be rolled back.
func (r *Runner) verifyAllRollbacks(ctx context.Context, db *sql.DB, files []string, befores []map[string]schema.TableInfo, beforeFPs []map[string]string, checksumUsed []bool, results []MigrationResult) {
	for i := len(files) - 1; i >= 0; i-- {
		if !r.verifyRollback(ctx, db, files[i], befores[i], beforeFPs[i], checksumUsed[i], &results[i]) {
			for skipped := i - 1; skipped >= 0; skipped-- {
				results[skipped].Rollback = append(results[skipped].Rollback, checks.Finding{
					Check: "rollback", Severity: checks.Info,
					Message:  "rollback verification skipped because an earlier rollback could not advance the reverse chain",
					Evidence: files[i],
				})
			}
			return
		}
	}
}

// verifyRollback applies the paired down migration and compares both schema
// and row counts with the pre-migration snapshot. It returns false when the
// reverse chain cannot safely continue.
func (r *Runner) verifyRollback(ctx context.Context, db *sql.DB, file string, before map[string]schema.TableInfo, beforeFP map[string]string, useChecksum bool, res *MigrationResult) bool {
	if !r.applyDownMigration(ctx, db, file, res) {
		return false
	}
	after, err := schema.Snapshot(ctx, db, r.dialect)
	if err != nil {
		res.Rollback = append(res.Rollback, checks.Finding{
			Check: "rollback", Severity: checks.Warning,
			Message: "post-rollback snapshot failed: " + err.Error(),
		})
		return false
	}
	var afterFP map[string]string
	if useChecksum {
		var fpErrs map[string]error
		afterFP, fpErrs = schema.Fingerprints(ctx, db, r.dialect, after)
		keys := make([]string, 0, len(fpErrs))
		for k := range fpErrs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			res.Rollback = append(res.Rollback, checks.Finding{
				Check: "rollback-data", Severity: checks.Info,
				Message:  "post-rollback content checksum skipped for table " + k,
				Evidence: fpErrs[k].Error(),
			})
		}
	}
	r.compareRollbackState(before, after, beforeFP, afterFP, useChecksum, res)
	return true
}

func (r *Runner) applyDownMigration(ctx context.Context, db *sql.DB, file string, res *MigrationResult) bool {
	down := findDownFile(file)
	if down == "" {
		f := checks.Finding{
			Check:    "rollback",
			Severity: checks.Info,
			Message:  "no down migration found; rollback not verified",
			Evidence: "looked for " + strings.TrimSuffix(file, ".sql") + ".down.sql",
		}
		if r.requireRollback {
			f.Severity = checks.Critical
			f.Suggestion = "add the paired down migration so this change can be rolled back"
		}
		res.Rollback = append(res.Rollback, f)
		return false
	}
	res.DownFile = down

	sqlText, err := os.ReadFile(down)
	if err != nil {
		res.Rollback = append(res.Rollback, checks.Finding{
			Check: "rollback", Severity: checks.Warning,
			Message: "down migration unreadable: " + err.Error(),
		})
		return false
	}
	if _, err := execStatements(ctx, db, string(sqlText)); err != nil {
		res.Rollback = append(res.Rollback, checks.Finding{
			Check: "rollback", Severity: checks.Critical,
			Message: "down migration failed to apply", Evidence: err.Error(),
		})
		return false
	}
	return true
}

func (r *Runner) compareRollbackState(before, after map[string]schema.TableInfo, beforeFP, afterFP map[string]string, useChecksum bool, res *MigrationResult) {
	rowDiffs := schema.DiffRowCounts(before, after)
	if len(rowDiffs) > 0 {
		res.Rollback = append(res.Rollback, checks.Finding{
			Check: "rollback-data", Severity: checks.Warning,
			Message:    fmt.Sprintf("row counts differ after rollback in %d table(s)", len(rowDiffs)),
			Evidence:   strings.Join(rowDiffs, "; "),
			Suggestion: "the down migration may not have restored all rows; matching row counts do not prove that the original values were restored",
		})
	}

	if !useChecksum && len(rowDiffs) == 0 && len(before) > 0 {
		res.Rollback = append(res.Rollback, checks.Finding{
			Check: "rollback-data", Severity: checks.Info,
			Message:    "row counts restored after rollback (row values not verified)",
			Evidence:   "equal row counts do not prove the original values came back",
			Suggestion: "pass --checksum to fingerprint table contents and verify values, not just counts",
		})
	}

	if useChecksum && len(beforeFP) > 0 {
		diffs := schema.DiffFingerprints(beforeFP, afterFP)
		if len(diffs) > 0 {
			res.Rollback = append(res.Rollback, checks.Finding{
				Check: "rollback-data", Severity: checks.Critical,
				Message:    fmt.Sprintf("table contents differ after rollback in %d table(s)", len(diffs)),
				Evidence:   strings.Join(diffs, ", "),
				Suggestion: "row values were not restored to their pre-migration contents; the down migration recreated different data (matching row counts alone would not have caught this)",
			})
		} else {
			res.Rollback = append(res.Rollback, checks.Finding{
				Check: "rollback-data", Severity: checks.Info,
				Message:  "table contents restored after rollback (checksum match)",
				Evidence: fmt.Sprintf("%d table(s) fingerprinted before and after", len(beforeFP)),
			})
		}
	}

	diffs := schema.Diff(before, after)
	if len(diffs) == 0 {
		res.Rollback = append(res.Rollback, checks.Finding{
			Check: "rollback", Severity: checks.Info,
			Message:  "down migration restores the pre-migration schema",
			Evidence: "normalized schema diff is empty",
		})
		return
	}
	res.Rollback = append(res.Rollback, checks.Finding{
		Check: "rollback", Severity: checks.Warning,
		Message:    fmt.Sprintf("down migration leaves %d schema difference(s)", len(diffs)),
		Evidence:   strings.Join(diffs, "; "),
		Suggestion: "the down migration does not fully restore the prior schema; data already destroyed cannot be recovered",
	})
}

// findDownFile returns the down-migration path paired with an up file:
// 001_foo.sql -> 001_foo.down.sql
func findDownFile(up string) string {
	candidate := strings.TrimSuffix(up, ".sql") + ".down.sql"
	if _, err := os.Stat(candidate); err == nil {
		return candidate
	}
	return ""
}

func (r *Runner) runOne(ctx context.Context, db, samplerDB, loadDB *sql.DB, migID int64, before map[string]schema.TableInfo, file, sqlText string) MigrationResult {
	res := MigrationResult{File: file}
	sess := checks.Session{DB: db, Dialect: r.dialect}

	statements := checks.SplitStatements(sqlText)
	for _, pre := range r.pre {
		res.Findings = append(res.Findings, pre.Analyze(ctx, sess, statements)...)
	}

	stop := make(chan struct{})
	var mu sync.Mutex
	seen := map[string]bool{}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		r.sampleLocks(ctx, samplerDB, migID, stop, &mu, seen, &res)
	}()

	// Opt-in concurrent workload runs only across statement execution:
	// snapshots and fingerprints before/after stay contention-free, so
	// load writes (value-preserving by construction) can neither skew
	// row counts nor invalidate checksums.
	var load *loadHandle
	if loadDB != nil {
		load = startLoad(ctx, loadDB, loadTargets(before, r.dialect), r.loadReaders, r.loadWriters)
	}

	// Execute statements one at a time: a single multi-statement Exec is
	// wrapped in one implicit transaction on Postgres, which breaks
	// CONCURRENTLY operations and hides per-statement row counts. Explicit
	// BEGIN/COMMIT inside a file still works because the pool is pinned
	// to a single connection (SetMaxOpenConns(1) above).
	start := time.Now()
	var affected int64
	for i, stmt := range statements {
		stmtStart := time.Now()
		n, err := execOne(ctx, db, stmt)
		sr := StatementResult{
			Index:        i + 1,
			Preview:      statementPreview(stmt),
			RowsAffected: n,
			Duration:     time.Since(stmtStart),
		}
		if err != nil {
			sr.Err = err.Error()
			res.Statements = append(res.Statements, sr)
			res.Duration = time.Since(start)
			close(stop)
			wg.Wait()
			if load != nil {
				res.Load = load.stop()
			}
			res.Err = err.Error()
			r.postChecks(ctx, db, before, &res)
			return res
		}
		affected += n
		res.Statements = append(res.Statements, sr)
	}
	res.Duration = time.Since(start)
	close(stop)
	wg.Wait()
	if load != nil {
		res.Load = load.stop()
	}
	res.RowsAffected = affected

	r.postChecks(ctx, db, before, &res)
	return res
}

func (r *Runner) postChecks(ctx context.Context, db *sql.DB, before map[string]schema.TableInfo, res *MigrationResult) {
	after, err := schema.Snapshot(ctx, db, r.dialect)
	if err != nil {
		return
	}
	sess := checks.Session{DB: db, Dialect: r.dialect}
	for _, post := range r.post {
		res.Findings = append(res.Findings, post.Analyze(ctx, sess, before, after)...)
	}
}

// statementPreview renders a one-line, length-capped view of a statement
// for per-statement attribution in reports.
func statementPreview(stmt string) string {
	p := checks.Normalize(stmt)
	if len(p) > 80 {
		p = p[:77] + "..."
	}
	return p
}

// execStatements runs each statement and returns the summed rows affected.
func execStatements(ctx context.Context, db *sql.DB, sqlText string) (int64, error) {
	var affected int64
	for _, stmt := range checks.SplitStatements(sqlText) {
		n, err := execOne(ctx, db, stmt)
		if err != nil {
			return affected, err
		}
		affected += n
	}
	return affected, nil
}

// execOne executes a single statement and returns rows affected.
func execOne(ctx context.Context, db *sql.DB, stmt string) (int64, error) {
	res, err := db.ExecContext(ctx, stmt)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, nil // some drivers don't report counts (e.g. DDL)
	}
	return n, nil
}

// verifyServerDialect confirms the connected server actually is the
// requested engine — catches --dsn/--engine mismatches early instead of
// failing deep inside catalog queries. Probe failures are ignored: some
// engines restrict version views, and the catalog queries will surface
// real errors anyway.
func verifyServerDialect(ctx context.Context, db *sql.DB, d engine.Dialect) error {
	var query string
	var wants []string
	switch d {
	case engine.Postgres:
		query, wants = "SELECT version()", []string{"postgresql"}
	case engine.MySQL:
		// @@version_comment carries the product name ("MySQL Community
		// Server", "MariaDB Community Server"); VERSION() is bare digits.
		query, wants = "SELECT @@version_comment", []string{"mysql", "mariadb"}
	case engine.MSSQL:
		query, wants = "SELECT @@VERSION", []string{"microsoft sql server"}
	case engine.Oracle:
		query, wants = "SELECT banner FROM v$version WHERE ROWNUM = 1", []string{"oracle"}
	default:
		return nil // SQLite: the file/driver pair defines the engine
	}
	var banner string
	if err := db.QueryRowContext(ctx, query).Scan(&banner); err != nil {
		return nil
	}
	lower := strings.ToLower(banner)
	for _, w := range wants {
		if strings.Contains(lower, w) {
			return nil
		}
	}
	return fmt.Errorf("server identifies as %q, not %s — check --dsn/--engine", banner, d)
}

// backendID returns the identifier the lock sampler filters on:
// pg_backend_pid() for Postgres, CONNECTION_ID() for MySQL, @@SPID for
// SQL Server, SYS_CONTEXT SID for Oracle. SQLite has no session id (its
// sampler probes the file lock instead), so it returns 0 (unused).
func backendID(ctx context.Context, db *sql.DB, d engine.Dialect) (int64, error) {
	var id int64
	var q string
	switch d {
	case engine.MySQL:
		q = "SELECT CONNECTION_ID()"
	case engine.SQLite:
		return 0, nil
	case engine.Oracle:
		q = "SELECT CAST(SYS_CONTEXT('USERENV', 'SID') AS NUMBER) FROM DUAL"
	case engine.MSSQL:
		q = "SELECT @@SPID"
	default:
		q = "SELECT pg_backend_pid()"
	}
	err := db.QueryRowContext(ctx, q).Scan(&id)
	return id, err
}

// Lock sampling is adaptive: it starts at 1ms so short-lived locks in
// fast migrations are not lost between 10ms polls, then backs off to
// 10ms after lockSampleFastWindow. The first sample runs immediately and
// a final sweep runs when the migration finishes.
const (
	lockSampleFastInterval = time.Millisecond
	lockSampleInterval     = 10 * time.Millisecond
	lockSampleFastWindow   = 100 * time.Millisecond
)

// lockSampleDelay returns the polling interval for elapsed sampler time.
func lockSampleDelay(elapsed time.Duration) time.Duration {
	if elapsed < lockSampleFastWindow {
		return lockSampleFastInterval
	}
	return lockSampleInterval
}

// sampleLocks polls the engine's lock catalog while a migration executes,
// recording distinct (relation, mode) pairs and how long ungranted locks
// waited. SQLite has no lock catalog; it is probed via BEGIN IMMEDIATE.
func (r *Runner) sampleLocks(ctx context.Context, db *sql.DB, migID int64, stop <-chan struct{}, mu *sync.Mutex, seen map[string]bool, res *MigrationResult) {
	if r.dialect == engine.SQLite {
		r.sampleSQLiteLocks(ctx, db, stop, mu, seen, res)
		return
	}
	tracker := &lockTracker{mu: mu, seen: seen, res: res, firstWait: map[string]time.Time{}, index: map[string]int{}}

	sampleOnce := func() {
		rows, err := r.queryLocks(ctx, db, migID)
		if err != nil {
			return
		}
		tracker.noteSample()
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var rel, mode string
			var granted bool
			var waitHint float64
			if err := rows.Scan(&rel, &mode, &granted, &waitHint); err != nil {
				continue
			}
			tracker.record(rel, mode, granted, waitHint)
		}
	}

	sampleOnce()
	start := time.Now()
	interval := lockSampleFastInterval
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			sampleOnce()
			tracker.finalizeWaits()
			return
		case <-ctx.Done():
			tracker.finalizeWaits()
			return
		case <-ticker.C:
			sampleOnce()
			if next := lockSampleDelay(time.Since(start)); next != interval {
				interval = next
				ticker.Reset(interval)
			}
		}
	}
}

// queryLocks returns the current locks held/waited by the migration
// session: (relation, mode, granted, wait_seconds_hint).
func (r *Runner) queryLocks(ctx context.Context, db *sql.DB, migID int64) (*sql.Rows, error) {
	switch r.dialect {
	case engine.MSSQL:
		return db.QueryContext(ctx, `
			SELECT COALESCE(OBJECT_NAME(resource_associated_entity_id), request_mode),
			       request_mode, request_status = 'GRANT', 0
			FROM sys.dm_tran_locks
			WHERE request_session_id = ?
			  AND resource_type IN ('OBJECT', 'KEY', 'PAGE', 'RID', 'HOBT')`, migID)
	case engine.MySQL:
		return db.QueryContext(ctx, `
			SELECT COALESCE(ml.OBJECT_NAME, ml.LOCK_TYPE), ml.LOCK_TYPE, ml.LOCK_STATUS = 'GRANTED', 0
			FROM performance_schema.metadata_locks ml
			JOIN performance_schema.threads t ON t.THREAD_ID = ml.THREAD_ID
			WHERE t.PROCESSLIST_ID = ?
			  AND ml.OBJECT_TYPE IN ('TABLE', 'TABLESPACE')`, migID)
	case engine.Oracle:
		return db.QueryContext(ctx, `
			SELECT COALESCE(obj.object_name, l.type),
			       CASE GREATEST(NVL(l.lmode, 0), NVL(l.request, 0))
			         WHEN 1 THEN 'NULL'
			         WHEN 2 THEN 'ROW SHARE'
			         WHEN 3 THEN 'ROW EXCLUSIVE'
			         WHEN 4 THEN 'SHARE'
			         WHEN 5 THEN 'SHARE ROW EXCLUSIVE'
			         WHEN 6 THEN 'EXCLUSIVE'
			         ELSE 'UNKNOWN(' || GREATEST(NVL(l.lmode, 0), NVL(l.request, 0)) || ')'
			       END,
			       l.request = 0,
			       CASE WHEN l.request > 0 THEN NVL(l.ctime, 0) ELSE 0 END
			FROM v$lock l
			LEFT JOIN all_objects obj ON obj.object_id = l.id1 AND l.type = 'TM'
			WHERE l.sid = ?
			  AND l.type IN ('TM', 'TX')`, migID)
	default:
		return db.QueryContext(ctx, `
			SELECT COALESCE(c.relname, l.locktype), l.mode, l.granted, 0
			FROM pg_locks l
			LEFT JOIN pg_class c ON c.oid = l.relation
			WHERE l.pid = $1
			  AND l.locktype IN ('relation', 'extend', 'page', 'tuple', 'object')
			  AND l.mode <> 'AccessShareLock'`, migID)
	}
}

// lockTracker deduplicates observations and measures ungranted-lock wait
// times across samples.
type lockTracker struct {
	mu        *sync.Mutex
	seen      map[string]bool
	res       *MigrationResult
	firstWait map[string]time.Time
	index     map[string]int
}

func (t *lockTracker) noteSample() {
	t.mu.Lock()
	t.res.LockSamples++
	t.mu.Unlock()
}

func (t *lockTracker) record(rel, mode string, granted bool, waitHint float64) {
	key := rel + "|" + mode
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.seen[key] {
		t.seen[key] = true
		t.index[key] = len(t.res.Locks)
		t.res.Locks = append(t.res.Locks, LockObservation{Relation: rel, Mode: mode, Granted: granted})
	}
	idx := t.index[key]
	if !granted {
		if _, ok := t.firstWait[key]; !ok {
			t.firstWait[key] = now
		}
	} else if first, ok := t.firstWait[key]; ok {
		t.res.Locks[idx].WaitSeconds = now.Sub(first).Seconds()
		delete(t.firstWait, key)
	}
	if waitHint > t.res.Locks[idx].WaitSeconds {
		t.res.Locks[idx].WaitSeconds = waitHint
	}
}

func (t *lockTracker) finalizeWaits() {
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	for key, first := range t.firstWait {
		if idx, ok := t.index[key]; ok {
			if waited := now.Sub(first).Seconds(); waited > t.res.Locks[idx].WaitSeconds {
				t.res.Locks[idx].WaitSeconds = waited
			}
		}
	}
}

// sampleSQLiteLocks probes SQLite's database write lock: a non-blocking
// BEGIN IMMEDIATE on the sampler connection fails with SQLITE_BUSY exactly
// while the migration connection holds the RESERVED/write lock. The probe
// transaction is rolled back immediately, so it never blocks the migration
// beyond a busy-timeout wait of microseconds.
func (r *Runner) sampleSQLiteLocks(ctx context.Context, db *sql.DB, stop <-chan struct{}, mu *sync.Mutex, seen map[string]bool, res *MigrationResult) {
	_, _ = db.ExecContext(ctx, "PRAGMA busy_timeout = 0")
	const key = "main|WRITE LOCK"
	var heldSince time.Time
	var heldIdx = -1

	probe := func() {
		mu.Lock()
		res.LockSamples++
		mu.Unlock()
		_, err := db.ExecContext(ctx, "BEGIN IMMEDIATE")
		if err != nil {
			if !strings.Contains(strings.ToLower(err.Error()), "busy") &&
				!strings.Contains(strings.ToLower(err.Error()), "locked") {
				return
			}
			now := time.Now()
			mu.Lock()
			defer mu.Unlock()
			if !seen[key] {
				seen[key] = true
				heldIdx = len(res.Locks)
				res.Locks = append(res.Locks, LockObservation{
					Relation: "main (database)", Mode: "WRITE LOCK (probed)", Granted: true,
				})
				heldSince = now
			}
			return
		}
		_, _ = db.ExecContext(ctx, "ROLLBACK")
		if heldIdx >= 0 && !heldSince.IsZero() {
			mu.Lock()
			res.Locks[heldIdx].WaitSeconds = time.Since(heldSince).Seconds()
			heldSince = time.Time{}
			mu.Unlock()
		}
	}

	probe()
	start := time.Now()
	interval := lockSampleFastInterval
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			probe()
			if heldIdx >= 0 && !heldSince.IsZero() {
				mu.Lock()
				res.Locks[heldIdx].WaitSeconds = time.Since(heldSince).Seconds()
				mu.Unlock()
			}
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
			probe()
			if next := lockSampleDelay(time.Since(start)); next != interval {
				interval = next
				ticker.Reset(interval)
			}
		}
	}
}
