package rollups

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

// Worker refreshes rollups in the background.
type Worker struct {
	db       *database.DB
	log      *slog.Logger
	interval time.Duration
	wg       sync.WaitGroup
}

// DefaultInterval is how often the worker looks for marked days. Until a
// day is refreshed, statistics read it from the plays (exact, only slower).
const DefaultInterval = time.Minute

// NewWorker creates a worker; interval 0 means DefaultInterval.
func NewWorker(db *database.DB, log *slog.Logger, interval time.Duration) *Worker {
	if interval <= 0 {
		interval = DefaultInterval
	}
	return &Worker{db: db, log: log, interval: interval}
}

// Start runs a refresh at once (after an upgrade every existing day is
// marked) and then every interval, until ctx ends.
func (w *Worker) Start(ctx context.Context) error {
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		t := time.NewTicker(w.interval)
		defer t.Stop()
		for {
			start := time.Now()
			n, err := Refresh(ctx, w.db, time.Now())
			switch {
			case err != nil && !errors.Is(err, context.Canceled):
				w.log.Error("play rollup refresh failed", "err", err)
			case n > 0:
				w.log.Debug("play rollups refreshed", "periods", n, "elapsed", time.Since(start))
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	return nil
}

// Wait returns when the worker has stopped.
func (w *Worker) Wait() { w.wg.Wait() }
