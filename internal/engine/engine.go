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
