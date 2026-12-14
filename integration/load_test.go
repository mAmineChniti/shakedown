package integration

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mAmineChniti/shakedown/internal/engine"
	"github.com/mAmineChniti/shakedown/internal/engine/mssql"
	"github.com/mAmineChniti/shakedown/internal/engine/mysql"
	"github.com/mAmineChniti/shakedown/internal/engine/oracle"
	"github.com/mAmineChniti/shakedown/internal/engine/postgres"
	"github.com/mAmineChniti/shakedown/internal/engine/sqlite"
	"github.com/mAmineChniti/shakedown/internal/runner"
)

// TestConcurrentLoad verifies the opt-in concurrent workload (#2): while
// a migration needing an exclusive-ish lock runs, background readers and
// writers actually execute queries against the pre-existing tables — and
// their value-preserving writes leave rollback verification undisturbed.
func TestConcurrentLoad(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test requires Docker; skipping under -short")
	}
	name := envOr("SHAKEDOWN_ENGINE", "postgres")
	var eng engine.Engine
	var err error
	switch name {
	case "postgres":
		eng, err = postgres.New(context.Background(), engine.Options{
			Progress: os.Stderr, Engine: engine.Postgres, Version: envOr("SHAKEDOWN_VERSION", "16")})
	case "mysql":
		eng, err = mysql.New(context.Background(), engine.Options{
			Progress: os.Stderr, Engine: engine.MySQL, Version: envOr("SHAKEDOWN_VERSION", "8.4")})
	case "sqlite":
		eng, err = sqlite.New(context.Background(), engine.Options{Engine: engine.SQLite})
	case "mssql":
		eng, err = mssql.New(context.Background(), engine.Options{
			Progress: os.Stderr, Engine: engine.MSSQL, Version: envOr("SHAKEDOWN_VERSION", "2022-latest")})
	case "oracle":
		eng, err = oracle.New(context.Background(), engine.Options{
			Progress: os.Stderr, Engine: engine.Oracle, Version: envOr("SHAKEDOWN_VERSION", "23-slim-faststart")})
	default:
		t.Fatalf("unknown SHAKEDOWN_ENGINE %q", name)
	}
	if err != nil {
		t.Fatalf("provision %s: %v", name, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	defer func() {
		tctx, c := context.WithTimeout(context.Background(), 30*time.Second)
		defer c()
		_ = eng.Teardown(tctx)
	}()

	baseline, err := os.ReadFile(filepath.Join("..", "testdata", "baseline_"+name+".sql"))
	if err != nil {
		t.Fatalf("read baseline: %v", err)
	}
	resetAndLoad(t, ctx, eng, baseline)

	// The busy statement (recursive count to ~1e6) keeps the migration
	// running long enough for the load workers to be scheduled and run
	// queries; a lone ALTER would finish in microseconds. Syntax and
	// recursion caps are per-dialect; DROP COLUMN below is uniform.
	var busy, alter string
	switch engine.Dialect(name) {
	case engine.MSSQL: // no COLUMN keyword, no RECURSIVE keyword
		busy = "WITH nums(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM nums WHERE n < 1000000) SELECT COUNT(*) FROM nums OPTION (MAXRECURSION 1000000);"
		alter = "ALTER TABLE users ADD load_probe NVARCHAR(100);"
	case engine.Oracle:
		busy = "SELECT COUNT(*) FROM (SELECT LEVEL AS x FROM DUAL CONNECT BY LEVEL <= 1000000);"
		alter = "ALTER TABLE users ADD COLUMN load_probe VARCHAR2(100);"
	case engine.MySQL:
		// Digit cross-join count (10^6 combos), like the baseline
		// fixtures: works on MySQL 8 and MariaDB alike, unlike
		// recursive CTEs (MySQL caps depth at 1000 by default and
		// MariaDB lacks cte_max_recursion_depth).
		var b strings.Builder
		b.WriteString("SELECT COUNT(*) FROM ")
		for i := 1; i <= 6; i++ {
			if i > 1 {
				b.WriteString(", ")
			}
			b.WriteString("(SELECT 0 AS x UNION ALL SELECT 1 UNION ALL SELECT 2 UNION ALL SELECT 3 UNION ALL SELECT 4 UNION ALL SELECT 5 UNION ALL SELECT 6 UNION ALL SELECT 7 UNION ALL SELECT 8 UNION ALL SELECT 9) d")
			b.WriteString(string(rune('0' + i)))
		}
		busy = b.String() + ";"
		alter = "ALTER TABLE users ADD COLUMN load_probe TEXT;"
	default:
		busy = "WITH RECURSIVE cnt(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM cnt WHERE x < 1000000) SELECT COUNT(*) FROM cnt;"
		alter = "ALTER TABLE users ADD COLUMN load_probe TEXT;"
	}
	upSQL := busy + "\n" + alter
	dir := t.TempDir()
	up := filepath.Join(dir, "001_load_probe.sql")
	if err := os.WriteFile(up, []byte(upSQL), 0o644); err != nil {
		t.Fatal(err)
	}
	down := filepath.Join(dir, "001_load_probe.down.sql")
	if err := os.WriteFile(down, []byte("ALTER TABLE users DROP COLUMN load_probe;"), 0o644); err != nil {
		t.Fatal(err)
	}

	results, runErr := runner.New(eng, runner.WithConcurrentLoad(1, 1)).Run(ctx, []string{up})
	if runErr != nil {
		t.Fatalf("run with load: %v", runErr)
	}
	if len(results) != 1 || results[0].Err != "" {
		t.Fatalf("unexpected results: %+v", results)
	}
	res := results[0]
	if res.Load == nil {
		t.Fatal("Load is nil with concurrent load enabled")
	}
	if res.Load.Readers != 1 || res.Load.Writers != 1 {
		t.Errorf("load workers = %d readers/%d writers, want 1/1", res.Load.Readers, res.Load.Writers)
	}
	if res.Load.Tables == 0 {
		t.Error("load targeted no tables")
	}
	if res.Load.Queries == 0 {
		t.Errorf("load executed no queries: %+v", res.Load)
	}
	t.Logf("load stats: %+v; locks observed: %d (samples %d)", res.Load, len(res.Locks), res.LockSamples)
	for _, f := range res.Rollback {
		if strings.Contains(f.Message, "differ after rollback") {
			t.Errorf("load writers disturbed rollback verification: %+v", f)
		}
	}
}
