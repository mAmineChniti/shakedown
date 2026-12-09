package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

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

func TestWithoutChecksumValueDriftIsInvisible(t *testing.T) {
	down := `UPDATE items SET val = 'z' WHERE val = 'temp';`
	results := runChecksumScenario(t, down, false)
	for _, f := range results[0].Rollback {
		if f.Check == "rollback-data" {
			t.Fatalf("checksum off but rollback-data finding emitted: %+v", f)
		}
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
