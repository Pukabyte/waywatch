package notify

import (
	"container/heap"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/alertstate"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/diagnostics"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/infra"
	"github.com/TaakoOfficial/waywatch/internal/library"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
)

// Options bounds the engine's resources. Zero values use the defaults.
type Options struct {
	Workers        int           // concurrent deliveries (default 4)
	QueueSize      int           // deliveries queued or waiting for a retry (default 256)
	MaxAttempts    int           // attempts per delivery including the first (default 5)
	BackoffBase    time.Duration // first retry delay (default 10s)
	BackoffMax     time.Duration // retry delay cap (default 10m)
	MaxRetryAfter  time.Duration // longest Retry-After honoured (default 15m)
	SendTimeout    time.Duration // per attempt (default 20s)
	EscalationTick time.Duration // how often escalations are checked (default 30s)
	PruneInterval  time.Duration // delivery log pruning (default 1h)
	// TLSCheckDelay is the delay before the first certificate check
	// (default 2m); negative disables the checker.
	TLSCheckDelay    time.Duration
	TLSCheckInterval time.Duration // default 12h
	// Maintenance, when set, suppresses server offline and restored
	// notifications (and escalations) while a maintenance window covers
	// the server, as well as infrastructure notifications about agents and
	// probe checks linked to that server. Suppressed decisions are logged
	// with reason maintenance.
	Maintenance MaintenanceChecker
}

// MaintenanceChecker reports whether an administrator-defined maintenance
// window covers a server at a given time. It is called from the event loop,
// so it must be fast and safe for concurrent use.
type MaintenanceChecker interface {
	InMaintenance(serverID int64, at time.Time) bool
}

// inMaintenance reports whether ev is an availability or infrastructure
// notification for a server under maintenance.
func (s *Service) inMaintenance(ev *Event, at time.Time) bool {
	if s.opts.Maintenance == nil || ev.ServerID == 0 || ev.Test || ev.Sample {
		return false
	}
	if ev.Trigger != TrigServerOffline && ev.Trigger != TrigServerRestored && !isInfraTrigger(ev.Trigger) && !isCDNTrigger(ev.Trigger) {
		return false
	}
	return s.opts.Maintenance.InMaintenance(ev.ServerID, at)
}

func (o *Options) defaults() {
	def := func(p *time.Duration, v time.Duration) {
		if *p == 0 {
			*p = v
		}
	}
	if o.Workers <= 0 {
		o.Workers = 4
	}
	if o.QueueSize <= 0 {
		o.QueueSize = 256
	}
	if o.MaxAttempts <= 0 {
		o.MaxAttempts = 5
	}
	def(&o.BackoffBase, 10*time.Second)
	def(&o.BackoffMax, 10*time.Minute)
	def(&o.MaxRetryAfter, 15*time.Minute)
	def(&o.SendTimeout, 20*time.Second)
	def(&o.EscalationTick, 30*time.Second)
	def(&o.PruneInterval, time.Hour)
	def(&o.TLSCheckDelay, 2*time.Minute)
	def(&o.TLSCheckInterval, 12*time.Hour)
}

const (
	dedupWindow  = 24 * time.Hour
	maxStateKeys = 50000
)

// Service is the notification engine.
type Service struct {
	Store   *Store
	hub     *events.Hub
	servers *servers.Store
	log     *slog.Logger
	opts    Options
	now     func() time.Time
	hc      *http.Client

	cfg      atomic.Pointer[config]
	reloadMu sync.Mutex

	queue    chan *job
	retryc   chan *job
	ruleIn   chan RuleNotice // matches from the automated rules engine
	push     *pushSender     // browser push signing key and public-only client
	inflight atomic.Int64
	wg       sync.WaitGroup

	// Engine state, only touched by the event loop goroutine (or by tests
	// that drive the engine synchronously without starting it).
	st engineState
	// Persistent copy of the engine state (persist.go), written by the
	// event loop goroutine.
	state    *alertstate.Store
	batch    alertstate.Batch
	infraSrc InfraSource
	started  time.Time // when restore ran; agents need this long to report
	resyncAt time.Time
}

type engineState struct {
	seen         map[string]time.Time // rule|occurrence -> handled at (deduplication)
	cooldown     map[string]time.Time // rule|key -> last delivery
	above        map[string]bool      // threshold edge state per rule version and server
	status       map[int64]string     // last known server status
	offlineSince map[int64]time.Time
	escalations  map[escKey]*pendingEscalation
	meta         map[int64]serverMeta
	infra        infraState
	polled       map[int64]bool       // a poll result arrived since the start
	cdn          map[string]*cdnState // CDN degradation episodes (cdn.go)
}

type escKey struct{ rule, server int64 }

type pendingEscalation struct {
	due time.Time
	ev  *Event
	// restored escalations wait for the first poll of their server after
	// the restart, so a server that came back meanwhile is not escalated.
	restored bool
}

type serverMeta struct{ name, provider string }

type cchannel struct {
	id      int64
	name    string
	kind    Kind
	enabled bool
	quiet   compiledQuiet
}

type config struct {
	rules    map[Trigger][]*Rule
	byID     map[int64]*Rule
	channels map[int64]*cchannel
}

// job is one delivery to one channel.
type job struct {
	deliveryID int64
	ruleID     int64
	channelID  int64
	ev         *Event
	tpl        Template
	attempt    int
	due        time.Time
}

// NewService creates the engine. Call Start to run it.
func NewService(db *database.DB, box *security.SecretBox, hub *events.Hub, srv *servers.Store, log *slog.Logger, opts Options) *Service {
	opts.defaults()
	hc, _ := security.NewHTTPClient(security.ClientOptions{
		// Self-hosted Gotify, ntfy and webhooks often live on the LAN, as
		// media servers do; link-local and metadata addresses stay blocked.
		Policy:       security.DestPolicy{AllowPrivate: true, AllowLoopback: true},
		Timeout:      opts.SendTimeout + 5*time.Second,
		MaxRedirects: 2,
	})
	s := &Service{Store: NewStore(db, box), hub: hub, servers: srv, log: log, opts: opts, now: time.Now, hc: hc,
		queue: make(chan *job, opts.QueueSize), retryc: make(chan *job, opts.QueueSize), ruleIn: make(chan RuleNotice, 64),
		push: newPushSender(opts.SendTimeout + 5*time.Second), state: alertstate.New(db, alertstate.Notify)}
	s.st = engineState{seen: map[string]time.Time{}, cooldown: map[string]time.Time{}, above: map[string]bool{},
		status: map[int64]string{}, offlineSince: map[int64]time.Time{}, escalations: map[escKey]*pendingEscalation{}, meta: map[int64]serverMeta{}, polled: map[int64]bool{},
		infra: newInfraState()}
	s.cfg.Store(&config{rules: map[Trigger][]*Rule{}, byID: map[int64]*Rule{}, channels: map[int64]*cchannel{}})
	return s
}

// Reload re-reads rules and channels. Call it after every change.
func (s *Service) Reload(ctx context.Context) error {
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	rules, err := s.Store.ListRules(ctx)
	if err != nil {
		return err
	}
	chans, err := s.Store.ListChannels(ctx)
	if err != nil {
		return err
	}
	c := &config{rules: map[Trigger][]*Rule{}, byID: map[int64]*Rule{}, channels: map[int64]*cchannel{}}
	for _, r := range rules {
		c.rules[r.Trigger] = append(c.rules[r.Trigger], r)
		c.byID[r.ID] = r
	}
	for _, ch := range chans {
		q, err := ch.QuietHours.compile()
		if err != nil {
			s.log.Warn("notification channel has invalid quiet hours; ignoring them", "channel_id", ch.ID, "err", err)
		}
		c.channels[ch.ID] = &cchannel{id: ch.ID, name: ch.Name, kind: ch.Kind, enabled: ch.Enabled, quiet: q}
	}
	s.cfg.Store(c)
	return nil
}

// Start loads the configuration and launches the event loop, the delivery
// workers, the retry scheduler and the TLS checker. They stop when ctx ends;
// call Wait afterwards.
func (s *Service) Start(ctx context.Context) error {
	if err := s.Store.abandonPending(ctx, s.now().UnixMilli()); err != nil {
		return err
	}
	if err := s.Reload(ctx); err != nil {
		return err
	}
	s.loadServers(ctx)
	if err := s.restore(ctx); err != nil {
		return err
	}
	sub := s.hub.Subscribe(1024, func(e events.Event) bool {
		switch e.Topic {
		case events.TopicPlayStarted, events.TopicPlayStopped, events.TopicServerStatus, events.TopicSessions,
			events.TopicUserNew, events.TopicDeviceNew, events.TopicServerTLS, events.TopicServerChange,
			events.TopicAgentMetrics, events.TopicAgentStatus, events.TopicProbeStatus, events.TopicProbeResult,
			events.TopicCDNComparison,
			events.TopicLibraryAdded:
			return true
		}
		return false
	})
	s.wg.Add(2 + s.opts.Workers)
	go func() {
		defer s.wg.Done()
		defer sub.Close()
		s.loop(ctx, sub)
	}()
	go func() {
		defer s.wg.Done()
		s.scheduler(ctx)
	}()
	for i := 0; i < s.opts.Workers; i++ {
		go func() {
			defer s.wg.Done()
			s.worker(ctx)
		}()
	}
	if s.opts.TLSCheckDelay >= 0 {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.tlsLoop(ctx)
		}()
	}
	return nil
}

// loadServers reads the stored server statuses. An outage that is still
// ongoing keeps its start time, so escalations and restored messages can say
// how long it lasted.
func (s *Service) loadServers(ctx context.Context) {
	list, err := s.servers.List(ctx)
	if err != nil {
		return
	}
	for _, sv := range list {
		s.st.status[sv.ID] = sv.Status
		s.st.meta[sv.ID] = serverMeta{sv.Name, string(sv.Provider)}
		if sv.Status == "offline" {
			since := s.now().UTC()
			if sv.StatusChangedAt != nil {
				since = time.UnixMilli(*sv.StatusChangedAt).UTC()
			}
			s.st.offlineSince[sv.ID] = since
		}
	}
}

// Wait blocks until every goroutine has stopped, then records deliveries
// that were still pending as dropped.
func (s *Service) Wait() {
	s.wg.Wait()
	for {
		select {
		case j := <-s.queue:
			s.finish(j, StatusDropped, "shutdown", "")
		case j := <-s.retryc:
			s.finish(j, StatusDropped, "shutdown", "")
		default:
			return
		}
	}
}

func (s *Service) loop(ctx context.Context, sub *events.Subscription) {
	esc := time.NewTicker(s.opts.EscalationTick)
	defer esc.Stop()
	prune := time.NewTicker(s.opts.PruneInterval)
	defer prune.Stop()
	// Store what changed without notifying, so a clean stop loses nothing.
	defer s.checkpoint(context.WithoutCancel(ctx))
	s.resyncInfra(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case e, ok := <-sub.C:
			if !ok {
				return
			}
			s.handleHub(ctx, e)
		case n := <-s.ruleIn:
			s.ruleNotice(ctx, n)
		case <-esc.C:
			if s.now().Sub(s.resyncAt) >= resyncInterval {
				s.resyncInfra(ctx)
			}
			s.checkEscalations(ctx)
			s.checkInfraHolds(ctx)
			s.sweep()
		case <-prune.C:
			if err := s.Store.prune(ctx, s.now().UnixMilli()); err != nil && ctx.Err() == nil {
				s.log.Warn("prune notification log", "err", err)
			}
			s.pruneState(ctx)
		}
	}
}

// sweep bounds the in-memory state.
func (s *Service) sweep() {
	now := s.now()
	for k, t := range s.st.seen {
		if now.Sub(t) > dedupWindow {
			delete(s.st.seen, k)
		}
	}
	for k, t := range s.st.cooldown {
		if now.Sub(t) > 7*24*time.Hour {
			delete(s.st.cooldown, k)
		}
	}
	for _, m := range []map[string]time.Time{s.st.seen, s.st.cooldown} {
		for k := range m {
			if len(m) <= maxStateKeys {
				break
			}
			delete(m, k)
		}
	}
	if len(s.st.above) > maxStateKeys {
		clear(s.st.above)
	}
	s.sweepInfra()
	s.sweepCDN()
}

// ---------------------------------------------------------------- event intake

func (s *Service) serverMeta(ctx context.Context, id int64) serverMeta {
	if m, ok := s.st.meta[id]; ok {
		return m
	}
	m := serverMeta{name: fmt.Sprintf("Server %d", id)}
	if sv, err := s.servers.Get(ctx, id); err == nil {
		m = serverMeta{sv.Name, string(sv.Provider)}
		s.st.meta[id] = m
	}
	return m
}

func (s *Service) withServer(ctx context.Context, ev *Event) *Event {
	m := s.serverMeta(ctx, ev.ServerID)
	if ev.ServerName == "" {
		ev.ServerName = m.name
	}
	ev.Provider = m.provider
	return ev
}

// handleHub converts a hub event into notification events and matches them.
func (s *Service) handleHub(ctx context.Context, e events.Event) {
	defer s.flushState(ctx)
	at := e.At.UTC()
	switch e.Topic {
	case events.TopicPlayStarted:
		if p, ok := e.Data.(sessions.PlaySummary); ok {
			s.match(ctx, s.withServer(ctx, playEvent(TrigPlayStarted, p, at)))
		}
	case events.TopicPlayStopped:
		if p, ok := e.Data.(sessions.PlaySummary); ok {
			s.match(ctx, s.withServer(ctx, playEvent(TrigPlayStopped, p, at)))
			if p.Outcome == string(sessions.OutcomeCompleted) {
				s.match(ctx, s.withServer(ctx, playEvent(TrigPlayCompleted, p, at)))
			}
		}
	case events.TopicServerStatus:
		data, _ := e.Data.(map[string]any)
		status, _ := data["status"].(string)
		msg, _ := data["message"].(string)
		s.serverStatus(ctx, e.ServerID, status, msg, at)
	case events.TopicSessions:
		if snap, ok := e.Data.(*sessions.ServerSnapshot); ok {
			s.st.polled[snap.ServerID] = true
			s.evalSnapshot(ctx, snap, at)
		}
	case events.TopicUserNew:
		if u, ok := e.Data.(sessions.NewUser); ok {
			ev := &Event{Trigger: TrigNewUser, ServerID: e.ServerID, At: at,
				Key:        fmt.Sprintf("server:%d:user:%s", e.ServerID, u.UserID),
				Occurrence: fmt.Sprintf("new_user:server:%d:%s", e.ServerID, u.UserID),
				Fields:     map[string]any{"User": u.UserName, "Source": u.Source}, user: u.UserName}
			s.match(ctx, s.withServer(ctx, ev))
		}
	case events.TopicDeviceNew:
		if d, ok := e.Data.(sessions.NewDevice); ok {
			ev := &Event{Trigger: TrigNewDevice, ServerID: e.ServerID, At: at,
				Key:        fmt.Sprintf("server:%d:device:%s", e.ServerID, d.DeviceID),
				Occurrence: fmt.Sprintf("new_device:server:%d:%s", e.ServerID, d.DeviceID),
				Fields:     map[string]any{"Device": d.DeviceName, "Client": d.Client, "AppVersion": d.AppVersion, "User": d.UserName},
				user:       d.UserName, client: d.Client}
			s.match(ctx, s.withServer(ctx, ev))
		}
	case events.TopicLibraryAdded:
		if d, ok := e.Data.(*library.AddedDigest); ok {
			s.newMedia(ctx, e.ServerID, d, at)
		}
	case events.TopicServerTLS:
		if t, ok := e.Data.(TLSStatus); ok {
			s.match(ctx, s.withServer(ctx, s.tlsEvent(t, at)))
		}
	case events.TopicAgentMetrics:
		if m, ok := e.Data.(infra.AgentMetricsEvent); ok {
			s.agentMetrics(ctx, m)
		}
	case events.TopicAgentStatus:
		if a, ok := e.Data.(infra.AgentStatusEvent); ok {
			s.agentStatus(ctx, a, at)
		}
	case events.TopicProbeStatus:
		if p, ok := e.Data.(infra.ProbeStatusEvent); ok {
			s.probeStatus(ctx, p, at)
		}
	case events.TopicProbeResult:
		if r, ok := e.Data.(infra.ProbeResultEvent); ok {
			s.probeResult(r)
		}
	case events.TopicCDNComparison:
		if g, ok := e.Data.(diagnostics.ComparisonEvent); ok {
			s.cdnComparison(ctx, g, at)
		}
	case events.TopicServerChange:
		delete(s.st.meta, e.ServerID)
		if _, err := s.servers.Get(ctx, e.ServerID); errors.Is(err, servers.ErrNotFound) {
			delete(s.st.status, e.ServerID)
			delete(s.st.offlineSince, e.ServerID)
			s.dropEscalations(e.ServerID)
		}
	}
}

func (s *Service) tlsEvent(t TLSStatus, at time.Time) *Event {
	left := t.NotAfter.Sub(s.now())
	days := int64(left / (24 * time.Hour))
	if left < 0 {
		days = -int64((-left + 24*time.Hour - 1) / (24 * time.Hour))
	}
	return &Event{Trigger: TrigTLSExpiring, ServerID: t.ServerID, At: at,
		Key:        fmt.Sprintf("server:%d", t.ServerID),
		Occurrence: fmt.Sprintf("tls:server:%d:%d:%s", t.ServerID, t.NotAfter.Unix(), s.now().UTC().Format("2006-01-02")),
		Fields: map[string]any{"Host": t.Host, "NotAfter": t.NotAfter.UTC(), "DaysLeft": days, "Expired": left < 0,
			"Subject": t.Subject, "Issuer": t.Issuer},
		metric: float64(days)}
}

func (s *Service) serverStatus(ctx context.Context, id int64, status, msg string, at time.Time) {
	s.st.polled[id] = true
	if _, ongoing := s.st.offlineSince[id]; ongoing && status == "degraded" {
		status = "offline" // one failed poll does not end an outage
	}
	prev := s.st.status[id]
	s.st.status[id] = status
	switch {
	case status == "offline" && prev != "offline":
		if _, ongoing := s.st.offlineSince[id]; ongoing {
			// Still the same outage: a server that was offline is
			// "degraded" after one failed poll following a restart of
			// Waywatch, then offline again. Only a successful poll ends
			// an outage.
			return
		}
		s.st.offlineSince[id] = at
		ev := &Event{Trigger: TrigServerOffline, ServerID: id, At: at,
			Key:        fmt.Sprintf("server:%d", id),
			Occurrence: fmt.Sprintf("server_offline:server:%d:%d", id, at.UnixMilli()),
			Fields:     map[string]any{"Message": msg, "OfflineFor": ""}}
		s.match(ctx, s.withServer(ctx, ev))
	case status == "online":
		s.dropEscalations(id)
		since, known := s.st.offlineSince[id]
		delete(s.st.offlineSince, id)
		if prev != "offline" {
			return
		}
		down := ""
		if known {
			down = humanDuration(at.Sub(since))
		}
		ev := &Event{Trigger: TrigServerRestored, ServerID: id, At: at,
			Key:        fmt.Sprintf("server:%d", id),
			Occurrence: fmt.Sprintf("server_restored:server:%d:%d", id, at.UnixMilli()),
			Fields:     map[string]any{"DownFor": down}}
		s.match(ctx, s.withServer(ctx, ev))
	}
}

func (s *Service) dropEscalations(server int64) {
	for k := range s.st.escalations {
		if k.server == server {
			delete(s.st.escalations, k)
			s.delEscalation(k)
		}
	}
}

func edgeKey(r *Rule, server int64) string {
	return fmt.Sprintf("%d:%d:%d", r.ID, r.UpdatedAt, server)
}

// evalSnapshot evaluates the threshold triggers. They fire when the value
// crosses the rule's threshold and re-arm once it drops below.
func (s *Service) evalSnapshot(ctx context.Context, snap *sessions.ServerSnapshot, at time.Time) {
	cfg := s.cfg.Load()
	if len(cfg.rules[TrigTranscodes])+len(cfg.rules[TrigBandwidth]) == 0 {
		return
	}
	m := metricsOf(snap)
	key := fmt.Sprintf("server:%d", snap.ServerID)
	for _, r := range cfg.rules[TrigTranscodes] {
		if !r.Enabled || !serverAllowed(r, snap.ServerID) {
			continue
		}
		ek := edgeKey(r, snap.ServerID)
		count, list := m.transcodes, m.transcodeList
		if r.Conditions.MinSourceHeight > 0 || r.Conditions.MaxOutputHeight > 0 {
			count, list = transcodesFor(snap, r.Conditions)
		}
		above := count >= r.Conditions.MinTranscodes
		was := s.st.above[ek]
		s.setAbove(ek, above, was)
		if above && !was {
			ev := &Event{Trigger: TrigTranscodes, ServerID: snap.ServerID, ServerName: snap.ServerName, At: at, Key: key,
				Occurrence: fmt.Sprintf("transcodes:server:%d:%d", snap.ServerID, at.UnixMilli()),
				Fields:     map[string]any{"Transcodes": int64(count), "Threshold": int64(r.Conditions.MinTranscodes), "Sessions": list},
				metric:     float64(count)}
			s.fire(ctx, r, s.withServer(ctx, ev))
		}
	}
	for _, r := range cfg.rules[TrigBandwidth] {
		if !r.Enabled || !serverAllowed(r, snap.ServerID) {
			continue
		}
		ek := edgeKey(r, snap.ServerID)
		above := m.mbps >= r.Conditions.MinMbps
		was := s.st.above[ek]
		s.setAbove(ek, above, was)
		if above && !was {
			ev := &Event{Trigger: TrigBandwidth, ServerID: snap.ServerID, ServerName: snap.ServerName, At: at, Key: key,
				Occurrence: fmt.Sprintf("bandwidth:server:%d:%d", snap.ServerID, at.UnixMilli()),
				Fields:     map[string]any{"Mbps": m.mbps, "ThresholdMbps": r.Conditions.MinMbps, "Streams": int64(m.playing), "Sessions": m.bandwidthList},
				metric:     m.mbps}
			s.fire(ctx, r, s.withServer(ctx, ev))
		}
	}
}

func (s *Service) setAbove(ek string, above, was bool) {
	if above == was {
		return
	}
	if above {
		s.st.above[ek] = true
	} else {
		delete(s.st.above, ek)
	}
	s.putEdge(ek, above)
}

func serverAllowed(r *Rule, id int64) bool {
	return r.ServerIDs == nil || slices.Contains(r.ServerIDs, id)
}

// match runs ev through every enabled rule of its trigger.
func (s *Service) match(ctx context.Context, ev *Event) {
	cfg := s.cfg.Load()
	maintenance := s.inMaintenance(ev, ev.At)
	for _, r := range cfg.rules[ev.Trigger] {
		if !r.Enabled || !serverAllowed(r, ev.ServerID) || !r.Conditions.match(ev) {
			continue
		}
		if maintenance {
			s.logDecision(ctx, r, nil, ev, StatusSuppressed, "maintenance", false)
			continue
		}
		s.fire(ctx, r, ev)
		if ev.Trigger == TrigServerOffline && r.Escalation != nil {
			k := escKey{r.ID, ev.ServerID}
			if _, pending := s.st.escalations[k]; !pending {
				p := &pendingEscalation{due: ev.At.Add(time.Duration(r.Escalation.AfterMinutes) * time.Minute), ev: ev}
				s.st.escalations[k] = p
				s.putEscalation(k, p)
			}
		}
	}
}

// fire applies deduplication and the cooldown, then dispatches to the
// rule's channels.
func (s *Service) fire(ctx context.Context, r *Rule, ev *Event) {
	now := s.now()
	dk := fmt.Sprintf("%d|%s", r.ID, ev.Occurrence)
	if t, ok := s.st.seen[dk]; ok && now.Sub(t) < dedupWindow {
		s.logDecision(ctx, r, nil, ev, StatusSuppressed, "duplicate", false)
		return
	}
	s.st.seen[dk] = now
	s.putSeen(dk)
	ck := fmt.Sprintf("%d|%s", r.ID, ev.Key)
	cd := time.Duration(r.CooldownSeconds) * time.Second
	if cd > 0 {
		if last, ok := s.st.cooldown[ck]; ok && now.Sub(last) < cd {
			s.logDecision(ctx, r, nil, ev, StatusSuppressed, "cooldown", false)
			return
		}
	}
	if s.dispatch(ctx, r, ev, r.ChannelIDs, false) > 0 && cd > 0 {
		s.st.cooldown[ck] = now
		s.putCooldown(ck)
	}
}

// checkEscalations sends due escalations for servers that are still
// offline. Each escalation fires at most once per outage.
//
// Escalations restored after a restart fire on the first check after their
// due time once a poll after the restart found the server still offline.
func (s *Service) checkEscalations(ctx context.Context) {
	defer s.flushState(ctx)
	now := s.now()
	cfg := s.cfg.Load()
	for k, p := range s.st.escalations {
		if now.Before(p.due) || (p.restored && !s.st.polled[k.server]) {
			continue
		}
		delete(s.st.escalations, k)
		s.delEscalation(k)
		r := cfg.byID[k.rule]
		if r == nil || !r.Enabled || r.Escalation == nil || s.st.status[k.server] != "offline" {
			continue
		}
		if s.inMaintenance(p.ev, now) {
			esc := *p.ev
			esc.Escalation = true
			s.logDecision(ctx, r, nil, &esc, StatusSuppressed, "maintenance", true)
			continue
		}
		ev := *p.ev
		ev.Escalation = true
		ev.Occurrence += ":escalation"
		ev.Fields = merge(p.ev.Fields, nil)
		if since, ok := s.st.offlineSince[k.server]; ok {
			ev.Fields["OfflineFor"] = humanDuration(now.Sub(since))
		}
		ev.At = now.UTC()
		s.dispatch(ctx, r, &ev, r.Escalation.ChannelIDs, true)
	}
}

// dispatch creates one delivery per channel, applying quiet hours. It
// returns the number of deliveries queued.
func (s *Service) dispatch(ctx context.Context, r *Rule, ev *Event, channelIDs []int64, escalation bool) int {
	cfg := s.cfg.Load()
	now := s.now()
	n := 0
	for _, id := range channelIDs {
		ch := cfg.channels[id]
		if ch == nil {
			continue
		}
		switch {
		case !ch.enabled:
			s.logDecision(ctx, r, ch, ev, StatusSuppressed, "channel_disabled", escalation)
			continue
		case !r.BypassQuietHours && ch.quiet.active(now):
			s.logDecision(ctx, r, ch, ev, StatusSuppressed, "quiet_hours", escalation)
			continue
		}
		if !s.acquire() {
			s.logDecision(ctx, r, ch, ev, StatusDropped, "queue_full", escalation)
			s.log.Warn("notification queue full; dropping delivery", "rule_id", r.ID, "channel_id", ch.id)
			continue
		}
		did := s.logDecision(ctx, r, ch, ev, StatusQueued, "", escalation)
		s.queue <- &job{deliveryID: did, ruleID: r.ID, channelID: ch.id, ev: ev, tpl: r.Template}
		n++
	}
	return n
}

func (s *Service) acquire() bool {
	for {
		cur := s.inflight.Load()
		if cur >= int64(s.opts.QueueSize) {
			return false
		}
		if s.inflight.CompareAndSwap(cur, cur+1) {
			return true
		}
	}
}

// logDecision writes a delivery log row and returns its id.
func (s *Service) logDecision(ctx context.Context, r *Rule, ch *cchannel, ev *Event, status, reason string, escalation bool) int64 {
	d := &Delivery{Trigger: string(ev.Trigger), DedupKey: ev.Key, Status: status, Reason: reason, Escalation: escalation,
		Title: render(Template{}, ev, nil, false).Title, Test: ev.Test}
	if r != nil && r.ID > 0 {
		d.RuleID = &r.ID
	}
	if ch != nil {
		d.ChannelID, d.ChannelName, d.ChannelKind = &ch.id, ch.name, string(ch.kind)
	}
	if ev.ServerID > 0 {
		d.ServerID = &ev.ServerID
	}
	id, err := s.Store.insertDelivery(dbctx(ctx), d, s.now().UnixMilli())
	if err != nil {
		s.log.Warn("write notification log", "err", err)
	}
	return id
}

// dbctx keeps final bookkeeping writes working while shutting down.
func dbctx(ctx context.Context) context.Context {
	if ctx.Err() != nil {
		return context.WithoutCancel(ctx)
	}
	return ctx
}

// ---------------------------------------------------------------- delivery

func (s *Service) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-s.queue:
			s.run(ctx, j)
		}
	}
}

// finish records a final state and frees the job's queue slot.
func (s *Service) finish(j *job, status, reason, lastErr string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Store.updateDelivery(ctx, j.deliveryID, status, reason, j.attempt, lastErr, "", s.now().UnixMilli()); err != nil {
		s.log.Warn("update notification log", "err", err)
	}
	s.inflight.Add(-1)
}

func (s *Service) run(ctx context.Context, j *job) {
	j.attempt++
	r, err := s.deliver(ctx, j.channelID, j.ruleID, j.ev, j.tpl)
	title, note := "", ""
	if r != nil {
		title = r.Title
		note = strings.Join(r.Notes, "; ")
	}
	now := s.now()
	if err == nil {
		_ = s.Store.updateDelivery(dbctx(ctx), j.deliveryID, StatusSent, "", j.attempt, note, title, now.UnixMilli())
		s.inflight.Add(-1)
		return
	}
	if ctx.Err() != nil {
		_ = s.Store.updateDelivery(dbctx(ctx), j.deliveryID, StatusDropped, "shutdown", j.attempt, err.Error(), title, now.UnixMilli())
		s.inflight.Add(-1)
		return
	}
	var de *deliveryError
	retryable := errors.As(err, &de) && de.retryable
	if retryable && j.attempt < s.opts.MaxAttempts {
		var after time.Duration
		if de.retryAfter > s.opts.MaxRetryAfter {
			_ = s.Store.updateDelivery(dbctx(ctx), j.deliveryID, StatusFailed, "rate_limited", j.attempt,
				err.Error()+fmt.Sprintf(" (asked to wait %s, longer than the %s limit)", de.retryAfter.Round(time.Second), s.opts.MaxRetryAfter), title, now.UnixMilli())
			s.inflight.Add(-1)
			return
		}
		after = s.backoff(j.attempt, de.retryAfter)
		j.due = now.Add(after)
		_ = s.Store.updateDelivery(dbctx(ctx), j.deliveryID, StatusRetrying, "", j.attempt, err.Error(), title, now.UnixMilli())
		s.retryc <- j // never blocks: capacity equals the in-flight limit
		return
	}
	_ = s.Store.updateDelivery(dbctx(ctx), j.deliveryID, StatusFailed, "", j.attempt, err.Error(), title, now.UnixMilli())
	s.inflight.Add(-1)
}

// backoff is exponential with full jitter in [d/2, d], capped, and never
// shorter than a server-requested Retry-After.
func (s *Service) backoff(attempt int, retryAfter time.Duration) time.Duration {
	d := s.opts.BackoffBase
	for i := 1; i < attempt && d < s.opts.BackoffMax; i++ {
		d *= 2
	}
	if d > s.opts.BackoffMax {
		d = s.opts.BackoffMax
	}
	d = d/2 + time.Duration(rand.Int64N(int64(d/2)+1))
	if retryAfter > d {
		d = retryAfter
	}
	return d
}

// deliver renders and sends one notification. Errors never contain secrets.
func (s *Service) deliver(ctx context.Context, channelID, ruleID int64, ev *Event, tpl Template) (*Rendered, error) {
	ch, drv, sec, err := s.Store.channelDriver(ctx, channelID)
	if err != nil {
		if errors.Is(err, ErrChannelNotFound) {
			return nil, permanentf("the channel was deleted")
		}
		return nil, permanentf("load channel: %v", err)
	}
	r := render(tpl, ev, drv.escape, drv.discord())
	if ch.Kind == KindInApp {
		n, err := s.Store.insertInApp(dbctx(ctx), ruleID, channelID, r, s.now().UnixMilli())
		if err != nil {
			return r, retryablef(0, "store in-app notification: %v", err)
		}
		var sid int64
		if n.ServerID != nil {
			sid = *n.ServerID
		}
		s.hub.Publish(events.Event{Topic: events.TopicNotification, ServerID: sid, Data: n})
		return r, nil
	}
	sctx, cancel := context.WithTimeout(ctx, s.opts.SendTimeout)
	defer cancel()
	err = s.send(sctx, drv, r)
	if err == nil {
		return r, nil
	}
	var de *deliveryError
	if errors.As(err, &de) {
		return r, &deliveryError{msg: redact(de.msg, sec), retryable: de.retryable, retryAfter: de.retryAfter}
	}
	return r, permanentf("%s", redact(stripURL(err).Error(), sec))
}

// scheduler holds jobs waiting for a retry and re-queues them when due.
func (s *Service) scheduler(ctx context.Context) {
	h := &jobHeap{}
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	reset := func() {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		if h.Len() > 0 {
			d := (*h)[0].due.Sub(s.now())
			if d < 0 {
				d = 0
			}
			timer.Reset(d)
		}
	}
	for {
		select {
		case <-ctx.Done():
			for h.Len() > 0 {
				s.finish(heap.Pop(h).(*job), StatusDropped, "shutdown", "")
			}
			return
		case j := <-s.retryc:
			heap.Push(h, j)
			reset()
		case <-timer.C:
			now := s.now()
			for h.Len() > 0 && !(*h)[0].due.After(now) {
				s.queue <- heap.Pop(h).(*job) // never blocks: capacity equals the in-flight limit
			}
			reset()
		}
	}
}

type jobHeap []*job

func (h jobHeap) Len() int           { return len(h) }
func (h jobHeap) Less(i, j int) bool { return h[i].due.Before(h[j].due) }
func (h jobHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *jobHeap) Push(x any)        { *h = append(*h, x.(*job)) }
func (h *jobHeap) Pop() any {
	old := *h
	n := len(old)
	x := old[n-1]
	*h = old[:n-1]
	return x
}

// ---------------------------------------------------------------- preview and test

// PreviewInput selects what to render.
type PreviewInput struct {
	Trigger   Trigger         `json:"trigger"`
	Template  Template        `json:"template"`
	Kind      Kind            `json:"kind"`       // channel format to preview
	ChannelID int64           `json:"channel_id"` // or a stored channel (its non-secret settings are used)
	Config    json.RawMessage `json:"config"`     // optional non-secret settings, e.g. Telegram parse_mode
}

// Preview is a rendered sample.
type Preview struct {
	Sample   bool     `json:"sample"`
	Notice   string   `json:"notice"`
	Trigger  Trigger  `json:"trigger"`
	Kind     Kind     `json:"kind"`
	Title    string   `json:"title"`
	Body     string   `json:"body"`
	Severity string   `json:"severity"`
	Payload  any      `json:"payload"`
	Notes    []string `json:"notes"`
}

// Preview renders a template against a sample event. It never uses real
// data and never sends anything.
func (s *Service) Preview(ctx context.Context, in PreviewInput) (*Preview, error) {
	if _, ok := lookupTrigger(in.Trigger); !ok {
		return nil, invalid("unknown or unavailable trigger %q", in.Trigger)
	}
	if err := in.Template.Validate(in.Trigger); err != nil {
		return nil, invalid("template: %v", err)
	}
	kind, cfg := in.Kind, in.Config
	if in.ChannelID > 0 {
		ch, err := s.Store.GetChannel(ctx, in.ChannelID)
		if err != nil {
			return nil, err
		}
		kind, cfg = ch.Kind, ch.Config
	}
	if kind == "" {
		kind = KindWebhook
	}
	drv, err := newDriver(kind, cfg, nil)
	if err != nil {
		return nil, invalid("%v", err)
	}
	ev := sampleEvent(in.Trigger, s.now())
	r := render(in.Template, ev, drv.escape, drv.discord())
	notes := r.Notes
	if notes == nil {
		notes = []string{}
	}
	return &Preview{Sample: true, Notice: "Rendered against sample data; nothing was sent.", Trigger: in.Trigger, Kind: kind,
		Title: r.Title, Body: r.Body, Severity: r.Severity, Payload: drv.payload(r), Notes: notes}, nil
}

// TestInput optionally renders a trigger's template instead of the generic
// test message.
type TestInput struct {
	Trigger  Trigger   `json:"trigger"`
	Template *Template `json:"template"`
}

// TestResult is the outcome of a test message.
type TestResult struct {
	OK         bool     `json:"ok"`
	Error      string   `json:"error,omitempty"`
	DeliveryID int64    `json:"delivery_id"`
	Title      string   `json:"title"`
	Notes      []string `json:"notes"`
}

// SendTest sends a labelled test message to a channel immediately (one
// attempt, no retries) and records it in the delivery log.
func (s *Service) SendTest(ctx context.Context, channelID int64, in TestInput) (*TestResult, error) {
	ch, err := s.Store.GetChannel(ctx, channelID)
	if err != nil {
		return nil, err
	}
	var ev *Event
	tpl := Template{}
	if in.Trigger != "" {
		if _, ok := lookupTrigger(in.Trigger); !ok {
			return nil, invalid("unknown or unavailable trigger %q", in.Trigger)
		}
		if in.Template != nil {
			if err := in.Template.Validate(in.Trigger); err != nil {
				return nil, invalid("template: %v", err)
			}
			tpl = *in.Template
		}
		ev = sampleEvent(in.Trigger, s.now())
		ev.Test = true
	} else {
		ev = sampleEvent(trigTest, s.now())
		ev.ServerName = ""
		ev.Provider = ""
		ev.Fields["ChannelName"] = ch.Name
	}
	d := &Delivery{ChannelID: &ch.ID, ChannelName: ch.Name, ChannelKind: string(ch.Kind), Trigger: string(ev.Trigger), DedupKey: "test",
		Status: StatusQueued, Test: true}
	did, err := s.Store.insertDelivery(ctx, d, s.now().UnixMilli())
	if err != nil {
		return nil, err
	}
	r, sendErr := s.deliver(ctx, ch.ID, 0, ev, tpl)
	res := &TestResult{DeliveryID: did, Notes: []string{}}
	if r != nil {
		res.Title = r.Title
		if r.Notes != nil {
			res.Notes = r.Notes
		}
	}
	status, msg := StatusSent, strings.Join(res.Notes, "; ")
	if sendErr != nil {
		status, msg = StatusFailed, sendErr.Error()
		res.Error = msg
	} else {
		res.OK = true
	}
	_ = s.Store.updateDelivery(dbctx(ctx), did, status, "", 1, msg, res.Title, s.now().UnixMilli())
	return res, nil
}
