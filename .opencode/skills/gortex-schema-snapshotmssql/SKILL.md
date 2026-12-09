---
name: gortex-schema-snapshotmssql
description: "Work in the schema · snapshotMSSQL area — 108 symbols across 3 files (82% cohesion)"
---

# schema · snapshotMSSQL

108 symbols | 3 files | 82% cohesion

## When to Use

Use this skill when working on files in:
- `internal/schema/schema.go`
- `internal/schema/schema_mssql.go`
- `internal/schema/schema_pg.go`

## Key Files

| File | Symbols |
|------|---------|
| `internal/schema/schema.go` | db, Snapshot, dialect, ctx |
| `internal/schema/schema_mssql.go` | err, idxRows, t, ok, n, ... |
| `internal/schema/schema_pg.go` | err, err, name, idxRows, rows, ... |

## Entry Points

- `internal/schema/schema_mssql.go::snapshotMSSQL`
- `internal/schema/schema_pg.go::snapshotPostgres`

## Connected Communities

- **. +7 dirs · New** (4 cross-edges)
- **. +2 dirs · analyzeCreateIndexToks** (3 cross-edges)
- **schema +4 dirs** (3 cross-edges)
- **schema +6 dirs** (2 cross-edges)
- **checks +1 dirs · Sprintf** (2 cross-edges)
- **. +3 dirs · resetAndLoad** (1 cross-edges)
- **. +2 dirs · snapshotOracle** (1 cross-edges)

## How to Explore

```
analyze(operation:"communities", id:"community-19")
explore(operation:"context", task:"understand schema · snapshotMSSQL", format:"gcx")
relations(operation:"usages", target:{symbol:"internal/schema/schema_mssql.go::snapshotMSSQL"}, format:"gcx")
```

_`format: "gcx"` returns the [GCX1 compact wire format](../../docs/wire-format.md) — round-trippable, ~27% fewer tokens than JSON. Drop it for JSON output; agents using `@gortex/wire` or the Go `github.com/gortexhq/gcx-go` package decode either._
