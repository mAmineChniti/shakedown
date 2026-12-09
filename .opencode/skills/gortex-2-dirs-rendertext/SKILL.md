---
name: gortex-2-dirs-rendertext
description: "Work in the . +2 dirs · renderText area — 23 symbols across 3 files (68% cohesion)"
---

# . +2 dirs · renderText

23 symbols | 3 files | 68% cohesion

## When to Use

Use this skill when working on files in:
- ``
- `internal/engine/engine_test.go`
- `internal/report/report.go`

## Key Files

| File | Symbols |
|------|---------|
| `` | bool |
| `internal/engine/engine_test.go` | t, TestValidateDSNHost, cases, tc, err |
| `internal/report/report.go` | r, status, sevColor, s, renderText, ... |

## Entry Points

- `internal/report/report.go::renderText`

## Connected Communities

- **. +3 dirs · run** (7 cross-edges)
- **schema +6 dirs** (3 cross-edges)
- **. +1 dirs · renderMarkdown** (2 cross-edges)
- **checks +1 dirs · Sprintf** (1 cross-edges)
- **. +7 dirs · New** (1 cross-edges)
- **. +2 dirs · analyzeCreateIndexToks** (1 cross-edges)

## How to Explore

```
analyze(operation:"communities", id:"community-10")
explore(operation:"context", task:"understand . +2 dirs · renderText", format:"gcx")
relations(operation:"usages", target:{symbol:"internal/report/report.go::renderText"}, format:"gcx")
```

_`format: "gcx"` returns the [GCX1 compact wire format](../../docs/wire-format.md) — round-trippable, ~27% fewer tokens than JSON. Drop it for JSON output; agents using `@gortex/wire` or the Go `github.com/gortexhq/gcx-go` package decode either._
