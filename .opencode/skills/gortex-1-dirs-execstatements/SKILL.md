---
name: gortex-1-dirs-execstatements
description: "Work in the . +1 dirs · execStatements area — 28 symbols across 2 files (72% cohesion)"
---

# . +1 dirs · execStatements

28 symbols | 2 files | 72% cohesion

## When to Use

Use this skill when working on files in:
- ``
- `internal/runner/runner.go`

## Key Files

| File | Symbols |
|------|---------|
| `` | int64 |
| `internal/runner/runner.go` | stmt, ctx, sqlText, db, q, ... |

## Connected Communities

- **checks +5 dirs** (1 cross-edges)

## How to Explore

```
analyze(operation:"communities", id:"community-13")
explore(operation:"context", task:"understand . +1 dirs · execStatements", format:"gcx")
```

_`format: "gcx"` returns the [GCX1 compact wire format](../../docs/wire-format.md) — round-trippable, ~27% fewer tokens than JSON. Drop it for JSON output; agents using `@gortex/wire` or the Go `github.com/gortexhq/gcx-go` package decode either._
