package schema

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

type postgresTableKey struct{ schema, name string }

// snapshotPostgres assembles a PostgreSQL snapshot from focused catalog
// readers so each catalog concern can be tested and maintained separately.
func snapshotPostgres(ctx context.Context, db *sql.DB) (map[string]TableInfo, error) {
	infos, err := postgresTables(ctx, db)
	if err != nil {
		return nil, err
	}
	if len(infos) == 0 {
		return map[string]TableInfo{}, nil
	}
	if err := postgresColumns(ctx, db, infos); err != nil {
		return nil, err
	}
	if err := postgresIndexes(ctx, db, infos); err != nil {
		return nil, err
	}
	if err := postgresConstraints(ctx, db, infos); err != nil {
		return nil, err
	}
	return postgresRowCounts(ctx, db, infos)
}

func postgresTables(ctx context.Context, db *sql.DB) (map[postgresTableKey]*TableInfo, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT n.nspname, c.relname, c.relfilenode::bigint
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind = 'r'
		  AND n.nspname NOT IN ('pg_catalog', 'information_schema')
		  AND n.nspname NOT LIKE 'pg_toast%'
		  AND n.nspname NOT LIKE 'pg_temp%'`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	infos := map[postgresTableKey]*TableInfo{}
	for rows.Next() {
		var key postgresTableKey
		var relfilenode int64
		if err := rows.Scan(&key.schema, &key.name, &relfilenode); err != nil {
			return nil, err
		}
		infos[key] = &TableInfo{
			Name: key.name, Schema: key.schema, RelFileNode: relfilenode,
			RewriteToken: fmt.Sprintf("relfilenode:%d", relfilenode),
			Columns:      map[string]string{}, Indexes: map[string]string{},
			Constraints: map[string]string{},
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return infos, nil
}

func postgresColumns(ctx context.Context, db *sql.DB, infos map[postgresTableKey]*TableInfo) error {
	rows, err := db.QueryContext(ctx, `
		SELECT n.nspname, c.relname, a.attname, format_type(a.atttypid, a.atttypmod)
		FROM pg_attribute a
		JOIN pg_class c ON c.oid = a.attrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind = 'r'
		  AND a.attnum > 0 AND NOT a.attisdropped
		  AND n.nspname NOT IN ('pg_catalog', 'information_schema')
		  AND n.nspname NOT LIKE 'pg_toast%'
		  AND n.nspname NOT LIKE 'pg_temp%'`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var schemaName, tableName, column, typ string
		if err := rows.Scan(&schemaName, &tableName, &column, &typ); err != nil {
			return err
		}
		if info, ok := infos[postgresTableKey{schemaName, tableName}]; ok {
			info.Columns[column] = typ
		}
	}
	return rows.Err()
}

func postgresIndexes(ctx context.Context, db *sql.DB, infos map[postgresTableKey]*TableInfo) error {
	rows, err := db.QueryContext(ctx, `
		SELECT schemaname, tablename, indexname, indexdef
		FROM pg_indexes
		WHERE schemaname NOT IN ('pg_catalog', 'information_schema')
		  AND schemaname NOT LIKE 'pg_toast%'
		  AND schemaname NOT LIKE 'pg_temp%'`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var schemaName, tableName, name, definition string
		if err := rows.Scan(&schemaName, &tableName, &name, &definition); err != nil {
			return err
		}
		if info, ok := infos[postgresTableKey{schemaName, tableName}]; ok {
			info.Indexes[name] = definition
		}
	}
	return rows.Err()
}

func postgresConstraints(ctx context.Context, db *sql.DB, infos map[postgresTableKey]*TableInfo) error {
	rows, err := db.QueryContext(ctx, `
		SELECT n.nspname, c.relname, con.conname, pg_get_constraintdef(con.oid)
		FROM pg_constraint con
		JOIN pg_class c ON c.oid = con.conrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname NOT IN ('pg_catalog', 'information_schema')
		  AND n.nspname NOT LIKE 'pg_toast%'
		  AND n.nspname NOT LIKE 'pg_temp%'`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var schemaName, tableName, name, definition string
		if err := rows.Scan(&schemaName, &tableName, &name, &definition); err != nil {
			return err
		}
		if info, ok := infos[postgresTableKey{schemaName, tableName}]; ok {
			info.Constraints[name] = definition
		}
	}
	return rows.Err()
}

func postgresRowCounts(ctx context.Context, db *sql.DB, infos map[postgresTableKey]*TableInfo) (map[string]TableInfo, error) {
	out := make(map[string]TableInfo, len(infos))
	for key, info := range infos {
		var count int64
		query := fmt.Sprintf("SELECT count(*) FROM %s.%s", quoteIdent(key.schema), quoteIdent(key.name))
		if err := db.QueryRowContext(ctx, query).Scan(&count); err != nil {
			return nil, fmt.Errorf("count %s.%s: %w", key.schema, key.name, err)
		}
		info.RowCount = count
		out[key.schema+"."+key.name] = *info
	}
	return out, nil
}

func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
