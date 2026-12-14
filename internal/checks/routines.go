package checks

import (
	"context"
	"database/sql"
	"strings"

	"github.com/mAmineChniti/shakedown/internal/engine"
)

// routineCallName returns the routine name for a leading CALL, or for an
// EXEC/EXECUTE that invokes a named routine rather than dynamic SQL. MySQL
// and Postgres use CALL for procedures; EXEC/EXECUTE on those engines is
// prepared-statement/dynamic-SQL execution, so it is not treated as a
// routine call there.
func routineCallName(d engine.Dialect, stmt string) (string, bool) {
	toks := lexSQL(stmt)
	if len(toks) < 2 {
		return "", false
	}
	if isKw(toks[0], "CALL") {
		return routineNameToken(toks[1].text)
	}
	if !isKw(toks[0], "EXEC") && !isKw(toks[0], "EXECUTE") {
		return "", false
	}
	if d != engine.MSSQL && d != engine.Oracle {
		return "", false
	}
	up := strings.ToUpper(toks[1].text)
	switch {
	case up == "IMMEDIATE", up == "AS", up == "PREPARE",
		strings.HasPrefix(up, "("), strings.HasPrefix(up, "'"),
		strings.HasPrefix(up, "N'"), strings.HasPrefix(up, "@"),
		strings.Contains(up, "SP_EXECUTESQL"):
		return "", false
	}
	return routineNameToken(toks[1].text)
}

// routineNameToken strips call parentheses and identifier quoting from a
// routine reference. Qualified names keep their qualifier for engines that
// resolve them through the catalog.
func routineNameToken(tok string) (string, bool) {
	if i := strings.Index(tok, "("); i >= 0 {
		tok = tok[:i]
	}
	tok = strings.TrimSpace(tok)
	tok = strings.ReplaceAll(tok, "[", "")
	tok = strings.ReplaceAll(tok, "]", "")
	tok = strings.Trim(tok, "`\"")
	if tok == "" || strings.ContainsAny(tok, "'@") {
		return "", false
	}
	return tok, true
}

// routineBodyFunc is a test hook; production always uses routineBody.
var routineBodyFunc = routineBody

// routineBody reads a stored routine's body from the engine catalog where
// the scratch user can see it. It returns false when the routine is not a
// stored procedure/function, the catalog is unreadable, or the dialect has
// no stored routines (SQLite).
func routineBody(ctx context.Context, sess Session, name string) (string, bool) {
	if sess.DB == nil {
		return "", false
	}
	base := routineBaseName(name)
	switch sess.Dialect {
	case engine.Postgres:
		var body sql.NullString
		err := sess.DB.QueryRowContext(ctx,
			`SELECT prosrc FROM pg_proc
			 WHERE proname = $1 AND prosrc IS NOT NULL
			 ORDER BY oid LIMIT 1`, base).Scan(&body)
		return body.String, err == nil && body.Valid && strings.TrimSpace(body.String) != ""
	case engine.MySQL:
		var body sql.NullString
		err := sess.DB.QueryRowContext(ctx,
			`SELECT routine_definition FROM information_schema.routines
			 WHERE routine_schema = DATABASE() AND routine_name = ?`, base).Scan(&body)
		return body.String, err == nil && body.Valid && strings.TrimSpace(body.String) != ""
	case engine.MSSQL:
		var body sql.NullString
		err := sess.DB.QueryRowContext(ctx,
			`SELECT definition FROM sys.sql_modules
			 WHERE object_id = OBJECT_ID(@p1)`, name).Scan(&body)
		return body.String, err == nil && body.Valid && strings.TrimSpace(body.String) != ""
	case engine.Oracle:
		rows, err := sess.DB.QueryContext(ctx,
			`SELECT text FROM user_source
			 WHERE name = UPPER(:1)
			   AND type IN ('PROCEDURE','FUNCTION','PACKAGE','PACKAGE BODY','TRIGGER')
			 ORDER BY type, line`, base)
		if err != nil {
			return "", false
		}
		defer func() { _ = rows.Close() }()
		var b strings.Builder
		for rows.Next() {
			var line sql.NullString
			if err := rows.Scan(&line); err != nil {
				return "", false
			}
			if line.Valid {
				b.WriteString(line.String)
				b.WriteByte('\n')
			}
		}
		body := strings.TrimSpace(b.String())
		return body, body != ""
	default:
		return "", false
	}
}

// routineBaseName drops a schema qualifier for catalogs that resolve
// routines in the current schema.
func routineBaseName(name string) string {
	if i := strings.LastIndex(name, "."); i >= 0 {
		return name[i+1:]
	}
	return name
}
