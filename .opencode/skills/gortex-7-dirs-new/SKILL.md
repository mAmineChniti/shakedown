---
name: gortex-7-dirs-new
description: "Work in the . +7 dirs · New area — 171 symbols across 8 files (77% cohesion)"
---

# . +7 dirs · New

171 symbols | 8 files | 77% cohesion

## When to Use

Use this skill when working on files in:
- ``
- `internal/engine/engine.go`
- `internal/engine/mssql/mssql.go`
- `internal/engine/mysql/mysql.go`
- `internal/engine/oracle/oracle.go`
- `internal/engine/postgres/postgres.go`
- `internal/schema/schema.go`
- `internal/synth/synth.go`

## Key Files

| File | Symbols |
|------|---------|
| `` | strings, strconv, url, LookPath, exec, ... |
| `internal/engine/engine.go` | allowRemote, i, j, u, h, ... |
| `internal/engine/mssql/mssql.go` | e, err, args, err, Engine, ... |
| `internal/engine/mysql/mysql.go` | ctx, out, portOut, suffix, err, ... |
| `internal/engine/oracle/oracle.go` | out, suffix, version, err, New, ... |
| `internal/engine/postgres/postgres.go` | err, err, New, image, ctx, ... |
| `internal/schema/schema.go` | m, k, RelFileNodes, t, tables |
| `internal/synth/synth.go` | fields, line, err, err, data, ... |

## Entry Points

- `internal/engine/oracle/oracle.go::New`
- `internal/engine/mysql/mysql.go::New`
- `internal/engine/mssql/mssql.go::New`
- `internal/engine/postgres/postgres.go::New`

## Connected Communities

- **checks +1 dirs · Sprintf** (6 cross-edges)
- **schema +6 dirs** (5 cross-edges)
- **. +7 dirs · waitReady** (5 cross-edges)
- **checks +5 dirs** (5 cross-edges)
- **. +2 dirs · HasPrefix** (3 cross-edges)
- **. +2 dirs · analyzeCreateIndexToks** (2 cross-edges)
- **report +6 dirs** (1 cross-edges)
- **checks +1 dirs · colName** (1 cross-edges)

## How to Explore

```
analyze(operation:"communities", id:"community-9")
explore(operation:"context", task:"understand . +7 dirs · New", format:"gcx")
relations(operation:"usages", target:{symbol:"internal/engine/oracle/oracle.go::New"}, format:"gcx")
```

_`format: "gcx"` returns the [GCX1 compact wire format](../../docs/wire-format.md) — round-trippable, ~27% fewer tokens than JSON. Drop it for JSON output; agents using `@gortex/wire` or the Go `github.com/gortexhq/gcx-go` package decode either._
