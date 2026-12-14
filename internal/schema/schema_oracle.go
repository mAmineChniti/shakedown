package schema

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// snapshotOracle assembles user-schema state using focused catalog readers.
func snapshotOracle(ctx context.Context, db *sql.DB) (map[string]TableInfo, error) {
	names, infos, err := oracleTables(ctx, db)
	if err != nil {
		return nil, err
	}
	if err := oracleColumns(ctx, db, infos); err != nil {
		return nil, err
	}
	if err := oracleIndexes(ctx, db, infos); err != nil {
		return nil, err
	}
	if err := oracleConstraints(ctx, db, infos); err != nil {
		return nil, err
	}
	oracleStorageTokens(ctx, db, infos)
	return oracleRowCounts(ctx, db, names, infos)
}

// oracleStorageTokens records each table's data object id. ALTER TABLE ...
// MOVE / rebuild allocates a new segment, changing the data object id.
// user_objects needs no catalog privilege and covers the scratch user's
// own tables; dba_objects is a best-effort fallback for environments
// where the caller has catalog access but the table owner differs from
// USER. Tables without a readable token simply carry no token and rewrite
// detection reports the coverage gap.
func oracleStorageTokens(ctx context.Context, db *sql.DB, infos map[string]*TableInfo) {
	oracleDataObjectTokens(ctx, db, infos,
		`SELECT object_name, data_object_id FROM user_objects
		 WHERE object_type = 'TABLE' AND data_object_id IS NOT NULL`)
	oracleDataObjectTokens(ctx, db, infos,
		`SELECT object_name, data_object_id FROM dba_objects
		 WHERE object_type = 'TABLE' AND owner = USER AND data_object_id IS NOT NULL`)
}

// oracleDataObjectTokens merges data object ids from one catalog view into
// infos, leaving tables that already have a token untouched.
func oracleDataObjectTokens(ctx context.Context, db *sql.DB, infos map[string]*TableInfo, query string) {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name string
		var id int64
		if err := rows.Scan(&name, &id); err != nil {
			return
		}
		if info, ok := infos[name]; ok && info.RewriteToken == "" {
			info.RewriteToken = fmt.Sprintf("dataobj:%d", id)
		}
	}
}

func oracleTables(ctx context.Context, db *sql.DB) ([]string, map[string]*TableInfo, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT table_name FROM user_tables
		WHERE table_name NOT LIKE '%$%'
		ORDER BY table_name`)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()

	names := []string{}
	infos := map[string]*TableInfo{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, nil, err
		}
		names = append(names, name)
		infos[name] = &TableInfo{
			Name: name, Columns: map[string]string{},
			Indexes: map[string]string{}, Constraints: map[string]string{},
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return names, infos, nil
}

func oracleColumns(ctx context.Context, db *sql.DB, infos map[string]*TableInfo) error {
	rows, err := db.QueryContext(ctx, `
		SELECT table_name, column_name, data_type ||
		       CASE WHEN data_type IN ('VARCHAR2','CHAR','NVARCHAR2','NCHAR','RAW')
		             THEN '(' || data_length || ')'
		            WHEN data_type = 'NUMBER' AND data_precision IS NOT NULL
		             THEN '(' || data_precision || ',' || NVL(data_scale,0) || ')'
		            ELSE '' END
		FROM user_tab_columns`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var table, column, typ string
		if err := rows.Scan(&table, &column, &typ); err != nil {
			return err
		}
		if info, ok := infos[table]; ok {
			info.Columns[column] = typ
		}
	}
	return rows.Err()
}

func oracleIndexes(ctx context.Context, db *sql.DB, infos map[string]*TableInfo) error {
	rows, err := db.QueryContext(ctx, `
		SELECT ui.index_name, ui.table_name,
		       ui.uniqueness || ' ' || ui.index_type || ' (' ||
		       LISTAGG(uic.column_name, ',') WITHIN GROUP (ORDER BY uic.column_position) || ')'
		FROM user_indexes ui
		JOIN user_ind_columns uic ON uic.index_name = ui.index_name AND uic.table_name = ui.table_name
		WHERE ui.table_name NOT LIKE '%$%'
		GROUP BY ui.index_name, ui.table_name, ui.uniqueness, ui.index_type`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name, table, definition string
		if err := rows.Scan(&name, &table, &definition); err != nil {
			return err
		}
		if info, ok := infos[table]; ok {
			info.Indexes[name] = definition
		}
	}
	return rows.Err()
}

func oracleConstraints(ctx context.Context, db *sql.DB, infos map[string]*TableInfo) error {
	rows, err := db.QueryContext(ctx, `
		SELECT constraint_name, table_name,
		       constraint_type || ':' || status || ':' || validated || ':' ||
		       NVL(search_condition_vc, '')
		FROM user_constraints
		WHERE table_name NOT LIKE '%$%'`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name, table, definition string
		if err := rows.Scan(&name, &table, &definition); err != nil {
			return err
		}
		if info, ok := infos[table]; ok {
			info.Constraints[name] = definition
		}
	}
	return rows.Err()
}

func oracleRowCounts(ctx context.Context, db *sql.DB, names []string, infos map[string]*TableInfo) (map[string]TableInfo, error) {
	sort.Strings(names)
	out := make(map[string]TableInfo, len(names))
	for _, name := range names {
		var count int64
		if err := db.QueryRowContext(ctx,
			fmt.Sprintf("SELECT count(*) FROM %s", qora(name))).Scan(&count); err != nil {
			return nil, fmt.Errorf("count %s: %w", name, err)
		}
		info := infos[name]
		info.RowCount = count
		out[name] = *info
	}
	return out, nil
}

func qora(s string) string { return `"` + strings.ToUpper(strings.ReplaceAll(s, `"`, `""`)) + `"` }
