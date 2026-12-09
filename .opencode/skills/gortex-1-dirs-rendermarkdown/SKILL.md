---
name: gortex-1-dirs-rendermarkdown
description: "Work in the . +1 dirs · renderMarkdown area — 22 symbols across 2 files (69% cohesion)"
---

# . +1 dirs · renderMarkdown

22 symbols | 2 files | 69% cohesion

## When to Use

Use this skill when working on files in:
- ``
- `internal/report/report.go`

## Key Files

| File | Symbols |
|------|---------|
| `` | Fprintln |
| `internal/report/report.go` | lines, status, l, w, r, ... |

## Entry Points

- `internal/report/report.go::renderMarkdown`

## Connected Communities

- **. +3 dirs · resetAndLoad** (4 cross-edges)
- **checks +1 dirs · Sprintf** (4 cross-edges)
- **. +2 dirs · analyzeCreateIndexToks** (2 cross-edges)
- **. +3 dirs · run** (2 cross-edges)

## How to Explore

```
analyze(operation:"communities", id:"community-27")
explore(operation:"context", task:"understand . +1 dirs · renderMarkdown", format:"gcx")
relations(operation:"usages", target:{symbol:"internal/report/report.go::renderMarkdown"}, format:"gcx")
```

_`format: "gcx"` returns the [GCX1 compact wire format](../../docs/wire-format.md) — round-trippable, ~27% fewer tokens than JSON. Drop it for JSON output; agents using `@gortex/wire` or the Go `github.com/gortexhq/gcx-go` package decode either._
