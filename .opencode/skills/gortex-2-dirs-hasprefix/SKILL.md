---
name: gortex-2-dirs-hasprefix
description: "Work in the . +2 dirs · HasPrefix area — 29 symbols across 3 files (75% cohesion)"
---

# . +2 dirs · HasPrefix

29 symbols | 3 files | 75% cohesion

## When to Use

Use this skill when working on files in:
- ``
- `internal/checks/preflight.go`
- `internal/engine/mysql/mysql.go`

## Key Files

| File | Symbols |
|------|---------|
| `` | HasPrefix, TrimPrefix |
| `internal/checks/preflight.go` | u, sess, up, up, isConstraintAction, ... |
| `internal/engine/mysql/mysql.go` | v, v, v, v, v, ... |

## Entry Points

- `internal/checks/preflight.go::DataSafety.analyzeAlterAction`
- `internal/checks/preflight.go::oracleCastType`
- `internal/checks/preflight.go::mysqlCastType`

## Connected Communities

- **checks +1 dirs · Sprintf** (11 cross-edges)
- **checks +5 dirs** (4 cross-edges)
- **schema +6 dirs** (1 cross-edges)
- **. +2 dirs · analyzeCreateIndexToks** (1 cross-edges)

## How to Explore

```
analyze(operation:"communities", id:"community-31")
explore(operation:"context", task:"understand . +2 dirs · HasPrefix", format:"gcx")
relations(operation:"usages", target:{symbol:"internal/checks/preflight.go::DataSafety.analyzeAlterAction"}, format:"gcx")
```

_`format: "gcx"` returns the [GCX1 compact wire format](../../docs/wire-format.md) — round-trippable, ~27% fewer tokens than JSON. Drop it for JSON output; agents using `@gortex/wire` or the Go `github.com/gortexhq/gcx-go` package decode either._
