---
name: gortex-report-6-dirs
description: "Work in the report +6 dirs area — 117 symbols across 9 files (79% cohesion)"
---

# report +6 dirs

117 symbols | 9 files | 79% cohesion

## When to Use

Use this skill when working on files in:
- ``
- `integration/corpus_test.go`
- `internal/checks/checks_test.go`
- `internal/engine/engine.go`
- `internal/engine/sqlite/sqlite.go`
- `internal/report/report.go`
- `internal/report/report_test.go`
- `internal/runner/runner.go`
- `internal/runner/runner_test.go`

## Key Files

| File | Symbols |
|------|---------|
| `` | MkdirTemp, testing, MkdirAll, json, WithTimeout, ... |
| `integration/corpus_test.go` | eng, err, TestCorpus, err, cancel, ... |
| `internal/checks/checks_test.go` | TestAnalyzeStatementNoProbe, sess, t, stmt, got |
| `internal/engine/engine.go` | Options, Version, Engine, DSN, AllowRemoteScratch |
| `internal/engine/sqlite/sqlite.go` | New, dir, e, path, suffix, ... |
| `internal/report/report.go` | ok, f, Render, results, useColor, ... |
| `internal/report/report_test.go` | TestGoldenFormats, sampleResults, format, closure@53, t |
| `internal/runner/runner.go` | Run, befores, closure@110, err, samplerDB, ... |
| `internal/runner/runner_test.go` | err, err, err, t, TestLoadMigrationsRecursive, ... |

## Entry Points

- `integration/corpus_test.go::TestCorpus`
- `internal/report/report_test.go::TestGoldenFormats`
- `internal/runner/runner_test.go::TestLoadMigrationsRecursive`
- `internal/engine/sqlite/sqlite.go::Engine.Teardown`
- `internal/runner/runner.go::Runner.Run`

## Connected Communities

- **. +2 dirs · analyzeCreateIndexToks** (9 cross-edges)
- **. +7 dirs · New** (9 cross-edges)
- **. +3 dirs · resetAndLoad** (6 cross-edges)
- **schema +6 dirs** (5 cross-edges)
- **schema +4 dirs** (2 cross-edges)
- **. +2 dirs · snapshotOracle** (1 cross-edges)
- **. +1 dirs · renderMarkdown** (1 cross-edges)
- **. +2 dirs · renderText** (1 cross-edges)
- **. +1 dirs · runOne** (1 cross-edges)
- **checks +1 dirs · ForDialect** (1 cross-edges)
- **. +1 dirs · execStatements** (1 cross-edges)
- **schema · snapshotMSSQL** (1 cross-edges)

## How to Explore

```
analyze(operation:"communities", id:"community-25")
explore(operation:"context", task:"understand report +6 dirs", format:"gcx")
relations(operation:"usages", target:{symbol:"integration/corpus_test.go::TestCorpus"}, format:"gcx")
```

_`format: "gcx"` returns the [GCX1 compact wire format](../../docs/wire-format.md) — round-trippable, ~27% fewer tokens than JSON. Drop it for JSON output; agents using `@gortex/wire` or the Go `github.com/gortexhq/gcx-go` package decode either._
