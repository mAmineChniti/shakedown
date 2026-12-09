---
name: gortex-checks-1-dirs-sprintf
description: "Work in the checks +1 dirs · Sprintf area — 194 symbols across 5 files (75% cohesion)"
---

# checks +1 dirs · Sprintf

194 symbols | 5 files | 75% cohesion

## When to Use

Use this skill when working on files in:
- ``
- `internal/checks/checks.go`
- `internal/checks/checks_test.go`
- `internal/checks/post.go`
- `internal/checks/preflight.go`

## Key Files

| File | Symbols |
|------|---------|
| `` | ToUpper, Trim, Sprintf |
| `internal/checks/checks.go` | Dialect, Evidence, Session, DB, Message, ... |
| `internal/checks/checks_test.go` | TestFirstParen, t, got |
| `internal/checks/post.go` | out, after, key, key, a, ... |
| `internal/checks/preflight.go` | sev, upType, sev, Name, ctx, ... |

## Entry Points

- `internal/checks/post.go::RowCountCheck.Analyze`
- `internal/checks/preflight.go::DataSafety.addConstraintProbe`
- `internal/checks/preflight.go::DataSafety.modifyColumnProbe`
- `internal/checks/preflight.go::DataSafety.typeChangeProbe`
- `internal/checks/post.go::RewriteCheck.Analyze`

## Connected Communities

- **schema +6 dirs** (16 cross-edges)
- **. +2 dirs · analyzeCreateIndexToks** (12 cross-edges)
- **. +3 dirs · resetAndLoad** (5 cross-edges)
- **checks +1 dirs · colName** (4 cross-edges)
- **checks +5 dirs** (4 cross-edges)
- **. +2 dirs · HasPrefix** (3 cross-edges)
- **. +7 dirs · New** (3 cross-edges)

## How to Explore

```
analyze(operation:"communities", id:"community-28")
explore(operation:"context", task:"understand checks +1 dirs · Sprintf", format:"gcx")
relations(operation:"usages", target:{symbol:"internal/checks/post.go::RowCountCheck.Analyze"}, format:"gcx")
```

_`format: "gcx"` returns the [GCX1 compact wire format](../../docs/wire-format.md) — round-trippable, ~27% fewer tokens than JSON. Drop it for JSON output; agents using `@gortex/wire` or the Go `github.com/gortexhq/gcx-go` package decode either._
