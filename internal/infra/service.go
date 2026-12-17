// Package infra is the central side of infrastructure monitoring: agent
// enrollment and credentials, host metric storage with downsampling and
// bounded retention, and remote probe checks with per-location status.
//
// Agents connect out to Waywatch (see internal/agentproto). The core
// application does not depend on any agent being present.
package infra

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
)

// Retention of stored data. Raw samples and 5-minute rollups are pruned
// hourly by this package. The hourly rollups, probe results and expired
// enrollment tokens are retention policies (see retention.go): these
// constants are their defaults, and HourlyRetention is also the longest
// range a metrics query covers.
const (
	RawRetention     = 24 * time.Hour
	FiveMinRetention = 8 * 24 * time.Hour
	HourlyRetention  = 90 * 24 * time.Hour
	ResultRetention  = 7 * 24 * time.Hour
)

// Errors.
var (
	ErrNotFound     = errors.New("not found")
	ErrUnauthorized = errors.New("agent credential is invalid or revoked")
	ErrTokenInvalid = errors.New("enrollment token is invalid, expired or already used")
	ErrRole         = errors.New("this agent is not enabled for that role")
)

// ValidationError is an input problem the caller can fix.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(msg string) error { return &ValidationError{Msg: msg} }

// Service owns infrastructure state.
type Service struct {
	db  *database.DB
	hub *events.Hub
	log *slog.Logger

	rev atomic.Int64 // probe assignment revision

	enrollLimit *limiter
	agentLimit  *limiter
	authFail    *limiter

	mu          sync.Mutex
	agentStatus map[int64]string
	checkStatus map[int64]string
	primed      bool

	wg sync.WaitGroup
	// now is replaceable in tests.
	now func() time.Time
}

// New creates the service. Call Start to run background maintenance.
func New(db *database.DB, hub *events.Hub, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	s := &Service{
		db: db, hub: hub, log: log,
		enrollLimit: newLimiter(10, time.Minute),
		agentLimit:  newLimiter(120, time.Minute),
		authFail:    newLimiter(30, time.Minute),
		agentStatus: map[int64]string{},
		checkStatus: map[int64]string{},
		now:         time.Now,
	}
	s.rev.Store(time.Now().UnixMilli())
	return s
}

func (s *Service) nowMS() int64 { return s.now().UnixMilli() }

// Revision identifies the current probe assignment state. Agents refetch
// their checks when it changes.
func (s *Service) Revision() string { return strconv.FormatInt(s.rev.Load(), 36) }

func (s *Service) bump() { s.rev.Add(1) }

// AllowEnroll applies the per-IP enrollment rate limit.
func (s *Service) AllowEnroll(ip string) (bool, time.Duration) { return s.enrollLimit.allow(ip) }

// AllowAgent applies the per-agent request rate limit.
func (s *Service) AllowAgent(id int64) (bool, time.Duration) {
	return s.agentLimit.allow(strconv.FormatInt(id, 10))
}

// AllowAuthFailure counts a failed agent authentication from ip.
func (s *Service) AllowAuthFailure(ip string) (bool, time.Duration) { return s.authFail.allow(ip) }

// AuthFailuresExceeded reports whether ip is currently over the failure limit
// without counting a new failure.
func (s *Service) AuthFailuresExceeded(ip string) bool { return s.authFail.exceeded(ip) }

// Start runs the status monitor, rollups and retention until ctx ends.
func (s *Service) Start(ctx context.Context) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.loop(ctx)
	}()
}

// Wait blocks until background work has stopped.
func (s *Service) Wait() { s.wg.Wait() }

func (s *Service) loop(ctx context.Context) {
	// First pass establishes the baseline silently.
	s.refreshStatuses(ctx)
	first := true
	status := time.NewTicker(15 * time.Second)
	rollup := time.NewTicker(5 * time.Minute)
	retention := time.NewTicker(time.Hour)
	defer status.Stop()
	defer rollup.Stop()
	defer retention.Stop()
	s.runRollups(ctx, true)
	s.runRetention(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-status.C:
			s.refreshStatuses(ctx)
		case <-rollup.C:
			s.runRollups(ctx, first)
			first = false
		case <-retention.C:
			s.runRetention(ctx)
		}
	}
}

func (s *Service) runRollups(ctx context.Context, full bool) {
	if err := s.Rollup(ctx, full); err != nil && ctx.Err() == nil {
		s.log.Warn("infrastructure metric rollup failed", "err", err)
	}
}

func (s *Service) runRetention(ctx context.Context) {
	if err := s.Prune(ctx); err != nil && ctx.Err() == nil {
		s.log.Warn("infrastructure retention failed", "err", err)
	}
}

func (s *Service) publish(topic string, serverID int64, data any) {
	if s.hub == nil {
		return
	}
	s.hub.Publish(events.Event{Topic: topic, ServerID: serverID, Data: data})
}

// ---------------------------------------------------------------- limiter

type limiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	hits   map[string]*hit
}

type hit struct {
	start time.Time
	n     int
}

func newLimiter(limit int, window time.Duration) *limiter {
	return &limiter{limit: limit, window: window, hits: map[string]*hit{}}
}

func (l *limiter) allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.hits) > 10000 {
		for k, h := range l.hits {
			if now.Sub(h.start) > l.window {
				delete(l.hits, k)
			}
		}
	}
	h, ok := l.hits[key]
	if !ok || now.Sub(h.start) > l.window {
		h = &hit{start: now}
		l.hits[key] = h
	}
	h.n++
	return h.n <= l.limit, l.window - now.Sub(h.start)
}

func (l *limiter) exceeded(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	h, ok := l.hits[key]
	return ok && time.Since(h.start) <= l.window && h.n >= l.limit
}
