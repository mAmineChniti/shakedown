---
name: gortex-2-dirs-analyzecreateindextoks
description: "Work in the . +2 dirs · analyzeCreateIndexToks area — 94 symbols across 3 files (65% cohesion)"
---

# . +2 dirs · analyzeCreateIndexToks

94 symbols | 3 files | 65% cohesion

## When to Use

Use this skill when working on files in:
- ``
- `cmd/shakedown/main.go`
- `internal/checks/preflight.go`

## Key Files

| File | Symbols |
|------|---------|
| `` | len, EqualFold |
| `cmd/shakedown/main.go` | i, name, out, out, out, ... |
| `internal/checks/preflight.go` | analyzeStatement, idxName, out, end, i, ... |

## Entry Points

- `internal/checks/preflight.go::DataSafety.analyzeCreateIndexToks`
- `internal/checks/preflight.go::DataSafety.analyzeStatement`
- `cmd/shakedown/main.go::expandShorthands`

## Connected Communities

- **checks +1 dirs · Sprintf** (12 cross-edges)
- **. +3 dirs · resetAndLoad** (10 cross-edges)
- **checks +5 dirs** (3 cross-edges)
- **. +7 dirs · New** (2 cross-edges)
- **. +2 dirs · HasPrefix** (1 cross-edges)
- **checks +1 dirs · lexSQL** (1 cross-edges)
- **checks · indexColumns** (1 cross-edges)
- **checks +1 dirs · colName** (1 cross-edges)
- **checks · splitActions** (1 cross-edges)

## How to Explore

```
analyze(operation:"communities", id:"community-5")
explore(operation:"context", task:"understand . +2 dirs · analyzeCreateIndexToks", format:"gcx")
relations(operation:"usages", target:{symbol:"internal/checks/preflight.go::DataSafety.analyzeCreateIndexToks"}, format:"gcx")
```

_`format: "gcx"` returns the [GCX1 compact wire format](../../docs/wire-format.md) — round-trippable, ~27% fewer tokens than JSON. Drop it for JSON output; agents using `@gortex/wire` or the Go `github.com/gortexhq/gcx-go` package decode either._
