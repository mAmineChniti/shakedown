package synth

import (
	"context"
	"database/sql"
	"testing"

	"github.com/mAmineChniti/shakedown/internal/engine"
	_ "modernc.org/sqlite"
)

func TestGenerateSQLiteExactRequestedRows(t *testing.T) {
	db, err := sql.Open("sqlite", "file:synth-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`CREATE TABLE orders (id INTEGER PRIMARY KEY, label TEXT)`); err != nil {
		t.Fatal(err)
	}

	if err := Generate(context.Background(), db, engine.SQLite, map[string]int64{"orders": 3}); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.QueryRow(`SELECT count(*) FROM orders`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("generated %d rows, want exactly 3", count)
	}
}
