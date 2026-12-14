package checks

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/mAmineChniti/shakedown/internal/engine"
	"github.com/mAmineChniti/shakedown/internal/schema"
)

func sqliteSession(t *testing.T) (Session, func()) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:checks-extra-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT, age INTEGER)`,
		`INSERT INTO users VALUES (1, 'a@x', -3), (2, 'a@x', 10), (3, 'b@x', 20)`,
		`CREATE TABLE logs (id INTEGER PRIMARY KEY, message TEXT)`,
		`INSERT INTO logs VALUES (1, 'one'), (2, 'two')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	return Session{DB: db, Dialect: engine.SQLite}, func() { _ = db.Close() }
}

func analyzeSQLite(t *testing.T, stmts ...string) []Finding {
	t.Helper()
	sess, done := sqliteSession(t)
	defer done()
	return (DataSafety{Dialect: engine.SQLite}).Analyze(context.Background(), sess, stmts)
}

func TestExtractDynamicSQL(t *testing.T) {
	vars := map[string]string{"@SQL": "DROP TABLE logs", "V_T": "logs", "@T": "logs"}
	cases := []struct {
		stmt    string
		wantIn  []string
		wantOpq bool
	}{
		{`EXEC sp_executesql N'DROP TABLE logs'`, []string{"DROP TABLE logs"}, false},
		{`EXECUTE sp_executesql @sql`, []string{"DROP TABLE logs"}, false},
		{`EXEC('DROP TABLE logs')`, []string{"DROP TABLE logs"}, false},
		{`DO $$ BEGIN EXECUTE 'DELETE FROM orders'; END $$`, []string{"DELETE FROM orders"}, false},
		{`PREPARE stmt FROM 'DELETE FROM orders WHERE id = 1'`, []string{"DELETE FROM orders WHERE id = 1"}, false},
		{`EXECUTE IMMEDIATE 'DROP TABLE logs'`, []string{"DROP TABLE logs"}, false},
		{`EXECUTE 'DROP TABLE ' || v_t`, []string{"DROP TABLE logs"}, false},
		{`EXEC 'DROP TABLE ' + @t`, []string{"DROP TABLE logs"}, false},
		{`EXECUTE 'DROP TABLE ' || QUOTENAME(v_t)`, []string{"DROP TABLE logs"}, false},
		{`DO $$ BEGIN EXECUTE format('DROP TABLE %I', 'logs'); END $$`, []string{"DROP TABLE logs"}, false},
		{`EXECUTE format('DELETE FROM %s WHERE id = 1', 'orders')`, []string{"DELETE FROM orders WHERE id = 1"}, false},
		{`EXECUTE format('DROP TABLE %I', v_t)`, []string{"DROP TABLE logs"}, false},
		{`EXECUTE prepared_stmt(1)`, nil, true},
		{`EXEC @missing`, nil, true},
		{`EXECUTE 'DROP TABLE ' || unknown_var`, nil, true},
		{`EXECUTE format('DROP TABLE %I', unknown_var)`, nil, true},
		{`SELECT 1`, nil, false},
	}
	for _, tc := range cases {
		got, opaque := extractDynamicSQL(tc.stmt, vars)
		if opaque != tc.wantOpq {
			t.Errorf("%q: opaque=%v want %v (inners=%v)", tc.stmt, opaque, tc.wantOpq, got)
		}
		if len(got) != len(tc.wantIn) {
			t.Errorf("%q: inners=%v want %v", tc.stmt, got, tc.wantIn)
			continue
		}
		for i := range got {
			if got[i] != tc.wantIn[i] {
				t.Errorf("%q: inner[%d]=%q want %q", tc.stmt, i, got[i], tc.wantIn[i])
			}
		}
	}
}

func TestDynamicSQLLiteralIsProbed(t *testing.T) {
	findings := analyzeSQLite(t, `EXEC('DROP TABLE logs')`)
	var found []Finding
	for _, f := range findings {
		if strings.Contains(f.Message, "permanently lost") {
			found = append(found, f)
		}
	}
	if len(found) != 1 {
		t.Fatalf("expected one dynamic-SQL drop finding, got %v", findings)
	}
	if found[0].Severity != Critical {
		t.Errorf("severity=%q want critical", found[0].Severity)
	}
	if !strings.HasPrefix(found[0].Evidence, "dynamic SQL:") {
		t.Errorf("evidence=%q, want dynamic SQL prefix", found[0].Evidence)
	}
	if found[0].Statement != 1 {
		t.Errorf("statement=%d want 1", found[0].Statement)
	}
}

func TestScanAssignmentsAndPGDeclare(t *testing.T) {
	vars := map[string]string{}
	scanAssignments(`DECLARE v_sql text := 'DROP TABLE logs';`, vars)
	if vars["V_SQL"] != "DROP TABLE logs" {
		t.Fatalf("PG DECLARE assignment not recorded: %v", vars)
	}
	scanAssignments(`v_sql := 'DELETE FROM logs';`, vars)
	if vars["V_SQL"] != "DELETE FROM logs" {
		t.Fatalf("PL/pgSQL := assignment not recorded: %v", vars)
	}
	scanAssignments(`SET @sql = N'DROP TABLE logs';`, vars)
	if vars["@SQL"] != "DROP TABLE logs" {
		t.Fatalf("@var assignment not recorded: %v", vars)
	}
}

func TestDynamicSQLExpressionFolding(t *testing.T) {
	cases := []struct {
		name  string
		stmts []string
		want  string
	}{
		{
			name:  "select into concatenation",
			stmts: []string{`SELECT 'DROP TABLE ' || UPPER('logs') INTO v_sql;`, `EXECUTE v_sql;`},
			want:  "DROP TABLE LOGS",
		},
		{
			name:  "declare replace",
			stmts: []string{`DECLARE v_sql text := REPLACE('DROP TABLE x', 'x', 'logs');`, `EXECUTE v_sql;`},
			want:  "DROP TABLE logs",
		},
		{
			name:  "set concat variable",
			stmts: []string{`SET @t = 'logs';`, `SET @sql = 'DROP TABLE ' + @t;`, `EXEC @sql;`},
			want:  "DROP TABLE logs",
		},
		{
			name:  "direct function concat",
			stmts: []string{`EXECUTE 'DROP TABLE ' || UPPER('logs');`},
			want:  "DROP TABLE LOGS",
		},
		{
			name:  "format literal concat",
			stmts: []string{`EXECUTE format('DROP TABLE %I', 'lo' || 'gs');`},
			want:  "DROP TABLE logs",
		},
		{
			name:  "format concat function",
			stmts: []string{`EXECUTE format('DROP TABLE %I', CONCAT('lo', 'gs'));`},
			want:  "DROP TABLE logs",
		},
		{
			name:  "select into concat function",
			stmts: []string{`SELECT CONCAT('DROP ', 'TABLE logs') INTO v;`, `EXECUTE v;`},
			want:  "DROP TABLE logs",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vars := map[string]string{}
			var inners []string
			for _, stmt := range tc.stmts {
				scanAssignments(stmt, vars)
				got, opaque := extractDynamicSQL(stmt, vars)
				if opaque {
					t.Fatalf("%q: unexpectedly opaque (inners=%v)", stmt, got)
				}
				inners = append(inners, got...)
			}
			if len(inners) != 1 || inners[0] != tc.want {
				t.Fatalf("inners = %v, want [%s]", inners, tc.want)
			}
		})
	}
}

func TestDynamicSQLStaleAssignmentIsCleared(t *testing.T) {
	vars := map[string]string{}
	stmts := []string{
		`SET @sql = 'DROP TABLE logs';`,
		`SET @sql = @unknown;`,
		`EXEC @sql;`,
	}
	for _, stmt := range stmts {
		scanAssignments(stmt, vars)
	}
	inners, opaque := extractDynamicSQL(stmts[2], vars)
	if !opaque || len(inners) != 0 {
		t.Fatalf("stale assignment must stay opaque: inners=%v opaque=%v", inners, opaque)
	}
}

func TestDynamicSQLUnresolvedExpressionStaysOpaque(t *testing.T) {
	vars := map[string]string{}
	stmt := `EXECUTE 'DROP TABLE ' || UPPER(unknown_col);`
	inners, opaque := extractDynamicSQL(stmt, vars)
	if !opaque || len(inners) != 0 {
		t.Fatalf("unresolved expression must stay opaque: inners=%v opaque=%v", inners, opaque)
	}
}

func TestResolveValueRejectsNonConstantExpressions(t *testing.T) {
	vars := map[string]string{"T": "logs"}
	for _, expr := range []string{
		`table_name`,
		`(SELECT table_name FROM catalog)`,
		`UPPER(column_name)`,
		`CAST(column_name AS VARCHAR(20))`,
		`CONCAT('DROP TABLE ', table_name)`,
		`'DROP TABLE ' || table_name`,
	} {
		if v, ok := resolveValue(expr, vars); ok {
			t.Errorf("resolveValue(%q) = %q, want unresolved", expr, v)
		}
	}
}

func TestDynamicSQLConcatIsProbed(t *testing.T) {
	// Variable assigned earlier in the same file resolves the concatenation.
	findings := analyzeSQLite(t,
		`SET @t = 'logs';`,
		`EXEC 'DROP TABLE ' + @t`,
	)
	found := false
	for _, f := range findings {
		if f.Severity == Critical && strings.Contains(f.Message, "permanently lost") && f.Statement == 2 {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected concat dynamic DROP finding at statement 2, got %+v", findings)
	}
}

func TestCreateRoutineBodyDynamicSQLProbed(t *testing.T) {
	fs := analyzeSQLite(t,
		`CREATE PROCEDURE p AS EXEC('DROP TABLE logs')`,
		`CREATE FUNCTION f() RETURNS void AS $$ BEGIN EXECUTE 'DROP TABLE logs'; END $$ LANGUAGE plpgsql`,
	)
	var found int
	for _, f := range fs {
		if f.Severity == Critical && strings.Contains(f.Message, "permanently lost") {
			found++
		}
	}
	if found != 2 {
		t.Fatalf("expected both routine definitions' dynamic DROP probed, got %+v", fs)
	}
}

func TestDeleteProbe(t *testing.T) {
	// No WHERE: critical, all rows.
	fs := analyzeSQLite(t, `DELETE FROM users`)
	if len(fs) != 1 || fs[0].Severity != Critical || !strings.Contains(fs[0].Message, "all 3 rows") {
		t.Fatalf("DELETE no-where: %+v", fs)
	}
	// With WHERE: warning with matched count (2 rows have age >= 10... age>=0 is 2).
	fs = analyzeSQLite(t, `DELETE FROM users WHERE age >= 0`)
	if len(fs) != 1 || fs[0].Severity != Warning || !strings.Contains(fs[0].Message, "2 rows") {
		t.Fatalf("DELETE where: %+v", fs)
	}
	// No matches: silent.
	fs = analyzeSQLite(t, `DELETE FROM users WHERE age > 1000`)
	if len(fs) != 0 {
		t.Fatalf("DELETE no-match should be silent, got %+v", fs)
	}
}

func TestUpdateProbe(t *testing.T) {
	fs := analyzeSQLite(t, `UPDATE users SET age = 0`)
	if len(fs) != 1 || fs[0].Severity != Warning || !strings.Contains(fs[0].Message, "all 3 rows") {
		t.Fatalf("UPDATE no-where: %+v", fs)
	}
	fs = analyzeSQLite(t, `UPDATE users SET age = 0 WHERE age < 0`)
	if len(fs) != 1 || fs[0].Severity != Info || !strings.Contains(fs[0].Message, "1 rows") {
		t.Fatalf("UPDATE where: %+v", fs)
	}
}

func TestCreateTableInlineConstraintsProbed(t *testing.T) {
	fs := analyzeSQLite(t, `CREATE TABLE IF NOT EXISTS users (id INTEGER PRIMARY KEY CHECK (age >= 0), email TEXT UNIQUE, age INTEGER)`)
	msgs := ""
	for _, f := range fs {
		msgs += f.Message + "\n"
		if f.Severity != Critical {
			t.Errorf("finding severity=%q want critical: %+v", f.Severity, f)
		}
	}
	if !strings.Contains(msgs, "violated by 1 existing rows") {
		t.Errorf("expected CHECK violation for 1 negative-age row, got %q", msgs)
	}
	if !strings.Contains(msgs, "duplicate groups") {
		t.Errorf("expected UNIQUE duplicate groups for a@x, got %q", msgs)
	}
}

func TestCreateTableFreshTableSilent(t *testing.T) {
	fs := analyzeSQLite(t, `CREATE TABLE brand_new (id INTEGER PRIMARY KEY CHECK (age >= 0), email TEXT UNIQUE)`)
	if len(fs) != 0 {
		t.Fatalf("fresh table inline constraints must be silent, got %+v", fs)
	}
}

func TestAddColumnInlineCheckProbed(t *testing.T) {
	fs := analyzeSQLite(t, `ALTER TABLE users ADD COLUMN lvl INTEGER CHECK (age >= 0)`)
	found := false
	for _, f := range fs {
		if f.Severity == Critical && strings.Contains(f.Message, "violated by 1 existing rows") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected ADD COLUMN CHECK critical finding, got %+v", fs)
	}
}

func TestCompositeFKOrphanProbe(t *testing.T) {
	sess, done := sqliteSession(t)
	defer done()
	db := sess.DB
	for _, stmt := range []string{
		`CREATE TABLE parent (a INTEGER, b INTEGER, PRIMARY KEY (a, b))`,
		`INSERT INTO parent VALUES (1, 1)`,
		`CREATE TABLE child (x INTEGER, y INTEGER)`,
		`INSERT INTO child VALUES (1, 1), (1, 9)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	fs := (DataSafety{Dialect: engine.SQLite}).Analyze(context.Background(), sess, []string{
		`ALTER TABLE child ADD CONSTRAINT fk_c FOREIGN KEY (x, y) REFERENCES parent (a, b)`,
	})
	found := false
	for _, f := range fs {
		if f.Severity == Critical && strings.Contains(f.Message, "has 1 orphan rows") && strings.Contains(f.Evidence, "orphan rows = 1") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected composite FK orphan finding, got %+v", fs)
	}
}

func TestRewriteCheckStorageToken(t *testing.T) {
	before := map[string]schema.TableInfo{
		"main.users": {Name: "users", RewriteToken: "alloc:111,222"},
		"main.logs":  {Name: "logs", RelFileNode: 42},
	}
	after := map[string]schema.TableInfo{
		"main.users": {Name: "users", RewriteToken: "alloc:333"},
		"main.logs":  {Name: "logs", RelFileNode: 42},
	}
	fs := (RewriteCheck{}).Analyze(context.Background(), Session{}, before, after)
	if len(fs) != 1 || !strings.Contains(fs[0].Message, "main.users") || !strings.Contains(fs[0].Message, "rebuilt/rewritten") {
		t.Fatalf("expected one rewrite finding for users, got %+v", fs)
	}
	// Identical tokens: silent.
	if fs := (RewriteCheck{}).Analyze(context.Background(), Session{}, before, before); len(fs) != 0 {
		t.Fatalf("identical snapshots must be silent, got %+v", fs)
	}
}

func TestRewriteCheckStorageTokenHint(t *testing.T) {
	before := map[string]schema.TableInfo{
		"main.users": {Name: "users"},
	}
	after := map[string]schema.TableInfo{
		"main.users": {Name: "users"},
	}
	fs := (RewriteCheck{}).Analyze(context.Background(), Session{Dialect: engine.MySQL}, before, after)
	if len(fs) != 1 || fs[0].Severity != Info || !strings.Contains(fs[0].Suggestion, "PROCESS") {
		t.Fatalf("expected MySQL privilege hint, got %+v", fs)
	}
	// Dialects without a privilege hint stay silent rather than noisy.
	if fs := (RewriteCheck{}).Analyze(context.Background(), Session{Dialect: engine.Postgres}, before, after); len(fs) != 0 {
		t.Fatalf("postgres token-less tables should be silent, got %+v", fs)
	}
}

func TestVarcharLengthPatternCoversOracleAliases(t *testing.T) {
	for _, tc := range []struct {
		typ  string
		want string
	}{
		{"varchar(10)", "10"},
		{"VARCHAR2(10)", "10"},
		{"NVARCHAR2(10)", "10"},
		{"char(1)", "1"},
		{"character varying(64)", "64"},
	} {
		m := reVarcharLen.FindStringSubmatch(tc.typ)
		if m == nil || m[1] != tc.want {
			t.Errorf("reVarcharLen(%q) = %v, want length %s", tc.typ, m, tc.want)
		}
	}
}
