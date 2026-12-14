package checks

import (
	"context"
	"fmt"

	"github.com/mAmineChniti/shakedown/internal/engine"
	"github.com/mAmineChniti/shakedown/internal/schema"
)

// RewriteCheck detects tables whose storage identity changed during the
// migration — the dialect's definitive-ish signal that the table was
// rewritten/rebuilt (Postgres relfilenode, SQLite rootpage, SQL Server
// allocation units, MySQL tablespace id, Oracle data object id). Tables with
// no storage token are skipped.
type RewriteCheck struct{}

func (RewriteCheck) Name() string { return "table-rewrite" }

func (RewriteCheck) Analyze(_ context.Context, sess Session, before, after map[string]schema.TableInfo) []Finding {
	var out []Finding
	missing := 0
	for key, b := range before {
		a, ok := after[key]
		if !ok {
			continue // table dropped; handled elsewhere
		}
		bTok, aTok := storageToken(b), storageToken(a)
		if bTok == "" || aTok == "" {
			missing++
			continue
		}
		if bTok == aTok {
			continue
		}
		out = append(out, Finding{
			Check:    "table-rewrite",
			Severity: Warning,
			Message:  fmt.Sprintf("table %s was rebuilt/rewritten (storage %s -> %s)", key, bTok, aTok),
			Evidence: fmt.Sprintf("storage identity changed: %s -> %s", bTok, aTok),
			Suggestion: "rewrites can hold blocking locks for the full duration on some engines; " +
				"on large tables prefer expand/contract migrations or online schema-change tooling",
		})
	}
	if hint := storageTokenHint(sess.Dialect); missing > 0 && hint != "" {
		out = append(out, Finding{
			Check:      "table-rewrite",
			Severity:   Info,
			Message:    fmt.Sprintf("rewrite detection skipped for %d table(s) with no readable storage identity", missing),
			Evidence:   "storage tokens unavailable",
			Suggestion: hint,
		})
	}
	return out
}

// storageTokenHint explains how to make the engine's storage identity
// readable when rewrite detection has to skip a table.
func storageTokenHint(d engine.Dialect) string {
	switch d {
	case engine.MySQL:
		return "grant PROCESS to the scratch user so information_schema.innodb_tablespaces is readable; " +
			"without it detection falls back to CREATE_TIME or is skipped"
	case engine.Oracle:
		return "grant SELECT_CATALOG_ROLE (or SELECT on DBA_OBJECTS) to the scratch user so data object ids are readable"
	default:
		return ""
	}
}

func storageToken(t schema.TableInfo) string {
	if t.RewriteToken != "" {
		return t.RewriteToken
	}
	if t.RelFileNode != 0 {
		return fmt.Sprintf("relfilenode:%d", t.RelFileNode)
	}
	return ""
}

// RowCountCheck reports tables whose row counts changed, so reviewers can
// see the data effects of the migration.
type RowCountCheck struct{}

func (RowCountCheck) Name() string { return "row-counts" }

func (RowCountCheck) Analyze(_ context.Context, _ Session, before, after map[string]schema.TableInfo) []Finding {
	var out []Finding
	for key, b := range before {
		a, ok := after[key]
		if !ok {
			continue
		}
		if a.RowCount != b.RowCount {
			out = append(out, Finding{
				Check:    "row-counts",
				Severity: Info,
				Message:  fmt.Sprintf("%s row count changed: %d -> %d", key, b.RowCount, a.RowCount),
				Evidence: fmt.Sprintf("count(*) before=%d after=%d", b.RowCount, a.RowCount),
			})
		}
	}
	// New tables have no "before" — report them too.
	for key, a := range after {
		if _, ok := before[key]; !ok && a.RowCount > 0 {
			out = append(out, Finding{
				Check:    "row-counts",
				Severity: Info,
				Message:  fmt.Sprintf("new table %s created with %d rows", key, a.RowCount),
				Evidence: fmt.Sprintf("count(*) = %d", a.RowCount),
			})
		}
	}
	return out
}
