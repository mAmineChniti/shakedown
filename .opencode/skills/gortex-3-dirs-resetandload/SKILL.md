---
name: gortex-3-dirs-resetandload
description: "Work in the . +3 dirs · resetAndLoad area — 116 symbols across 4 files (66% cohesion)"
---

# . +3 dirs · resetAndLoad

116 symbols | 4 files | 66% cohesion

## When to Use

Use this skill when working on files in:
- ``
- `integration/corpus_test.go`
- `internal/runner/runner.go`
- `internal/schema/diff.go`

## Key Files

| File | Symbols |
|------|---------|
| `` | WalkDir, TrimSuffix, Stat, append, byte, ... |
| `integration/corpus_test.go` | tables, tb, tables, resetAndLoad, err, ... |
| `internal/runner/runner.go` | err, findDownFile, isUpMigration, res, sqlText, ... |
| `internal/schema/diff.go` | name, diffTable, ok, a, bdef, ... |

## Entry Points

- `integration/corpus_test.go::resetAndLoad`
- `internal/runner/runner.go::Runner.verifyRollback`
- `internal/schema/diff.go::diffTable`

## Connected Communities

- **checks +1 dirs · Sprintf** (10 cross-edges)
- **schema +6 dirs** (4 cross-edges)
- **. +2 dirs · analyzeCreateIndexToks** (3 cross-edges)
- **schema · Diff** (1 cross-edges)
- **report +6 dirs** (1 cross-edges)
- **checks +1 dirs · colName** (1 cross-edges)
- **checks +5 dirs** (1 cross-edges)
- **. +7 dirs · waitReady** (1 cross-edges)
- **. +7 dirs · New** (1 cross-edges)
- **. +2 dirs · snapshotOracle** (1 cross-edges)
- **. +1 dirs · execStatements** (1 cross-edges)
- **schema · snapshotMSSQL** (1 cross-edges)
- **. +3 dirs · run** (1 cross-edges)

## How to Explore

```
analyze(operation:"communities", id:"community-15")
explore(operation:"context", task:"understand . +3 dirs · resetAndLoad", format:"gcx")
relations(operation:"usages", target:{symbol:"integration/corpus_test.go::resetAndLoad"}, format:"gcx")
```

_`format: "gcx"` returns the [GCX1 compact wire format](../../docs/wire-format.md) — round-trippable, ~27% fewer tokens than JSON. Drop it for JSON output; agents using `@gortex/wire` or the Go `github.com/gortexhq/gcx-go` package decode either._
