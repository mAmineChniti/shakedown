---
name: gortex-checks-splitactions
description: "Work in the checks · splitActions area — 26 symbols across 2 files (79% cohesion)"
---

# checks · splitActions

26 symbols | 2 files | 79% cohesion

## When to Use

Use this skill when working on files in:
- `internal/checks/checks_test.go`
- `internal/checks/preflight.go`

## Key Files

| File | Symbols |
|------|---------|
| `internal/checks/checks_test.go` | got, TestSplitActions, t, want, got, ... |
| `internal/checks/preflight.go` | out, inS, inS, inB, out, ... |

## Connected Communities

- **checks +1 dirs · lexSQL** (2 cross-edges)
- **. +3 dirs · resetAndLoad** (2 cross-edges)
- **checks +5 dirs** (2 cross-edges)
- **. +2 dirs · analyzeCreateIndexToks** (1 cross-edges)

## How to Explore

```
analyze(operation:"communities", id:"community-8")
explore(operation:"context", task:"understand checks · splitActions", format:"gcx")
```

_`format: "gcx"` returns the [GCX1 compact wire format](../../docs/wire-format.md) — round-trippable, ~27% fewer tokens than JSON. Drop it for JSON output; agents using `@gortex/wire` or the Go `github.com/gortexhq/gcx-go` package decode either._
