package runner

import (
	"context"
	"database/sql"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mAmineChniti/shakedown/internal/engine"
	"github.com/mAmineChniti/shakedown/internal/schema"
)

// LoadStats summarizes the opt-in concurrent workload that ran alongside
// one migration: how many background readers/writers were active, which
// tables they targeted, and the operations they completed (and how many
// failed, typically because the migration itself held the locks or a
// table was dropped mid-flight). MaxLatency is the slowest single
// operation, including time spent waiting on locks held by the
// migration — the closest a scratch rehearsal gets to contention under
// real traffic.
type LoadStats struct {
	Readers    int           `json:"readers"`
	Writers    int           `json:"writers"`
	Tables     int           `json:"tables"`
	Queries    int64         `json:"queries"`
	Errors     int64         `json:"errors"`
	MaxLatency time.Duration `json:"max_latency"`
}

// loadPace is the minimum think time between worker operations. The
// actual pause adapts to the last operation's latency (see pace), so
// lock duty cycle stays near/below ~50% even when a statement touches
// a large table — without it, back-to-back writer transactions on
// SQLite (single-writer by design) starve the migration's own writes
// past any busy timeout, which tests nothing about contention.
const loadPace = time.Millisecond

// pace waits out the adaptive think time for one just-completed
// operation, returning false when the load context expired.
func pace(ctx context.Context, last time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(loadPace + last):
		return true
	}
}

// loadTarget is one table the load workers exercise. writeCol is the
// quoted first column used for value-preserving UPDATEs ("" when the
// table has no known columns, in which case writers skip it).
type loadTarget struct {
	table    string
	writeCol string
}

// loadTargets derives the workload tables from the pre-migration
// snapshot: every existing table, in name order for determinism. The
// writer column is the table's first column (alphabetical) — an UPDATE
// that assigns a column to itself changes no values, so checksums and
// row counts stay stable, but it still takes the same write locks a
// real writer would.
func loadTargets(before map[string]schema.TableInfo, d engine.Dialect) []loadTarget {
	infos := make([]schema.TableInfo, 0, len(before))
	for _, t := range before {
		infos = append(infos, t)
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].Name < infos[j].Name })

	targets := make([]loadTarget, 0, len(infos))
	for _, t := range infos {
		lt := loadTarget{table: engine.QuoteIdent(d, t.Name)}
		if len(t.Columns) > 0 {
			cols := make([]string, 0, len(t.Columns))
			for c := range t.Columns {
				cols = append(cols, c)
			}
			sort.Strings(cols)
			lt.writeCol = engine.QuoteIdent(d, cols[0])
		}
		targets = append(targets, lt)
	}
	return targets
}

// loadHandle owns the background workers for one migration. Workers run
// until stop cancels their context; results arrive via atomics so no
// locking is needed on the hot path.
type loadHandle struct {
	cancel context.CancelFunc
	wg     sync.WaitGroup
	stats  *LoadStats

	queries atomic.Int64
	errs    atomic.Int64
	maxNs   atomic.Int64
}

// startLoad launches the reader/writer goroutines. Workers exit
// immediately when there is nothing to target (empty snapshot, or no
// writable tables for writers); the handle still reports zeroed stats.
func startLoad(ctx context.Context, db *sql.DB, targets []loadTarget, readers, writers int) *loadHandle {
	ctx, cancel := context.WithCancel(ctx)
	h := &loadHandle{
		cancel: cancel,
		stats:  &LoadStats{Readers: readers, Writers: writers, Tables: len(targets)},
	}
	writable := make([]loadTarget, 0, len(targets))
	for _, t := range targets {
		if t.writeCol != "" {
			writable = append(writable, t)
		}
	}
	for i := 0; i < readers && len(targets) > 0; i++ {
		h.wg.Add(1)
		go h.readerLoop(ctx, db, targets, i)
	}
	for i := 0; i < writers && len(writable) > 0; i++ {
		h.wg.Add(1)
		go h.writerLoop(ctx, db, writable, i)
	}
	return h
}

// stop halts the workers and returns the collected statistics.
func (h *loadHandle) stop() *LoadStats {
	h.cancel()
	h.wg.Wait()
	h.stats.Queries = h.queries.Load()
	h.stats.Errors = h.errs.Load()
	h.stats.MaxLatency = time.Duration(h.maxNs.Load())
	return h.stats
}

// note records one completed operation. Callers only invoke it when the
// load context is still live, so shutdown-induced cancellations are
// never counted as errors.
func (h *loadHandle) note(latency time.Duration, err error) {
	h.queries.Add(1)
	if err != nil {
		h.errs.Add(1)
	}
	ns := latency.Nanoseconds()
	for {
		cur := h.maxNs.Load()
		if ns <= cur || h.maxNs.CompareAndSwap(cur, ns) {
			break
		}
	}
}

// readerLoop counts rows in the target tables round-robin. A point
// SELECT takes the weakest read lock available, contending with
// migrations that need exclusive table locks.
func (h *loadHandle) readerLoop(ctx context.Context, db *sql.DB, targets []loadTarget, offset int) {
	defer h.wg.Done()
	for i := offset; ; i++ {
		if ctx.Err() != nil {
			return
		}
		t := targets[i%len(targets)]
		start := time.Now()
		var n int64
		err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+t.table).Scan(&n)
		latency := time.Since(start)
		if ctx.Err() == nil {
			h.note(latency, err)
		}
		if !pace(ctx, latency) {
			return
		}
	}
}

// writerLoop repeatedly runs a minimal write transaction per target
// table: UPDATE assigns the first column to itself (values unchanged,
// locks held until COMMIT). Under a migration holding conflicting
// locks these transactions wait or fail — exactly the contention the
// mode exists to surface.
func (h *loadHandle) writerLoop(ctx context.Context, db *sql.DB, targets []loadTarget, offset int) {
	defer h.wg.Done()
	for i := offset; ; i++ {
		if ctx.Err() != nil {
			return
		}
		t := targets[i%len(targets)]
		start := time.Now()
		err := loadWriteOnce(ctx, db, t)
		latency := time.Since(start)
		if ctx.Err() == nil {
			h.note(latency, err)
		}
		if !pace(ctx, latency) {
			return
		}
	}
}

func loadWriteOnce(ctx context.Context, db *sql.DB, t loadTarget) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE "+t.table+" SET "+t.writeCol+" = "+t.writeCol); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}
