package schema

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestSnapshotSQLiteCollectsTableColumnsIndexesAndRows(t *testing.T) {
	db, err := sql.Open("sqlite", "file:snapshot-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	for _, stmt := range []string{
		`CREATE TABLE "odd""table" (id INTEGER PRIMARY KEY, label TEXT NOT NULL)`,
		`CREATE INDEX idx_odd_label ON "odd""table" (label)`,
		`INSERT INTO "odd""table" (label) VALUES ('one'), ('two')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}

	got, err := snapshotSQLite(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	info, ok := got[`main.odd"table`]
	if !ok {
		t.Fatalf("quoted table missing from snapshot: %#v", got)
	}
	if info.RowCount != 2 {
		t.Errorf("RowCount = %d, want 2", info.RowCount)
	}
	if info.Columns["label"] != "TEXT" {
		t.Errorf("label type = %q, want TEXT", info.Columns["label"])
	}
	if _, ok := info.Indexes["idx_odd_label"]; !ok {
		t.Errorf("index not captured: %#v", info.Indexes)
	}
}

func TestSnapshotSQLiteCapturesForeignKeysAndChecks(t *testing.T) {
	db, err := sql.Open("sqlite", "file:snapshot-constraints-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	for _, stmt := range []string{
		`CREATE TABLE parent (id INTEGER PRIMARY KEY)`,
		`CREATE TABLE child (
			id INTEGER PRIMARY KEY,
			parent_id INTEGER REFERENCES parent(id) ON DELETE CASCADE,
			amount INTEGER CHECK (amount > 0 AND amount <> 'x(y'),
			CHECK (id <> parent_id)
		)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}

	got, err := snapshotSQLite(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	info, ok := got["main.child"]
	if !ok {
		t.Fatalf("child table missing: %#v", got)
	}

	var fkDef string
	checks := 0
	for name, def := range info.Constraints {
		if strings.HasPrefix(def, "FOREIGN KEY") {
			fkDef = def
			if !strings.Contains(def, "REFERENCES parent (id)") || !strings.Contains(def, "ON DELETE CASCADE") {
				t.Errorf("unexpected FK definition %q (%s)", def, name)
			}
		}
		if strings.HasPrefix(def, "CHECK") {
			checks++
		}
	}
	if fkDef == "" {
		t.Errorf("foreign key not captured: %#v", info.Constraints)
	}
	if checks != 2 {
		t.Errorf("captured %d CHECK constraints, want 2: %#v", checks, info.Constraints)
	}
}

func TestExtractChecksIgnoresParensInStrings(t *testing.T) {
	got := extractChecks(`CREATE TABLE t (a TEXT CHECK (a <> ')x' AND a <> '('), b INT)`)
	if len(got) != 1 || !strings.Contains(got[0], `a <> ')x'`) {
		t.Fatalf("extractChecks = %q", got)
	}
}
