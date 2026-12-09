---
name: gortex-schema-6-dirs
description: "Work in the schema +6 dirs area — 92 symbols across 10 files (55% cohesion)"
---

# schema +6 dirs

92 symbols | 10 files | 55% cohesion

## When to Use

Use this skill when working on files in:
- ``
- `integration/corpus_test.go`
- `internal/checks/preflight.go`
- `internal/checks/sqlsplit.go`
- `internal/engine/engine.go`
- `internal/runner/runner.go`
- `internal/schema/schema_mssql.go`
- `internal/schema/schema_oracle.go`
- `internal/schema/schema_pg.go`
- `internal/synth/synth.go`

## Key Files

| File | Symbols |
|------|---------|
| `` | Join, ToLower, Contains, string, ReplaceAll |
| `integration/corpus_test.go` | h, t, f, line, f, ... |
| `internal/checks/preflight.go` | t, sqliteCastType, u |
| `internal/checks/sqlsplit.go` | Normalize, s |
| `internal/engine/engine.go` | d, QuoteIdent, s |
| `internal/runner/runner.go` | wants, wants, query, wants, query, ... |
| `internal/schema/schema_mssql.go` | qbr, s |
| `internal/schema/schema_oracle.go` | qora, s |
| `internal/schema/schema_pg.go` | quoteIdent, s |
| `internal/synth/synth.go` | typ, colQuery, extra, name, err, ... |

## Entry Points

- `internal/synth/synth.go::generateTable`
- `integration/corpus_test.go::verifyExpectations`
- `internal/synth/synth.go::valueExpr`

## Connected Communities

- **checks +1 dirs · Sprintf** (13 cross-edges)
- **. +3 dirs · resetAndLoad** (3 cross-edges)
- **. +7 dirs · New** (3 cross-edges)
- **checks +5 dirs** (2 cross-edges)
- **. +2 dirs · analyzeCreateIndexToks** (1 cross-edges)
- **checks +1 dirs · colName** (1 cross-edges)

## How to Explore

```
analyze(operation:"communities", id:"community-30")
explore(operation:"context", task:"understand schema +6 dirs", format:"gcx")
relations(operation:"usages", target:{symbol:"internal/synth/synth.go::generateTable"}, format:"gcx")
```

_`format: "gcx"` returns the [GCX1 compact wire format](../../docs/wire-format.md) — round-trippable, ~27% fewer tokens than JSON. Drop it for JSON output; agents using `@gortex/wire` or the Go `github.com/gortexhq/gcx-go` package decode either._
