---
name: gortex-2-dirs-snapshotoracle
description: "Work in the . +2 dirs · snapshotOracle area — 59 symbols across 3 files (80% cohesion)"
---

# . +2 dirs · snapshotOracle

59 symbols | 3 files | 80% cohesion

## When to Use

Use this skill when working on files in:
- ``
- `internal/schema/schema_oracle.go`
- `internal/synth/synth.go`

## Key Files

| File | Symbols |
|------|---------|
| `` | sort, Strings |
| `internal/schema/schema_oracle.go` | table, err, n, infos, snapshotOracle, ... |
| `internal/synth/synth.go` | ctx, table, Generate, names, err, ... |

## Entry Points

- `internal/schema/schema_oracle.go::snapshotOracle`

## Connected Communities

- **. +7 dirs · New** (3 cross-edges)
- **. +3 dirs · resetAndLoad** (2 cross-edges)
- **schema +6 dirs** (2 cross-edges)
- **. +2 dirs · analyzeCreateIndexToks** (1 cross-edges)
- **checks +1 dirs · Sprintf** (1 cross-edges)

## How to Explore

```
analyze(operation:"communities", id:"community-14")
explore(operation:"context", task:"understand . +2 dirs · snapshotOracle", format:"gcx")
relations(operation:"usages", target:{symbol:"internal/schema/schema_oracle.go::snapshotOracle"}, format:"gcx")
```

_`format: "gcx"` returns the [GCX1 compact wire format](../../docs/wire-format.md) — round-trippable, ~27% fewer tokens than JSON. Drop it for JSON output; agents using `@gortex/wire` or the Go `github.com/gortexhq/gcx-go` package decode either._
