package schema

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

type mysqlTableKey struct{ schema, name string }

// snapshotMySQL assembles information_schema state from focused catalog
// readers for tables, columns, indexes, constraints and row counts.
func snapshotMySQL(ctx context.Context, db *sql.DB) (map[string]TableInfo, error) {
	infos, err := mysqlTables(ctx, db)
	if err != nil {
		return nil, err
	}
	if len(infos) == 0 {
		return map[string]TableInfo{}, nil
	}
	if err := mysqlColumns(ctx, db, infos); err != nil {
		return nil, err
	}
	if err := mysqlIndexes(ctx, db, infos); err != nil {
		return nil, err
	}
	if err := mysqlConstraints(ctx, db, infos); err != nil {
		return nil, err
	}
	mysqlStorageTokens(ctx, db, infos)
	return mysqlRowCounts(ctx, db, infos)
}

// mysqlStorageTokens records each table's InnoDB tablespace id from
// information_schema.innodb_tablespaces. A table rebuild (e.g.
// ALGORITHM=COPY) allocates a new tablespace, changing the id. Best
// effort: servers/views without the column simply yield no token.
func mysqlStorageTokens(ctx context.Context, db *sql.DB, infos map[mysqlTableKey]*TableInfo) {
	rows, err := db.QueryContext(ctx, `SELECT SPACE, NAME FROM information_schema.innodb_tablespaces`)
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var space int64
		var name string
		if err := rows.Scan(&space, &name); err != nil {
			return
		}
		// NAME is "<schema>/<table>" with "/" and "\" in identifiers
		// escaped as @002f / @005c.
		unescaped := strings.ReplaceAll(strings.ReplaceAll(name, "@002f", "/"), "@005c", `\`)
		i := strings.LastIndex(unescaped, "/")
		if i < 0 {
			continue
		}
		key := mysqlTableKey{unescaped[:i], unescaped[i+1:]}
		if info, ok := infos[key]; ok {
			info.RewriteToken = fmt.Sprintf("tablespace:%d", space)
		}
	}
}

func mysqlTables(ctx context.Context, db *sql.DB) (map[mysqlTableKey]*TableInfo, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT table_schema, table_name
		FROM information_schema.tables
		WHERE table_type = 'BASE TABLE'
		  AND table_schema NOT IN ('mysql', 'information_schema', 'performance_schema', 'sys')`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	infos := map[mysqlTableKey]*TableInfo{}
	for rows.Next() {
		var key mysqlTableKey
		if err := rows.Scan(&key.schema, &key.name); err != nil {
			return nil, err
		}
		infos[key] = &TableInfo{
			Name: key.name, Schema: key.schema, Columns: map[string]string{},
			Indexes: map[string]string{}, Constraints: map[string]string{},
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return infos, nil
}

func mysqlColumns(ctx context.Context, db *sql.DB, infos map[mysqlTableKey]*TableInfo) error {
	rows, err := db.QueryContext(ctx, `
		SELECT table_schema, table_name, column_name,
		       CASE
		         WHEN data_type IN ('varchar','char','varbinary','binary')
		           THEN CONCAT(data_type, '(', COALESCE(character_maximum_length, 0), ')')
		         WHEN data_type IN ('decimal','numeric')
		           THEN CONCAT(data_type, '(', COALESCE(numeric_precision, 0), ',', COALESCE(numeric_scale, 0), ')')
		         WHEN data_type IN ('enum','set') THEN column_type
		         ELSE data_type
		       END AS formatted
		FROM information_schema.columns
		WHERE table_schema NOT IN ('mysql', 'information_schema', 'performance_schema', 'sys')`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var schemaName, tableName, column, typ string
		if err := rows.Scan(&schemaName, &tableName, &column, &typ); err != nil {
			return err
		}
		if info, ok := infos[mysqlTableKey{schemaName, tableName}]; ok {
			info.Columns[column] = typ
		}
	}
	return rows.Err()
}

func mysqlIndexes(ctx context.Context, db *sql.DB, infos map[mysqlTableKey]*TableInfo) error {
	rows, err := db.QueryContext(ctx, `
		SELECT table_schema, table_name, index_name,
		       GROUP_CONCAT(column_name ORDER BY seq_in_index),
		       MAX(non_unique)
		FROM information_schema.statistics
		WHERE table_schema NOT IN ('mysql', 'information_schema', 'performance_schema', 'sys')
		GROUP BY table_schema, table_name, index_name`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var schemaName, tableName, name, columns string
		var nonUnique int
		if err := rows.Scan(&schemaName, &tableName, &name, &columns, &nonUnique); err != nil {
			return err
		}
		if info, ok := infos[mysqlTableKey{schemaName, tableName}]; ok {
			kind := "UNIQUE INDEX"
			if nonUnique == 1 {
				kind = "INDEX"
			}
			info.Indexes[name] = fmt.Sprintf("%s (%s) ON %s.%s (%s)", kind, name, schemaName, tableName, columns)
		}
	}
	return rows.Err()
}

func mysqlConstraints(ctx context.Context, db *sql.DB, infos map[mysqlTableKey]*TableInfo) error {
	rows, err := db.QueryContext(ctx, `
		SELECT table_schema, table_name, constraint_name, constraint_type
		FROM information_schema.table_constraints
		WHERE table_schema NOT IN ('mysql', 'information_schema', 'performance_schema', 'sys')
		  AND constraint_type IN ('CHECK', 'FOREIGN KEY', 'UNIQUE')`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var schemaName, tableName, name, constraintType string
		if err := rows.Scan(&schemaName, &tableName, &name, &constraintType); err != nil {
			return err
		}
		if info, ok := infos[mysqlTableKey{schemaName, tableName}]; ok {
			info.Constraints[name] = constraintType
		}
	}
	return rows.Err()
}

func mysqlRowCounts(ctx context.Context, db *sql.DB, infos map[mysqlTableKey]*TableInfo) (map[string]TableInfo, error) {
	keys := make([]mysqlTableKey, 0, len(infos))
	for key := range infos {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].schema != keys[j].schema {
			return keys[i].schema < keys[j].schema
		}
		return keys[i].name < keys[j].name
	})
	out := make(map[string]TableInfo, len(keys))
	for _, key := range keys {
		var count int64
		query := fmt.Sprintf("SELECT count(*) FROM %s.%s", qi(key.schema), qi(key.name))
		if err := db.QueryRowContext(ctx, query).Scan(&count); err != nil {
			return nil, fmt.Errorf("count %s.%s: %w", key.schema, key.name, err)
		}
		info := infos[key]
		info.RowCount = count
		out[key.schema+"."+key.name] = *info
	}
	return out, nil
}

func qi(s string) string { return "`" + strings.ReplaceAll(s, "`", "``") + "`" }
