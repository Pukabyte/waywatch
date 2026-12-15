package integrations

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/events"
)

// TopicStatus is the hub topic published when an integration's status
// changes (ok, warning, error). The payload is a StatusEvent.
const TopicStatus = "integration.status"

// StatusEvent is the payload of TopicStatus.
type StatusEvent struct {
	IntegrationID int64  `json:"integration_id"`
	Name          string `json:"name"`
	Kind          Kind   `json:"kind"`
	KindName      string `json:"kind_name"`
	Status        Health `json:"status"`
	Previous      Health `json:"previous"`
	Up            bool   `json:"up"`
	Message       string `json:"message"`
}

// Options tunes the Manager.
type Options struct {
	// Concurrency bounds simultaneous checks across all integrations (default 4).
	Concurrency int
	// CheckTimeout bounds one check (default 30s).
	CheckTimeout time.Duration
	// StartJitter spreads the first checks after startup (default 10s; negative = none).
	StartJitter time.Duration
	// MaxBackoff caps the delay between checks of a failing integration (default 15m).
	MaxBackoff time.Duration
}

// Manager runs the periodic checks: one goroutine per enabled integration
// and nothing at all for disabled ones.
type Manager struct {
	store *Store
	hub   *events.Hub
	log   *slog.Logger
	opts  Options
	sem   chan struct{}

	mu       sync.Mutex
	ctx      context.Context
	workers  map[int64]*worker
	checkers map[int64]Checker
	locks    map[int64]*sync.Mutex
	fails    map[int64]int
	wg       sync.WaitGroup
	now      func() time.Time
}

type worker struct {
	cancel context.CancelFunc
	wake   chan struct{}
	done   chan struct{}
}

// NewManager creates a manager. Call Start to launch the workers.
func NewManager(store *Store, hub *events.Hub, log *slog.Logger, o Options) *Manager {
	if o.Concurrency <= 0 {
		o.Concurrency = 4
	}
	if o.CheckTimeout <= 0 {
		o.CheckTimeout = 30 * time.Second
	}
	if o.StartJitter == 0 {
		o.StartJitter = 10 * time.Second
	}
	if o.MaxBackoff <= 0 {
		o.MaxBackoff = 15 * time.Minute
	}
	return &Manager{store: store, hub: hub, log: log, opts: o, sem: make(chan struct{}, o.Concurrency),
		workers: map[int64]*worker{}, checkers: map[int64]Checker{}, locks: map[int64]*sync.Mutex{}, fails: map[int64]int{},
		now: time.Now}
}

// Store returns the underlying store.
func (m *Manager) Store() *Store { return m.store }

// Start launches a worker for every enabled integration. Workers stop when
// ctx ends.
func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	m.ctx = ctx
	m.mu.Unlock()
	list, err := m.store.List(ctx)
	if err != nil {
		return err
	}
	for _, it := range list {
		if it.Enabled {
			delay := time.Duration(0)
			if m.opts.StartJitter > 0 {
				delay = time.Duration(rand.Int64N(int64(m.opts.StartJitter)))
			}
			m.startWorker(it.ID, time.Duration(it.PollIntervalSeconds)*time.Second, delay)
		}
	}
	return nil
}

// Wait blocks until every worker has exited.
func (m *Manager) Wait() { m.wg.Wait() }

// Running returns the number of running workers (for tests and metrics).
func (m *Manager) Running() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.workers)
}

// Reload applies a configuration change: the worker is stopped and, if the
// integration still exists and is enabled, restarted with an immediate check.
func (m *Manager) Reload(ctx context.Context, id int64) {
	m.stopWorker(id)
	m.mu.Lock()
	delete(m.checkers, id)
	m.mu.Unlock()
	it, err := m.store.Get(ctx, id)
	if err != nil {
		m.mu.Lock()
		delete(m.fails, id)
		delete(m.locks, id)
		m.mu.Unlock()
		return
	}
	if it.Enabled {
		m.startWorker(id, time.Duration(it.PollIntervalSeconds)*time.Second, 0)
	}
}

func (m *Manager) startWorker(id int64, interval, delay time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx == nil || m.ctx.Err() != nil {
		return
	}
	if _, running := m.workers[id]; running {
		return
	}
	ctx, cancel := context.WithCancel(m.ctx)
	w := &worker{cancel: cancel, wake: make(chan struct{}, 1), done: make(chan struct{})}
	m.workers[id] = w
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer close(w.done)
		m.loop(ctx, id, w, interval, delay)
	}()
}

func (m *Manager) stopWorker(id int64) {
	m.mu.Lock()
	w := m.workers[id]
	delete(m.workers, id)
	m.mu.Unlock()
	if w != nil {
		w.cancel()
		<-w.done
	}
}

func (m *Manager) loop(ctx context.Context, id int64, w *worker, interval, delay time.Duration) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
		}
		_, err := m.check(ctx, id)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, ErrNotFound) {
			return
		}
		timer.Reset(m.nextDelay(id, interval))
	}
}

// nextDelay is the interval, doubled for each consecutive failure up to
// MaxBackoff (but never shorter than the interval).
func (m *Manager) nextDelay(id int64, interval time.Duration) time.Duration {
	m.mu.Lock()
	n := m.fails[id]
	m.mu.Unlock()
	d := interval
	for i := 1; i < n && d < m.opts.MaxBackoff; i++ {
		d *= 2
	}
	if d > m.opts.MaxBackoff && interval < m.opts.MaxBackoff {
		d = m.opts.MaxBackoff
	}
	return d
}

func (m *Manager) lock(id int64) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.locks[id]
	if l == nil {
		l = &sync.Mutex{}
		m.locks[id] = l
	}
	return l
}

func (m *Manager) acquire(ctx context.Context) bool {
	select {
	case m.sem <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (m *Manager) release() { <-m.sem }

// CheckNow runs a check immediately (also for a disabled integration, on an
// administrator's request) and returns the updated integration.
func (m *Manager) CheckNow(ctx context.Context, id int64) (*Integration, error) {
	if _, err := m.check(ctx, id); err != nil && !isCheckFailure(err) {
		return nil, err
	}
	return m.store.Get(ctx, id)
}

// checkFailure wraps an error returned by a Checker (as opposed to a
// storage error), so callers can tell them apart.
type checkFailure struct{ err error }

func (c *checkFailure) Error() string { return c.err.Error() }
func (c *checkFailure) Unwrap() error { return c.err }

func isCheckFailure(err error) bool {
	var cf *checkFailure
	return errors.As(err, &cf)
}

// check runs one check of id, stores the result and publishes a status
// change.
func (m *Manager) check(ctx context.Context, id int64) (*State, error) {
	l := m.lock(id)
	l.Lock()
	defer l.Unlock()

	it, err := m.store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	c := m.checkers[id]
	m.mu.Unlock()
	if c == nil {
		_, c, err = m.store.checker(ctx, id)
		if err != nil {
			// A configuration that cannot be built is reported as a failed check.
			return m.record(ctx, it, nil, err, 0)
		}
		m.mu.Lock()
		m.checkers[id] = c
		m.mu.Unlock()
	}
	if !m.acquire(ctx) {
		return nil, ctx.Err()
	}
	cctx, cancel := context.WithTimeout(ctx, m.opts.CheckTimeout)
	start := m.now()
	res, cerr := c.Check(cctx)
	dur := m.now().Sub(start)
	cancel()
	m.release()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return m.record(ctx, it, res, cerr, dur)
}

// record turns a check outcome into the stored state.
func (m *Manager) record(ctx context.Context, it *Integration, res *Result, cerr error, dur time.Duration) (*State, error) {
	now := m.now().UnixMilli()
	prev := it.State
	st := prev
	st.CheckedAt = &now
	ms := dur.Milliseconds()
	st.DurationMS = &ms
	if cerr != nil {
		st.Status = HealthError
		st.Up = false
		st.Message = Message(cerr)
		// Last known statistics stay visible (with their success time) but
		// are not exported as current values while the service is down.
		m.mu.Lock()
		m.fails[it.ID]++
		m.mu.Unlock()
	} else {
		res.finish()
		st.Status = res.Health
		if st.Status == "" || st.Status == HealthUnknown {
			st.Status = HealthOK
		}
		st.Up = true
		st.Message = res.Message
		st.Product = truncate(res.Product, 100)
		st.Version = truncate(res.Version, 100)
		st.Stats = res.Stats
		st.Issues = res.Issues
		st.Extra = res.Extra
		st.SuccessAt = &now
		m.mu.Lock()
		m.fails[it.ID] = 0
		m.mu.Unlock()
	}
	if st.Stats == nil {
		st.Stats = map[StatKey]float64{}
	}
	if st.Issues == nil {
		st.Issues = []Issue{}
	}
	changed := prev.Status != st.Status
	if changed || prev.ChangedAt == nil {
		st.ChangedAt = &now
	}
	if err := m.store.saveState(ctx, it.ID, st); err != nil {
		return nil, err
	}
	if changed {
		kindName := string(it.Kind)
		if def, ok := Lookup(it.Kind); ok {
			kindName = def.Name
		}
		if st.Status == HealthError {
			m.log.Warn("integration check failed", "integration_id", it.ID, "kind", it.Kind, "err", st.Message)
		} else {
			m.log.Info("integration status changed", "integration_id", it.ID, "kind", it.Kind, "status", st.Status, "previous", prev.Status)
		}
		if m.hub != nil {
			m.hub.Publish(events.Event{Topic: TopicStatus, At: time.UnixMilli(now), Data: StatusEvent{
				IntegrationID: it.ID, Name: it.Name, Kind: it.Kind, KindName: kindName,
				Status: st.Status, Previous: prev.Status, Up: st.Up, Message: st.Message}})
		}
	}
	if cerr != nil {
		return &st, &checkFailure{err: cerr}
	}
	return &st, nil
}

// Test runs a check against unsaved settings and returns the result. When
// id is non-zero, stored secrets fill in secret settings left empty.
// Nothing is stored.
func (m *Manager) Test(ctx context.Context, id int64, in Input) (*Result, time.Duration, error) {
	c, err := m.store.testChecker(ctx, id, in)
	if err != nil {
		return nil, 0, err
	}
	if !m.acquire(ctx) {
		return nil, 0, ctx.Err()
	}
	defer m.release()
	cctx, cancel := context.WithTimeout(ctx, m.opts.CheckTimeout)
	defer cancel()
	start := m.now()
	res, err := c.Check(cctx)
	dur := m.now().Sub(start)
	if err != nil {
		return nil, dur, &checkFailure{err: err}
	}
	res.finish()
	return res, dur, nil
}

// IsCheckFailure reports whether err came from the service (unreachable,
// rejected credentials, unexpected response) rather than from Waywatch.
func IsCheckFailure(err error) bool { return isCheckFailure(err) }

// Delete removes an integration and stops its worker.
func (m *Manager) Delete(ctx context.Context, id int64) error {
	m.stopWorker(id)
	if err := m.store.Delete(ctx, id); err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.checkers, id)
	delete(m.fails, id)
	delete(m.locks, id)
	m.mu.Unlock()
	return nil
}
