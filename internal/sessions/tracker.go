package sessions

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

// LiveSession is a provider session enriched with tracking data, as served
// to the UI.
type LiveSession struct {
	providers.Session
	ServerID     int64     `json:"server_id"`
	ServerName   string    `json:"server_name"`
	Provider     string    `json:"provider"`
	PlayID       int64     `json:"play_id,omitempty"`
	StartedAt    time.Time `json:"started_at,omitzero"`
	WatchedMS    int64     `json:"watched_ms"`
	PausedMS     int64     `json:"paused_ms"`
	StallSuspect bool      `json:"stall_suspected"`
}

// ServerSnapshot is the latest known live state of one server.
type ServerSnapshot struct {
	ServerID   int64         `json:"server_id"`
	ServerName string        `json:"server_name"`
	Provider   string        `json:"provider"`
	Status     string        `json:"status"` // online, offline, unknown
	Message    string        `json:"message,omitempty"`
	ObservedAt time.Time     `json:"observed_at,omitzero"`
	Realtime   bool          `json:"realtime"` // push connection active
	Sessions   []LiveSession `json:"sessions"`
}

// Tracker runs one worker per enabled server.
type Tracker struct {
	servers  *servers.Store
	store    *Store
	hub      *events.Hub
	log      *slog.Logger
	cfg      Config
	interval time.Duration
	sem      chan struct{}

	mu      sync.RWMutex
	workers map[int64]*worker
	snaps   map[int64]*ServerSnapshot
	ctx     context.Context
	wg      sync.WaitGroup

	libraryChanged atomic.Pointer[func(serverID int64)]
}

// OnLibraryChanged registers fn to be called when a server announces that its
// library changed (providers.EventLibraryChanged). fn must not block.
func (t *Tracker) OnLibraryChanged(fn func(serverID int64)) {
	t.libraryChanged.Store(&fn)
}

// NewTracker creates a tracker. interval is the base polling interval and
// maxConcurrent bounds simultaneous provider requests across all servers.
func NewTracker(st *servers.Store, store *Store, hub *events.Hub, log *slog.Logger, cfg Config, interval time.Duration, maxConcurrent int) *Tracker {
	if store.hub == nil {
		store.hub = hub // first sightings of users and devices
	}
	return &Tracker{servers: st, store: store, hub: hub, log: log, cfg: cfg, interval: interval,
		sem: make(chan struct{}, maxConcurrent), workers: map[int64]*worker{}, snaps: map[int64]*ServerSnapshot{}}
}

// Start launches workers for all enabled servers. Workers stop when ctx ends.
func (t *Tracker) Start(ctx context.Context) error {
	t.mu.Lock()
	t.ctx = ctx
	t.mu.Unlock()
	list, err := t.servers.List(ctx)
	if err != nil {
		return err
	}
	for _, s := range list {
		if s.Enabled {
			t.startWorker(s.ID)
		}
	}
	return nil
}

// Wait blocks until all workers have exited and flushed state.
func (t *Tracker) Wait() { t.wg.Wait() }

// Reload restarts (or stops) the worker for one server after a config change.
func (t *Tracker) Reload(serverID int64) {
	t.mu.Lock()
	if w, ok := t.workers[serverID]; ok {
		w.cancel()
		delete(t.workers, serverID)
	}
	t.mu.Unlock()
	s, err := t.servers.Get(context.Background(), serverID)
	if err != nil || !s.Enabled {
		t.mu.Lock()
		delete(t.snaps, serverID)
		t.mu.Unlock()
		return
	}
	t.startWorker(serverID)
}

// PollNow asks a server's worker to poll immediately.
func (t *Tracker) PollNow(serverID int64) {
	t.mu.RLock()
	w := t.workers[serverID]
	t.mu.RUnlock()
	if w != nil {
		w.kick()
	}
}

// Snapshots returns the latest snapshot of every tracked server.
func (t *Tracker) Snapshots() []*ServerSnapshot {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]*ServerSnapshot, 0, len(t.snaps))
	for _, s := range t.snaps {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ServerName < out[j].ServerName })
	return out
}

// Provider returns a live provider instance for serverID, for actions such as
// stopping a stream.
func (t *Tracker) Provider(serverID int64) (providers.Provider, error) {
	t.mu.RLock()
	w := t.workers[serverID]
	t.mu.RUnlock()
	if w == nil {
		return nil, errors.New("server is not connected")
	}
	// The worker sets its provider from its own goroutine, after it is
	// registered, so read it under provMu.
	w.provMu.RLock()
	prov := w.prov
	w.provMu.RUnlock()
	if prov == nil {
		return nil, errors.New("server is not connected")
	}
	return prov, nil
}

// Acquire takes one of the slots that bound simultaneous provider requests
// across all servers (max concurrent polls), for background jobs such as
// library sync that call providers outside the workers. It blocks until a
// slot is free or ctx ends; release must be called once when ok is true.
func (t *Tracker) Acquire(ctx context.Context) (release func(), ok bool) {
	select {
	case t.sem <- struct{}{}:
		return func() { <-t.sem }, true
	case <-ctx.Done():
		return nil, false
	}
}

func (t *Tracker) startWorker(id int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ctx == nil {
		return
	}
	ctx, cancel := context.WithCancel(t.ctx)
	w := &worker{t: t, id: id, cancel: cancel, wake: make(chan struct{}, 1), push: make(chan []providers.Session, 1)}
	t.workers[id] = w
	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		w.run(ctx)
	}()
}

func (t *Tracker) setSnap(s *ServerSnapshot) {
	t.mu.Lock()
	t.snaps[s.ServerID] = s
	t.mu.Unlock()
	t.hub.Publish(events.Event{Topic: events.TopicSessions, ServerID: s.ServerID, Data: s})
}

type worker struct {
	t      *Tracker
	id     int64
	cancel context.CancelFunc
	wake   chan struct{}
	push   chan []providers.Session // latest complete list pushed by the server; newest wins

	srv       *servers.Server
	prov      providers.Provider // written once by run; other goroutines read it under provMu
	provMu    sync.RWMutex
	machine   *Machine
	realtime  bool
	failures  int
	status    string    // last status written; only touched under mu
	lastFetch time.Time // when the last fetch finished; only the run loop touches it
	mu        sync.Mutex
}

// minFetchGap is the shortest time between two event-triggered fetches.
const minFetchGap = 750 * time.Millisecond

func (w *worker) kick() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// pushSessions hands over a server-pushed session list, replacing one that has
// not been consumed yet so only the newest is applied.
func (w *worker) pushSessions(s []providers.Session) {
	if s == nil {
		s = []providers.Session{}
	}
	select {
	case w.push <- s:
	default:
		select {
		case <-w.push:
		default:
		}
		select {
		case w.push <- s:
		default:
		}
	}
}

func (w *worker) logger() *slog.Logger { return w.t.log.With("server_id", w.id) }

func (w *worker) run(ctx context.Context) {
	log := w.logger()
	srv, cfg, err := w.t.servers.ProviderConfig(ctx, w.id)
	if err != nil {
		log.Error("cannot load server configuration", "err", err)
		return
	}
	w.srv = srv
	prov, err := providers.New(srv.Provider, cfg)
	if err != nil {
		log.Error("cannot create provider", "err", err)
		return
	}
	w.provMu.Lock()
	w.prov = prov
	w.provMu.Unlock()
	w.machine = NewMachine(w.id, w.t.cfg)
	if active, err := w.t.store.LoadActive(ctx, w.id); err != nil {
		log.Error("cannot restore active plays", "err", err)
	} else if len(active) > 0 {
		w.machine.Restore(active)
		log.Info("restored active plays", "count", len(active))
	}
	w.t.setSnap(&ServerSnapshot{ServerID: w.id, ServerName: srv.Name, Provider: string(srv.Provider), Status: srv.Status, Sessions: []LiveSession{}})

	w.refreshIdentity(ctx)

	if es, ok := prov.(providers.EventStreamer); ok && srv.Capabilities.Has(providers.CapRealtimeEvents) {
		go w.streamLoop(ctx, es)
	}

	inventory := time.NewTicker(6 * time.Hour)
	defer inventory.Stop()
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			w.flush()
			return
		case <-inventory.C:
			w.refreshIdentity(ctx)
		case <-w.wake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			if gap := minFetchGap - time.Since(w.lastFetch); gap > 0 {
				timer.Reset(gap) // a burst of events becomes one fetch
			} else {
				timer.Reset(w.poll(ctx))
			}
		case sessions := <-w.push:
			// The server already sent its full session list; use it instead
			// of fetching the same list again.
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(w.apply(ctx, time.Now(), sessions, nil, true))
		case <-timer.C:
			timer.Reset(w.poll(ctx))
		}
	}
}

// refreshIdentity re-reads server identity and capabilities.
func (w *worker) refreshIdentity(ctx context.Context) {
	if !w.acquire(ctx) {
		return
	}
	defer w.release()
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	info, err := w.prov.Info(cctx)
	if err != nil {
		return // the poll loop reports reachability
	}
	caps, err := w.prov.DetectCapabilities(cctx)
	if err != nil {
		w.logger().Warn("capability detection failed", "err", err)
		return
	}
	caps = providers.Effective(w.prov, caps)
	if err := w.t.servers.SetIdentity(ctx, w.id, info, caps); err != nil {
		w.logger().Error("store identity", "err", err)
	}
	if s, err := w.t.servers.Get(ctx, w.id); err == nil {
		w.srv = s
	}
	ictx, icancel := context.WithTimeout(ctx, 2*time.Minute)
	defer icancel()
	if err := w.t.store.SyncInventory(ictx, w.id, w.prov, caps); err != nil {
		w.logger().Warn("inventory sync failed", "err", err)
	}
}

func (w *worker) acquire(ctx context.Context) bool {
	select {
	case w.t.sem <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (w *worker) release() { <-w.t.sem }

// poll fetches sessions once and returns the delay until the next poll.
func (w *worker) poll(ctx context.Context) time.Duration {
	if !w.acquire(ctx) {
		return time.Second
	}
	start := time.Now()
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	sessions, err := w.prov.Sessions(cctx)
	cancel()
	w.release()
	w.lastFetch = time.Now()
	if ctx.Err() != nil {
		return time.Second
	}
	return w.apply(ctx, start, sessions, err, false)
}

// apply feeds one observation (a fetched list, a fetch error, or a list the
// server pushed) into the state machine and returns the delay until the next
// poll. pushed observations skip the status write while the server is already
// known to be online, since they can arrive every couple of seconds.
func (w *worker) apply(ctx context.Context, start time.Time, sessions []providers.Session, err error, pushed bool) time.Duration {
	now := time.Now().UTC()
	log := w.logger()

	w.mu.Lock()
	defer w.mu.Unlock()
	if err != nil {
		w.failures++
		changes := w.machine.Unreachable(now)
		if aerr := w.t.store.Apply(ctx, w.id, changes); aerr != nil {
			log.Error("persist plays", "err", aerr)
		}
		w.publishEnded(changes)
		status := "degraded"
		if w.failures >= 2 {
			status = "offline"
		}
		msg := errorMessage(err)
		w.status = status
		if changed, _ := w.t.servers.SetStatus(ctx, w.id, status, msg, 0, false); changed {
			log.Warn("server unreachable", "status", status, "err", err)
			w.t.hub.Publish(events.Event{Topic: events.TopicServerStatus, ServerID: w.id, Data: map[string]any{"status": status, "message": msg}})
		}
		w.t.setSnap(&ServerSnapshot{ServerID: w.id, ServerName: w.srv.Name, Provider: string(w.srv.Provider), Status: status,
			Message: msg, ObservedAt: w.lastObserved(), Realtime: w.realtime, Sessions: w.liveFromMachine(nil)})
		return backoff(w.failures, w.t.interval, retryAfter(err))
	}

	w.failures = 0
	if f := w.t.store.AddressFilter; f != nil {
		for i := range sessions {
			sessions[i].RemoteAddress = f(sessions[i].RemoteAddress)
		}
	}
	changes := w.machine.Observe(now, sessions)
	if aerr := w.t.store.Apply(ctx, w.id, changes); aerr != nil {
		log.Error("persist plays", "err", aerr)
	}
	for _, ch := range changes {
		switch ch.Kind {
		case ChangeStarted:
			w.t.hub.Publish(events.Event{Topic: events.TopicPlayStarted, ServerID: w.id, Data: playSummary(ch.Play, w.srv)})
		case ChangeUpdated:
			for _, e := range ch.Events {
				switch e.Kind {
				case EvPause:
					w.t.hub.Publish(events.Event{Topic: events.TopicPlayPaused, ServerID: w.id, Data: playSummary(ch.Play, w.srv)})
				case EvResume:
					w.t.hub.Publish(events.Event{Topic: events.TopicPlayResumed, ServerID: w.id, Data: playSummary(ch.Play, w.srv)})
				}
			}
		}
	}
	w.publishEnded(changes)
	if !pushed || w.status != "online" {
		if changed, _ := w.t.servers.SetStatus(ctx, w.id, "online", "", time.Since(start), !pushed); changed {
			log.Info("server online")
			w.t.hub.Publish(events.Event{Topic: events.TopicServerStatus, ServerID: w.id, Data: map[string]any{"status": "online"}})
		}
		w.status = "online"
	}
	w.t.setSnap(&ServerSnapshot{ServerID: w.id, ServerName: w.srv.Name, Provider: string(w.srv.Provider), Status: "online",
		ObservedAt: now, Realtime: w.realtime, Sessions: w.liveFromMachine(sessions)})

	// Adaptive interval: base rate while something plays; slower when idle,
	// and slower still when push events will wake us on new playback.
	if pushed {
		// The server is telling us about every change; the next fetch is only
		// a safety net in case the pushes stop without the socket closing.
		return 6 * w.t.interval
	}
	if len(w.machine.active) > 0 {
		return w.t.interval
	}
	if w.realtime {
		return 6 * w.t.interval
	}
	return 3 * w.t.interval
}

func (w *worker) lastObserved() time.Time { return w.machine.lastObserved }

func (w *worker) publishEnded(changes []Change) {
	for _, ch := range changes {
		if ch.Kind == ChangeEnded {
			w.t.hub.Publish(events.Event{Topic: events.TopicPlayStopped, ServerID: w.id, Data: playSummary(ch.Play, w.srv)})
		}
	}
}

// liveFromMachine merges provider sessions with tracked play data. When
// sessions is nil (server unreachable), the last known plays are returned.
func (w *worker) liveFromMachine(sessions []providers.Session) []LiveSession {
	out := []LiveSession{}
	if sessions == nil {
		return out
	}
	for _, s := range sessions {
		if s.Item.ID == "" {
			continue
		}
		ls := LiveSession{Session: s, ServerID: w.id, ServerName: w.srv.Name, Provider: string(w.srv.Provider)}
		if p, ok := w.machine.active[playKey(s.ID, s.Item.ID)]; ok {
			ls.PlayID, ls.StartedAt, ls.WatchedMS, ls.PausedMS = p.DBID, p.StartedAt, p.WatchedMS, p.PausedMS
			ls.StallSuspect = p.stalledIntervals >= w.t.cfg.StallIntervals
		}
		out = append(out, ls)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.Before(out[j].StartedAt) })
	return out
}

// flush persists the latest counters on shutdown. Plays stay active so they
// can be resumed after restart.
func (w *worker) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.machine == nil {
		return
	}
	var changes []Change
	for _, p := range w.machine.active {
		if p.DBID != 0 {
			changes = append(changes, Change{Kind: ChangeUpdated, Play: p.clone(), Live: p})
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := w.t.store.Apply(ctx, w.id, changes); err != nil {
		w.logger().Error("flush plays on shutdown", "err", err)
	}
}

func (w *worker) streamLoop(ctx context.Context, es providers.EventStreamer) {
	attempt := 0
	for ctx.Err() == nil {
		connectedAt := time.Now()
		err := es.Stream(ctx, func(e providers.Event) {
			switch e.Kind {
			case providers.EventConnected:
				w.mu.Lock()
				w.realtime = true
				w.mu.Unlock()
				attempt = 0
			case providers.EventSessionsChanged, providers.EventPlaybackStarted, providers.EventPlaybackStopped:
				if e.Kind == providers.EventSessionsChanged && e.Complete {
					w.pushSessions(e.Sessions)
				} else {
					w.kick()
				}
			case providers.EventLibraryChanged:
				if fn := w.t.libraryChanged.Load(); fn != nil && *fn != nil {
					(*fn)(w.id)
				}
			case providers.EventServerRestarting, providers.EventServerShuttingDown:
				w.logger().Info("server announced restart or shutdown", "event", e.Kind)
				w.kick()
			}
		})
		w.mu.Lock()
		w.realtime = false
		w.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if time.Since(connectedAt) > time.Minute {
			attempt = 0
		}
		attempt++
		d := backoff(attempt, 2*time.Second, 0)
		w.logger().Debug("event stream disconnected", "err", err, "retry_in", d)
		select {
		case <-ctx.Done():
			return
		case <-time.After(d):
		}
	}
}

// backoff returns an exponential delay with full jitter, capped at 2 minutes,
// honoring a server-provided Retry-After when larger.
func backoff(attempt int, base, retryAfter time.Duration) time.Duration {
	d := base
	for i := 1; i < attempt && d < 2*time.Minute; i++ {
		d *= 2
	}
	if d > 2*time.Minute {
		d = 2 * time.Minute
	}
	d = d/2 + time.Duration(rand.Int64N(int64(d/2)+1))
	if retryAfter > d {
		d = retryAfter
	}
	return d
}

func retryAfter(err error) time.Duration {
	var pe *providers.Error
	if errors.As(err, &pe) {
		return pe.RetryAfter
	}
	return 0
}

func errorMessage(err error) string {
	var pe *providers.Error
	if errors.As(err, &pe) && pe.Hint != "" {
		return pe.Hint
	}
	return err.Error()
}

// PlaySummary is the payload of play.* events.
type PlaySummary struct {
	PlayID      int64    `json:"play_id"`
	ServerID    int64    `json:"server_id"`
	ServerName  string   `json:"server_name"`
	UserName    string   `json:"user_name"`
	Title       string   `json:"title"`
	SeriesTitle string   `json:"series_title,omitempty"`
	ItemType    string   `json:"item_type"`
	Client      string   `json:"client"`
	DeviceName  string   `json:"device_name"`
	Method      string   `json:"method"`
	WatchedMS   int64    `json:"watched_ms"`
	Outcome     string   `json:"outcome,omitempty"`
	Completion  *float64 `json:"completion_pct,omitempty"`
	// Stream detail, for notifications that explain how the media is delivered.
	Source         providers.StreamInfo     `json:"source,omitzero"`
	Output         *providers.StreamInfo    `json:"output,omitempty"`
	Transcode      *providers.TranscodeInfo `json:"transcode,omitempty"`
	SubtitleBurnIn *bool                    `json:"subtitle_burn_in,omitempty"`
}

func playSummary(p *Play, s *servers.Server) PlaySummary {
	return PlaySummary{PlayID: p.DBID, ServerID: s.ID, ServerName: s.Name, UserName: p.UserName, Title: p.Item.Title,
		SeriesTitle: p.Item.SeriesTitle, ItemType: string(p.Item.Type), Client: p.Client, DeviceName: p.DeviceName,
		Method: string(p.Method), WatchedMS: p.WatchedMS, Outcome: string(p.Outcome), Completion: p.CompletionPct(),
		Source: p.Source, Output: p.Output, Transcode: p.Transcode, SubtitleBurnIn: p.SubtitleBurnIn}
}
