# shakedown

[![CI](https://github.com/mAmineChniti/shakedown/actions/workflows/ci.yml/badge.svg)](https://github.com/mAmineChniti/shakedown/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/go-1.27+-00ADD8?logo=go)](https://go.dev)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

**Migration rehearsal for databases.** shakedown executes your migrations
against a disposable database — provisioned in Docker or supplied via DSN —
and reports what actually happened: locks held, table rewrites, rows
affected, data-loss exposure, and whether the down migration restores the
schema. Findings use live observations where available and supplement them
with migration/catalog evidence for engine-specific checks.

## Demo

![shakedown demo](demo.gif)

## Supported engines

| Engine | Versions | Scratch provisioning | Lock observation | Rewrite detection |
|---|---|---|---|---|
| PostgreSQL | 14+ (`--version 16`, `latest`, …) | Docker `postgres:X` or DSN | `pg_locks` sampling | `relfilenode` diff |
| MySQL / MariaDB | MySQL 8.x; MariaDB 10.x/11.x (`8.4`, `mariadb:11.4`) | Docker `mysql:X`/`mariadb:X` or DSN | `performance_schema.metadata_locks` | `ALGORITHM=` analysis |
| SQLite | any | temp file (no Docker) | — | — |
| SQL Server | 2019/2022 (`2022-latest`) | Docker `mssql/server:X` or DSN | `sys.dm_tran_locks` | — |
| Oracle | 23c (`23-slim-faststart`) | Docker `oracle-free:X` or DSN | — | — |

## What it checks

- **Lock exposure** — samples the engine's lock catalog while each
  migration executes and reports the lock modes observed. Very brief locks
  can fall between samples.
- **Table rewrites** — Postgres: a changed `relfilenode` is proof of a
  rewrite. MySQL: `ALGORITHM=COPY`/`INPLACE`/`INSTANT` clauses are analyzed
  and reported.
- **Data safety** — for supported, recognized DDL, live `count(*)` probes run
  before execution to flag values discarded by `DROP COLUMN`, rows that
  violate supported `NOT NULL`/`UNIQUE`/`CHECK`/foreign-key changes, values
  that cannot survive a narrowed type, and rows destroyed by `DROP`/`TRUNCATE`.
  This is not a general SQL parser; see limitations below.
- **Analysis coverage** — informational findings call out detected `EXEC`,
  `EXECUTE`, `PREPARE`, or `sp_executesql` paths that static data-safety probes
  cannot inspect.
- **Rollback** — `NNN_name.down.sql` files are applied in reverse order and
  the resulting schema is diffed against the pre-migration state (tables,
  columns, indexes, and constraints where supported by the engine). It also
  compares per-table row counts as a coarse data-restoration signal; equal
  counts do not prove that the original values were restored. With
  `--checksum`, shakedown additionally fingerprints every table's contents
  before each migration and verifies after rollback that the same rows
  (values included, order aside) are back — a down migration that deletes
  and reinserts different values fails as critical. Missing down
  migrations are reported as informational, not errors — pass
  `--require-rollback` to make them critical instead.
- **Image pulls** — before starting a scratch container (and in
  `shakedown init`), shakedown runs `docker pull` itself and streams
  progress: per-layer percentages, an elapsed-time heartbeat while a
  download is slow, and the total pull time when it finishes. It never
  starts a container against a half-pulled image silently.

## Install

**Prebuilt binaries** — grab the binary for your platform from
[Releases](https://github.com/mAmineChniti/shakedown/releases)
(Linux, macOS, Windows × amd64/arm64; `.sha256` checksums included):

```bash
chmod +x shakedown_linux_amd64
./shakedown_linux_amd64 version
```

**Debian/Ubuntu** — download the `.deb` for your architecture from
[Releases](https://github.com/mAmineChniti/shakedown/releases) and install:

```bash
sudo dpkg -i shakedown_0.3.6_amd64.deb
```

**Arch Linux (AUR)** — via `yay` (or any AUR helper):

```bash
yay -Syu shakedown-cli
```

**From source** — requires Go 1.27+:

```bash
go install github.com/mAmineChniti/shakedown/cmd/shakedown@latest
```

Docker is required for server engines; SQLite and `--dsn` modes need
no Docker.

**Cleanup** — remove leftover scratch containers created by shakedown after a
crash or kill. It only targets labeled containers; containers from older
releases without the label are not matched. `--cleanup-dry-run` lists matches
without removing them:

```bash
shakedown --cleanup-dry-run
shakedown cleanup
```

**Init** — pull an engine image ahead of a run; omit the version to pull that
engine's default image:

```bash
shakedown init postgres 16
shakedown init mysql 8.4
shakedown init mysql mariadb:11.4
shakedown init mssql 2022-latest
shakedown init oracle 23-slim-faststart
```

## Usage

### Interactive

Running `shakedown` with no arguments on a terminal launches a guided
wizard for the engine/version, migration path, optional baseline/data/
stats files, and output format. Arrow keys move, enter opens a folder or
selects a file, `o`/`→` opens folders, and tab skips an optional picker.
Flags you already passed are used as the defaults; ctrl+c cancels.

### Command line

```bash
shakedown [flags] <migration.sql|dir>...
```

The positional argument is **the migrations you want to test** — a single
`.sql` file or a directory of them (applied in filename order; `*.down.sql`
files are used for rollback verification, not run as migrations).

The flags build the **starting state** the migrations run against:

| Flag | Shorthand | What it is |
|---|---|---|
| `--engine` | `-e` | Database engine: `postgres` (default), `mysql`, `sqlite`, `mssql`, `oracle` |
| `--version` | `-v` | Engine version / Docker image tag (`16`, `8.4`, `mariadb:11.4`, `2022-latest`, …) |
| `--baseline` | `-b` | **Schema dump of your current database** — `pg_dump --schema-only`, `mysqldump --no-data`, etc. Loaded first so migrations run against your real tables |
| `--data` | `-D` | Optional **data dump** loaded after the baseline |
| `--stats` | `-s` | **Synthetic volume** instead of a data dump: a text file with `table_name row_count` per line (e.g. `orders 500000`). shakedown generates that many rows per table |
| `--dsn` | `-d` | Use an existing scratch database instead of provisioning one |
| `--allow-remote-scratch` | | Permit non-local `--dsn` hosts (never use on production) |
| `--format` | `-f` | Output: `text` (default, colored), `json`, `markdown` |
| `--min-severity` | `-m` | Lowest severity that fails the run: `info`, `warning` (default), `critical` |
| `--no-interactive` | | Disable the interactive wizard (use flags only) |
| `--checksum` | `-c` | Fingerprint table contents; verify values restored after rollback |
| `--require-rollback` | | Missing down migration is critical instead of informational |

So this command:

```bash
shakedown -e mysql -v 8.4 -b schema.sql -s rows.txt migrations/
```

means: *spin up MySQL 8.4 → load `schema.sql` as the current schema →
generate the row counts in `rows.txt` → run every migration in
`migrations/` → report locks, rewrites, data loss, and rollback results.*

```bash
# PostgreSQL 16 with a schema dump
shakedown -e postgres -v 16 -b schema.sql migrations/

# MySQL 8 with synthetic volume
shakedown -e mysql -v 8.4 -b schema.sql -s rows.txt migrations/

# Existing scratch database
shakedown -d 'postgres://u:p@localhost:5432/scratch' migrations/

# CI-friendly machine output
shakedown -f json migrations/ > report.json
```

### Output

Text output is colorized on terminals and plain when piped (`NO_COLOR`
is respected). `--format markdown` produces a PR-ready report.

### Exit codes

| Code | Meaning |
|---|---|
| `0` | No findings at or above `--min-severity` |
| `1` | Findings at or above `--min-severity`, or a migration failed |
| `2` | Tool or input error |

## Troubleshooting

Shakedown errors include a `Fix:` hint for common configuration, file, and
container failures. For Docker-backed engines, verify the CLI and daemon first:

```bash
docker info
shakedown init postgres 16
```

If a database container starts but does not become ready, inspect it with
`docker ps -a` and `docker logs <container>`. For external databases, use a
local scratch DSN or pass `--allow-remote-scratch` only when the remote target
is disposable.

## Design notes

- **Evidence over heuristics.** Live catalog and row-count observations are
  preferred where available; migration-text analysis supplements engine gaps
  such as MySQL's `ALGORITHM=` rewrite hints.
- **Disposable by construction.** Docker engines run in throwaway
  containers on loopback with random names/ports; teardown happens on
  exit, interrupt, and failure paths. `--dsn` hosts must be local unless
  `--allow-remote-scratch` is passed explicitly.
- **Untrusted input.** Migration files and dumps are only ever executed
  through the database connection; credentials and DSNs are never logged.
- **Per-engine dialects.** Catalog queries, lock sources, and type-cast
  probes are implemented per engine behind `engine.Dialect`; there is no
  pretend-universal SQL.

## Known limitations

- Verifies schema/data effects, not application logic.
- Rollback verification compares schema plus per-table row counts; it cannot
  restore data. `--checksum` extends this to row values via per-table
  content fingerprints (one full scan per table — opt-in for large scratch
  databases), but fingerprints prove multiset equality of values, not that
  a live production restore would behave identically.
- Scratch databases have no production workload — lock *modes* are
  proven, lock *wait times* are not.
- Dynamic SQL (`EXEC`/`EXECUTE`/`PREPARE`) is not statically analyzed; detected
  keywords produce an informational coverage finding, but generated statements
  and SQL hidden inside external procedures are not parsed.
- Multi-statement files report summed row counts.
- MySQL has no `relfilenode` equivalent; rewrite risk is inferred from
  `ALGORITHM` clauses. SQLite and Oracle have no sampled lock source.
- On SQLite, CHECK expressions are extracted from CREATE TABLE text and
  foreign keys from `PRAGMA foreign_key_list`, so both join rollback diffs.
  Constraints declared inline in `CREATE TABLE` are still outside the
  complete data-safety preflight coverage.

## Development

```bash
go build ./cmd/shakedown
go test -short ./...                                   # unit tests

# Integration corpora — real databases in Docker
SHAKEDOWN_ENGINE=postgres SHAKEDOWN_VERSION=16 go test ./integration/
SHAKEDOWN_ENGINE=mysql    SHAKEDOWN_VERSION=8.4  go test ./integration/
SHAKEDOWN_ENGINE=mysql    SHAKEDOWN_VERSION=mariadb:11.4 go test ./integration/
SHAKEDOWN_ENGINE=mssql    SHAKEDOWN_VERSION=2022-latest go test ./integration/
SHAKEDOWN_ENGINE=sqlite   go test ./integration/
SHAKEDOWN_ENGINE=oracle   SHAKEDOWN_VERSION=23-slim-faststart go test ./integration/
```

Fixture corpora live in `testdata/corpus_<engine>/` (`up.sql`, optional
`up.down.sql`, `expected.txt`).

## Contributing

Issues, bug reports, new engines, and check improvements are welcome.
Setup, test commands, fixture-corpus conventions, and code-layout notes
are in [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE) © 2026 mAmineChniti
