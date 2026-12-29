// Package shortplays keeps play attempts that were barely watched out of the
// statistics. A finished play watched for less than the configured minimum
// has state 'short' instead of 'ended' (docs/metrics.md). Nothing is deleted,
// so changing the minimum sorts the existing plays again.
package shortplays

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

const (
	// DefaultMinSeconds applies until an administrator chooses another minimum.
	DefaultMinSeconds = 30
	// MaxMinSeconds is the highest minimum that can be set.
	MaxMinSeconds = 3600

	settingKey = "min_watch_seconds"
	appliedKey = "min_watch_seconds_applied" // the minimum existing plays were last sorted by
	batchIDs   = 5000
	batchPause = 20 * time.Millisecond
)

const minMS = `1000*COALESCE((SELECT CAST(value AS INTEGER) FROM settings WHERE key='` + settingKey + `'), 30)`

// isShort decides whether a finished play is a short attempt. Completed plays
// never are. Without a media duration (live TV) the position may not move, so
// the time the play lasted counts instead. A play with neither a watched time
// nor an end, from a source that does not record them, is not judged.
const isShort = `(outcome IS NOT 'completed' AND CASE
	WHEN media_duration_ms IS NULL THEN stopped_at IS NOT NULL AND MAX(watched_ms, stopped_at-started_at-paused_ms) < ` + minMS + `
	ELSE (watched_ms > 0 OR stopped_at IS NOT NULL) AND watched_ms < ` + minMS + ` END)`

// MarkSQL turns the finished play with the given id into a short attempt if
// it is one. Run it after storing a finished play, in the same transaction.
const MarkSQL = `UPDATE plays SET state='short' WHERE id=? AND state='ended' AND ` + isShort

// Service holds the setting and sorts existing plays when it changes.
type Service struct {
	db   *database.DB
	log  *slog.Logger
	kick chan struct{}
	wg   sync.WaitGroup
}

// New creates the service. Call Start to sort existing plays.
func New(db *database.DB, log *slog.Logger) *Service {
	return &Service{db: db, log: log, kick: make(chan struct{}, 1)}
}

func (s *Service) read(ctx context.Context, key string) (int, bool, error) {
	var v int
	err := s.db.R.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM settings WHERE key=?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return v, err == nil, err
}

func (s *Service) write(ctx context.Context, key string, v int) error {
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, key, strconv.Itoa(v), database.NowMS())
	return err
}

// MinSeconds is the watched time a play needs to count; 0 counts every play.
func (s *Service) MinSeconds(ctx context.Context) (int, error) {
	v, ok, err := s.read(ctx, settingKey)
	if err == nil && !ok {
		v = DefaultMinSeconds
	}
	return v, err
}

// SetMinSeconds stores the minimum. New plays use it at once; existing ones
// are sorted in the background.
func (s *Service) SetMinSeconds(ctx context.Context, v int) error {
	if err := s.write(ctx, settingKey, v); err != nil {
		return err
	}
	select {
	case s.kick <- struct{}{}:
	default:
	}
	return nil
}

// Start sorts existing plays whenever the minimum differs from the one they
// were last sorted by: after an upgrade, an interrupted run or a change.
func (s *Service) Start(ctx context.Context) error {
	s.wg.Go(func() {
		for {
			if err := s.Apply(ctx); err != nil && ctx.Err() == nil {
				s.log.Error("sort short play attempts", "err", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-s.kick:
			}
		}
	})
	return nil
}

// Wait returns when the background work has stopped.
func (s *Service) Wait() { s.wg.Wait() }

// Apply sorts every stored play by the current minimum, in batches, and does
// nothing when that was done already.
func (s *Service) Apply(ctx context.Context) error {
	want, err := s.MinSeconds(ctx)
	if err != nil {
		return err
	}
	if done, ok, err := s.read(ctx, appliedKey); err != nil || (ok && done == want) {
		return err
	}
	var last int64
	if err := s.db.R.QueryRowContext(ctx, `SELECT COALESCE(MAX(id),0) FROM plays`).Scan(&last); err != nil {
		return err
	}
	var changed int64
	for from := int64(0); from < last; from += batchIDs {
		res, err := s.db.W.ExecContext(ctx, `UPDATE plays SET state=CASE state WHEN 'ended' THEN 'short' ELSE 'ended' END
			WHERE id>? AND id<=? AND state IN ('ended','short') AND (state='short') <> `+isShort, from, from+batchIDs)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if changed += n; n > 0 {
			select { // let other writers in
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(batchPause):
			}
		}
	}
	s.log.Info("play history sorted by minimum watch time", "min_seconds", want, "changed", changed)
	return s.write(ctx, appliedKey, want)
}
