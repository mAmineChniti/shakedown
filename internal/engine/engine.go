// Package engine abstracts the scratch database that migrations are
// rehearsed against. It ships implementations for Postgres, MySQL/MariaDB,
// SQLite, SQL Server, and Oracle; the interface is kept deliberately small
// so more engines can be added.
package engine

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"strings"
)

// Dialect identifies the database engine family; checks and catalog
// queries are written per dialect.
type Dialect string

const (
	Postgres Dialect = "postgres"
	MySQL    Dialect = "mysql"
	SQLite   Dialect = "sqlite"
	MSSQL    Dialect = "mssql"
	Oracle   Dialect = "oracle"
)

// Options controls how the scratch database is obtained.
type Options struct {
	// Engine selects the database engine ("postgres", "mysql", "sqlite",
	// "mssql", or "oracle").
	Engine Dialect

	// Version selects the Docker image tag (e.g. "16" for postgres,
	// "8.4"/"mariadb:11.4" for mysql, "2022-latest" for mssql,
	// "23-slim-faststart" for oracle). Ignored when DSN is set or the
	// engine is SQLite.
	Version string

	// DSN points at an existing scratch database. The host must be local
	// (localhost, 127.0.0.1, ::1, or a unix socket) unless
	// AllowRemoteScratch is true.
	DSN string

	// AllowRemoteScratch permits non-local DSN hosts. Never use this
	// against anything resembling production.
	AllowRemoteScratch bool

	// Progress, when set, receives streamed `docker pull` progress before
	// a scratch container is started. Nil discards pull output (the pull
	// still happens and is waited on).
	Progress io.Writer
}

// Engine owns the lifecycle of a disposable database.
type Engine interface {
	// Connect returns a connection pool to the scratch database.
	Connect(ctx context.Context) (*sql.DB, error)
	// Dialect reports the engine family for check/catalog selection.
	Dialect() Dialect
	// Teardown destroys the scratch database/container. Must be safe to
	// call multiple times and after partial startup failures.
	Teardown(ctx context.Context) error
}

// BackupEngine is optionally implemented by engines that can snapshot
// the scratch database with engine-native tooling and restore it into
// a fresh drill database on the same server. The runner uses it for
// the opt-in restore drill; engines without native side-by-side
// restore (SQL Server scratch state lives in master, Oracle needs
// Data Pump directory privileges) simply don't implement it.
type BackupEngine interface {
	// DumpTo writes a backup of the scratch database to path (a host
	// filesystem path, replaced if it exists).
	DumpTo(ctx context.Context, path string) error
	// RestoreTo creates a new drill database, restores the backup at
	// path into it, and returns an open pool to the drill database
	// plus a cleanup function (close the pool, drop the drill
	// database). The caller owns cleanup.
	RestoreTo(ctx context.Context, path string) (*sql.DB, func() error, error)
}

// DockerExec runs a command inside a container (used by backup tooling
// that ships in the engine image rather than on the host), streaming
// stdin/stdout through. env entries are passed as `docker exec -e`
// flags (before the container name, as the CLI requires). Stderr is
// captured for error reporting.
func DockerExec(ctx context.Context, container string, stdin io.Reader, stdout io.Writer, env []string, args ...string) error {
	full := []string{"exec"}
	if stdin != nil {
		full = append(full, "-i")
	}
	for _, kv := range env {
		full = append(full, "-e", kv)
	}
	full = append(full, container)
	full = append(full, args...)
	cmd := exec.CommandContext(ctx, "docker", full...)
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	var errBuf strings.Builder
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(errBuf.String())
		if detail == "" {
			detail = err.Error()
		}
		// Only the binary name — args may carry credentials.
		bin := ""
		if len(args) > 0 {
			bin = args[0] + " "
		}
		return fmt.Errorf("docker exec %s %s: %s", container, bin, detail)
	}
	return nil
}

// RequireTool resolves a backup tool (pg_dump, mysqldump, ...) on PATH,
// returning a clear error the restore drill can report as a skip.
func RequireTool(name string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("%s not found on PATH (needed for the restore drill): %w", name, err)
	}
	return path, nil
}

// ValidateDSNHost refuses non-local DSN hosts unless explicitly allowed.
func ValidateDSNHost(dsn string, allowRemote bool) error {
	host := dsnHost(dsn)
	if host == "" {
		return nil // unix socket or keyword DSN without host
	}
	local := host == "localhost" || host == "127.0.0.1" || host == "::1" ||
		strings.HasPrefix(host, "/")
	if !local && !allowRemote {
		return fmt.Errorf("refusing non-local scratch DSN host %q; pass --allow-remote-scratch to override", host)
	}
	return nil
}

// dsnHost extracts the host from either a URL-style DSN or a MySQL
// go-sql-driver DSN (user:pass@tcp(host:port)/db).
func dsnHost(dsn string) string {
	if u, err := url.Parse(dsn); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	if i := strings.Index(dsn, "tcp("); i >= 0 {
		rest := dsn[i+4:]
		if j := strings.Index(rest, ")"); j >= 0 {
			h := rest[:j]
			if k := strings.LastIndex(h, ":"); k >= 0 {
				h = h[:k]
			}
			return strings.Trim(h, "[]")
		}
	}
	return ""
}

// QuoteIdent quotes an identifier for the dialect. Only used for names we
// generate or read from catalogs — never for migration text.
func QuoteIdent(d Dialect, s string) string {
	switch d {
	case MySQL:
		return "`" + strings.ReplaceAll(s, "`", "``") + "`"
	case MSSQL:
		return "[" + strings.ReplaceAll(s, "]", "]]") + "]"
	case Oracle:
		// Oracle folds unquoted identifiers to uppercase; quoting must
		// preserve that or "logs" won't resolve to LOGS.
		return `"` + strings.ToUpper(strings.ReplaceAll(s, `"`, `""`)) + `"`
	default:
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
}
