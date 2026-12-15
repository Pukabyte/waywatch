package probe

import (
	"context"
	"math/rand/v2"
	"reflect"
	"sync"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
)

// MaxBuffered bounds results waiting to be sent; the oldest are dropped.
const MaxBuffered = 500

// Scheduler runs each assigned check on its interval (first run after a
// random delay within the interval, so checks spread out) and buffers the
// results. A check never overlaps with itself.
type Scheduler struct {
	runner *Runner
	mu     sync.Mutex
	checks map[int64]*scheduled
	buf    []agentproto.ProbeResult
	notify chan struct{}
	wg     sync.WaitGroup
	// firstDelay spreads the first runs; replaceable in tests.
	firstDelay func(interval time.Duration) time.Duration
}

type scheduled struct {
	check  agentproto.ProbeCheck
	cancel context.CancelFunc
}

// NewScheduler creates a scheduler.
func NewScheduler(r *Runner) *Scheduler {
	return &Scheduler{runner: r, checks: map[int64]*scheduled{}, notify: make(chan struct{}, 1),
		firstDelay: func(interval time.Duration) time.Duration {
			return time.Duration(rand.Int64N(int64(min(interval, 30*time.Second)))) + time.Second
		}}
}

// Ready signals that results are waiting.
func (s *Scheduler) Ready() <-chan struct{} { return s.notify }

// Update replaces the assignment set: new checks start, removed checks
// stop, and changed checks restart.
func (s *Scheduler) Update(ctx context.Context, checks []agentproto.ProbeCheck) {
	s.mu.Lock()
	defer s.mu.Unlock()
	want := map[int64]agentproto.ProbeCheck{}
	for _, c := range checks {
		want[c.ID] = c
	}
	for id, sc := range s.checks {
		if c, ok := want[id]; !ok || !reflect.DeepEqual(c, sc.check) {
			sc.cancel()
			delete(s.checks, id)
		}
	}
	for id, c := range want {
		if _, ok := s.checks[id]; ok {
			continue
		}
		cctx, cancel := context.WithCancel(ctx)
		s.checks[id] = &scheduled{check: c, cancel: cancel}
		s.wg.Add(1)
		go s.loop(cctx, c)
	}
}

// Count returns the number of scheduled checks.
func (s *Scheduler) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.checks)
}

func (s *Scheduler) loop(ctx context.Context, c agentproto.ProbeCheck) {
	defer s.wg.Done()
	interval := time.Duration(max(c.IntervalSeconds, agentproto.ProbeMinInterval)) * time.Second
	wait := s.firstDelay(interval)
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		res := s.runner.Run(ctx, c)
		if ctx.Err() != nil {
			return
		}
		s.push(res)
		wait = interval
	}
}

func (s *Scheduler) push(r agentproto.ProbeResult) {
	s.mu.Lock()
	s.buf = append(s.buf, r)
	if len(s.buf) > MaxBuffered {
		s.buf = s.buf[len(s.buf)-MaxBuffered:]
	}
	s.mu.Unlock()
	select {
	case s.notify <- struct{}{}:
	default:
	}
}

// Take removes up to n buffered results.
func (s *Scheduler) Take(n int) []agentproto.ProbeResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	n = min(n, len(s.buf))
	out := append([]agentproto.ProbeResult(nil), s.buf[:n]...)
	s.buf = s.buf[n:]
	return out
}

// Requeue puts results back at the front after a failed upload.
func (s *Scheduler) Requeue(rs []agentproto.ProbeResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.buf = append(append([]agentproto.ProbeResult(nil), rs...), s.buf...)
	if len(s.buf) > MaxBuffered {
		s.buf = s.buf[len(s.buf)-MaxBuffered:]
	}
}

// Pending returns the number of buffered results.
func (s *Scheduler) Pending() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.buf)
}

// Stop cancels every check and waits for running ones to finish.
func (s *Scheduler) Stop() {
	s.mu.Lock()
	for id, sc := range s.checks {
		sc.cancel()
		delete(s.checks, id)
	}
	s.mu.Unlock()
	s.wg.Wait()
}
