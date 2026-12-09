package schema

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"time"

	"github.com/mAmineChniti/shakedown/internal/engine"
)

// Fingerprints computes an order-independent content hash for every table in
// the snapshot: each row is hashed independently, the row hashes are sorted,
// and the sorted list is hashed together with the row count. Two snapshots
// fingerprint equal only when both tables hold the same multiset of row
// values — unlike a row count, a delete-and-reinsert with different values
// does not match. The cost is one full table scan per table (row hashes are
// held in memory), so callers should treat this as opt-in verification for
// rehearsal-sized scratch databases.
//
// Tables that cannot be read are omitted from the result and reported in
// errs, keyed by table, so one unreadable table does not void the rest.
func Fingerprints(ctx context.Context, db *sql.DB, dialect engine.Dialect, tables map[string]TableInfo) (map[string]string, map[string]error) {
	keys := make([]string, 0, len(tables))
	for k := range tables {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make(map[string]string, len(keys))
	errs := map[string]error{}
	for _, k := range keys {
		h, err := tableFingerprint(ctx, db, dialect, tables[k])
		if err != nil {
			errs[k] = err
			continue
		}
		out[k] = h
	}
	return out, errs
}

func tableFingerprint(ctx context.Context, db *sql.DB, dialect engine.Dialect, t TableInfo) (string, error) {
	name := engine.QuoteIdent(dialect, t.Name)
	if t.Schema != "" {
		name = engine.QuoteIdent(dialect, t.Schema) + "." + name
	}
	rows, err := db.QueryContext(ctx, "SELECT * FROM "+name)
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()

	cols, err := rows.Columns()
	if err != nil {
		return "", err
	}

	var rowHashes []string
	for rows.Next() {
		values := make([]any, len(cols))
		dest := make([]any, len(cols))
		for i := range values {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return "", err
		}
		rowHashes = append(rowHashes, hashRow(cols, values))
	}
	if err := rows.Err(); err != nil {
		return "", err
	}

	sort.Strings(rowHashes)
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "rows=%d\n", len(rowHashes))
	for _, rh := range rowHashes {
		_, _ = fmt.Fprintln(h, rh)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashRow(cols []string, values []any) string {
	h := sha256.New()
	for i, col := range cols {
		_, _ = fmt.Fprintf(h, "%s=%s;", col, formatValue(values[i]))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// formatValue renders a driver value in a canonical, type-tagged form. The
// %q wrapper frames strings so adjacent values cannot blur together; binary
// values are hex-encoded so embedded separators cannot forge a match.
func formatValue(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case []byte:
		return "bytes:" + hex.EncodeToString(x)
	case string:
		return fmt.Sprintf("str:%q", x)
	case int64:
		return "int:" + strconv.FormatInt(x, 10)
	case float64:
		return "float:" + strconv.FormatFloat(x, 'g', -1, 64)
	case bool:
		if x {
			return "bool:true"
		}
		return "bool:false"
	case time.Time:
		return "time:" + x.UTC().Format(time.RFC3339Nano)
	default:
		return fmt.Sprintf("%T:%q", v, fmt.Sprint(v))
	}
}

// DiffFingerprints returns the sorted names of tables present in both maps
// whose content hashes differ.
func DiffFingerprints(before, after map[string]string) []string {
	var diffs []string
	for table, hash := range before {
		if other, ok := after[table]; ok && other != hash {
			diffs = append(diffs, table)
		}
	}
	sort.Strings(diffs)
	return diffs
}
