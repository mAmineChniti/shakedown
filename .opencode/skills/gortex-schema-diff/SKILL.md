---
name: gortex-schema-diff
description: "Work in the schema · Diff area — 48 symbols across 3 files (75% cohesion)"
---

# schema · Diff

48 symbols | 3 files | 75% cohesion

## When to Use

Use this skill when working on files in:
- `internal/schema/diff.go`
- `internal/schema/diff_test.go`
- `internal/schema/schema.go`

## Key Files

| File | Symbols |
|------|---------|
| `internal/schema/diff.go` | diffs, diffs, ok, diffs, Diff, ... |
| `internal/schema/diff_test.go` | after, d, before, before, TestDiffColumnTypeChange, ... |
| `internal/schema/schema.go` | Name, Indexes, RelFileNode, RowCount, Constraints, ... |

## Connected Communities

- **. +2 dirs · analyzeCreateIndexToks** (5 cross-edges)
- **. +3 dirs · resetAndLoad** (4 cross-edges)
- **checks +1 dirs · Sprintf** (2 cross-edges)
- **schema +6 dirs** (2 cross-edges)
- **. +2 dirs · snapshotOracle** (1 cross-edges)

## How to Explore

```
analyze(operation:"communities", id:"community-16")
explore(operation:"context", task:"understand schema · Diff", format:"gcx")
```

_`format: "gcx"` returns the [GCX1 compact wire format](../../docs/wire-format.md) — round-trippable, ~27% fewer tokens than JSON. Drop it for JSON output; agents using `@gortex/wire` or the Go `github.com/gortexhq/gcx-go` package decode either._
