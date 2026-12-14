package mysql

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/mAmineChniti/shakedown/internal/engine"
)

// toolInContainer resolves the first available binary among candidates
// inside the container (MariaDB 11 renamed mysqldump/mysql to
// mariadb-dump/mariadb; MySQL kept the old names).
func toolInContainer(ctx context.Context, container string, candidates ...string) (string, error) {
	script := "for b in " + strings.Join(candidates, " ") + "; do command -v \"$b\" >/dev/null 2>&1 && { command -v \"$b\"; exit 0; }; done; exit 1"
	var buf bytes.Buffer
	if err := engine.DockerExec(ctx, container, nil, &buf, nil, "sh", "-c", script); err != nil {
		return "", fmt.Errorf("none of %s found in container %s", strings.Join(candidates, ", "), container)
	}
	return strings.TrimSpace(buf.String()), nil
}

// hostTool resolves the first available binary on the host PATH.
func hostTool(candidates ...string) (string, error) {
	for _, name := range candidates {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("none of %s found on PATH (needed for the restore drill)", strings.Join(candidates, ", "))
}

// mysqldump/mysql run inside the scratch container when one was
// provisioned (the image ships them); for --dsn scratch databases the
// host binaries are used. Drill restores land in a second database on
// the same server so the live rehearsal state is never touched.

// mysqlDSNParts is the parsed form of a go-sql-driver DSN:
// [user[:pass]@][tcp(host:port)|unix(socket)]/db[?params]
type mysqlDSNParts struct {
	user, pass   string
	network      string // "tcp" or "unix"
	addr         string // host:port for tcp, socket path for unix
	db           string
	paramsSuffix string // "?..." verbatim, or ""
}

func parseMySQLDSN(dsn string) (mysqlDSNParts, error) {
	var p mysqlDSNParts
	at := strings.Index(dsn, "@tcp(")
	protoLen := len("@tcp(")
	if at < 0 {
		at = strings.Index(dsn, "@unix(")
		protoLen = len("@unix(")
	}
	if at < 0 {
		return p, fmt.Errorf("unsupported MySQL DSN shape for restore drill")
	}
	p.network = dsn[at+1 : at+protoLen-1]
	if i := strings.Index(dsn[at+protoLen:], ")"); i >= 0 {
		p.addr = dsn[at+protoLen : at+protoLen+i]
		rest := dsn[at+protoLen+i+1:]
		if !strings.HasPrefix(rest, "/") {
			return p, fmt.Errorf("unsupported MySQL DSN shape for restore drill")
		}
		rest = rest[1:]
		if q := strings.Index(rest, "?"); q >= 0 {
			p.db, p.paramsSuffix = rest[:q], rest[q:]
		} else {
			p.db = rest
		}
	}
	userinfo := dsn[:at]
	if i := strings.Index(userinfo, ":"); i >= 0 {
		p.user, p.pass = userinfo[:i], userinfo[i+1:]
	} else {
		p.user = userinfo
	}
	return p, nil
}

// drillDSN rebuilds the DSN pointing at another database.
func (p mysqlDSNParts) drillDSN(db string) string {
	return fmt.Sprintf("%s:%s@%s(%s)/%s%s", p.user, p.pass, p.network, p.addr, db, p.paramsSuffix)
}

// clientArgs are the mysqldump/mysql connection flags for the parsed
// DSN (host mode). Password is passed inline; scratch credentials are
// throwaway by construction.
func (p mysqlDSNParts) clientArgs() []string {
	args := []string{"-u" + p.user}
	if p.pass != "" {
		args = append(args, "-p"+p.pass)
	}
	if p.network == "unix" {
		args = append(args, "--socket="+p.addr)
	} else {
		host, port, found := strings.Cut(p.addr, ":")
		if !found {
			host, port = p.addr, "3306"
		}
		args = append(args, "-h", host, "-P", port)
	}
	return args
}

func drillName() (string, error) {
	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		return "", err
	}
	return "shakedown_drill_" + hex.EncodeToString(suffix), nil
}

// DumpTo backs up the scratch database with mysqldump.
func (e *Engine) DumpTo(ctx context.Context, path string) error {
	parts, err := parseMySQLDSN(e.dsn)
	if err != nil {
		return err
	}
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { _ = out.Close() }()

	if e.container != "" {
		tool, err := toolInContainer(ctx, e.container, "mysqldump", "mariadb-dump")
		if err != nil {
			return err
		}
		args := []string{tool, "--single-transaction", "-u" + parts.user, "-p" + parts.pass, parts.db}
		return engine.DockerExec(ctx, e.container, nil, out, nil, args...)
	}
	bin, err := hostTool("mysqldump", "mariadb-dump")
	if err != nil {
		return err
	}
	args := append(append([]string{"--single-transaction"}, parts.clientArgs()...), parts.db)
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdout = out
	if o, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("mysqldump: %w\n%s", err, o)
	}
	return nil
}

// RestoreTo creates a drill database, imports the dump at path into
// it with the mysql client, and returns a pool to it. Cleanup closes
// the pool and drops the drill database.
func (e *Engine) RestoreTo(ctx context.Context, path string) (*sql.DB, func() error, error) {
	parts, err := parseMySQLDSN(e.dsn)
	if err != nil {
		return nil, nil, err
	}
	name, err := drillName()
	if err != nil {
		return nil, nil, err
	}
	scratch, err := e.Connect(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = scratch.Close() }()

	if _, err := scratch.ExecContext(ctx, "CREATE DATABASE "+engine.QuoteIdent(engine.MySQL, name)); err != nil {
		return nil, nil, fmt.Errorf("create drill database: %w", err)
	}
	cleanup := func() error {
		_, err := scratch.ExecContext(context.Background(), "DROP DATABASE IF EXISTS "+engine.QuoteIdent(engine.MySQL, name))
		return err
	}

	in, err := os.Open(path)
	if err != nil {
		return nil, cleanup, err
	}
	defer func() { _ = in.Close() }()

	if e.container != "" {
		tool, err := toolInContainer(ctx, e.container, "mysql", "mariadb")
		if err != nil {
			return nil, cleanup, err
		}
		args := []string{tool, "-u" + parts.user, "-p" + parts.pass, name}
		if err := engine.DockerExec(ctx, e.container, in, nil, nil, args...); err != nil {
			return nil, cleanup, err
		}
	} else {
		bin, err := hostTool("mysql", "mariadb")
		if err != nil {
			return nil, cleanup, err
		}
		args := append(parts.clientArgs(), name)
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Stdin = in
		if o, err := cmd.CombinedOutput(); err != nil {
			return nil, cleanup, fmt.Errorf("mysql import: %w\n%s", err, o)
		}
	}

	pool, err := sql.Open("mysql", parts.drillDSN(name))
	if err != nil {
		return nil, cleanup, err
	}
	if err := pool.PingContext(ctx); err != nil {
		_ = pool.Close()
		return nil, cleanup, fmt.Errorf("connect to drill database: %w", err)
	}
	return pool, func() error {
		_ = pool.Close()
		return cleanup()
	}, nil
}

var _ engine.BackupEngine = (*Engine)(nil)
