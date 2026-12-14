package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mAmineChniti/shakedown/internal/checks"
	"github.com/mAmineChniti/shakedown/internal/engine"
	"github.com/mAmineChniti/shakedown/internal/engine/sqlite"
)

func drillFindings(t *testing.T, results []MigrationResult) []checks.Finding {
	t.Helper()
	var out []checks.Finding
	for _, r := range results {
		for _, f := range r.Findings {
			if f.Check == "restore-drill" {
				out = append(out, f)
			}
		}
	}
	return out
}

func sqliteDrillFixture(t *testing.T) (engine.Engine, string, func()) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "scratch.db")
	eng, err := sqlite.New(ctx, engine.Options{DSN: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	db, err := eng.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE items (val TEXT)`,
		`INSERT INTO items VALUES ('a'), ('b'), ('c')`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	_ = db.Close()

	write := func(name, sql string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(sql), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	up := write("001_items.sql", "ALTER TABLE items ADD COLUMN note TEXT;")
	write("001_items.down.sql", "ALTER TABLE items DROP COLUMN note;")
	return eng, up, func() { _ = eng.Teardown(ctx) }
}

func TestRestoreDrillOnSQLite(t *testing.T) {
	ctx := context.Background()
	eng, up, done := sqliteDrillFixture(t)
	defer done()

	results, err := New(eng, WithRestoreDrill(true)).Run(ctx, []string{up})
	if err != nil {
		t.Fatalf("run with drill: %v", err)
	}
	if len(results) != 1 || results[0].Err != "" {
		t.Fatalf("unexpected results: %+v", results)
	}
	fs := drillFindings(t, results)
	if len(fs) != 1 {
		t.Fatalf("drill findings = %+v, want exactly one pass finding", fs)
	}
	f := fs[0]
	if f.Severity != checks.Info || !strings.Contains(f.Message, "restore drill passed") {
		t.Errorf("drill finding = %+v, want info pass", f)
	}
	if !strings.Contains(f.Evidence, "1 table(s) compared") {
		t.Errorf("drill evidence = %q", f.Evidence)
	}

	// Off by default: no drill findings at all.
	results2, err := New(eng).Run(ctx, []string{up})
	if err != nil {
		t.Fatalf("run without drill: %v", err)
	}
	if fs := drillFindings(t, results2); len(fs) != 0 {
		t.Errorf("drill findings without the flag: %+v", fs)
	}
}

// noBackupEngine hides sqlite's BackupEngine implementation so the
// drill's assertion fails and the skip path runs.
type noBackupEngine struct{ engine.Engine }

func TestRestoreDrillSkippedWithoutBackupEngine(t *testing.T) {
	ctx := context.Background()
	eng, up, done := sqliteDrillFixture(t)
	defer done()

	results, err := New(noBackupEngine{eng}, WithRestoreDrill(true)).Run(ctx, []string{up})
	if err != nil {
		t.Fatalf("run with unsupported drill: %v", err)
	}
	if len(results) != 1 || results[0].Err != "" {
		t.Fatalf("unexpected results: %+v", results)
	}
	fs := drillFindings(t, results)
	if len(fs) != 1 {
		t.Fatalf("drill findings = %+v, want one skip finding", fs)
	}
	f := fs[0]
	if f.Severity != checks.Info || !strings.Contains(f.Message, "restore drill skipped") {
		t.Errorf("drill finding = %+v, want info skip", f)
	}
	if !strings.Contains(f.Evidence, "unsupported") {
		t.Errorf("skip evidence = %q, want unsupported reason", f.Evidence)
	}
}
