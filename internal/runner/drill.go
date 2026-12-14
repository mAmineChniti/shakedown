package runner

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mAmineChniti/shakedown/internal/checks"
	"github.com/mAmineChniti/shakedown/internal/engine"
	"github.com/mAmineChniti/shakedown/internal/schema"
)

// restoreDrill holds the pre-migration snapshot and native-tooling
// backup used to prove the restore path works: dump the initial state,
// run the migrations, restore the dump into a side database, and
// verify the restored state matches the initial snapshot exactly
// (schema and contents). It complements down-migration verification —
// it cannot prove a down migration restores destroyed data, and down
// migrations cannot prove a backup restores at all.
type restoreDrill struct {
	dialect   engine.Dialect
	be        engine.BackupEngine
	dir       string
	dumpPath  string
	initial   map[string]schema.TableInfo
	initialFP map[string]string
	skip      string // non-empty: drill skipped, this explains why
}

func drillUnsupportedReason(d engine.Dialect) string {
	switch d {
	case engine.MSSQL:
		return "restore drill unsupported for mssql: scratch state lives in master, which cannot be restored side-by-side"
	case engine.Oracle:
		return "restore drill unsupported for oracle: Data Pump needs DIRECTORY objects and privileges the scratch user may not have"
	default:
		return fmt.Sprintf("restore drill unsupported for %s: no engine-native dump/restore", d)
	}
}

// setupRestoreDrill captures the initial snapshot and dumps it with
// engine-native tooling. It never fails the run: any problem becomes
// a skip reason reported as an informational finding.
func setupRestoreDrill(ctx context.Context, eng engine.Engine, db *sql.DB, dialect engine.Dialect) *restoreDrill {
	d := &restoreDrill{dialect: dialect}
	be, ok := eng.(engine.BackupEngine)
	if !ok {
		d.skip = drillUnsupportedReason(dialect)
		return d
	}
	d.be = be

	initial, err := schema.Snapshot(ctx, db, dialect)
	if err != nil {
		d.skip = "pre-drill snapshot failed: " + err.Error()
		return d
	}
	d.initial = initial

	fp, fpErrs := schema.Fingerprints(ctx, db, dialect, initial)
	if len(fpErrs) > 0 {
		names := make([]string, 0, len(fpErrs))
		for name := range fpErrs {
			names = append(names, name)
		}
		sort.Strings(names)
		d.skip = "content fingerprinting failed for table(s) " + strings.Join(names, ", ") + "; drill needs full fidelity"
		return d
	}
	d.initialFP = fp

	dir, err := os.MkdirTemp("", "shakedown-drill-")
	if err != nil {
		d.skip = "creating drill workspace failed: " + err.Error()
		return d
	}
	d.dir = dir
	d.dumpPath = filepath.Join(dir, "backup.dump")
	if err := be.DumpTo(ctx, d.dumpPath); err != nil {
		d.skip = "dump failed: " + err.Error()
		return d
	}
	return d
}

// restoreAndCompare restores the dump into a drill database and diffs
// it against the initial snapshot. Tooling failures are warnings (the
// drill could not run); a successfully restored database that does
// not match is critical (the restore path itself is broken).
func (d *restoreDrill) restoreAndCompare(ctx context.Context) []checks.Finding {
	finding := func(sev checks.Severity, msg, evidence string) []checks.Finding {
		return []checks.Finding{{Check: "restore-drill", Severity: sev, Message: msg, Evidence: evidence}}
	}
	if d.skip != "" {
		return finding(checks.Info, "restore drill skipped", d.skip)
	}
	defer func() { _ = os.RemoveAll(d.dir) }()

	drillDB, cleanup, err := d.be.RestoreTo(ctx, d.dumpPath)
	if err != nil {
		return finding(checks.Warning, "restore drill could not restore the snapshot", err.Error())
	}
	defer func() { _ = cleanup() }()

	after, err := schema.Snapshot(ctx, drillDB, d.dialect)
	if err != nil {
		return finding(checks.Warning, "post-restore snapshot failed", err.Error())
	}
	afterFP, fpErrs := schema.Fingerprints(ctx, drillDB, d.dialect, after)
	if len(fpErrs) > 0 {
		names := make([]string, 0, len(fpErrs))
		for name := range fpErrs {
			names = append(names, name)
		}
		sort.Strings(names)
		return finding(checks.Warning, "post-restore fingerprinting failed", strings.Join(names, ", "))
	}

	// Snapshot keys may be schema-qualified (MySQL: "shakedown.users");
	// the drill database has a different schema name, so re-key both
	// sides by bare table name before comparing.
	initial := rekeyTables(d.initial)
	restored := rekeyTables(after)
	initialFP := rekeyFingerprints(d.initialFP)
	restoredFP := rekeyFingerprints(afterFP)

	var evidence []string
	if diffs := schema.Diff(initial, restored); len(diffs) > 0 {
		evidence = append(evidence, "schema: "+strings.Join(diffs, "; "))
	}
	if diffs := schema.DiffFingerprints(initialFP, restoredFP); len(diffs) > 0 {
		evidence = append(evidence, "contents: "+strings.Join(diffs, ", "))
	}
	if len(evidence) > 0 {
		return []checks.Finding{{
			Check: "restore-drill", Severity: checks.Critical,
			Message:    "restored database does not match the pre-migration snapshot",
			Evidence:   strings.Join(evidence, "; "),
			Suggestion: "the backup/restore path does not reproduce the original state; investigate dump tooling and restore ordering (constraints, sequences)",
		}}
	}
	return finding(checks.Info,
		"restore drill passed: restored database matches the pre-migration snapshot (schema and contents)",
		fmt.Sprintf("%d table(s) compared", len(d.initial)))
}

// tableKeyName strips any schema qualification from a snapshot key.
func tableKeyName(key string) string {
	if i := strings.LastIndex(key, "."); i >= 0 {
		return key[i+1:]
	}
	return key
}

func rekeyTables(in map[string]schema.TableInfo) map[string]schema.TableInfo {
	out := make(map[string]schema.TableInfo, len(in))
	for key, t := range in {
		name := t.Name
		if name == "" {
			name = tableKeyName(key)
		}
		// Index/constraint definitions embed the schema name
		// ("INDEX x ON shakedown.users (...)"); strip it so the
		// side database's definitions compare equal.
		if t.Schema != "" {
			prefix := t.Schema + "."
			strip := func(m map[string]string) map[string]string {
				if m == nil {
					return nil
				}
				out := make(map[string]string, len(m))
				for name, def := range m {
					out[name] = strings.ReplaceAll(def, prefix, "")
				}
				return out
			}
			t.Indexes = strip(t.Indexes)
			t.Constraints = strip(t.Constraints)
		}
		out[tableKeyName(name)] = t
	}
	return out
}

func rekeyFingerprints(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for key, hash := range in {
		out[tableKeyName(key)] = hash
	}
	return out
}
