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

// TestRestoreDrill verifies the opt-in snapshot/restore drill (#4) end
// to end: the pre-migration state is dumped with engine-native
// tooling, migrations mutate it, and the dump is restored into a side
// database that must match the initial snapshot. MSSQL (scratch
// state in master) and Oracle (Data Pump privileges) skip with an
// informational finding instead.
func TestRestoreDrill(t *testing.T) {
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

	var alter string
	switch engine.Dialect(name) {
	case engine.MSSQL: // no COLUMN keyword
		alter = "ALTER TABLE users ADD drill_probe NVARCHAR(100);"
	case engine.Oracle:
		alter = "ALTER TABLE users ADD COLUMN drill_probe VARCHAR2(100);"
	default:
		alter = "ALTER TABLE users ADD COLUMN drill_probe TEXT;"
	}
	dir := t.TempDir()
	up := filepath.Join(dir, "001_drill_probe.sql")
	if err := os.WriteFile(up, []byte(alter), 0o644); err != nil {
		t.Fatal(err)
	}
	down := filepath.Join(dir, "001_drill_probe.down.sql")
	if err := os.WriteFile(down, []byte("ALTER TABLE users DROP COLUMN drill_probe;"), 0o644); err != nil {
		t.Fatal(err)
	}

	results, runErr := runner.New(eng, runner.WithRestoreDrill(true)).Run(ctx, []string{up})
	if runErr != nil {
		t.Fatalf("run with drill: %v", runErr)
	}
	if len(results) != 1 || results[0].Err != "" {
		t.Fatalf("unexpected results: %+v", results)
	}

	var drillMsg, drillEvidence string
	found := false
	for _, f := range results[0].Findings {
		if f.Check == "restore-drill" {
			drillMsg, drillEvidence, found = f.Message, f.Evidence, true
		}
	}
	if !found {
		t.Fatalf("no restore-drill finding in %+v", results[0].Findings)
	}
	t.Logf("drill: %s (%s)", drillMsg, drillEvidence)

	switch engine.Dialect(name) {
	case engine.MSSQL, engine.Oracle:
		if !strings.Contains(drillMsg, "skipped") {
			t.Errorf("drill = %q, want skip finding for %s", drillMsg, name)
		}
	default:
		if !strings.Contains(drillMsg, "restore drill passed") {
			t.Errorf("drill = %q (%s), want pass finding", drillMsg, drillEvidence)
		}
	}
}
