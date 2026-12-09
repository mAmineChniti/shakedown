---
name: gortex-3-dirs-run
description: "Work in the . +3 dirs · run area — 90 symbols across 4 files (75% cohesion)"
---

# . +3 dirs · run

90 symbols | 4 files | 75% cohesion

## When to Use

Use this skill when working on files in:
- ``
- `cmd/shakedown/main.go`
- `internal/engine/mssql/mssql.go`
- `internal/report/report.go`

## Key Files

| File | Symbols |
|------|---------|
| `` | Println, NewFlagSet, signal, NotifyContext, Exit, ... |
| `cmd/shakedown/main.go` | dbEngine, err, run, closure@112, stdout, ... |
| `internal/engine/mssql/mssql.go` | Dialect |
| `internal/report/report.go` | f, b, SummaryLine, f, results, ... |

## Entry Points

- `cmd/shakedown/main.go::run`
- `cmd/shakedown/main.go::main`
- `internal/report/report.go::SummaryLine`
- `cmd/shakedown/main.go::engSetup`

## Connected Communities

- **. +2 dirs · analyzeCreateIndexToks** (9 cross-edges)
- **report +6 dirs** (6 cross-edges)
- **. +3 dirs · resetAndLoad** (3 cross-edges)
- **checks +5 dirs** (3 cross-edges)
- **checks +2 dirs** (3 cross-edges)
- **. +7 dirs · waitReady** (2 cross-edges)
- **schema +6 dirs** (2 cross-edges)
- **. +7 dirs · New** (2 cross-edges)
- **checks +1 dirs · colName** (1 cross-edges)
- **. +2 dirs · snapshotOracle** (1 cross-edges)
- **checks +1 dirs · ForDialect** (1 cross-edges)
- **schema +4 dirs** (1 cross-edges)
- **. +1 dirs · renderMarkdown** (1 cross-edges)

## How to Explore

```
analyze(operation:"communities", id:"community-26")
explore(operation:"context", task:"understand . +3 dirs · run", format:"gcx")
relations(operation:"usages", target:{symbol:"cmd/shakedown/main.go::run"}, format:"gcx")
```

_`format: "gcx"` returns the [GCX1 compact wire format](../../docs/wire-format.md) — round-trippable, ~27% fewer tokens than JSON. Drop it for JSON output; agents using `@gortex/wire` or the Go `github.com/gortexhq/gcx-go` package decode either._
