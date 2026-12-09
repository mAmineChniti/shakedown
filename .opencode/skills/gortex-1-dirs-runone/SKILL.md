---
name: gortex-1-dirs-runone
description: "Work in the . +1 dirs · runOne area — 75 symbols across 2 files (83% cohesion)"
---

# . +1 dirs · runOne

75 symbols | 2 files | 83% cohesion

## When to Use

Use this skill when working on files in:
- ``
- `internal/runner/runner.go`

## Key Files

| File | Symbols |
|------|---------|
| `` | Since, NewTicker, close |
| `internal/runner/runner.go` | rows, closure@249, DownFile, statements, err, ... |

## Entry Points

- `internal/runner/runner.go::Runner.runOne`
- `internal/runner/runner.go::Runner.sampleLocks`

## Connected Communities

- **. +3 dirs · resetAndLoad** (3 cross-edges)
- **. +7 dirs · New** (1 cross-edges)
- **checks +5 dirs** (1 cross-edges)
- **. +1 dirs · execStatements** (1 cross-edges)
- **. +7 dirs · waitReady** (1 cross-edges)
- **schema · snapshotMSSQL** (1 cross-edges)

## How to Explore

```
analyze(operation:"communities", id:"community-12")
explore(operation:"context", task:"understand . +1 dirs · runOne", format:"gcx")
relations(operation:"usages", target:{symbol:"internal/runner/runner.go::Runner.runOne"}, format:"gcx")
```

_`format: "gcx"` returns the [GCX1 compact wire format](../../docs/wire-format.md) — round-trippable, ~27% fewer tokens than JSON. Drop it for JSON output; agents using `@gortex/wire` or the Go `github.com/gortexhq/gcx-go` package decode either._
