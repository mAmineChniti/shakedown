package checks

import (
	"context"
	"strings"
	"testing"

	"github.com/mAmineChniti/shakedown/internal/engine"
)

func TestRoutineBodyVariablesDoNotLeak(t *testing.T) {
	old := routineBodyFunc
	defer func() { routineBodyFunc = old }()
	routineBodyFunc = func(_ context.Context, _ Session, name string) (string, bool) {
		if name == "setter" {
			return "SET @v = 'DROP TABLE logs';", true
		}
		return "", false
	}
	sess, done := sqliteSession(t)
	defer done()

	// @v is assigned inside the routine body; it must not resolve in the
	// caller's scope, or a later EXECUTE(@v) would be probed against the
	// wrong SQL text.
	fs := (DataSafety{Dialect: engine.SQLite}).Analyze(context.Background(), sess,
		[]string{`CALL setter()`, `EXECUTE(@v)`})
	for _, f := range fs {
		if f.Severity == Critical && strings.Contains(f.Message, "permanently lost") {
			t.Fatalf("routine-local variable leaked into caller: %+v", f)
		}
	}
}

func TestRoutineCallName(t *testing.T) {
	cases := []struct {
		dialect engine.Dialect
		stmt    string
		want    string
		ok      bool
	}{
		{engine.Postgres, `CALL archive_logs()`, "archive_logs", true},
		{engine.Postgres, `CALL public.archive_logs('x')`, "public.archive_logs", true},
		{engine.MSSQL, `EXEC dbo.drop_logs`, "dbo.drop_logs", true},
		{engine.MSSQL, `EXEC [dbo].[drop_logs] @x = 1`, "dbo.drop_logs", true},
		{engine.Oracle, `EXECUTE cleanup`, "cleanup", true},
		{engine.Postgres, `EXECUTE 'DROP TABLE logs'`, "", false},
		{engine.Postgres, `EXECUTE prepared_stmt(1)`, "", false},
		{engine.MySQL, `EXECUTE stmt`, "", false},
		{engine.MSSQL, `EXEC sp_executesql N'DROP TABLE logs'`, "", false},
		{engine.MSSQL, `EXEC @sql`, "", false},
		{engine.Oracle, `EXECUTE IMMEDIATE 'DROP TABLE logs'`, "", false},
		{engine.SQLite, `CALL cleanup()`, "cleanup", true},
	}
	for _, tc := range cases {
		got, ok := routineCallName(tc.dialect, tc.stmt)
		if ok != tc.ok || got != tc.want {
			t.Errorf("routineCallName(%s, %q) = %q, %v; want %q, %v", tc.dialect, tc.stmt, got, ok, tc.want, tc.ok)
		}
	}
}

func TestRoutineBodyUnavailable(t *testing.T) {
	if _, ok := routineBody(context.Background(), Session{}, "p"); ok {
		t.Fatal("routineBody without a DB must report unavailable")
	}
	if _, ok := routineBody(context.Background(), Session{Dialect: engine.SQLite}, "p"); ok {
		t.Fatal("SQLite has no stored routines")
	}
}

func TestRoutineBodyIsProbed(t *testing.T) {
	old := routineBodyFunc
	defer func() { routineBodyFunc = old }()
	routineBodyFunc = func(_ context.Context, _ Session, name string) (string, bool) {
		switch name {
		case "drop_logs":
			return "DROP TABLE logs", true
		case "declared_proc":
			return "DECLARE v text := 'DROP TABLE logs'; BEGIN EXECUTE v; END;", true
		case "resolved_proc":
			return "EXECUTE 'DROP TABLE logs';", true
		case "opaque_proc":
			return "EXECUTE v_sql;", true
		}
		return "", false
	}
	sess, done := sqliteSession(t)
	defer done()

	fs := (DataSafety{Dialect: engine.SQLite}).Analyze(context.Background(), sess, []string{`CALL drop_logs()`})
	var dropFinding bool
	for _, f := range fs {
		if f.Severity == Critical && strings.Contains(f.Message, "permanently lost") &&
			strings.HasPrefix(f.Evidence, "routine drop_logs:") {
			dropFinding = true
		}
	}
	if !dropFinding {
		t.Fatalf("expected routine body DROP finding, got %+v", fs)
	}
	fs = (DataSafety{Dialect: engine.SQLite}).Analyze(context.Background(), sess, []string{`CALL declared_proc()`})
	dropFinding = false
	for _, f := range fs {
		if f.Severity == Critical && strings.Contains(f.Message, "permanently lost") &&
			strings.HasPrefix(f.Evidence, "routine declared_proc:") {
			dropFinding = true
		}
	}
	if !dropFinding {
		t.Fatalf("expected resolved variable inside routine body to be probed, got %+v", fs)
	}

	check := DynamicSQLCoverageCheck{}
	if fs := check.Analyze(context.Background(), sess, []string{`CALL resolved_proc()`}); len(fs) != 0 {
		t.Fatalf("resolved routine body must not be flagged opaque, got %+v", fs)
	}
	fs = check.Analyze(context.Background(), sess, []string{`CALL opaque_proc()`})
	if len(fs) != 1 || fs[0].Statement != 1 || !strings.Contains(fs[0].Evidence, "routine opaque_proc: statement 1 contains EXECUTE") {
		t.Fatalf("expected opaque routine-body coverage finding, got %+v", fs)
	}
}
