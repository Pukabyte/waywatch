// Package incidents records availability incidents, maintenance windows and
// historical uptime, and builds the optional public status page.
//
// Automatic incidents come from availability verdicts. The built-in source
// is Waywatch's own polling: a server reported "offline" by the session
// tracker (two consecutive failed polls) opens an incident once it has
// stayed offline for Options.OpenDelay, and the incident is resolved when
// the server is "online" again. A server that fails again within
// Options.ReopenWindow of recovering reopens the same incident instead of
// creating a new one, so a flapping server does not flood the list.
//
// Other sources (remote probes, host agents) can feed the same engine by
// publishing an Observation on the hub topic events.TopicAvailability, or
// by calling Service.Report. Each (server, source, region) subject has its
// own state, so a regional outage seen by one probe does not resolve or
// open incidents of another.
//
// During a maintenance window that covers a server, no automatic incident
// is opened for it and the notification engine suppresses server offline
// and restored notifications (see Service.InMaintenance).
package incidents

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

// Options tunes the engine. Zero values use the defaults.
type Options struct {
	OpenDelay      time.Duration // how long a subject must stay down before an incident opens (default 2m)
	ReopenWindow   time.Duration // flap suppression window (default 15m)
	Tick           time.Duration // how often pending incidents are evaluated (default 15s)
	RollupInterval time.Duration // uptime rollup refresh (default 5m)
	MaxCheckGap    time.Duration // longest time one poll result stands for (default 5m)
	PruneInterval  time.Duration // retention job (default 1h)
	Retention      Retention
}

func (o *Options) defaults() {
	def := func(p *time.Duration, v time.Duration) {
		if *p <= 0 {
			*p = v
		}
	}
	def(&o.OpenDelay, 2*time.Minute)
	def(&o.ReopenWindow, 15*time.Minute)
	def(&o.Tick, 15*time.Second)
	def(&o.RollupInterval, 5*time.Minute)
	def(&o.MaxCheckGap, 5*time.Minute)
	def(&o.PruneInterval, time.Hour)
	def(&o.Retention.Incidents, 365*24*time.Hour)
	def(&o.Retention.Maintenance, 365*24*time.Hour)
	if o.Retention.UptimeDays <= 0 {
		o.Retention.UptimeDays = 400
	}
}

// Observation is an availability verdict about one server from one source.
// Sources other than Waywatch's own polls (for example a remote probe in
// another region, or an agent on the media server host) publish these on
// events.TopicAvailability. Down reports the source's current verdict; the
// engine applies the open delay and flap suppression itself.
type Observation struct {
	ServerID int64     `json:"server_id"`
	Source   string    `json:"source"`           // e.g. "probe:fra-1"; "waywatch" is reserved
	Region   string    `json:"region,omitempty"` // free-form region label, e.g. "eu-central"
	At       time.Time `json:"at"`
	Down     bool      `json:"down"`
	// Detail is kept as administrator-only evidence (an error message,
	// for example). It is never shown on the public status page.
	Detail string `json:"detail,omitempty"`
}

// IncidentEvent is the payload of events.TopicIncident.
type IncidentEvent struct {
	ID        int64   `json:"id"`
	Action    string  `json:"action"` // opened, updated, note, resolved, reopened, recovered, deleted
	Status    string  `json:"status"`
	Origin    string  `json:"origin"`
	ServerIDs []int64 `json:"server_ids"`
}

type avail struct {
	down     bool
	since    time.Time
	detail   string
	incident int64
}

// Service is the incidents engine.
type Service struct {
	Store   *Store
	db      *database.DB
	hub     *events.Hub
	servers *servers.Store
	log     *slog.Logger
	opts    Options
	now     func() time.Time

	maint atomic.Pointer[[]*Window]

	mu        sync.Mutex
	dirtyDays map[int64]map[string]bool
	page      pageCache

	// st is owned by the event loop (or by tests driving it synchronously).
	st map[autoKey]*avail

	reports chan Observation
	wg      sync.WaitGroup
}

// NewService creates the engine. Call Start to run it.
func NewService(db *database.DB, hub *events.Hub, srv *servers.Store, log *slog.Logger, opts Options) *Service {
	opts.defaults()
	s := &Service{Store: NewStore(db), db: db, hub: hub, servers: srv, log: log, opts: opts, now: time.Now,
		dirtyDays: map[int64]map[string]bool{}, st: map[autoKey]*avail{}, reports: make(chan Observation, 256)}
	empty := []*Window{}
	s.maint.Store(&empty)
	return s
}

// Report feeds an observation to the engine without blocking. It returns
// false when the queue is full or the observation is invalid.
func (s *Service) Report(o Observation) bool {
	if !validObservation(o) {
		return false
	}
	select {
	case s.reports <- o:
		return true
	default:
		return false
	}
}

func validObservation(o Observation) bool {
	src := strings.TrimSpace(o.Source)
	return o.ServerID > 0 && src != "" && src != SourceWaywatch && len(src) <= 64 && len(o.Region) <= 64 && !o.At.IsZero()
}

// Start reconciles open incidents with the current server status, then runs
// the event loop and the rollup/retention worker until ctx ends.
func (s *Service) Start(ctx context.Context) error {
	if err := s.ReloadMaintenance(ctx); err != nil {
		return err
	}
	if err := s.reconcile(ctx); err != nil {
		return err
	}
	sub := s.hub.Subscribe(256, func(e events.Event) bool {
		switch e.Topic {
		case events.TopicServerStatus, events.TopicServerChange, events.TopicAvailability, events.TopicProbeResult:
			return true
		}
		return false
	})
	s.wg.Add(2)
	go func() {
		defer s.wg.Done()
		defer sub.Close()
		s.loop(ctx, sub)
	}()
	go func() {
		defer s.wg.Done()
		s.background(ctx)
	}()
	return nil
}

// Wait blocks until the goroutines have stopped.
func (s *Service) Wait() { s.wg.Wait() }

func (s *Service) loop(ctx context.Context, sub *events.Subscription) {
	tick := time.NewTicker(s.opts.Tick)
	defer tick.Stop()
	maint := time.NewTicker(time.Minute)
	defer maint.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case e, ok := <-sub.C:
			if !ok {
				return
			}
			s.handle(ctx, e)
		case o := <-s.reports:
			s.observe(ctx, autoKey{o.ServerID, strings.TrimSpace(o.Source), strings.TrimSpace(o.Region)}, o.Down, o.At, o.Detail)
		case <-tick.C:
			s.tick(ctx)
		case <-maint.C:
			if err := s.ReloadMaintenance(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("reload maintenance windows", "err", err)
			}
		}
	}
}

func (s *Service) background(ctx context.Context) {
	first := time.NewTimer(5 * time.Second)
	defer first.Stop()
	select {
	case <-ctx.Done():
		return
	case <-first.C:
	}
	s.rollupAll(ctx, true)
	s.pruneNow(ctx)
	roll := time.NewTicker(s.opts.RollupInterval)
	defer roll.Stop()
	prune := time.NewTicker(s.opts.PruneInterval)
	defer prune.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-roll.C:
			s.rollupAll(ctx, false)
		case <-prune.C:
			s.pruneNow(ctx)
		}
	}
}

func (s *Service) pruneNow(ctx context.Context) {
	if err := s.Store.prune(ctx, s.opts.Retention, s.now()); err != nil && ctx.Err() == nil {
		s.log.Warn("prune incidents", "err", err)
	}
}

// handle converts hub events into observations.
func (s *Service) handle(ctx context.Context, e events.Event) {
	at := e.At
	if at.IsZero() {
		at = s.now()
	}
	switch e.Topic {
	case events.TopicServerStatus:
		data, _ := e.Data.(map[string]any)
		status, _ := data["status"].(string)
		msg, _ := data["message"].(string)
		k := autoKey{e.ServerID, SourceWaywatch, ""}
		switch status {
		case "offline":
			s.observe(ctx, k, true, at, msg)
		case "online":
			s.observe(ctx, k, false, at, "")
		}
	case events.TopicAvailability:
		if o, ok := e.Data.(Observation); ok && validObservation(o) {
			s.observe(ctx, autoKey{o.ServerID, strings.TrimSpace(o.Source), strings.TrimSpace(o.Region)}, o.Down, o.At, o.Detail)
		}
	case events.TopicProbeResult:
		if o, ok := probeObservation(e); ok {
			s.observe(ctx, autoKey{o.ServerID, o.Source, o.Region}, o.Down, o.At, o.Detail)
		}
	case events.TopicServerChange:
		sv, err := s.servers.Get(ctx, e.ServerID)
		switch {
		case errors.Is(err, servers.ErrNotFound):
			for k := range s.st {
				if k.server == e.ServerID {
					delete(s.st, k)
				}
			}
			s.invalidatePage()
		case err == nil && !sv.Enabled:
			s.monitoringStopped(ctx, e.ServerID, at)
		}
	}
}

// monitoringStopped closes the built-in incident of a disabled server:
// Waywatch no longer polls it, so it would never recover on its own.
func (s *Service) monitoringStopped(ctx context.Context, serverID int64, at time.Time) {
	k := autoKey{serverID, SourceWaywatch, ""}
	st := s.st[k]
	if st == nil {
		return
	}
	delete(s.st, k)
	if st.incident == 0 {
		return
	}
	ev := map[string]any{"observed_from": "Waywatch host", "note": "monitoring of this server was disabled"}
	if err := s.Store.resolveAutomatic(ctx, st.incident, at.UnixMilli(), "Monitoring of this service was paused; recovery was not observed.", ev, s.now().UnixMilli()); err != nil {
		s.log.Warn("close incident of disabled server", "incident", st.incident, "err", err)
		return
	}
	s.published(st.incident, UpdResolved, StatusResolved, OriginAutomatic, []int64{serverID})
}

// observe applies one verdict.
func (s *Service) observe(ctx context.Context, k autoKey, down bool, at time.Time, detail string) {
	st := s.st[k]
	if down {
		if st == nil {
			st = &avail{}
			s.st[k] = st
		}
		if !st.down {
			st.down, st.since = true, at
		}
		if detail != "" {
			st.detail = truncate(detail, 500)
		}
		return
	}
	if st == nil {
		return
	}
	delete(s.st, k)
	if st.incident == 0 {
		return // recovered before the open delay elapsed
	}
	ev := map[string]any{"observed_from": "Waywatch host", "source": k.source, "status": "reachable",
		"down_since": st.since.UnixMilli(), "recovered_at": at.UnixMilli()}
	if k.source != SourceWaywatch {
		ev["observed_from"] = k.source
	}
	if k.region != "" {
		ev["region"] = k.region
	}
	if err := s.Store.resolveAutomatic(ctx, st.incident, at.UnixMilli(), "", ev, s.now().UnixMilli()); err != nil {
		s.log.Warn("resolve incident", "incident", st.incident, "err", err)
		return
	}
	s.published(st.incident, UpdRecovered, StatusResolved, OriginAutomatic, []int64{k.server})
}

// tick opens incidents for subjects that stayed down past the open delay.
func (s *Service) tick(ctx context.Context) {
	now := s.now()
	for k, st := range s.st {
		if !st.down || st.incident != 0 || now.Sub(st.since) < s.opts.OpenDelay {
			continue
		}
		if s.InMaintenance(k.server, now) {
			continue
		}
		start := st.since
		if end := s.lastMaintenanceEnd(k.server, st.since, now); end.After(start) {
			start = end
		}
		id, reopened, err := s.openAutomatic(ctx, k, st, start)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				delete(s.st, k) // server deleted
				continue
			}
			s.log.Warn("open incident", "server_id", k.server, "err", err)
			continue
		}
		st.incident = id
		action := UpdOpened
		if reopened {
			action = UpdReopened
		}
		s.published(id, action, StatusOpen, OriginAutomatic, []int64{k.server})
	}
}

func (s *Service) openAutomatic(ctx context.Context, k autoKey, st *avail, start time.Time) (int64, bool, error) {
	sv, err := s.servers.Get(ctx, k.server)
	if err != nil {
		if errors.Is(err, servers.ErrNotFound) {
			return 0, false, ErrNotFound
		}
		return 0, false, err
	}
	ev := map[string]any{"observed_from": "Waywatch host", "source": k.source, "status": "unreachable",
		"down_since": st.since.UnixMilli()}
	title := fmt.Sprintf("%s is unreachable from Waywatch", sv.Name)
	if k.source != SourceWaywatch {
		ev["observed_from"] = k.source
		where := k.source
		if k.region != "" {
			where = k.region
			ev["region"] = k.region
		}
		title = fmt.Sprintf("%s is unreachable from %s", sv.Name, where)
	}
	if st.detail != "" {
		ev["last_error"] = st.detail
	}
	if start.After(st.since) {
		ev["note"] = "the server was already unreachable during a maintenance window; the incident starts when the window ended"
	}
	if k.source == SourceWaywatch {
		var failed int
		if err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM server_checks WHERE server_id=? AND ts>=? AND ok=0`, k.server, st.since.UnixMilli()-time.Minute.Milliseconds()).Scan(&failed); err == nil {
			ev["failed_polls"] = failed
		}
		if sv.LastSeenAt != nil {
			ev["last_successful_poll"] = *sv.LastSeenAt
		}
	}
	public := false
	if cfg, err := s.StatusPageConfig(ctx); err == nil && cfg.PublishAutomatic {
		for _, c := range cfg.Components {
			if c.ServerID == k.server {
				public = true
			}
		}
	}
	return s.Store.openOrReopen(ctx, autoOpenInput{key: k, title: title, startedAt: start.UnixMilli(), public: public, evidence: ev,
		reopenAfter: start.Add(-s.opts.ReopenWindow).UnixMilli()}, s.now().UnixMilli())
}

// reconcile restores engine state after a restart.
func (s *Service) reconcile(ctx context.Context) error {
	open, err := s.Store.openAutomatic(ctx)
	if err != nil {
		return err
	}
	for k, o := range open {
		s.st[k] = &avail{down: true, since: time.UnixMilli(o.startedAt), incident: o.id}
	}
	list, err := s.servers.List(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	for _, sv := range list {
		k := autoKey{sv.ID, SourceWaywatch, ""}
		changed := now
		if sv.StatusChangedAt != nil {
			changed = time.UnixMilli(*sv.StatusChangedAt)
		}
		switch {
		case !sv.Enabled:
			s.monitoringStopped(ctx, sv.ID, now)
		case sv.Status == "offline":
			if s.st[k] == nil {
				s.st[k] = &avail{down: true, since: changed, detail: truncate(sv.StatusMessage, 500)}
			}
		case sv.Status == "online":
			if st := s.st[k]; st != nil && changed.After(st.since) {
				s.observe(ctx, k, false, changed, "")
			}
		}
	}
	return nil
}

func (s *Service) published(id int64, action, status, origin string, serverIDs []int64) {
	s.invalidatePage()
	if serverIDs == nil {
		serverIDs = []int64{}
	}
	s.hub.Publish(events.Event{Topic: events.TopicIncident, At: s.now(), Data: IncidentEvent{ID: id, Action: action, Status: status, Origin: origin, ServerIDs: serverIDs}})
}

func truncate(v string, n int) string {
	if len(v) <= n {
		return v
	}
	return v[:n]
}

// ---------------------------------------------------------------- maintenance

// ReloadMaintenance refreshes the in-memory list of current and future
// maintenance windows used by InMaintenance.
func (s *Service) ReloadMaintenance(ctx context.Context) error {
	now := s.now()
	ws, err := s.Store.Windows(ctx, now.Add(-24*time.Hour).UnixMilli(), 500, now.UnixMilli())
	if err != nil {
		return err
	}
	s.maint.Store(&ws)
	return nil
}

// InMaintenance reports whether a maintenance window covers serverID at
// at. It is safe for concurrent use and never touches the database, so the
// notification engine can call it on every event.
func (s *Service) InMaintenance(serverID int64, at time.Time) bool {
	t := at.UnixMilli()
	for _, w := range *s.maint.Load() {
		if w.Covers(serverID, t) {
			return true
		}
	}
	return false
}

// lastMaintenanceEnd returns the latest end of a window for serverID that
// ended within (from, to], or the zero time.
func (s *Service) lastMaintenanceEnd(serverID int64, from, to time.Time) time.Time {
	var best int64
	for _, w := range *s.maint.Load() {
		if w.AppliesTo(serverID) && w.EndsAt > from.UnixMilli() && w.EndsAt <= to.UnixMilli() && w.EndsAt > best {
			best = w.EndsAt
		}
	}
	if best == 0 {
		return time.Time{}
	}
	return time.UnixMilli(best)
}

// ---------------------------------------------------------------- administrator actions

// CreateManual records a manual incident.
func (s *Service) CreateManual(ctx context.Context, in CreateInput, author string) (*Incident, error) {
	now := s.now().UnixMilli()
	id, err := s.Store.CreateManual(ctx, in, author, now)
	if err != nil {
		return nil, err
	}
	inc, err := s.Store.Get(ctx, id, now)
	if err != nil {
		return nil, err
	}
	s.published(id, UpdOpened, inc.Status, inc.Origin, inc.ServerIDs)
	return inc, nil
}

// UpdateIncident applies a patch.
func (s *Service) UpdateIncident(ctx context.Context, id int64, p Patch) (*Incident, error) {
	now := s.now().UnixMilli()
	if err := s.Store.Update(ctx, id, p, now); err != nil {
		return nil, err
	}
	inc, err := s.Store.Get(ctx, id, now)
	if err != nil {
		return nil, err
	}
	s.published(id, "updated", inc.Status, inc.Origin, inc.ServerIDs)
	return inc, nil
}

// AddNote appends an administrator update (optionally resolving or
// reopening the incident).
func (s *Service) AddNote(ctx context.Context, id int64, in NoteInput, author string) (*Incident, error) {
	now := s.now().UnixMilli()
	if err := s.Store.AddNote(ctx, id, in, author, now); err != nil {
		return nil, err
	}
	inc, err := s.Store.Get(ctx, id, now)
	if err != nil {
		return nil, err
	}
	action := UpdNote
	switch {
	case in.Resolve:
		action = UpdResolved
	case in.Reopen:
		action = UpdReopened
	}
	s.published(id, action, inc.Status, inc.Origin, inc.ServerIDs)
	return inc, nil
}

// DeleteIncident removes an incident.
func (s *Service) DeleteIncident(ctx context.Context, id int64) error {
	inc, err := s.Store.Get(ctx, id, s.now().UnixMilli())
	if err != nil {
		return err
	}
	if err := s.Store.Delete(ctx, id); err != nil {
		return err
	}
	s.published(id, "deleted", inc.Status, inc.Origin, inc.ServerIDs)
	return nil
}

// CreateWindow stores a maintenance window.
func (s *Service) CreateWindow(ctx context.Context, in WindowInput, author string) (*Window, error) {
	now := s.now().UnixMilli()
	id, err := s.Store.CreateWindow(ctx, in, author, now)
	if err != nil {
		return nil, err
	}
	w, err := s.Store.Window(ctx, id, now)
	if err != nil {
		return nil, err
	}
	s.windowChanged(ctx, nil, w)
	return w, nil
}

// UpdateWindow replaces a maintenance window.
func (s *Service) UpdateWindow(ctx context.Context, id int64, in WindowInput) (*Window, error) {
	now := s.now().UnixMilli()
	old, err := s.Store.Window(ctx, id, now)
	if err != nil {
		return nil, err
	}
	if err := s.Store.UpdateWindow(ctx, id, in, now); err != nil {
		return nil, err
	}
	w, err := s.Store.Window(ctx, id, now)
	if err != nil {
		return nil, err
	}
	s.windowChanged(ctx, old, w)
	return w, nil
}

// DeleteWindow removes a maintenance window.
func (s *Service) DeleteWindow(ctx context.Context, id int64) error {
	old, err := s.Store.Window(ctx, id, s.now().UnixMilli())
	if err != nil {
		return err
	}
	if err := s.Store.DeleteWindow(ctx, id); err != nil {
		return err
	}
	s.windowChanged(ctx, old, nil)
	return nil
}

func (s *Service) windowChanged(ctx context.Context, old, cur *Window) {
	if err := s.ReloadMaintenance(ctx); err != nil {
		s.log.Warn("reload maintenance windows", "err", err)
	}
	for _, w := range []*Window{old, cur} {
		if w != nil {
			s.markDirty(w.ServerIDs, w.StartsAt, w.EndsAt)
		}
	}
	s.invalidatePage()
}
