package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"

	"github.com/mAmineChniti/shakedown/internal/engine"
)

// SQLite backup is a file copy via VACUUM INTO: the dump is a complete
// database file, opened directly as the drill database. No external
// tooling required on either side.

// DumpTo vacuums the scratch database into path.
func (e *Engine) DumpTo(ctx context.Context, path string) error {
	db, err := e.Connect(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	// VACUUM INTO refuses to overwrite an existing file.
	_ = os.Remove(path)
	escaped := strings.ReplaceAll(path, "'", "''")
	if _, err := db.ExecContext(ctx, "VACUUM INTO '"+escaped+"'"); err != nil {
		return fmt.Errorf("vacuum into %s: %w", path, err)
	}
	return nil
}

// RestoreTo opens the dump file as the drill database. Cleanup closes
// the pool (the runner removes the temp directory).
func (e *Engine) RestoreTo(ctx context.Context, path string) (*sql.DB, func() error, error) {
	pool, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, nil, err
	}
	pool.SetMaxOpenConns(1)
	if err := pool.PingContext(ctx); err != nil {
		_ = pool.Close()
		return nil, nil, fmt.Errorf("open drill database: %w", err)
	}
	return pool, func() error { return pool.Close() }, nil
}

var _ engine.BackupEngine = (*Engine)(nil)
