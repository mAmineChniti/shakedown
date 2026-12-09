---
name: gortex-schema-4-dirs
description: "Work in the schema +4 dirs area — 118 symbols across 6 files (78% cohesion)"
---

# schema +4 dirs

118 symbols | 6 files | 78% cohesion

## When to Use

Use this skill when working on files in:
- ``
- `cmd/shakedown/main.go`
- `external-call::dep:golang.org/x/term`
- `internal/checks/sqlsplit.go`
- `internal/schema/schema_mysql.go`
- `internal/schema/schema_sqlite.go`

## Key Files

| File | Symbols |
|------|---------|
| `` | int, Slice |
| `cmd/shakedown/main.go` | stdinIsTTY |
| `external-call::dep:golang.org/x/term` | golang.org/x/term |
| `internal/checks/sqlsplit.go` | cj, dollarTagEnd, sql, i, j |
| `internal/schema/schema_mysql.go` | rows, s, ctype, err, s, ... |
| `internal/schema/schema_sqlite.go` | colRows, err, k, err, err, ... |

## Entry Points

- `internal/schema/schema_sqlite.go::snapshotSQLite`
- `internal/schema/schema_mysql.go::snapshotMySQL`

## Connected Communities

- **checks +1 dirs · Sprintf** (7 cross-edges)
- **. +2 dirs · analyzeCreateIndexToks** (5 cross-edges)
- **. +7 dirs · New** (4 cross-edges)
- **. +3 dirs · resetAndLoad** (4 cross-edges)
- **schema +6 dirs** (2 cross-edges)

## How to Explore

```
analyze(operation:"communities", id:"community-21")
explore(operation:"context", task:"understand schema +4 dirs", format:"gcx")
relations(operation:"usages", target:{symbol:"internal/schema/schema_sqlite.go::snapshotSQLite"}, format:"gcx")
```

_`format: "gcx"` returns the [GCX1 compact wire format](../../docs/wire-format.md) — round-trippable, ~27% fewer tokens than JSON. Drop it for JSON output; agents using `@gortex/wire` or the Go `github.com/gortexhq/gcx-go` package decode either._
