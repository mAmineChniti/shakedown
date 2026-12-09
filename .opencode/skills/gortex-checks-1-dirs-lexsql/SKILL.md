---
name: gortex-checks-1-dirs-lexsql
description: "Work in the checks +1 dirs · lexSQL area — 37 symbols across 3 files (81% cohesion)"
---

# checks +1 dirs · lexSQL

37 symbols | 3 files | 81% cohesion

## When to Use

Use this skill when working on files in:
- ``
- `internal/checks/checks_test.go`
- `internal/checks/preflight.go`

## Key Files

| File | Symbols |
|------|---------|
| `` | reflect, DeepEqual, rune |
| `internal/checks/checks_test.go` | t, tok, got, want, tc, ... |
| `internal/checks/preflight.go` | j, toks, i, toks, n, ... |

## Entry Points

- `internal/checks/checks_test.go::TestLexSQL`

## Connected Communities

- **. +3 dirs · resetAndLoad** (4 cross-edges)
- **. +7 dirs · New** (1 cross-edges)
- **checks +5 dirs** (1 cross-edges)
- **. +2 dirs · analyzeCreateIndexToks** (1 cross-edges)

## How to Explore

```
analyze(operation:"communities", id:"community-29")
explore(operation:"context", task:"understand checks +1 dirs · lexSQL", format:"gcx")
relations(operation:"usages", target:{symbol:"internal/checks/checks_test.go::TestLexSQL"}, format:"gcx")
```

_`format: "gcx"` returns the [GCX1 compact wire format](../../docs/wire-format.md) — round-trippable, ~27% fewer tokens than JSON. Drop it for JSON output; agents using `@gortex/wire` or the Go `github.com/gortexhq/gcx-go` package decode either._
