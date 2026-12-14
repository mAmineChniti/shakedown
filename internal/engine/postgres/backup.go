package postgres

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/url"
	"os/exec"
	"strings"

	"github.com/mAmineChniti/shakedown/internal/engine"
)

// pg_dump/pg_restore run inside the scratch container when one was
// provisioned (the image ships them); for --dsn scratch databases the
// host binaries are used. Drill restores land in a second database on
// the same server so the live rehearsal state is never touched.

const drillFileInContainer = "/tmp/shakedown-drill.dump"

// dsnParts extracts user/password/db from the stored DSN.
func (e *Engine) dsnParts() (user, password, db string, err error) {
	u, perr := url.Parse(e.dsn)
	if perr != nil {
		return "", "", "", fmt.Errorf("parse scratch DSN: %w", perr)
	}
	user = u.User.Username()
	if pw, ok := u.User.Password(); ok {
		password = pw
	}
	db = strings.TrimPrefix(u.Path, "/")
	return user, password, db, nil
}

// drillDSN returns the scratch DSN retargeted at another database.
func drillDSN(dsn, db string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return "", fmt.Errorf("parse scratch DSN: %w", err)
	}
	u.Path = "/" + db
	return u.String(), nil
}

func drillName() (string, error) {
	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		return "", err
	}
	return "shakedown_drill_" + hex.EncodeToString(suffix), nil
}

// DumpTo backs up the scratch database with pg_dump (custom format).
func (e *Engine) DumpTo(ctx context.Context, path string) error {
	_, password, db, err := e.dsnParts()
	if err != nil {
		return err
	}
	if e.container != "" {
		if err := engine.DockerExec(ctx, e.container, nil, nil, []string{"PGPASSWORD=" + password},
			"pg_dump", "-U", "postgres", "-d", db,
			"-Fc", "-f", drillFileInContainer); err != nil {
			return err
		}
		defer func() {
			_ = engine.DockerExec(context.Background(), e.container, nil, nil, nil, "rm", "-f", drillFileInContainer)
		}()
		out, err := exec.CommandContext(ctx, "docker", "cp", e.container+":"+drillFileInContainer, path).CombinedOutput()
		if err != nil {
			return fmt.Errorf("docker cp dump out of %s: %w\n%s", e.container, err, out)
		}
		return nil
	}
	bin, err := engine.RequireTool("pg_dump")
	if err != nil {
		return err
	}
	out, err := exec.CommandContext(ctx, bin, "--dbname="+e.dsn, "-Fc", "--file="+path).CombinedOutput()
	if err != nil {
		return fmt.Errorf("pg_dump: %w\n%s", err, out)
	}
	return nil
}

// RestoreTo creates a drill database, restores path into it with
// pg_restore, and returns a pool to it. Cleanup closes the pool and
// drops the drill database.
func (e *Engine) RestoreTo(ctx context.Context, path string) (*sql.DB, func() error, error) {
	_, password, _, err := e.dsnParts()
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

	if _, err := scratch.ExecContext(ctx, "CREATE DATABASE "+engine.QuoteIdent(engine.Postgres, name)); err != nil {
		return nil, nil, fmt.Errorf("create drill database: %w", err)
	}
	cleanup := func() error {
		_, err := scratch.ExecContext(context.Background(), "DROP DATABASE IF EXISTS "+engine.QuoteIdent(engine.Postgres, name)+" WITH (FORCE)")
		return err
	}

	drill, err := drillDSN(e.dsn, name)
	if err != nil {
		return nil, cleanup, err
	}
	if e.container != "" {
		out, err := exec.CommandContext(ctx, "docker", "cp", path, e.container+":"+drillFileInContainer).CombinedOutput()
		if err != nil {
			return nil, cleanup, fmt.Errorf("docker cp dump into %s: %w\n%s", e.container, err, out)
		}
		defer func() {
			_ = engine.DockerExec(context.Background(), e.container, nil, nil, nil, "rm", "-f", drillFileInContainer)
		}()
		if err := engine.DockerExec(ctx, e.container, nil, nil, []string{"PGPASSWORD=" + password},
			"pg_restore", "-U", "postgres", "-d", name, drillFileInContainer); err != nil {
			return nil, cleanup, err
		}
	} else {
		bin, err := engine.RequireTool("pg_restore")
		if err != nil {
			return nil, cleanup, err
		}
		out, err := exec.CommandContext(ctx, bin, "--dbname="+drill, path).CombinedOutput()
		if err != nil {
			return nil, cleanup, fmt.Errorf("pg_restore: %w\n%s", err, out)
		}
	}

	pool, err := sql.Open("pgx", drill)
	if err != nil {
		return nil, cleanup, err
	}
	if err := pool.PingContext(ctx); err != nil {
		_ = pool.Close()
		return nil, cleanup, fmt.Errorf("connect to drill database: %w", err)
	}
	cleanupPool := cleanup
	return pool, func() error {
		_ = pool.Close()
		return cleanupPool()
	}, nil
}

var _ engine.BackupEngine = (*Engine)(nil)
