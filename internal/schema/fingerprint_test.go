package schema

import (
	"context"
	"database/sql"
	"testing"

	"github.com/mAmineChniti/shakedown/internal/engine"
	_ "modernc.org/sqlite"
)

func mustExec(t *testing.T, db *sql.DB, stmts ...string) {
	t.Helper()
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

func TestFingerprintsOrderIndependentButValueSensitive(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", "file:fingerprint-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	mustExec(t, db,
		`CREATE TABLE items (id INTEGER, val TEXT, blob BLOB, note TEXT)`,
		`INSERT INTO items VALUES (1, 'a', x'00ff', NULL), (2, 'b', x'0102', 'hi')`,
	)

	snap, err := snapshotSQLite(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	fp1, errs := Fingerprints(ctx, db, engine.SQLite, snap)
	if len(errs) != 0 {
		t.Fatalf("unexpected fingerprint errors: %v", errs)
	}
	before := fp1["main.items"]
	if before == "" {
		t.Fatalf("no fingerprint for main.items: %v", fp1)
	}

	// Same values, rebuilt in a different physical order: must still match.
	mustExec(t, db,
		`DELETE FROM items`,
		`INSERT INTO items VALUES (2, 'b', x'0102', 'hi'), (1, 'a', x'00ff', NULL)`,
	)
	fp2, _ := Fingerprints(ctx, db, engine.SQLite, snap)
	if diffs := DiffFingerprints(fp1, fp2); len(diffs) != 0 {
		t.Fatalf("reordered identical rows fingerprinted differently: %v", diffs)
	}

	// Same row count, one value changed: must differ (counts cannot see this).
	mustExec(t, db, `UPDATE items SET val = 'z' WHERE id = 1`)
	fp3, _ := Fingerprints(ctx, db, engine.SQLite, snap)
	if diffs := DiffFingerprints(fp1, fp3); len(diffs) != 1 || diffs[0] != "main.items" {
		t.Fatalf("changed value not detected: %v", diffs)
	}
}
