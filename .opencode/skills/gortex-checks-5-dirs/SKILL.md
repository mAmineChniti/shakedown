---
name: gortex-checks-5-dirs
description: "Work in the checks +5 dirs area — 62 symbols across 7 files (70% cohesion)"
---

# checks +5 dirs

62 symbols | 7 files | 70% cohesion

## When to Use

Use this skill when working on files in:
- ``
- `cmd/shakedown/main.go`
- `external-call::dep:github.com/charmbracelet/bubbles/key`
- `external-call::dep:github.com/charmbracelet/huh`
- `integration/corpus_test.go`
- `internal/checks/preflight.go`
- `internal/checks/sqlsplit.go`

## Key Files

| File | Symbols |
|------|---------|
| `` | Is, errors, TrimSpace |
| `cmd/shakedown/main.go` | err, closure@327, interactive, mig, err, ... |
| `external-call::dep:github.com/charmbracelet/bubbles/key` | github.com/charmbracelet/bubbles/key |
| `external-call::dep:github.com/charmbracelet/huh` | github.com/charmbracelet/huh |
| `integration/corpus_test.go` | stmt, ctx, err, execAll, sqlText, ... |
| `internal/checks/preflight.go` | out, out, s, splitNameList, p, ... |
| `internal/checks/sqlsplit.go` | i, i, n, i, c, ... |

## Entry Points

- `cmd/shakedown/main.go::interactive`
- `internal/checks/sqlsplit.go::SplitStatements`

## Connected Communities

- **. +7 dirs · New** (7 cross-edges)
- **. +3 dirs · resetAndLoad** (6 cross-edges)
- **. +2 dirs · analyzeCreateIndexToks** (4 cross-edges)
- **report +6 dirs** (1 cross-edges)
- **. +1 dirs · renderMarkdown** (1 cross-edges)
- **schema +4 dirs** (1 cross-edges)
- **checks +1 dirs · Sprintf** (1 cross-edges)

## How to Explore

```
analyze(operation:"communities", id:"community-32")
explore(operation:"context", task:"understand checks +5 dirs", format:"gcx")
relations(operation:"usages", target:{symbol:"cmd/shakedown/main.go::interactive"}, format:"gcx")
```

_`format: "gcx"` returns the [GCX1 compact wire format](../../docs/wire-format.md) — round-trippable, ~27% fewer tokens than JSON. Drop it for JSON output; agents using `@gortex/wire` or the Go `github.com/gortexhq/gcx-go` package decode either._
