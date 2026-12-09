---
name: gortex-7-dirs-waitready
description: "Work in the . +7 dirs · waitReady area — 87 symbols across 8 files (75% cohesion)"
---

# . +7 dirs · waitReady

87 symbols | 8 files | 75% cohesion

## When to Use

Use this skill when working on files in:
- ``
- `cmd/shakedown/main.go`
- `internal/engine/engine.go`
- `internal/engine/mssql/mssql.go`
- `internal/engine/mysql/mysql.go`
- `internal/engine/oracle/oracle.go`
- `internal/engine/postgres/postgres.go`
- `internal/engine/sqlite/sqlite.go`

## Key Files

| File | Symbols |
|------|---------|
| `` | Open, error, After, Now, sql, ... |
| `cmd/shakedown/main.go` | version, ctx, opts, dsn, newEngine, ... |
| `internal/engine/engine.go` | Dialect, Engine |
| `internal/engine/mssql/mssql.go` | lastErr, deadline, lastErr, err, Connect, ... |
| `internal/engine/mysql/mysql.go` | lastErr, deadline, lastErr, db, externalDSN, ... |
| `internal/engine/oracle/oracle.go` | err, closure@119, Dialect, stmt, container, ... |
| `internal/engine/postgres/postgres.go` | err, waitReady, db, Engine, ctx, ... |
| `internal/engine/sqlite/sqlite.go` | dsn, path, Connect, external, opts, ... |

## Entry Points

- `internal/engine/sqlite/sqlite.go::Engine.Connect`
- `internal/engine/mssql/mssql.go::Engine.waitReady`
- `internal/engine/mysql/mysql.go::Engine.waitReady`
- `internal/engine/oracle/oracle.go::Engine.waitReady`
- `internal/engine/postgres/postgres.go::Engine.waitReady`

## Connected Communities

- **. +7 dirs · New** (10 cross-edges)
- **checks +1 dirs · Sprintf** (3 cross-edges)
- **report +6 dirs** (1 cross-edges)
- **schema +6 dirs** (1 cross-edges)

## How to Explore

```
analyze(operation:"communities", id:"community-33")
explore(operation:"context", task:"understand . +7 dirs · waitReady", format:"gcx")
relations(operation:"usages", target:{symbol:"internal/engine/sqlite/sqlite.go::Engine.Connect"}, format:"gcx")
```

_`format: "gcx"` returns the [GCX1 compact wire format](../../docs/wire-format.md) — round-trippable, ~27% fewer tokens than JSON. Drop it for JSON output; agents using `@gortex/wire` or the Go `github.com/gortexhq/gcx-go` package decode either._
