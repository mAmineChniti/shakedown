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
| MySQL / MariaDB | MySQL 8.x; MariaDB 10.x/11.x (`8.4`, `mariadb:11.4`) | Docker `mysql:X`/`mariadb:X` or DSN | `performance_schema.metadata_locks` | InnoDB tablespace id (or `CREATE_TIME` fallback) + `ALGORITHM=` |
| SQLite | any | temp file (no Docker) | write-lock probe | `rootpage` diff |
| SQL Server | 2019/2022 (`2022-latest`) | Docker `mssql/server:X` or DSN | `sys.dm_tran_locks` | allocation-unit diff |
| Oracle | 23c (`23-slim-faststart`) | Docker `oracle-free:X` or DSN | `v$lock` sampling | `USER_OBJECTS`/`DBA_OBJECTS` data-object-id diff |

## What it checks

- **Lock exposure** — samples the engine's lock catalog while each
  migration executes (Postgres `pg_locks`, MySQL `metadata_locks`, SQL
  Server `sys.dm_tran_locks`, Oracle `v$lock`; SQLite is probed with a
  non-blocking `BEGIN IMMEDIATE` that detects the migration session
  holding the database write lock) and reports the lock modes observed,
  including how long ungranted locks waited when measurable. Sampling
  runs immediately, at 1ms for the first 100ms (so short-lived locks in
  fast migrations are not lost between coarse polls), then every 10ms,
  and once more at completion; the report includes the poll count
  (`lock_samples`) behind the observations, and sub-millisecond locks can
  still fall between samples.
- **Table rewrites** — each engine supplies a storage identity per table
  (Postgres `relfilenode`, SQLite `rootpage`, SQL Server heap/clustered
  allocation units, MySQL InnoDB tablespace id, Oracle data object id); a
  change proves the table was rebuilt/rewritten. MySQL tries
  `innodb_tablespaces`, `innodb_tables`, and `innodb_sys_tables`, then
  falls back to the privilege-free `CREATE_TIME`; Oracle reads
  `user_objects` (no extra privilege) then `dba_objects`. Missing
  identities produce an informational finding with the catalog grant
  needed to restore full detection. MySQL `ALGORITHM=` clauses are
  additionally analyzed in the pre-flight check.
- **Data safety** — for supported, recognized DDL/DML, live `count(*)`
  probes run before execution to flag values discarded by `DROP COLUMN`,
  rows that violate supported `NOT NULL`/`UNIQUE`/`CHECK`/foreign-key
  changes (including inline constraints in `CREATE TABLE` and
  `ADD COLUMN ... CHECK` against existing rows), values that cannot
  survive a narrowed type, rows destroyed by `DROP`/`TRUNCATE`, and rows
  matched by `DELETE`/`UPDATE` predicates — a `DELETE` without `WHERE`
  that matches rows is critical. This is not a general SQL parser;
  unrecognized exotic syntax is left to runtime execution and catalog
  checks. The integration corpus exercises these shapes per engine.
- **Analysis coverage** — dynamic execution (`EXEC`/`EXECUTE`/`PREPARE`/
  `sp_executesql`/`EXECUTE IMMEDIATE`) is extracted and run through the
  same data-safety probes whenever its SQL text is statically knowable:
  string literals, variables assigned a literal or simple constant
  expression (including PL/pgSQL `DECLARE ... :=`, `:=`, `SET @x = ...`,
  and `SELECT ... INTO`), `+`/`||` concatenations of resolvable operands
  (including `QUOTENAME`), `CONCAT`, `UPPER`/`LOWER`/`TRIM`/`REPLACE`/
  `CAST`-style constants, Postgres `format()` calls, and stored routine
  bodies readable from `pg_proc`, `information_schema.routines`,
  `sys.sql_modules`, or `user_source`. Truly opaque dynamic SQL (names
  computed from runtime data or catalog lookups, or routine bodies the
  scratch user cannot read) produces an informational coverage finding.
- **Per-statement attribution** — multi-statement files report rows
  affected, duration, and errors per statement (findings carry the
  statement number), not just a summed total.
- **Rollback** — `NNN_name.down.sql` files are applied in reverse order and
  the resulting schema is diffed against the pre-migration state (tables,
  columns, indexes, and constraints where supported by the engine). It also
  compares per-table row counts as a coarse data-restoration signal; equal
  counts do not prove that the original values were restored. With
  `--checksum` — and automatically on small scratch databases (≤100,000
  total rows, where the full scan is cheap) — shakedown fingerprints
  every table's contents before each migration and verifies after
  rollback that the same rows (values included, order aside) are back:
  a down migration that deletes and reinserts different values fails as
  critical. Above that size without `--checksum`, a rollback whose row
  counts match carries an informational note that values were not
  verified. Missing down migrations are reported as
  informational, not errors — pass `--require-rollback` to make them
  critical instead.
- **Concurrent load (opt-in)** — `--concurrent-readers`/`--concurrent-writers`
  run background `SELECT COUNT(*)` readers and value-preserving `UPDATE`
  writers against the pre-migration tables while each migration executes,
  so contention and load-induced lock waits surface in the report.
- **Restore drill (opt-in)** — `--restore-drill` dumps the pre-migration
  state with engine-native tooling, restores it into a side database after
  the migrations, and verifies schema and contents match the initial
  snapshot.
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
sudo dpkg -i shakedown_0.4.0_amd64.deb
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
stats files, and output format — including `--checksum` and
`--require-rollback` confirms. Arrow keys move; `o`/`l`/`→`/`enter`
opens a folder or selects the highlighted file; `h`/`←`/backspace go
up a directory and `esc` closes the picker; tab skips an optional
picker. Flags you already passed are used as the defaults; ctrl+c
cancels.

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
| `--checksum` | `-c` | Fingerprint table contents; verify values restored after rollback (auto-enabled when the scratch DB totals ≤100,000 rows) |
| `--require-rollback` | | Missing down migration is critical instead of informational |
| `--concurrent-readers` | `-r` | Background reader workers during rehearsal (`SELECT COUNT(*)` loops); 0 = off (default) |
| `--concurrent-writers` | `-w` | Background writer workers during rehearsal (value-preserving `UPDATE` transactions); 0 = off (default) |
| `--restore-drill` | | Dump the pre-migration state with engine-native tooling (`pg_dump`, `mysqldump`, `VACUUM INTO`), restore it into a side database after the migrations, and verify schema + contents match |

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
is disposable. For the deepest rewrite evidence on a `--dsn` database, grant
the scratch user catalog access: MySQL `PROCESS` for the InnoDB tablespace
views, Oracle `SELECT_CATALOG_ROLE` or `SELECT` on `DBA_OBJECTS`. Both engines
fall back to privilege-free signals and report the coverage gap when even
those are unreadable.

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

shakedown verifies schema/data effects and lock behavior of migrations; it
does not verify application logic. The limitations below are documented
with the mitigations already in place, not fine print. Contributions are
welcome; see [CONTRIBUTING.md](CONTRIBUTING.md).

- **Sub-millisecond locks can be missed** — lock sampling
  is polling (immediate sample, then 1ms for the first 100ms, then every
  10ms, plus a final sweep). Locks held for less than the active interval
  can fall between polls. Mitigations in place: wait times are measured
  per lock, Oracle waits use `v$lock.ctime`, and every report carries the
  `lock_samples` poll count. SQLite's probe detects the database write
  lock being held, not per-table lock modes; Oracle sampling needs catalog
  privileges (`v$lock`) and is best-effort.
- **Synthetic load only, no production traffic** — `--concurrent-readers`
  / `--concurrent-writers` (off by default) run background `SELECT COUNT(*)`
  readers and value-preserving `UPDATE` writers against the pre-migration
  tables while each migration executes, so contention and load-induced lock
  waits surface in the report (per-migration load stats in text/JSON/
  markdown). This reproduces contention classes, not your production query
  mix or traffic shape.
- **Restore drill is engine-native and opt-in** — `--restore-drill`
  dumps the pre-migration state (`pg_dump`/`pg_restore`, `mysqldump`/
  `mysql`, SQLite `VACUUM INTO`; host binaries or in-container tools),
  restores it into a side database after the migrations, and verifies
  schema and contents match the initial snapshot — proving the
  backup/restore path itself, complementing (not replacing) rollback
  verification. SQL Server (scratch state lives in `master`, which
  cannot be restored side-by-side) and Oracle (Data Pump needs
  DIRECTORY privileges) skip with an informational finding.

### Fundamental (by design)

- **Runtime-only dynamic SQL remains opaque.** SQL whose text depends on
  column or catalog values at execution time cannot be inspected
  statically, and routine bodies the scratch user cannot read are opaque;
  both produce an informational analysis-coverage finding.
- **Rollback cannot un-destroy data.** If an up migration drops a column,
  its down migration can recreate the column but not the discarded values.
  `--checksum` (or the small-database auto-checksum) proves values are
  back *when the down migration restores them*; it cannot resurrect what
  was destroyed. `--restore-drill` complements this by verifying the
  backup/restore path itself; it is not a replacement for rollback
  verification.
- **Fingerprints prove multiset equality, not live-restore equivalence.**
  `--checksum` compares sorted per-row hashes of table contents before
  and after rollback. That proves the same values came back (order
  aside); it does not prove a production restore would behave
  identically (indexes, sequences, and timing are out of scope).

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
