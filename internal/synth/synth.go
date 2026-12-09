// Package synth generates synthetic rows for baseline tables so data-safety
// checks run against realistic volume. The stats file is line-based:
//
//	# comments allowed
//	table_name row_count
//	orders 500000
//
// Column types are introspected from the baseline schema; values are
// deterministic functions of the row number.
package synth

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/mAmineChniti/shakedown/internal/engine"
)

// LoadStats parses a stats file into table -> row count.
func LoadStats(path string) (map[string]int64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for ln, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("%s:%d: expected 'table rows', got %q", path, ln+1, line)
		}
		n, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("%s:%d: invalid row count %q", path, ln+1, fields[1])
		}
		out[fields[0]] = n
	}
	return out, nil
}

// Generate inserts synthetic rows for each table in stats. Tables are
// processed in name order; stats authors must respect foreign keys
// (parent tables need enough rows for child references).
func Generate(ctx context.Context, db *sql.DB, dialect engine.Dialect, stats map[string]int64) error {
	names := make([]string, 0, len(stats))
	var maxRows int64
	for t, count := range stats {
		names = append(names, t)
		if count > maxRows {
			maxRows = count
		}
	}
	sort.Strings(names)
	if dialect == engine.MySQL && maxRows > 0 {
		db.SetMaxOpenConns(1) // retain the session recursion setting across statements
		if err := configureMySQLRecursion(ctx, db, maxRows); err != nil {
			return fmt.Errorf("configure MySQL synthetic row generation: %w", err)
		}
	}
	for _, table := range names {
		if stats[table] == 0 {
			continue
		}
		if err := generateTable(ctx, db, dialect, table, stats[table]); err != nil {
			return fmt.Errorf("synth %s: %w", table, err)
		}
	}
	return nil
}

type column struct {
	name     string
	typ      string
	deflt    string
	identity string
	extra    string
}

func configureMySQLRecursion(ctx context.Context, db *sql.DB, rows int64) error {
	var version string
	if err := db.QueryRowContext(ctx, "SELECT VERSION()").Scan(&version); err != nil {
		return err
	}
	setting := "cte_max_recursion_depth"
	if strings.Contains(strings.ToLower(version), "mariadb") {
		setting = "max_recursive_iterations"
	}
	_, err := db.ExecContext(ctx, fmt.Sprintf("SET SESSION %s = %d", setting, rows))
	return err
}

func generateTable(ctx context.Context, db *sql.DB, d engine.Dialect, table string, rows int64) error {
	rowsQ, err := db.QueryContext(ctx, columnQuery(d, table))
	if err != nil {
		return err
	}
	var cols []column
	for rowsQ.Next() {
		var c column
		if err := rowsQ.Scan(&c.name, &c.typ, &c.deflt, &c.identity, &c.extra); err != nil {
			_ = rowsQ.Close()
			return err
		}
		// Skip sequence-backed and identity columns: they auto-assign,
		// and explicit values would collide with existing rows.
		if strings.Contains(c.deflt, "nextval") || c.identity == "YES" ||
			strings.Contains(strings.ToLower(c.extra), "auto_increment") ||
			strings.Contains(strings.ToLower(c.deflt), "autoincrement") {
			continue
		}
		// SQLite INTEGER PRIMARY KEY is a rowid alias — auto-assigns.
		if d == engine.SQLite && c.extra == "1" {
			continue
		}
		cols = append(cols, c)
	}
	_ = rowsQ.Close()
	if err := rowsQ.Err(); err != nil {
		return err
	}
	if len(cols) == 0 {
		return fmt.Errorf("table %q not found or has no insertable columns", table)
	}

	qi := func(s string) string { return engine.QuoteIdent(d, s) }
	var exprs, names []string
	for _, c := range cols {
		names = append(names, qi(c.name))
		exprs = append(exprs, valueExpr(d, c.name, c.typ))
	}

	sqlText := buildInsertSQL(d, table, names, exprs, rows)
	_, err = db.ExecContext(ctx, sqlText)
	return err
}

// buildInsertSQL renders the bulk-insert statement for a dialect using a
// recursive/series row generator aliased g, which valueExpr builds on.
func buildInsertSQL(d engine.Dialect, table string, names, exprs []string, rows int64) string {
	qi := func(s string) string { return engine.QuoteIdent(d, s) }
	cols := strings.Join(names, ", ")
	vals := strings.Join(exprs, ", ")
	switch d {
	case engine.MySQL:
		return fmt.Sprintf(
			"INSERT INTO %s (%s) SELECT %s FROM (WITH RECURSIVE seq(g) AS (SELECT 1 UNION ALL SELECT g+1 FROM seq WHERE g < %d) SELECT g FROM seq) nums",
			qi(table), cols, vals, rows)
	case engine.SQLite:
		return fmt.Sprintf(
			"WITH RECURSIVE seq(g) AS (SELECT 1 UNION ALL SELECT g+1 FROM seq WHERE g < %d) INSERT INTO %s (%s) SELECT %s FROM seq",
			rows, qi(table), cols, vals)
	case engine.MSSQL:
		return fmt.Sprintf(
			";WITH seq(g) AS (SELECT 1 UNION ALL SELECT g+1 FROM seq WHERE g < %d) INSERT INTO %s (%s) SELECT %s FROM seq OPTION (MAXRECURSION 0)",
			rows, qi(table), cols, vals)
	case engine.Oracle:
		return fmt.Sprintf(
			"INSERT INTO %s (%s) SELECT %s FROM (SELECT LEVEL AS g FROM dual CONNECT BY LEVEL <= %d)",
			qi(table), cols, vals, rows)
	default:
		return fmt.Sprintf(
			"INSERT INTO %s (%s) SELECT %s FROM generate_series(1, %d) g",
			qi(table), cols, vals, rows)
	}
}

// columnQuery returns the per-dialect introspection query listing a
// table's insertable columns as (name, type, default, identity, extra).
func columnQuery(d engine.Dialect, table string) string {
	var colQuery string
	switch d {
	case engine.MySQL:
		colQuery = `
		SELECT column_name, data_type, COALESCE(column_default, ''),
		       CASE WHEN extra LIKE '%auto_increment%' THEN 'YES' ELSE '' END,
		       COALESCE(extra, '')
		FROM information_schema.columns
		WHERE table_schema = DATABASE() AND table_name = '` + strings.ReplaceAll(table, "'", "''") + `'
		ORDER BY ordinal_position`
	case engine.SQLite:
		colQuery = `SELECT name, type, COALESCE(dflt_value, ''), '', CAST(pk AS TEXT)
		FROM pragma_table_info('` + strings.ReplaceAll(table, "'", "''") + `')`
	case engine.Oracle:
		colQuery = `
		SELECT column_name, data_type, COALESCE(TO_CHAR(data_default), ''),
		       CASE WHEN identity_column = 'YES' THEN 'YES' ELSE '' END, ''
		FROM user_tab_columns
		WHERE table_name = '` + strings.ReplaceAll(strings.ToUpper(table), "'", "''") + `'
		ORDER BY column_id`
	case engine.MSSQL:
		colQuery = `
		SELECT c.name, ty.name, '',
		       CASE WHEN c.is_identity = 1 THEN 'YES' ELSE '' END, ''
		FROM sys.columns c
		JOIN sys.tables t ON t.object_id = c.object_id
		JOIN sys.schemas s ON s.schema_id = t.schema_id
		JOIN sys.types ty ON ty.user_type_id = c.user_type_id
		WHERE t.is_ms_shipped = 0 AND s.name = SCHEMA_NAME() AND t.name = '` +
			strings.ReplaceAll(table, "'", "''") + `'
		ORDER BY c.column_id`
	default:
		colQuery = `
		SELECT column_name, data_type, COALESCE(column_default, ''), is_identity, ''
		FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = '` + strings.ReplaceAll(table, "'", "''") + `'
		ORDER BY ordinal_position`
	}
	return colQuery
}

// valueExpr maps a column to a deterministic expression over g.
func valueExpr(d engine.Dialect, name, typ string) string {
	l := strings.ToLower(typ)
	switch {
	case strings.Contains(l, "int") || strings.Contains(l, "serial") ||
		strings.Contains(l, "numeric") || strings.Contains(l, "decimal") ||
		l == "real" || strings.Contains(l, "double") || strings.Contains(l, "float"):
		return "g"
	case strings.Contains(l, "bool") || strings.Contains(l, "bit"):
		return "(g % 2 = 0)"
	case strings.Contains(l, "timestamp") || strings.Contains(l, "datetime") ||
		strings.Contains(l, "date"):
		if d == engine.SQLite {
			return "datetime('now')"
		}
		if d == engine.MSSQL {
			return "GETDATE()"
		}
		if d == engine.Oracle {
			return "SYSDATE"
		}
		return "NOW()"
	case strings.Contains(l, "json"):
		if d == engine.SQLite {
			return "json_object('id', g, 'k', 'v')"
		}
		if d == engine.MSSQL {
			return `'{"id":' + CAST(g AS NVARCHAR) + ',"k":"v"}'`
		}
		if d == engine.MySQL {
			return "JSON_OBJECT('id', g, 'k', 'v')"
		}
		if d == engine.Oracle {
			return "'{}'"
		}
		return "jsonb_build_object('id', g, 'k', 'v')"
	case strings.Contains(l, "uuid"):
		if d == engine.SQLite {
			return "lower(hex(randomblob(16)))"
		}
		if d == engine.MSSQL {
			return "NEWID()"
		}
		if d == engine.MySQL {
			return "UUID()"
		}
		if d == engine.Oracle {
			return "SYS_GUID()"
		}
		return "gen_random_uuid()"
	default:
		lit := strings.ReplaceAll(name, "'", "''")
		if d == engine.MySQL {
			return fmt.Sprintf("CONCAT('synth-', g, '-', '%s')", lit)
		}
		if d == engine.MSSQL {
			return fmt.Sprintf("CONCAT('synth-', CAST(g AS NVARCHAR), '-', '%s')", lit)
		}
		return fmt.Sprintf("('synth-' || g || '-' || '%s')", lit)
	}
}
