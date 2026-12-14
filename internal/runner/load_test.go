package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mAmineChniti/shakedown/internal/engine"
	"github.com/mAmineChniti/shakedown/internal/engine/sqlite"
	"github.com/mAmineChniti/shakedown/internal/schema"
)

func TestLoadTargetsSortedWithFirstColumn(t *testing.T) {
	before := map[string]schema.TableInfo{
		"zeta":  {Name: "zeta", Columns: map[string]string{"b": "INT", "a": "TEXT"}},
		"alpha": {Name: "alpha", Columns: map[string]string{"id": "INT"}},
		"bare":  {Name: "bare"},
	}
	got := loadTargets(before, engine.Postgres)
	if len(got) != 3 {
		t.Fatalf("targets = %d, want 3 (%+v)", len(got), got)
	}
	// Sorted by table name; writer column is the alphabetically first.
	if got[0].table != `"alpha"` || got[0].writeCol != `"id"` {
		t.Errorf("target[0] = %+v, want alpha/id", got[0])
	}
	if got[1].table != `"bare"` || got[1].writeCol != "" {
		t.Errorf("target[1] = %+v, want bare with no write column", got[1])
	}
	if got[2].table != `"zeta"` || got[2].writeCol != `"a"` {
		t.Errorf("target[2] = %+v, want zeta/a", got[2])
	}
	// MySQL uses backticks and MSSQL brackets.
	if my := loadTargets(before, engine.MySQL); my[0].table != "`alpha`" || my[0].writeCol != "`id`" {
		t.Errorf("mysql target[0] = %+v", my[0])
	}
	if ms := loadTargets(before, engine.MSSQL); ms[0].table != "[alpha]" || ms[0].writeCol != "[id]" {
		t.Errorf("mssql target[0] = %+v", ms[0])
	}
}

func TestConcurrentLoadOnSQLite(t *testing.T) {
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
		`INSERT INTO items VALUES ('a'), ('b'), ('c'), ('d'), ('e')`,
		`CREATE TABLE notes (body TEXT)`,
		`INSERT INTO notes VALUES ('x')`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	_ = db.Close()

	writeMig := func(name, sql string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(sql), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// The recursive-CTE statement keeps the migration running long
	// enough for the load workers to be scheduled and run queries.
	up := writeMig("001_items.sql",
		"WITH RECURSIVE cnt(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM cnt WHERE x < 500000) SELECT COUNT(*) FROM cnt;\n"+
			"ALTER TABLE items ADD COLUMN note TEXT;")
	writeMig("001_items.down.sql", "ALTER TABLE items DROP COLUMN note;")

	results, err := New(eng, WithConcurrentLoad(1, 1)).Run(ctx, []string{up})
	if err != nil {
		t.Fatalf("run with load: %v", err)
	}
	if len(results) != 1 || results[0].Err != "" {
		t.Fatalf("unexpected results: %+v", results)
	}
	load := results[0].Load
	if load == nil {
		t.Fatal("Load is nil with --concurrent-load enabled")
	}
	if load.Readers != 1 || load.Writers != 1 || load.Tables != 2 {
		t.Errorf("load config = %+v, want 1 reader, 1 writer, 2 tables", load)
	}
	if load.Queries == 0 {
		t.Errorf("load ran zero queries: %+v", load)
	}
	// The writers' self-assign UPDATEs must not disturb rollback
	// verification: down restores the schema and (small DB) contents.
	for _, f := range results[0].Rollback {
		if strings.Contains(f.Message, "differ after rollback") {
			t.Errorf("rollback disturbed by load writers: %+v", f)
		}
	}

	// Default (no option) keeps results load-free.
	results2, err := New(eng).Run(ctx, []string{up})
	if err != nil {
		t.Fatalf("run without load: %v", err)
	}
	if len(results2) != 1 || results2[0].Load != nil {
		t.Fatalf("Load must be nil when load is off: %+v", results2)
	}
}

// TestLoadWorkersRunQueries exercises startLoad directly with an
// explicit dwell time, isolating worker mechanics from migration
// duration (which TestConcurrentLoadOnSQLite covers end to end).
func TestLoadWorkersRunQueries(t *testing.T) {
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
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(ctx, `CREATE TABLE items (val TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO items VALUES ('a'), ('b')`); err != nil {
		t.Fatal(err)
	}

	before := map[string]schema.TableInfo{
		"items": {Name: "items", Columns: map[string]string{"val": "TEXT"}},
	}
	h := startLoad(ctx, db, loadTargets(before, engine.SQLite), 1, 1)
	time.Sleep(150 * time.Millisecond)
	stats := h.stop()
	if stats.Readers != 1 || stats.Writers != 1 || stats.Tables != 1 {
		t.Errorf("stats config = %+v, want 1/1/1", stats)
	}
	if stats.Queries == 0 {
		t.Errorf("workers ran zero queries in 150ms: %+v", stats)
	}
	if stats.MaxLatency == 0 {
		t.Errorf("max latency never recorded: %+v", stats)
	}
	// Values must be untouched by the writers' self-assign UPDATEs.
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM items WHERE val IN ('a','b')`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("items rows changed by load writers: count=%d, want 2", n)
	}
}
