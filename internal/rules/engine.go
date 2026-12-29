package rules

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/alertstate"
	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/diagnostics"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/notify"
	"github.com/TaakoOfficial/waywatch/internal/people"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/servers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
)

// LiveSource is the session tracker.
type LiveSource interface {
	Snapshots() []*sessions.ServerSnapshot
	Provider(serverID int64) (providers.Provider, error)
	PollNow(serverID int64)
}

// ServerSource lists configured servers.
type ServerSource interface {
	List(ctx context.Context) ([]*servers.Server, error)
}

// Notifier delivers rule matches (implemented by notify.Service).
type Notifier interface {
	NotifyRule(n notify.RuleNotice) bool
}

// Authorizer resolves the account that authorized enforcement.
type Authorizer interface {
	AccountPrincipal(ctx context.Context, id int64) (*auth.Principal, error)
}

// Options bounds the engine. Zero values use the defaults.
type Options struct {
	EvalInterval  time.Duration // periodic evaluation for time-based conditions (default 15s)
	PruneInterval time.Duration // activity log row cap (default 1h)
	ActionTimeout time.Duration // per provider call (default 15s)
	ActionQueue   int           // pending enforcement jobs (default 64)
}

func (o *Options) defaults() {
	if o.EvalInterval <= 0 {
		o.EvalInterval = 15 * time.Second
	}
	if o.PruneInterval <= 0 {
		o.PruneInterval = time.Hour
	}
	if o.ActionTimeout <= 0 {
		o.ActionTimeout = 15 * time.Second
	}
	if o.ActionQueue <= 0 {
		o.ActionQueue = 64
	}
}

const (
	transcodeMemory   = 24 * time.Hour // longest repeated-transcoding window
	maxTranscodedKeys = 20000
	recentMemory      = 7 * 24 * time.Hour // longest sharing-detection window
	personRefresh     = time.Minute
)

// Engine evaluates rules against live data and runs their actions. One
// goroutine owns all evaluation state; provider calls run on a separate
// worker so a slow media server never delays evaluation or the event hub.
type Engine struct {
	Store    *Store
	db       *database.DB
	hub      *events.Hub
	live     LiveSource
	servers  ServerSource
	notifier Notifier
	authz    Authorizer
	log      *slog.Logger
	opts     Options
	now      func() time.Time

	rules    atomic.Pointer[[]*Rule]
	settings atomic.Pointer[Settings]
	reloadMu sync.Mutex

	jobs chan *actionJob
	wg   sync.WaitGroup

	// Owned by the loop goroutine (or by tests driving the engine directly).
	snaps      map[int64]*sessions.ServerSnapshot
	srv        map[int64]*ServerState
	transcoded map[string]Session
	recent     map[string]Session // every play seen recently, for window conditions
	persons    map[string]Person
	personsAt  time.Time
	devSeen    map[string]time.Time // "<server id>:<device id>" -> first seen, recent devices only
	devSeenAt  time.Time
	eps        *tracker
	hosts      map[int64]*HostState
	probes     map[int64]*ProbeState
	infraAt    time.Time
	attempts   map[int][]Attempts // see World.Attempts
	attemptsAt time.Time

	addresses   map[int][]people.AddressUse // see World.Addresses
	addressesAt time.Time

	infra InfraSource // set by UseInfra before Start

	state  *alertstate.Store // persistent cooldowns and episodes (persist.go)
	batch  alertstate.Batch
	cdn    map[int64]*diagnostics.ComparisonEvent // newest comparison per endpoint group
	cdnAt  time.Time
	cdnSrc CDNSource // set by UseCDN before Start
}

// New creates an engine. Call Start to run it.
func New(db *database.DB, hub *events.Hub, live LiveSource, srv ServerSource, n Notifier, authz Authorizer, log *slog.Logger, opts Options) *Engine {
	opts.defaults()
	e := &Engine{Store: NewStore(db), db: db, hub: hub, live: live, servers: srv, notifier: n, authz: authz, log: log, opts: opts,
		now: time.Now, jobs: make(chan *actionJob, opts.ActionQueue), snaps: map[int64]*sessions.ServerSnapshot{},
		srv: map[int64]*ServerState{}, transcoded: map[string]Session{}, recent: map[string]Session{}, eps: newTracker(),
		hosts: map[int64]*HostState{}, probes: map[int64]*ProbeState{}, state: alertstate.New(db, alertstate.Rules)}
	e.eps.batch = &e.batch
	empty := []*Rule{}
	e.rules.Store(&empty)
	e.settings.Store(&Settings{})
	return e
}

// Reload re-reads rules and settings. Call it after every change.
func (e *Engine) Reload(ctx context.Context) error {
	e.reloadMu.Lock()
	defer e.reloadMu.Unlock()
	list, err := e.Store.List(ctx)
	if err != nil {
		return err
	}
	st, err := e.Store.Settings(ctx)
	if err != nil {
		return err
	}
	e.rules.Store(&list)
	e.settings.Store(&st)
	return nil
}

// Settings returns the current global enforcement switches.
func (e *Engine) Settings() Settings { return *e.settings.Load() }

// Start loads the configuration and runs the evaluation loop and the action
// worker until ctx ends. Call Wait afterwards.
func (e *Engine) Start(ctx context.Context) error {
	if err := e.Reload(ctx); err != nil {
		return err
	}
	if err := e.restoreState(ctx); err != nil {
		return err
	}
	e.refreshServers(ctx)
	if err := e.seedTranscoded(ctx); err != nil {
		e.log.Warn("rules: cannot load recent transcodes", "err", err)
	}
	if err := e.seedRecent(ctx); err != nil {
		e.log.Warn("rules: cannot load recent plays", "err", err)
	}
	sub := e.hub.Subscribe(256, func(ev events.Event) bool {
		switch ev.Topic {
		case events.TopicSessions, events.TopicServerStatus, events.TopicServerChange,
			events.TopicAgentMetrics, events.TopicAgentStatus, events.TopicProbeStatus, events.TopicCDNComparison:
			return true
		}
		return false
	})
	e.wg.Add(2)
	go func() {
		defer e.wg.Done()
		defer sub.Close()
		e.loop(ctx, sub)
	}()
	go func() {
		defer e.wg.Done()
		e.worker(ctx)
	}()
	return nil
}

// Wait blocks until the engine has stopped.
func (e *Engine) Wait() { e.wg.Wait() }

func (e *Engine) loop(ctx context.Context, sub *events.Subscription) {
	tick := time.NewTicker(e.opts.EvalInterval)
	defer tick.Stop()
	prune := time.NewTicker(e.opts.PruneInterval)
	defer prune.Stop()
	defer e.checkpointState(context.WithoutCancel(ctx))
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-sub.C:
			if !ok {
				return
			}
			e.handle(ctx, ev)
		case <-tick.C:
			e.refreshServers(ctx)
			e.evaluate(ctx, e.now())
		case <-prune.C:
			if err := e.Store.prune(ctx); err != nil && ctx.Err() == nil {
				e.log.Warn("rules: prune activity log", "err", err)
			}
			e.pruneState(ctx)
		}
	}
}

func (e *Engine) handle(ctx context.Context, ev events.Event) {
	switch ev.Topic {
	case events.TopicSessions:
		snap, ok := ev.Data.(*sessions.ServerSnapshot)
		if !ok {
			return
		}
		e.snaps[snap.ServerID] = snap
		e.observeStatus(snap.ServerID, snap.Status, ev.At)
		e.observeTranscodes(snap, ev.At)
		e.observeRecent(snap, ev.At)
		e.evaluate(ctx, e.now())
	case events.TopicServerStatus:
		data, _ := ev.Data.(map[string]any)
		status, _ := data["status"].(string)
		e.observeStatus(ev.ServerID, status, ev.At)
	case events.TopicServerChange:
		e.refreshServers(ctx)
	case events.TopicAgentMetrics, events.TopicAgentStatus, events.TopicProbeStatus:
		// Evaluated on the next tick; nothing here touches the database.
		e.observeInfra(ev)
	case events.TopicCDNComparison:
		e.observeCDN(ev)
	}
}

func (e *Engine) observeStatus(id int64, status string, at time.Time) {
	st := e.srv[id]
	if st == nil || status == "" || (status == "degraded" && st.Status == "offline") {
		// One failed poll after a restart of Waywatch reports "degraded":
		// only a successful poll ends an outage.
		return
	}
	if status == "offline" && st.Status != "offline" {
		st.OfflineSince = at
	}
	if status != "offline" {
		st.OfflineSince = time.Time{}
	}
	st.Status = status
}

// observeRecent remembers every live session (once) for conditions that
// look back over a window. A later snapshot may fill in an address or
// device the first one lacked.
func (e *Engine) observeRecent(snap *sessions.ServerSnapshot, at time.Time) {
	for _, ls := range snap.Sessions {
		s := FromLive(ls)
		k := s.key()
		if old, seen := e.recent[k]; seen {
			if old.Address == "" && s.Address != "" {
				old.Address = s.Address
			}
			if old.DeviceID == "" && old.DeviceName == "" {
				old.DeviceID, old.DeviceName = s.DeviceID, s.DeviceName
			}
			e.recent[k] = old
			continue
		}
		if s.StartedAt.IsZero() {
			s.StartedAt = at
		}
		e.recent[k] = s
	}
}

func (e *Engine) observeTranscodes(snap *sessions.ServerSnapshot, at time.Time) {
	for _, ls := range snap.Sessions {
		if ls.Method != providers.MethodTranscode {
			continue
		}
		s := FromLive(ls)
		k := s.key()
		if _, seen := e.transcoded[k]; seen {
			continue
		}
		if s.StartedAt.IsZero() {
			s.StartedAt = at
		}
		e.transcoded[k] = s
	}
}

// buildServerStates converts configured servers (enabled ones only).
func buildServerStates(list []*servers.Server, prev map[int64]*ServerState) map[int64]*ServerState {
	out := make(map[int64]*ServerState, len(list))
	for _, sv := range list {
		if !sv.Enabled {
			continue
		}
		st := &ServerState{ID: sv.ID, Name: sv.Name, Provider: string(sv.Provider), Status: sv.Status, Caps: sv.Capabilities}
		var was *ServerState
		if prev != nil {
			was = prev[sv.ID]
		}
		if sv.Status == "degraded" && was != nil && was.Status == "offline" {
			st.Status = "offline" // the outage continues until a successful poll
		}
		if st.Status == "offline" {
			switch {
			case was != nil && was.Status == "offline" && !was.OfflineSince.IsZero():
				st.OfflineSince = was.OfflineSince
			case sv.StatusChangedAt != nil:
				st.OfflineSince = time.UnixMilli(*sv.StatusChangedAt)
			}
		}
		out[sv.ID] = st
	}
	return out
}

func (e *Engine) refreshServers(ctx context.Context) {
	list, err := e.servers.List(ctx)
	if err != nil {
		if ctx.Err() == nil {
			e.log.Warn("rules: list servers", "err", err)
		}
		return
	}
	e.srv = buildServerStates(list, e.srv)
	for id := range e.snaps {
		if e.srv[id] == nil {
			delete(e.snaps, id)
		}
	}
}

func (e *Engine) usesLinked() bool {
	for _, r := range *e.rules.Load() {
		if r.Enabled && r.Params.Bool("across_linked") {
			return true
		}
	}
	return false
}

func (e *Engine) refreshPersons(ctx context.Context, now time.Time) {
	if !e.usesLinked() {
		e.persons = nil
		return
	}
	if e.persons != nil && now.Sub(e.personsAt) < personRefresh {
		return
	}
	p, err := loadPersons(ctx, e.db)
	if err != nil {
		if ctx.Err() == nil {
			e.log.Warn("rules: load linked accounts", "err", err)
		}
		return
	}
	e.persons, e.personsAt = p, now
}

// loadPersons maps "<server id>:<remote user id>" to linked people.
func loadPersons(ctx context.Context, db *database.DB) (map[string]Person, error) {
	rows, err := db.R.QueryContext(ctx, `SELECT u.server_id,u.remote_id,p.id,p.display_name FROM media_users u JOIN people p ON p.id=u.person_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Person{}
	for rows.Next() {
		var sid int64
		var remote string
		var p Person
		if err := rows.Scan(&sid, &remote, &p.ID, &p.Name); err != nil {
			return nil, err
		}
		out[fmt.Sprintf("%d:%s", sid, remote)] = p
	}
	return out, rows.Err()
}

// liveWorld builds the evaluation input from the latest snapshots.
func liveWorld(now time.Time, snaps []*sessions.ServerSnapshot, srv map[int64]*ServerState, transcoded []Session, persons map[string]Person) *World {
	w := &World{Now: now, Servers: srv, Transcoded: transcoded, Persons: persons}
	for _, snap := range snaps {
		if srv[snap.ServerID] == nil {
			continue
		}
		for _, ls := range snap.Sessions {
			w.Sessions = append(w.Sessions, FromLive(ls))
		}
	}
	return w
}

// recentList returns the remembered plays newer than recentMemory, pruning
// the rest. Capped at maxTranscodedKeys (newest kept). When want is false
// it only prunes and returns nil.
func (e *Engine) recentList(now time.Time, want bool) []Session {
	cutoff := now.Add(-recentMemory)
	var out []Session
	if want {
		out = make([]Session, 0, len(e.recent))
	}
	for k, s := range e.recent {
		if s.StartedAt.Before(cutoff) {
			delete(e.recent, k)
			continue
		}
		if want {
			out = append(out, s)
		}
	}
	if !want {
		return nil
	}
	if len(out) > maxTranscodedKeys {
		sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
		out = out[:maxTranscodedKeys]
		clear(e.recent)
		for _, s := range out {
			e.recent[s.key()] = s
		}
	}
	return out
}

func usesRecent(rules []*Rule) bool {
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		if def, ok := Lookup(r.Condition); ok && def.Available && def.Recent {
			return true
		}
	}
	return false
}

func (e *Engine) world(now time.Time) *World {
	cutoff := now.Add(-transcodeMemory)
	tc := make([]Session, 0, len(e.transcoded))
	for k, s := range e.transcoded {
		if s.StartedAt.Before(cutoff) {
			delete(e.transcoded, k)
			continue
		}
		tc = append(tc, s)
	}
	if len(e.transcoded) > maxTranscodedKeys {
		sort.Slice(tc, func(i, j int) bool { return tc[i].StartedAt.After(tc[j].StartedAt) })
		tc = tc[:maxTranscodedKeys]
		clear(e.transcoded)
		for _, s := range tc {
			e.transcoded[s.key()] = s
		}
	}
	snaps := make([]*sessions.ServerSnapshot, 0, len(e.snaps))
	ids := make([]int64, 0, len(e.snaps))
	for id := range e.snaps {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		snaps = append(snaps, e.snaps[id])
	}
	w := liveWorld(now, snaps, e.srv, tc, e.persons)
	w.Hosts, w.Probes, w.CDN, w.Attempts, w.Addresses = e.hosts, e.probes, e.cdn, e.attempts, e.addresses
	return w
}

// evaluate runs every enabled rule once.
func (e *Engine) evaluate(ctx context.Context, now time.Time) {
	rules := *e.rules.Load()
	if len(rules) == 0 {
		e.recentList(now, false)
		return
	}
	e.refreshPersons(ctx, now)
	e.refreshDevices(ctx, now, rules)
	e.refreshInfra(ctx, now)
	e.refreshCDN(ctx, now)
	e.refreshAttempts(ctx, now, rules)
	e.refreshAddresses(ctx, now, rules)
	w := e.world(now)
	w.applyDeviceFirstSeen(e.devSeen)
	w.Recent = e.recentList(now, usesRecent(rules))
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		def, ok := Lookup(r.Condition)
		if !ok || !def.Available {
			continue
		}
		for _, f := range e.eps.step(r, def.Evaluate(r, w), now) {
			e.act(ctx, r, def, f, w)
		}
	}
	e.eps.retain(rules, now)
	e.flushState(ctx)
}

// authorityFor resolves the account that enabled enforcement for r.
func (e *Engine) authorityFor(ctx context.Context, r *Rule) (*auth.Principal, string) {
	if !r.Enforce {
		return nil, ""
	}
	if r.EnforceAccountID == nil {
		return nil, "the account that enabled enforcement was deleted; save the rule again to re-enable it"
	}
	p, err := e.authz.AccountPrincipal(ctx, *r.EnforceAccountID)
	switch {
	case errors.Is(err, auth.ErrDisabled):
		return nil, "the account that enabled enforcement is disabled"
	case errors.Is(err, sql.ErrNoRows):
		return nil, "the account that enabled enforcement was deleted; save the rule again to re-enable it"
	case err != nil:
		return nil, "the account that enabled enforcement could not be checked"
	}
	return p, ""
}

func nz(id int64) *int64 {
	if id == 0 {
		return nil
	}
	return &id
}

// act logs a firing and runs (or, in dry-run mode, describes) its actions.
func (e *Engine) act(ctx context.Context, r *Rule, def *ConditionDef, f Firing, w *World) {
	ctx = dbctx(ctx)
	id := r.ID
	entry := &LogEntry{TS: f.At.UnixMilli(), RuleID: &id, RuleName: r.Name, Condition: r.Condition, ServerID: nz(f.ServerID),
		SubjectKey: f.SubjectKey, Subject: f.Subject, Summary: f.Summary,
		Details: LogDetails{Value: f.Value, Threshold: f.Threshold, Unit: f.Unit, HeldSeconds: int(f.HeldFor.Seconds()), Sessions: f.Sessions},
		Actions: []ActionResult{}}
	if f.Decision == DecCooldown {
		entry.Status = StatusCooldown
		entry.Summary += fmt.Sprintf(" No action: within the %s cooldown.", minutes(time.Duration(r.CooldownSeconds)*time.Second))
		if _, err := e.Store.insertLog(ctx, entry); err != nil {
			e.log.Warn("rules: write activity log", "err", err)
		}
		return
	}
	g := gate{settings: e.Settings(), servers: w.Servers}
	g.authority, g.authorityErr = e.authorityFor(ctx, r)
	p := plan(r, def, f.Match, g, r.DryRun)
	entry.Status = StatusTriggered
	if r.DryRun {
		entry.Status = StatusDryRun
	}
	entry.Actions = results(p)
	logID, err := e.Store.insertLog(ctx, entry)
	if err != nil {
		e.log.Warn("rules: write activity log", "err", err)
	}
	if r.DryRun {
		return
	}
	changed := false
	job := &actionJob{eventID: logID, ruleID: r.ID, ruleName: r.Name, match: f.Match, results: entry.Actions,
		authorityID: r.EnforceAccountID, rule: r}
	for i := range p {
		if p[i].Status != ResQueued {
			continue
		}
		if p[i].Kind == ActNotify {
			n := notify.RuleNotice{RuleID: r.ID, RuleName: r.Name, Condition: string(r.Condition), ConditionName: def.Name,
				ServerID: f.ServerID, Subject: f.Subject, SubjectKey: f.SubjectKey, Summary: f.Summary, Value: f.Value,
				Threshold: f.Threshold, Unit: f.Unit, Sessions: noticeSessions(f.Sessions), Actions: describe(entry.Actions, ActNotify),
				ChannelIDs: p[i].action.ChannelIDs, BypassQuietHours: p[i].action.BypassQuietHours, At: f.At, EventID: logID}
			if e.notifier != nil && e.notifier.NotifyRule(n) {
				entry.Actions[i].Status = ResDone
				entry.Actions[i].Reason = "handed to the notification engine; see the notification delivery log"
			} else {
				entry.Actions[i].Status, entry.Actions[i].Reason = ResFailed, "the notification engine is busy; the notice was dropped"
			}
			changed = true
			continue
		}
		job.pending = append(job.pending, pendingAction{index: i, action: p[i].action})
	}
	if len(job.pending) > 0 {
		select {
		case e.jobs <- job:
		default:
			for _, pa := range job.pending {
				entry.Actions[pa.index].Status, entry.Actions[pa.index].Reason = ResSkipped, "too many enforcement actions are pending; this one was not run"
			}
			changed = true
			job.pending = nil
		}
	}
	if changed && logID > 0 && len(job.pending) == 0 {
		if err := e.Store.updateLogActions(ctx, logID, entry.Actions); err != nil {
			e.log.Warn("rules: update activity log", "err", err)
		}
	}
}

func noticeSessions(list []Session) []notify.RuleNoticeSession {
	out := make([]notify.RuleNoticeSession, 0, len(list))
	for _, s := range list {
		out = append(out, notify.RuleNoticeSession{User: s.UserName, Title: s.Title, Client: s.Client, Device: s.DeviceName, Method: s.Method, Server: s.ServerName})
	}
	return out
}

// dbctx keeps bookkeeping writes working while shutting down.
func dbctx(ctx context.Context) context.Context {
	if ctx.Err() != nil {
		return context.WithoutCancel(ctx)
	}
	return ctx
}

// ---------------------------------------------------------------- action worker

type pendingAction struct {
	index  int
	action Action
}

type actionJob struct {
	eventID     int64
	ruleID      int64
	ruleName    string
	rule        *Rule
	match       Match
	results     []ActionResult
	pending     []pendingAction
	authorityID *int64
}

func (e *Engine) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			// Never act after shutdown began; record what was left.
			for {
				select {
				case j := <-e.jobs:
					for _, pa := range j.pending {
						j.results[pa.index].Status, j.results[pa.index].Reason = ResSkipped, "Waywatch was shutting down"
					}
					_ = e.Store.updateLogActions(context.WithoutCancel(ctx), j.eventID, j.results)
				default:
					return
				}
			}
		case j := <-e.jobs:
			e.runJob(ctx, j)
		}
	}
}

// runJob performs enforcement actions. Every gate is checked again right
// before the provider is called, because settings or permissions may have
// changed since the rule fired.
func (e *Engine) runJob(ctx context.Context, j *actionJob) {
	authority, authErr := e.authorityFor(ctx, j.rule)
	settings := e.Settings()
	polled := map[int64]bool{}
	for _, pa := range j.pending {
		res := &j.results[pa.index]
		target := Session{ServerID: res.ServerID, SessionID: res.SessionID, ServerName: fmt.Sprintf("server %d", res.ServerID)}
		for _, t := range j.match.Targets {
			if t.ServerID == res.ServerID && t.SessionID == res.SessionID {
				target = t
			}
		}
		why := ""
		switch {
		case !settings.allows(res.Kind):
			why = "turned off globally before the action ran"
		case authority == nil:
			why = authErr
		case !authority.Can(requiredPermission(res.Kind)):
			why = fmt.Sprintf("%s no longer holds the %s permission", authority.Username, requiredPermission(res.Kind))
		case !authority.CanServer(res.ServerID):
			why = fmt.Sprintf("%s has no access to this server", authority.Username)
		}
		if why != "" {
			res.Status, res.Reason = ResSkipped, why
			continue
		}
		err := e.runOne(ctx, j, pa.action, target)
		details := map[string]any{"rule_id": j.ruleID, "rule_name": j.ruleName, "server_id": res.ServerID, "user": target.UserName,
			"title": target.Title, "authorized_by": authority.Username, "authorized_by_id": authority.AccountID, "log_id": j.eventID}
		if err != nil {
			res.Status, res.Reason = ResFailed, truncate(err.Error(), 300)
			details["error"] = res.Reason
		} else {
			res.Status, res.Reason = ResDone, ""
		}
		details["result"] = res.Status
		action := "rule.session.messaged"
		if res.Kind == ActStop {
			action = "rule.session.stopped"
			if err == nil {
				polled[res.ServerID] = true
			}
		}
		auth.Audit(dbctx(ctx), e.db, nil, "", action, res.SessionID, details)
	}
	if err := e.Store.updateLogActions(dbctx(ctx), j.eventID, j.results); err != nil {
		e.log.Warn("rules: update activity log", "err", err)
	}
	for id := range polled {
		e.live.PollNow(id)
	}
}

func (e *Engine) runOne(ctx context.Context, j *actionJob, a Action, t Session) error {
	prov, err := e.live.Provider(t.ServerID)
	if err != nil {
		return err
	}
	ctl, ok := prov.(providers.SessionController)
	if !ok {
		return errors.New("this server does not support the action")
	}
	cctx, cancel := context.WithTimeout(ctx, e.opts.ActionTimeout)
	defer cancel()
	switch a.Kind {
	case ActMessage:
		header := a.Header
		if header == "" {
			header = "Message from the server administrator"
		}
		return ctl.SendMessage(cctx, t.SessionID, fill(header, j.rule, j.match, t), fill(a.Text, j.rule, j.match, t), 10*time.Second)
	case ActStop:
		if a.Text != "" {
			// Best effort: show the reason before stopping.
			_ = ctl.SendMessage(cctx, t.SessionID, "Waywatch", fill(a.Text, j.rule, j.match, t), 10*time.Second)
		}
		return ctl.StopPlayback(cctx, t.SessionID)
	}
	return fmt.Errorf("unknown action %s", a.Kind)
}

// ---------------------------------------------------------------- history

const playCols = `p.id,p.server_id,p.remote_session_id,COALESCE(u.remote_id,''),p.user_name,COALESCE(d.remote_id,''),p.device_name,p.client,
	p.ip_address,p.item_type,p.library_remote_id,p.title,p.series_title,p.play_method,p.transcode_reasons,
	COALESCE(p.stream_bitrate,p.source_bitrate,0),p.started_at,COALESCE(p.stopped_at,p.last_seen_at),s.name,
	COALESCE(p.source_width,0),COALESCE(p.source_height,0),COALESCE(p.stream_width,0),COALESCE(p.stream_height,0),COALESCE(d.first_seen_at,0)`

const playFrom = ` FROM plays p JOIN servers s ON s.id=p.server_id LEFT JOIN media_users u ON u.id=p.media_user_id LEFT JOIN devices d ON d.id=p.device_id`

type histPlay struct {
	Session
	end time.Time
}

func scanPlays(rows *sql.Rows) ([]histPlay, error) {
	defer rows.Close()
	var out []histPlay
	for rows.Next() {
		var h histPlay
		var reasons, series string
		var start, end, devSeen int64
		if err := rows.Scan(&h.PlayID, &h.ServerID, &h.SessionID, &h.UserID, &h.UserName, &h.DeviceID, &h.DeviceName, &h.Client,
			&h.Address, &h.ItemType, &h.LibraryID, &h.Title, &series, &h.Method, &reasons, &h.BitrateBPS, &start, &end, &h.ServerName,
			&h.SourceWidth, &h.SourceHeight, &h.StreamWidth, &h.StreamHeight, &devSeen); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(reasons), &h.Reasons)
		h.Title = fullTitle(series, h.Title)
		h.State = "playing"
		h.StartedAt = time.UnixMilli(start)
		h.end = time.UnixMilli(end)
		if devSeen > 0 {
			h.DeviceFirstSeen = time.UnixMilli(devSeen)
		}
		if h.SessionID == "" {
			h.SessionID = fmt.Sprintf("play-%d", h.PlayID)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func recentTranscodes(ctx context.Context, db *database.DB, since time.Time) ([]Session, error) {
	return recentPlays(ctx, db, since, true)
}

// recentPlays lists plays started since the given time, newest first,
// optionally only transcoded ones.
func recentPlays(ctx context.Context, db *database.DB, since time.Time, transcodeOnly bool) ([]Session, error) {
	where := ""
	if transcodeOnly {
		where = "p.play_method='transcode' AND "
	}
	rows, err := db.R.QueryContext(ctx, `SELECT `+playCols+playFrom+` WHERE `+where+`p.started_at>=? ORDER BY p.started_at DESC LIMIT ?`,
		since.UnixMilli(), maxTranscodedKeys)
	if err != nil {
		return nil, err
	}
	list, err := scanPlays(rows)
	if err != nil {
		return nil, err
	}
	out := make([]Session, len(list))
	for i, h := range list {
		out[i] = h.Session
	}
	return out, nil
}

// seedTranscoded restores the repeated-transcoding memory after a restart.
func (e *Engine) seedTranscoded(ctx context.Context) error {
	list, err := recentTranscodes(ctx, e.db, e.now().Add(-transcodeMemory))
	if err != nil {
		return err
	}
	for _, s := range list {
		e.transcoded[s.key()] = s
	}
	return nil
}

// seedRecent restores the recent-plays memory after a restart.
func (e *Engine) seedRecent(ctx context.Context) error {
	list, err := recentPlays(ctx, e.db, e.now().Add(-recentMemory), false)
	if err != nil {
		return err
	}
	for _, s := range list {
		e.recent[s.key()] = s
	}
	return nil
}
