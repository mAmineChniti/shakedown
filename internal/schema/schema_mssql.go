package schema

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

type mssqlTableKey struct{ schema, name string }

// snapshotMSSQL assembles sys-catalog state from focused readers.
func snapshotMSSQL(ctx context.Context, db *sql.DB) (map[string]TableInfo, error) {
	infos, err := mssqlTables(ctx, db)
	if err != nil {
		return nil, err
	}
	if len(infos) == 0 {
		return map[string]TableInfo{}, nil
	}
	if err := mssqlColumns(ctx, db, infos); err != nil {
		return nil, err
	}
	if err := mssqlIndexes(ctx, db, infos); err != nil {
		return nil, err
	}
	if err := mssqlConstraints(ctx, db, infos); err != nil {
		return nil, err
	}
	if err := mssqlStorageTokens(ctx, db, infos); err != nil {
		return nil, err
	}
	return mssqlRowCounts(ctx, db, infos)
}

// mssqlStorageTokens fingerprints each table's heap/clustered allocation
// units. Rebuilding the heap or clustered index reallocates them, while
// ordinary inserts and nonclustered index DDL leave them untouched.
func mssqlStorageTokens(ctx context.Context, db *sql.DB, infos map[mssqlTableKey]*TableInfo) error {
	rows, err := db.QueryContext(ctx, `
		SELECT s.name, t.name,
		       STRING_AGG(CAST(au.allocation_unit_id AS varchar(20)), ',')
		         WITHIN GROUP (ORDER BY au.allocation_unit_id)
		FROM sys.tables t
		JOIN sys.schemas s ON s.schema_id = t.schema_id
		JOIN sys.partitions p ON p.object_id = t.object_id AND p.index_id IN (0, 1)
		JOIN sys.allocation_units au ON au.container_id = p.partition_id
		WHERE t.is_ms_shipped = 0
		  AND s.name NOT IN ('sys', 'INFORMATION_SCHEMA')
		GROUP BY s.name, t.name`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var schemaName, tableName, token string
		if err := rows.Scan(&schemaName, &tableName, &token); err != nil {
			return err
		}
		if info, ok := infos[mssqlTableKey{schemaName, tableName}]; ok {
			info.RewriteToken = "alloc:" + token
		}
	}
	return rows.Err()
}

func mssqlTables(ctx context.Context, db *sql.DB) (map[mssqlTableKey]*TableInfo, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT s.name, t.name
		FROM sys.tables t
		JOIN sys.schemas s ON s.schema_id = t.schema_id
		WHERE t.is_ms_shipped = 0
		  AND s.name NOT IN ('sys', 'INFORMATION_SCHEMA')`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	infos := map[mssqlTableKey]*TableInfo{}
	for rows.Next() {
		var key mssqlTableKey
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

func mssqlColumns(ctx context.Context, db *sql.DB, infos map[mssqlTableKey]*TableInfo) error {
	rows, err := db.QueryContext(ctx, `
		SELECT s.name, t.name, c.name,
		       ty.name + CASE WHEN c.max_length > 0 AND ty.name IN ('varchar','nvarchar','char','nchar','varbinary','binary')
		                     THEN '(' + CAST(c.max_length AS varchar) + ')'
		                     WHEN c.precision > 0 AND ty.name IN ('decimal','numeric')
		                     THEN '(' + CAST(c.precision AS varchar) + ',' + CAST(c.scale AS varchar) + ')'
		                     ELSE '' END
		FROM sys.columns c
		JOIN sys.tables t ON t.object_id = c.object_id
		JOIN sys.schemas s ON s.schema_id = t.schema_id
		JOIN sys.types ty ON ty.user_type_id = c.user_type_id
		WHERE t.is_ms_shipped = 0
		  AND s.name NOT IN ('sys', 'INFORMATION_SCHEMA')`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var schemaName, tableName, column, typ string
		if err := rows.Scan(&schemaName, &tableName, &column, &typ); err != nil {
			return err
		}
		if info, ok := infos[mssqlTableKey{schemaName, tableName}]; ok {
			info.Columns[column] = typ
		}
	}
	return rows.Err()
}

func mssqlIndexes(ctx context.Context, db *sql.DB, infos map[mssqlTableKey]*TableInfo) error {
	// Aggregate the column list in a subquery grouped only by integer keys:
	// GROUP BY cannot be used on i.filter_definition (nvarchar(max)), and
	// joining it into the aggregate query would also multiply rows.
	rows, err := db.QueryContext(ctx, `
		SELECT s.name, t.name, i.name,
		       CASE WHEN i.is_unique = 1 THEN 'UNIQUE ' ELSE '' END + i.type_desc COLLATE DATABASE_DEFAULT +
		       ' (' + agg.cols COLLATE DATABASE_DEFAULT + ')' +
		       COALESCE(' WHERE ' + i.filter_definition COLLATE DATABASE_DEFAULT, '')
		FROM sys.indexes i
		JOIN sys.tables t ON t.object_id = i.object_id
		JOIN sys.schemas s ON s.schema_id = t.schema_id
		JOIN (
			SELECT ic.object_id, ic.index_id,
			       STRING_AGG(c.name, N',') WITHIN GROUP (ORDER BY ic.index_column_id) AS cols
			FROM sys.index_columns ic
			JOIN sys.columns c ON c.object_id = ic.object_id AND c.column_id = ic.column_id
			WHERE ic.is_included_column = 0
			GROUP BY ic.object_id, ic.index_id
		) agg ON agg.object_id = i.object_id AND agg.index_id = i.index_id
		WHERE t.is_ms_shipped = 0 AND i.name IS NOT NULL AND i.is_hypothetical = 0
		  AND s.name NOT IN ('sys', 'INFORMATION_SCHEMA')`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var schemaName, tableName, name, definition string
		if err := rows.Scan(&schemaName, &tableName, &name, &definition); err != nil {
			return err
		}
		if info, ok := infos[mssqlTableKey{schemaName, tableName}]; ok {
			info.Indexes[name] = definition
		}
	}
	return rows.Err()
}

func mssqlConstraints(ctx context.Context, db *sql.DB, infos map[mssqlTableKey]*TableInfo) error {
	rows, err := db.QueryContext(ctx, `
		SELECT s.name, t.name, kc.name, kc.type_desc
		FROM sys.key_constraints kc
		JOIN sys.tables t ON t.object_id = kc.parent_object_id
		JOIN sys.schemas s ON s.schema_id = t.schema_id
		WHERE t.is_ms_shipped = 0
		  AND s.name NOT IN ('sys', 'INFORMATION_SCHEMA')`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var schemaName, tableName, name, typ string
		if err := rows.Scan(&schemaName, &tableName, &name, &typ); err != nil {
			_ = rows.Close()
			return err
		}
		if info, ok := infos[mssqlTableKey{schemaName, tableName}]; ok {
			info.Constraints[name] = typ
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}

	rows, err = db.QueryContext(ctx, `
		SELECT s.name, t.name, f.name,
		       'FOREIGN KEY (' + (STRING_AGG(pc.name, N',') WITHIN GROUP (ORDER BY fkc.constraint_column_id)) COLLATE DATABASE_DEFAULT +
		       ') REFERENCES ' + rs.name COLLATE DATABASE_DEFAULT + '.' + rt.name COLLATE DATABASE_DEFAULT + ' (' +
		       (STRING_AGG(rc.name, N',') WITHIN GROUP (ORDER BY fkc.constraint_column_id)) COLLATE DATABASE_DEFAULT + ')'
		FROM sys.foreign_keys f
		JOIN sys.tables t ON t.object_id = f.parent_object_id
		JOIN sys.schemas s ON s.schema_id = t.schema_id
		JOIN sys.foreign_key_columns fkc ON fkc.constraint_object_id = f.object_id
		JOIN sys.columns pc ON pc.object_id = fkc.parent_object_id AND pc.column_id = fkc.parent_column_id
		JOIN sys.tables rt ON rt.object_id = fkc.referenced_object_id
		JOIN sys.schemas rs ON rs.schema_id = rt.schema_id
		JOIN sys.columns rc ON rc.object_id = fkc.referenced_object_id AND rc.column_id = fkc.referenced_column_id
		WHERE t.is_ms_shipped = 0 AND s.name NOT IN ('sys', 'INFORMATION_SCHEMA')
		GROUP BY s.name, t.name, f.name, rs.name, rt.name`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var schemaName, tableName, name, definition string
		if err := rows.Scan(&schemaName, &tableName, &name, &definition); err != nil {
			_ = rows.Close()
			return err
		}
		if info, ok := infos[mssqlTableKey{schemaName, tableName}]; ok {
			info.Constraints[name] = definition
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}

	rows, err = db.QueryContext(ctx, `
		SELECT s.name, t.name, cc.name,
		       'CHECK ' + cc.definition COLLATE DATABASE_DEFAULT + CASE WHEN cc.is_disabled = 1 THEN ' DISABLED' ELSE '' END
		FROM sys.check_constraints cc
		JOIN sys.tables t ON t.object_id = cc.parent_object_id
		JOIN sys.schemas s ON s.schema_id = t.schema_id
		WHERE t.is_ms_shipped = 0 AND s.name NOT IN ('sys', 'INFORMATION_SCHEMA')`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var schemaName, tableName, name, definition string
		if err := rows.Scan(&schemaName, &tableName, &name, &definition); err != nil {
			return err
		}
		if info, ok := infos[mssqlTableKey{schemaName, tableName}]; ok {
			info.Constraints[name] = definition
		}
	}
	return rows.Err()
}

func mssqlRowCounts(ctx context.Context, db *sql.DB, infos map[mssqlTableKey]*TableInfo) (map[string]TableInfo, error) {
	keys := make([]mssqlTableKey, 0, len(infos))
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
		query := fmt.Sprintf("SELECT count(*) FROM %s.%s", qbr(key.schema), qbr(key.name))
		if err := db.QueryRowContext(ctx, query).Scan(&count); err != nil {
			return nil, fmt.Errorf("count %s.%s: %w", key.schema, key.name, err)
		}
		info := infos[key]
		info.RowCount = count
		out[key.schema+"."+key.name] = *info
	}
	return out, nil
}

func qbr(s string) string { return "[" + strings.ReplaceAll(s, "]", "]]") + "]" }
