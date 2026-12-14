package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mAmineChniti/shakedown/internal/checks"
	"github.com/mAmineChniti/shakedown/internal/engine"
	"github.com/mAmineChniti/shakedown/internal/engine/sqlite"
)

func TestLoadMigrationsRecursive(t *testing.T) {
	dir := t.TempDir()
	nested := filepath.Join(dir, "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "001_a.sql"), []byte("SELECT 1;"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "002_b.sql"), []byte("SELECT 2;"), 0o644); err != nil {
		t.Fatal(err)
	}
	files, err := LoadMigrations([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("got %d files, want 2", len(files))
	}
}

// TestChecksumCatchesValueDriftAfterRollback: the down migration restores
// the row count and schema but writes a wrong value. Row-count checks pass;
// only the content checksum can see the drift.
func TestChecksumCatchesValueDriftAfterRollback(t *testing.T) {
	down := `UPDATE items SET val = 'z' WHERE val = 'temp';`
	results := runChecksumScenario(t, down, true)
	msgs := rollbackMessages(results)
	found := false
	for _, f := range results[0].Rollback {
		if f.Check == "rollback-data" && f.Severity == checks.Critical {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected critical rollback-data finding, got rollback=%v (msgs=%v)", results[0].Rollback, msgs)
	}
}

func TestChecksumVerifiesRestoredValues(t *testing.T) {
	down := `UPDATE items SET val = 'a' WHERE val = 'temp';`
	results := runChecksumScenario(t, down, true)
	for _, f := range results[0].Rollback {
		if f.Check == "rollback-data" && f.Severity >= checks.Warning {
			t.Fatalf("correct rollback flagged: %+v", f)
		}
	}
	found := false
	for _, f := range results[0].Rollback {
		if f.Message == "table contents restored after rollback (checksum match)" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected checksum-match info finding, got %v", results[0].Rollback)
	}
}

func TestAutoChecksumCatchesValueDriftOnSmallDatabase(t *testing.T) {
	// No --checksum flag, but the scratch DB is tiny: fingerprinting
	// enables itself and catches the value drift.
	down := `UPDATE items SET val = 'z' WHERE val = 'temp';`
	results := runChecksumScenario(t, down, false)
	found := false
	for _, f := range results[0].Rollback {
		if f.Check == "rollback-data" && f.Severity == checks.Critical {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected auto-checksum critical rollback-data finding, got %v", results[0].Rollback)
	}
}

func TestLargeDatabaseSkipsAutoChecksum(t *testing.T) {
	// Above the auto cap (and without --checksum), values are not
	// verified: drift stays invisible at warning+, but the informational
	// "values not verified" note must appear.
	old := autoChecksumMaxRows
	autoChecksumMaxRows = 0
	defer func() { autoChecksumMaxRows = old }()

	down := `UPDATE items SET val = 'z' WHERE val = 'temp';`
	results := runChecksumScenario(t, down, false)
	noteFound := false
	for _, f := range results[0].Rollback {
		if f.Check == "rollback-data" && f.Severity >= checks.Warning {
			t.Fatalf("above auto cap must not catch value drift at warning+, got %+v", f)
		}
		if f.Check == "rollback-data" && f.Severity == checks.Info {
			noteFound = true
		}
	}
	if !noteFound {
		t.Fatalf("expected informational values-not-verified note, got %v", results[0].Rollback)
	}
}

func TestPerStatementAttribution(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "scratch.db")
	eng, err := sqlite.New(ctx, engine.Options{DSN: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Teardown(ctx) }()
	db, err := eng.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE items (val TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO items VALUES ('a')`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	upPath := filepath.Join(dir, "001_multi.sql")
	if err := os.WriteFile(upPath, []byte("INSERT INTO items VALUES ('b');\nDELETE FROM items WHERE val = 'a';"), 0o644); err != nil {
		t.Fatal(err)
	}
	results, err := New(eng).Run(ctx, []string{upPath})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(results) != 1 || results[0].Err != "" {
		t.Fatalf("unexpected results: %+v", results)
	}
	stmts := results[0].Statements
	if len(stmts) != 2 {
		t.Fatalf("statements=%d want 2 (%+v)", len(stmts), stmts)
	}
	if stmts[0].Index != 1 || stmts[0].RowsAffected != 1 || !strings.Contains(stmts[0].Preview, "INSERT") {
		t.Errorf("stmt1 wrong: %+v", stmts[0])
	}
	if stmts[1].Index != 2 || stmts[1].RowsAffected != 1 || !strings.Contains(stmts[1].Preview, "DELETE") {
		t.Errorf("stmt2 wrong: %+v", stmts[1])
	}
	// The DELETE probe finding must be attributed to statement 2.
	found := false
	for _, f := range results[0].Findings {
		if f.Statement == 2 && strings.Contains(f.Message, "DELETE will remove") {
			found = true
		}
	}
	if !found {
		t.Errorf("expected statement-2 DELETE finding, got %+v", results[0].Findings)
	}
}

func TestLockSampleDelayAdapts(t *testing.T) {
	cases := []struct {
		elapsed time.Duration
		want    time.Duration
	}{
		{0, lockSampleFastInterval},
		{lockSampleFastWindow - time.Millisecond, lockSampleFastInterval},
		{lockSampleFastWindow, lockSampleInterval},
		{time.Second, lockSampleInterval},
	}
	for _, tc := range cases {
		if got := lockSampleDelay(tc.elapsed); got != tc.want {
			t.Errorf("lockSampleDelay(%s) = %s, want %s", tc.elapsed, got, tc.want)
		}
	}
}

func TestSQLiteLockSamplerProbesWriteLock(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "scratch.db")
	eng, err := sqlite.New(ctx, engine.Options{DSN: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Teardown(ctx) }()

	holder, err := eng.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Close() }()
	if _, err := holder.ExecContext(ctx, `CREATE TABLE items (val TEXT)`); err != nil {
		t.Fatal(err)
	}

	sampler, err := eng.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sampler.Close() }()
	sampler.SetMaxOpenConns(1)

	// Hold the write lock from the holder connection.
	if _, err := holder.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	if _, err := holder.ExecContext(ctx, `INSERT INTO items VALUES ('x')`); err != nil {
		t.Fatalf("holder insert: %v", err)
	}

	var mu sync.Mutex
	seen := map[string]bool{}
	res := &MigrationResult{}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		New(eng).sampleSQLiteLocks(ctx, sampler, stop, &mu, seen, res)
	}()
	time.Sleep(120 * time.Millisecond)
	if _, err := holder.ExecContext(ctx, "ROLLBACK"); err != nil {
		t.Fatalf("holder rollback: %v", err)
	}
	// Let the sampler observe the lock released, then stop it.
	time.Sleep(60 * time.Millisecond)
	close(stop)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("sampler did not stop")
	}

	if len(res.Locks) != 1 {
		t.Fatalf("locks=%v want exactly the probed write lock", res.Locks)
	}
	if res.Locks[0].Mode != "WRITE LOCK (probed)" || !res.Locks[0].Granted {
		t.Errorf("lock wrong: %+v", res.Locks[0])
	}
	if res.Locks[0].WaitSeconds <= 0 {
		t.Errorf("expected positive held duration, got %+v", res.Locks[0])
	}
	if res.LockSamples == 0 {
		t.Errorf("expected sampler poll count to be recorded")
	}
}

func TestRequireRollbackMakesMissingDownCritical(t *testing.T) {
	results := runNoDownScenario(t, true)
	found := false
	for _, f := range results[0].Rollback {
		if f.Check == "rollback" && f.Severity == checks.Critical {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected critical rollback finding with --require-rollback, got %v", results[0].Rollback)
	}

	results = runNoDownScenario(t, false)
	for _, f := range results[0].Rollback {
		if f.Check == "rollback" && f.Severity != checks.Info {
			t.Fatalf("missing down migration should stay informational without --require-rollback, got %+v", f)
		}
	}
}

func runNoDownScenario(t *testing.T, requireRollback bool) []MigrationResult {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "scratch.db")

	eng, err := sqlite.New(ctx, engine.Options{DSN: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Teardown(ctx) }()

	db, err := eng.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE items (val TEXT)`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	upPath := filepath.Join(dir, "001_change.sql")
	if err := os.WriteFile(upPath, []byte(`INSERT INTO items VALUES ('x');`), 0o644); err != nil {
		t.Fatal(err)
	}

	results, err := New(eng, WithRequireRollback(requireRollback)).Run(ctx, []string{upPath})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(results) != 1 || results[0].Err != "" {
		t.Fatalf("unexpected results: %+v", results)
	}
	return results
}

func rollbackMessages(results []MigrationResult) []string {
	var msgs []string
	for _, r := range results {
		for _, f := range r.Rollback {
			msgs = append(msgs, f.Message)
		}
	}
	return msgs
}

func runChecksumScenario(t *testing.T, down string, checksum bool) []MigrationResult {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "scratch.db")

	eng, err := sqlite.New(ctx, engine.Options{DSN: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Teardown(ctx) }()

	db, err := eng.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE items (val TEXT)`,
		`INSERT INTO items VALUES ('a'), ('b')`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()

	upPath := filepath.Join(dir, "001_change.sql")
	if err := os.WriteFile(upPath, []byte(`UPDATE items SET val = 'temp' WHERE val = 'a';`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "001_change.down.sql"), []byte(down), 0o644); err != nil {
		t.Fatal(err)
	}

	results, err := New(eng, WithChecksum(checksum)).Run(ctx, []string{upPath})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(results) != 1 || results[0].Err != "" {
		t.Fatalf("unexpected results: %+v", results)
	}
	return results
}
