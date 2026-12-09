package schema

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// snapshotSQLite reads SQLite's catalog in table-focused phases. SQLite has
// no separate constraint catalog: foreign keys come from
// PRAGMA foreign_key_list and CHECK expressions are extracted from the
// CREATE TABLE text in sqlite_master, so both appear in
// TableInfo.Constraints and participate in rollback diffs.
func snapshotSQLite(ctx context.Context, db *sql.DB) (map[string]TableInfo, error) {
	names, rootpages, err := sqliteTableNames(ctx, db)
	if err != nil {
		return nil, err
	}

	out := make(map[string]TableInfo, len(names))
	for _, name := range names {
		info := TableInfo{
			Name: name, Schema: "main",
			RewriteToken: fmt.Sprintf("rootpage:%d", rootpages[name]),
			Columns:      map[string]string{}, Indexes: map[string]string{},
			Constraints: map[string]string{},
		}
		if err := sqliteColumns(ctx, db, name, info.Columns); err != nil {
			return nil, fmt.Errorf("read columns for %s: %w", name, err)
		}
		if err := sqliteIndexes(ctx, db, name, info.Indexes); err != nil {
			return nil, fmt.Errorf("read indexes for %s: %w", name, err)
		}
		if err := sqliteConstraints(ctx, db, name, info.Constraints); err != nil {
			return nil, fmt.Errorf("read constraints for %s: %w", name, err)
		}
		count, err := sqliteRowCount(ctx, db, name)
		if err != nil {
			return nil, fmt.Errorf("count %s: %w", name, err)
		}
		info.RowCount = count
		out["main."+name] = info
	}
	return out, nil
}

func sqliteTableNames(ctx context.Context, db *sql.DB) ([]string, map[string]int64, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT name, rootpage FROM sqlite_master
		WHERE type = 'table' AND name NOT LIKE 'sqlite_%'
		ORDER BY name`)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()

	var names []string
	rootpages := map[string]int64{}
	for rows.Next() {
		var name string
		var rootpage sql.NullInt64
		if err := rows.Scan(&name, &rootpage); err != nil {
			return nil, nil, err
		}
		names = append(names, name)
		rootpages[name] = rootpage.Int64
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return names, rootpages, nil
}

func sqliteColumns(ctx context.Context, db *sql.DB, table string, columns map[string]string) error {
	// PRAGMA cannot bind parameters; table is read from sqlite_master and qi quotes it.
	rows, err := db.QueryContext(ctx, fmt.Sprintf("PRAGMA table_info(%s)", qi(table)))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &defaultValue, &pk); err != nil {
			return err
		}
		columns[name] = typ
	}
	return rows.Err()
}

func sqliteIndexes(ctx context.Context, db *sql.DB, table string, indexes map[string]string) error {
	rows, err := db.QueryContext(ctx, fmt.Sprintf("PRAGMA index_list(%s)", qi(table)))
	if err != nil {
		return err
	}
	type index struct{ name, origin string }
	var found []index
	for rows.Next() {
		var seq int
		var name, unique, origin, partial string
		if err := rows.Scan(&seq, &name, &unique, &origin, &partial); err != nil {
			_ = rows.Close()
			return err
		}
		found = append(found, index{name: name, origin: origin})
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}

	for _, idx := range found {
		cols, err := sqliteIndexColumns(ctx, db, idx.name)
		if err != nil {
			return fmt.Errorf("index %s: %w", idx.name, err)
		}
		kind := "INDEX"
		if idx.origin == "pk" {
			kind = "PRIMARY KEY"
		}
		indexes[idx.name] = fmt.Sprintf("%s (%s) ON %s (%s)", kind, idx.name, table, strings.Join(cols, ","))
	}
	return nil
}

func sqliteIndexColumns(ctx context.Context, db *sql.DB, name string) ([]string, error) {
	rows, err := db.QueryContext(ctx, fmt.Sprintf("PRAGMA index_info(%s)", qi(name)))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var cols []string
	for rows.Next() {
		var seqno, cid int
		var colName sql.NullString
		if err := rows.Scan(&seqno, &cid, &colName); err != nil {
			return nil, err
		}
		cols = append(cols, colName.String)
	}
	return cols, rows.Err()
}

func sqliteRowCount(ctx context.Context, db *sql.DB, table string) (int64, error) {
	var count int64
	err := db.QueryRowContext(ctx, fmt.Sprintf("SELECT count(*) FROM %s", qi(table))).Scan(&count)
	return count, err
}

// sqliteConstraints fills FOREIGN KEY (PRAGMA foreign_key_list) and CHECK
// (extracted from the CREATE TABLE text) definitions.
func sqliteConstraints(ctx context.Context, db *sql.DB, table string, constraints map[string]string) error {
	if err := sqliteForeignKeys(ctx, db, table, constraints); err != nil {
		return err
	}
	return sqliteChecks(ctx, db, table, constraints)
}

func sqliteForeignKeys(ctx context.Context, db *sql.DB, table string, constraints map[string]string) error {
	rows, err := db.QueryContext(ctx, fmt.Sprintf("PRAGMA foreign_key_list(%s)", qi(table)))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	type fk struct {
		refTable string
		onUpdate string
		onDelete string
		from, to []string
	}
	byID := map[int]*fk{}
	var ids []int
	for rows.Next() {
		var id, seq int
		var refTable, from, to sql.NullString
		var onUpdate, onDelete, match string
		if err := rows.Scan(&id, &seq, &refTable, &from, &to, &onUpdate, &onDelete, &match); err != nil {
			return err
		}
		f, ok := byID[id]
		if !ok {
			f = &fk{refTable: refTable.String, onUpdate: onUpdate, onDelete: onDelete}
			byID[id] = f
			ids = append(ids, id)
		}
		f.from = append(f.from, from.String)
		f.to = append(f.to, to.String)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	sort.Ints(ids)
	for i, id := range ids {
		f := byID[id]
		def := fmt.Sprintf("FOREIGN KEY (%s) REFERENCES %s (%s) ON DELETE %s ON UPDATE %s",
			strings.Join(f.from, ","), f.refTable, strings.Join(f.to, ","), f.onDelete, f.onUpdate)
		constraints[fmt.Sprintf("fk_%d", i)] = def
	}
	return nil
}

func sqliteChecks(ctx context.Context, db *sql.DB, table string, constraints map[string]string) error {
	var createSQL sql.NullString
	err := db.QueryRowContext(ctx,
		`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&createSQL)
	if err != nil || !createSQL.Valid {
		return err
	}
	for i, expr := range extractChecks(createSQL.String) {
		constraints[fmt.Sprintf("check_%d", i)] = "CHECK " + expr
	}
	return nil
}

// extractChecks returns the parenthesized expressions following each CHECK
// keyword in CREATE TABLE text, in order of appearance. Parentheses inside
// quoted strings/identifiers do not affect balancing.
func extractChecks(sqlText string) []string {
	var out []string
	upper := strings.ToUpper(sqlText)
	for search := 0; search < len(sqlText); {
		i := strings.Index(upper[search:], "CHECK")
		if i < 0 {
			break
		}
		i += search
		j := i + len("CHECK")
		for j < len(sqlText) && (sqlText[j] == ' ' || sqlText[j] == '\t' || sqlText[j] == '\n' || sqlText[j] == '\r') {
			j++
		}
		if j >= len(sqlText) || sqlText[j] != '(' {
			search = i + len("CHECK")
			continue
		}
		expr, end, ok := balancedParens(sqlText, j)
		if !ok {
			break
		}
		out = append(out, expr)
		search = end
		upper = strings.ToUpper(sqlText)
	}
	return out
}

func balancedParens(s string, open int) (string, int, bool) {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '\'', '"', '`':
			quote := s[i]
			i++
			for i < len(s) {
				if s[i] == quote {
					if i+1 < len(s) && s[i+1] == quote { // doubled quote escape
						i += 2
						continue
					}
					break
				}
				i++
			}
		case '[':
			for i < len(s) && s[i] != ']' {
				i++
			}
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return s[open+1 : i], i + 1, true
			}
		}
	}
	return "", 0, false
}
