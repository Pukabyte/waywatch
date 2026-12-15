package rules

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/notify"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/retention"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
)

// ---------------------------------------------------------------- fakes

type fakeCtl struct {
	mu       sync.Mutex
	stopped  []string
	messages []string
	fail     error
}

func (f *fakeCtl) Kind() providers.Kind { return providers.KindJellyfin }
func (f *fakeCtl) Info(context.Context) (providers.ServerInfo, error) {
	return providers.ServerInfo{}, nil
}
func (f *fakeCtl) DetectCapabilities(context.Context) (providers.Capabilities, error) {
	return nil, nil
}
func (f *fakeCtl) Sessions(context.Context) ([]providers.Session, error) { return nil, nil }
func (f *fakeCtl) StopPlayback(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	f.stopped = append(f.stopped, id)
	return nil
}
func (f *fakeCtl) SendMessage(_ context.Context, id, header, text string, _ time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.messages = append(f.messages, id+"|"+header+"|"+text)
	return nil
}

type fakeLive struct {
	ctl    *fakeCtl
	snaps  []*sessions.ServerSnapshot
	polled []int64
}

func (l *fakeLive) Snapshots() []*sessions.ServerSnapshot { return l.snaps }
func (l *fakeLive) Provider(int64) (providers.Provider, error) {
	return l.ctl, nil
}
func (l *fakeLive) PollNow(id int64) { l.polled = append(l.polled, id) }

type fakeNotifier struct {
	notices []notify.RuleNotice
	full    bool
}

func (n *fakeNotifier) NotifyRule(x notify.RuleNotice) bool {
	if n.full {
		return false
	}
	n.notices = append(n.notices, x)
	return true
}

type harness struct {
	t        *testing.T
	ctx      context.Context
	db       *database.DB
	e        *Engine
	live     *fakeLive
	notifier *fakeNotifier
	auth     *auth.Service
	admin    *auth.Principal
	operator *auth.Principal
	enforcer *auth.Principal // rules.manage + stream permissions
	viewerID int64
	now      time.Time
}

const fullCaps = `{"sessions":{"support":"native"},"stop_playback":{"support":"native"},"send_message":{"support":"native"},"remote_address":{"support":"native"}}`

func newHarness(t *testing.T) *harness {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	box, _ := security.NewSecretBox(make([]byte, 32))
	for _, q := range []string{
		`INSERT INTO servers(id,name,provider,url,credential_enc,capabilities,status,created_at,updated_at) VALUES(1,'Home','jellyfin','http://192.0.2.1',x'00','` + fullCaps + `','online',0,0)`,
		`INSERT INTO servers(id,name,provider,url,credential_enc,capabilities,status,created_at,updated_at) VALUES(2,'Cabin','emby','http://192.0.2.2',x'00','{"sessions":{"support":"native"}}','online',0,0)`,
	} {
		if _, err := db.W.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	as := auth.NewService(db, box)
	adminID, err := as.CreateFirstAdmin(ctx, "root", "a-long-password-1")
	if err != nil {
		t.Fatal(err)
	}
	var opRole, viewRole int64
	_ = db.R.QueryRowContext(ctx, `SELECT id FROM roles WHERE name='operator'`).Scan(&opRole)
	_ = db.R.QueryRowContext(ctx, `SELECT id FROM roles WHERE name='viewer'`).Scan(&viewRole)
	opID, err := as.CreateAccount(ctx, "op", "a-long-password-2", opRole, nil)
	if err != nil {
		t.Fatal(err)
	}
	viewID, err := as.CreateAccount(ctx, "view", "a-long-password-3", viewRole, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := db.W.ExecContext(ctx, `INSERT INTO roles(name,permissions) VALUES('enforcer','["activity.view","rules.view","rules.manage","streams.message","streams.terminate"]')`)
	if err != nil {
		t.Fatal(err)
	}
	enfRole, _ := res.LastInsertId()
	enfID, err := as.CreateAccount(ctx, "enf", "a-long-password-4", enfRole, nil)
	if err != nil {
		t.Fatal(err)
	}
	enf, _ := as.AccountPrincipal(ctx, enfID)
	admin, _ := as.AccountPrincipal(ctx, adminID)
	op, _ := as.AccountPrincipal(ctx, opID)
	live := &fakeLive{ctl: &fakeCtl{}}
	n := &fakeNotifier{}
	e := New(db, events.NewHub(), live, servers.NewStore(db, box), n, as, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{})
	h := &harness{t: t, ctx: ctx, db: db, e: e, live: live, notifier: n, auth: as, admin: admin, operator: op, enforcer: enf, viewerID: viewID, now: t0}
	e.now = func() time.Time { return h.now }
	e.refreshServers(ctx)
	return h
}

func (h *harness) rule(in RuleInput, authority *auth.Principal) *Rule {
	h.t.Helper()
	if in.Name == "" {
		in.Name = "limit"
	}
	r, err := Normalize(in)
	if err != nil {
		h.t.Fatal(err)
	}
	if r.Enforce {
		if err := CheckAuthority(authority, r); err != nil {
			h.t.Fatal(err)
		}
		id := authority.AccountID
		r.EnforceAccountID = &id
	}
	id, err := h.e.Store.Create(h.ctx, r)
	if err != nil {
		h.t.Fatal(err)
	}
	if err := h.e.Reload(h.ctx); err != nil {
		h.t.Fatal(err)
	}
	r.ID = id
	return r
}

func (h *harness) settings(st Settings) {
	h.t.Helper()
	if err := h.e.Store.SaveSettings(h.ctx, st); err != nil {
		h.t.Fatal(err)
	}
	if err := h.e.Reload(h.ctx); err != nil {
		h.t.Fatal(err)
	}
}

func live(id, user string, startMin int) sessions.LiveSession {
	return sessions.LiveSession{Session: providers.Session{ID: id, UserID: "id-" + user, UserName: user, Client: "Web", DeviceName: "Dev " + id,
		Item: providers.MediaItem{ID: "item-" + id, Type: providers.ItemMovie, Title: "Film " + id}, State: providers.StatePlaying,
		Method: providers.MethodDirectPlay, Source: providers.StreamInfo{Bitrate: 8_000_000}},
		ServerID: 1, ServerName: "Home", Provider: "jellyfin", StartedAt: t0.Add(time.Duration(startMin) * time.Minute)}
}

// observe publishes a snapshot of server 1 to the engine synchronously.
func (h *harness) observe(list ...sessions.LiveSession) {
	if list == nil {
		list = []sessions.LiveSession{}
	}
	snap := &sessions.ServerSnapshot{ServerID: 1, ServerName: "Home", Provider: "jellyfin", Status: "online", ObservedAt: h.now, Sessions: list}
	h.e.handle(h.ctx, events.Event{Topic: events.TopicSessions, ServerID: 1, At: h.now, Data: snap})
}

func (h *harness) log() []LogEntry {
	h.t.Helper()
	l, err := h.e.Store.ListLog(h.ctx, LogFilter{})
	if err != nil {
		h.t.Fatal(err)
	}
	return l
}

// drain runs queued enforcement jobs synchronously.
func (h *harness) drain() int {
	n := 0
	for {
		select {
		case j := <-h.e.jobs:
			h.e.runJob(h.ctx, j)
			n++
		default:
			return n
		}
	}
}

func (h *harness) audits(action string) []string {
	rows, err := h.db.R.QueryContext(h.ctx, `SELECT details FROM audit_log WHERE action=? ORDER BY id`, action)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var d string
		_ = rows.Scan(&d)
		out = append(out, d)
	}
	return out
}

var stopAll = []Action{{Kind: ActNotify, ChannelIDs: []int64{7}}, {Kind: ActMessage, Header: "Limit", Text: "{user}: {count} of {limit}"}, {Kind: ActStop, Text: "Stopping"}}

func three() []sessions.LiveSession {
	return []sessions.LiveSession{live("a", "alice", 0), live("b", "alice", 1), live("c", "alice", 2)}
}

// ---------------------------------------------------------------- tests

func TestEngineDefaultRuleOnlyRecordsDryRun(t *testing.T) {
	h := newHarness(t)
	h.rule(RuleInput{Condition: CondConcurrentStreams, Actions: stopAll}, nil)
	h.observe(three()...)
	l := h.log()
	if len(l) != 1 || l[0].Status != StatusDryRun {
		t.Fatalf("log = %+v", l)
	}
	for _, a := range l[0].Actions {
		if a.Status == ResDone || a.Status == ResQueued {
			t.Fatalf("dry run executed %s", a.Kind)
		}
	}
	if len(h.notifier.notices) != 0 || h.drain() != 0 || len(h.live.ctl.stopped)+len(h.live.ctl.messages) != 0 {
		t.Fatal("dry-run rule acted")
	}
	if l[0].Details.Value != 3 || l[0].Details.Threshold != 2 || len(l[0].Details.Sessions) != 3 {
		t.Fatalf("details = %+v", l[0].Details)
	}
	// Same episode: nothing new.
	h.now = h.now.Add(time.Minute)
	h.observe(three()...)
	if len(h.log()) != 1 {
		t.Fatal("logged twice in one episode")
	}
}

func TestEngineNotify(t *testing.T) {
	h := newHarness(t)
	f := false
	r := h.rule(RuleInput{Condition: CondConcurrentStreams, DryRun: &f, Actions: []Action{{Kind: ActNotify, ChannelIDs: []int64{7, 8}, BypassQuietHours: true}}}, nil)
	h.observe(three()...)
	if len(h.notifier.notices) != 1 {
		t.Fatalf("notices = %d", len(h.notifier.notices))
	}
	n := h.notifier.notices[0]
	l := h.log()
	if n.RuleID != r.ID || n.EventID != l[0].ID || len(n.ChannelIDs) != 2 || !n.BypassQuietHours || n.Value != 3 || len(n.Sessions) != 3 {
		t.Fatalf("notice = %+v", n)
	}
	if l[0].Status != StatusTriggered || l[0].Actions[0].Status != ResDone {
		t.Fatalf("log = %+v", l[0])
	}
	// A full notification queue is recorded, not hidden.
	h.notifier.full = true
	h.observe()
	h.now = h.now.Add(20 * time.Minute) // past the default cooldown
	h.observe(three()...)
	if l := h.log(); l[0].Actions[0].Status != ResFailed {
		t.Fatalf("queue full not recorded: %+v", l[0].Actions)
	}
}

func TestEngineEnforcementGates(t *testing.T) {
	h := newHarness(t)
	f := false
	h.rule(RuleInput{Condition: CondConcurrentStreams, DryRun: &f, Enforce: true, CooldownSeconds: ptr(0), Actions: stopAll}, h.enforcer)

	// Opted in, but the global switches are off.
	h.observe(three()...)
	if h.drain() != 0 || len(h.live.ctl.stopped) != 0 {
		t.Fatal("acted with the global switches off")
	}
	if a := h.log()[0].Actions; a[1].Status != ResSkipped || !strings.Contains(a[1].Reason, "turned off globally") {
		t.Fatalf("actions = %+v", a)
	}

	// Switches on: the newest session beyond the limit is messaged and stopped.
	h.settings(Settings{AllowMessages: true, AllowStops: true})
	h.observe()
	h.observe(three()...)
	if n := h.drain(); n != 1 {
		t.Fatalf("jobs = %d", n)
	}
	if len(h.live.ctl.stopped) != 1 || h.live.ctl.stopped[0] != "c" {
		t.Fatalf("stopped = %v", h.live.ctl.stopped)
	}
	if len(h.live.ctl.messages) != 2 || h.live.ctl.messages[0] != "c|Limit|alice: 3 of 2" || h.live.ctl.messages[1] != "c|Waywatch|Stopping" {
		t.Fatalf("messages = %v", h.live.ctl.messages)
	}
	if len(h.live.polled) != 1 {
		t.Fatal("no poll after stopping")
	}
	l := h.log()[0]
	for _, a := range l.Actions {
		if a.Status != ResDone {
			t.Fatalf("action not done: %+v", a)
		}
	}
	stops := h.audits("rule.session.stopped")
	if len(stops) != 1 || !strings.Contains(stops[0], `"authorized_by":"enf"`) || !strings.Contains(stops[0], `"result":"done"`) {
		t.Fatalf("audit = %v", stops)
	}
	if len(h.audits("rule.session.messaged")) != 1 {
		t.Fatal("message not audited")
	}

	// Switches turned off after the rule fired but before the job ran.
	h.observe()
	h.observe(three()...)
	h.settings(Settings{})
	h.drain()
	if len(h.live.ctl.stopped) != 1 {
		t.Fatal("stopped after the switch was turned off")
	}
	if a := h.log()[0].Actions; a[2].Status != ResSkipped || !strings.Contains(a[2].Reason, "before the action ran") {
		t.Fatalf("actions = %+v", a)
	}

	// The authorizing account is disabled: nothing runs.
	h.settings(Settings{AllowMessages: true, AllowStops: true})
	if _, err := h.db.W.ExecContext(h.ctx, `UPDATE accounts SET disabled=1 WHERE id=?`, h.enforcer.AccountID); err != nil {
		t.Fatal(err)
	}
	h.observe()
	h.observe(three()...)
	h.drain()
	if len(h.live.ctl.stopped) != 1 {
		t.Fatal("acted for a disabled account")
	}
	if a := h.log()[0].Actions; !strings.Contains(a[2].Reason, "disabled") {
		t.Fatalf("actions = %+v", a)
	}
}

func TestEngineAuthorityLosesPermission(t *testing.T) {
	h := newHarness(t)
	f := false
	h.rule(RuleInput{Condition: CondConcurrentStreams, DryRun: &f, Enforce: true, Actions: []Action{{Kind: ActStop}}}, h.enforcer)
	h.settings(Settings{AllowStops: true})
	// The authorizing account's role loses streams.terminate.
	if _, err := h.db.W.ExecContext(h.ctx, `UPDATE roles SET permissions='["activity.view","rules.manage"]' WHERE name='enforcer'`); err != nil {
		t.Fatal(err)
	}
	h.observe(three()...)
	h.drain()
	if len(h.live.ctl.stopped) != 0 {
		t.Fatal("stopped without streams.terminate")
	}
	if a := h.log()[0].Actions[0]; a.Status != ResSkipped || !strings.Contains(a.Reason, "streams.terminate") {
		t.Fatalf("action = %+v", a)
	}
}

func TestEngineProviderFailureIsRecorded(t *testing.T) {
	h := newHarness(t)
	f := false
	h.rule(RuleInput{Condition: CondConcurrentStreams, DryRun: &f, Enforce: true, Actions: []Action{{Kind: ActStop}}}, h.admin)
	h.settings(Settings{AllowStops: true})
	h.live.ctl.fail = errors.New("HTTP 500")
	h.observe(three()...)
	h.drain()
	if a := h.log()[0].Actions[0]; a.Status != ResFailed || !strings.Contains(a.Reason, "HTTP 500") {
		t.Fatalf("action = %+v", a)
	}
	if au := h.audits("rule.session.stopped"); len(au) != 1 || !strings.Contains(au[0], `"result":"failed"`) {
		t.Fatalf("audit = %v", au)
	}
}

func TestEngineCooldownAndHold(t *testing.T) {
	h := newHarness(t)
	h.rule(RuleInput{Condition: CondConcurrentStreams, HoldSeconds: 60, CooldownSeconds: ptr(600), Actions: notifyAction}, nil)
	h.observe(three()...)
	if len(h.log()) != 0 {
		t.Fatal("fired before the hold time")
	}
	h.now = h.now.Add(61 * time.Second)
	h.e.evaluate(h.ctx, h.now) // the periodic tick
	if l := h.log(); len(l) != 1 || l[0].Details.HeldSeconds != 61 {
		t.Fatalf("log = %+v", l)
	}
	h.observe(live("a", "alice", 0))
	h.observe(three()...)
	h.now = h.now.Add(2 * time.Minute)
	h.e.evaluate(h.ctx, h.now)
	if l := h.log(); len(l) != 2 || l[0].Status != StatusCooldown {
		t.Fatalf("log = %+v", l)
	}
}

func TestEngineRepeatedTranscodingAndOffline(t *testing.T) {
	h := newHarness(t)
	h.now = t0.Add(10 * time.Minute)
	h.rule(RuleInput{Name: "tc", Condition: CondRepeatedTranscoding, Params: Params{"min_plays": 2, "window_minutes": 60}, Actions: notifyAction}, nil)
	h.rule(RuleInput{Name: "down", Condition: CondServerOffline, Params: Params{"offline_minutes": 5}, Actions: notifyAction}, nil)
	a := live("a", "alice", 0)
	a.Method = providers.MethodTranscode
	h.observe(a)
	h.observe(a) // same play seen again is not counted twice
	if len(h.log()) != 0 {
		t.Fatal("one transcoded play fired")
	}
	b := live("b", "alice", 3)
	b.Method = providers.MethodTranscode
	h.observe(b)
	if l := h.log(); len(l) != 1 || l[0].RuleName != "tc" || l[0].Details.Value != 2 {
		t.Fatalf("log = %+v", l)
	}

	h.e.handle(h.ctx, events.Event{Topic: events.TopicServerStatus, ServerID: 2, At: h.now, Data: map[string]any{"status": "offline"}})
	h.now = h.now.Add(4 * time.Minute)
	h.e.evaluate(h.ctx, h.now)
	if len(h.log()) != 1 {
		t.Fatal("offline fired too early")
	}
	h.now = h.now.Add(2 * time.Minute)
	h.e.evaluate(h.ctx, h.now)
	if l := h.log(); len(l) != 2 || l[0].RuleName != "down" || *l[0].ServerID != 2 {
		t.Fatalf("log = %+v", l)
	}
}

func TestEngineTestNowNeverActs(t *testing.T) {
	h := newHarness(t)
	h.settings(Settings{AllowMessages: true, AllowStops: true})
	h.live.snaps = []*sessions.ServerSnapshot{{ServerID: 1, ServerName: "Home", Status: "online", Sessions: three()}}
	f := false
	r, _ := Normalize(RuleInput{Name: "x", Condition: CondConcurrentStreams, DryRun: &f, Enforce: true, Actions: stopAll})
	res, err := h.e.TestNow(h.ctx, r, h.admin)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Matches) != 1 || res.Matches[0].Value != 3 {
		t.Fatalf("matches = %+v", res.Matches)
	}
	for _, a := range res.Matches[0].Actions {
		if a.Status != ResWould {
			t.Fatalf("test action %s = %s (%s)", a.Kind, a.Status, a.Reason)
		}
	}
	// Tested by an account without stream permissions: shown as skipped.
	viewer, _ := h.auth.AccountPrincipal(h.ctx, h.viewerID)
	res, _ = h.e.TestNow(h.ctx, r, viewer)
	if a := res.Matches[0].Actions[2]; a.Status != ResSkipped || !strings.Contains(a.Reason, "streams.terminate") {
		t.Fatalf("viewer stop = %+v", a)
	}
	if h.drain() != 0 || len(h.live.ctl.stopped) != 0 || len(h.notifier.notices) != 0 || len(h.log()) != 0 {
		t.Fatal("a test acted or logged")
	}
}

func (h *harness) play(server int64, user, method string, startMin, endMin int) {
	h.t.Helper()
	start := t0.Add(time.Duration(startMin) * time.Minute).UnixMilli()
	end := t0.Add(time.Duration(endMin) * time.Minute).UnixMilli()
	if _, err := h.db.W.ExecContext(h.ctx, `INSERT INTO plays(server_id,remote_session_id,user_name,client,title,item_type,play_method,started_at,stopped_at,last_seen_at,state)
		VALUES(?,?,?,?,?,?,?,?,?,?,'ended')`, server, "", user, "Web", "Film", "movie", method, start, end, end); err != nil {
		h.t.Fatal(err)
	}
}

func TestReplayPlays(t *testing.T) {
	h := newHarness(t)
	h.now = t0.Add(48 * time.Hour)
	// alice: 3 overlapping plays from minute 10 to 20; again 3 at 100-140.
	h.play(1, "alice", "direct_play", 0, 30)
	h.play(1, "alice", "transcode", 5, 20)
	h.play(1, "alice", "direct_play", 10, 20)
	h.play(1, "alice", "direct_play", 100, 140)
	h.play(1, "alice", "direct_play", 100, 140)
	h.play(1, "alice", "direct_play", 101, 102) // too short for a 5 minute hold on its own
	h.play(1, "alice", "direct_play", 110, 140)
	h.play(1, "bob", "direct_play", 0, 30)

	r, _ := Normalize(RuleInput{Name: "x", Condition: CondConcurrentStreams, HoldSeconds: 300, CooldownSeconds: ptr(0), Actions: notifyAction})
	res, err := h.e.Replay(h.ctx, r, 3, h.admin)
	if err != nil {
		t.Fatal(err)
	}
	if res.Fired != 2 || res.Scanned != 8 {
		t.Fatalf("fired = %d scanned = %d matches = %+v", res.Fired, res.Scanned, res.Matches)
	}
	if want := t0.Add(15 * time.Minute); !res.Matches[0].At.Equal(want) {
		t.Fatalf("first firing at %v, want %v (start + hold)", res.Matches[0].At, want)
	}
	if want := t0.Add(115 * time.Minute); !res.Matches[1].At.Equal(want) {
		t.Fatalf("second firing at %v, want %v", res.Matches[1].At, want)
	}
	// With a long cooldown the second episode is suppressed.
	r.CooldownSeconds = 7200
	res, _ = h.e.Replay(h.ctx, r, 3, h.admin)
	if res.Fired != 1 || res.Cooldowns != 1 {
		t.Fatalf("fired = %d cooldowns = %d", res.Fired, res.Cooldowns)
	}
	// Transcodes: one at a time, so a limit of 0 fires once.
	tr, _ := Normalize(RuleInput{Name: "t", Condition: CondServerTranscodes, Params: Params{"max_transcodes": 0}, CooldownSeconds: ptr(0), Actions: notifyAction})
	if res, _ := h.e.Replay(h.ctx, tr, 3, h.admin); res.Fired != 1 {
		t.Fatalf("transcodes fired = %d", res.Fired)
	}
	if _, err := h.e.Replay(h.ctx, r, 31, h.admin); err == nil {
		t.Fatal("31 days accepted")
	}
}

func TestReplayServerChecks(t *testing.T) {
	h := newHarness(t)
	h.now = t0.Add(24 * time.Hour)
	check := func(min int, ok bool) {
		if _, err := h.db.W.ExecContext(h.ctx, `INSERT INTO server_checks(server_id,ts,ok) VALUES(2,?,?)`, t0.Add(time.Duration(min)*time.Minute).UnixMilli(), ok); err != nil {
			t.Fatal(err)
		}
	}
	check(0, true)
	check(1, false) // outage starts
	check(2, false) // offline from here
	check(6, false)
	check(30, true) // back after 29 minutes
	check(40, false)
	check(41, false)
	check(43, true) // short outage
	r, _ := Normalize(RuleInput{Name: "down", Condition: CondServerOffline, Params: Params{"offline_minutes": 10}, CooldownSeconds: ptr(0), Actions: notifyAction})
	res, err := h.e.Replay(h.ctx, r, 2, h.admin)
	if err != nil {
		t.Fatal(err)
	}
	if res.Fired != 1 || !res.Matches[0].At.Equal(t0.Add(11*time.Minute)) {
		t.Fatalf("fired = %d matches = %+v", res.Fired, res.Matches)
	}
}

func TestLogPruneAndScope(t *testing.T) {
	h := newHarness(t)
	one, two := int64(1), int64(2)
	// The age limit is the rule_events retention policy, 30 days by default.
	policy, ok := retention.Lookup("rule_events")
	if !ok || policy.DefaultDays != 30 || policy.Fixed {
		t.Fatalf("rule_events policy = %+v, registered %v", policy, ok)
	}
	cutoff := h.now.UnixMilli() - int64(policy.DefaultDays)*retention.DayMS
	for i := 0; i < 3; i++ {
		_, _ = h.e.Store.insertLog(h.ctx, &LogEntry{TS: cutoff - 1, RuleName: "old", Condition: CondServerOffline, ServerID: &one, Status: StatusDryRun})
	}
	_, _ = h.e.Store.insertLog(h.ctx, &LogEntry{TS: h.now.UnixMilli(), RuleName: "new", Condition: CondServerOffline, ServerID: &two, Status: StatusDryRun})
	_, _ = h.e.Store.insertLog(h.ctx, &LogEntry{TS: h.now.UnixMilli(), RuleName: "person", Condition: CondConcurrentStreams, Status: StatusTriggered})
	if err := h.e.Store.prune(h.ctx); err != nil { // row cap only
		t.Fatal(err)
	}
	if l := h.log(); len(l) != 5 {
		t.Fatalf("row cap pruned by age: %d entries", len(l))
	}
	if n, err := policy.Prune(h.ctx, h.db.W, cutoff, 1000); err != nil || n != 3 {
		t.Fatalf("age prune = %d, %v", n, err)
	}
	if l := h.log(); len(l) != 2 {
		t.Fatalf("after prune: %d entries", len(l))
	}
	scoped, _ := h.e.Store.ListLog(h.ctx, LogFilter{Scope: []int64{2}})
	if len(scoped) != 1 || scoped[0].RuleName != "new" {
		t.Fatalf("scoped = %+v", scoped)
	}
	byStatus, _ := h.e.Store.ListLog(h.ctx, LogFilter{Status: StatusTriggered})
	if len(byStatus) != 1 {
		t.Fatalf("by status = %+v", byStatus)
	}
}

func TestSettingsDefaultOffAndCorruptValue(t *testing.T) {
	h := newHarness(t)
	if st, _ := h.e.Store.Settings(h.ctx); st.AllowMessages || st.AllowStops {
		t.Fatal("enforcement on by default")
	}
	if _, err := h.db.W.ExecContext(h.ctx, `INSERT INTO settings(key,value,updated_at) VALUES('rules.enforcement','not json',0)`); err != nil {
		t.Fatal(err)
	}
	if st, err := h.e.Store.Settings(h.ctx); err != nil || st.AllowStops {
		t.Fatalf("corrupt settings: %+v %v", st, err)
	}
}

func TestOperatorRoleSeededWithRulesView(t *testing.T) {
	h := newHarness(t)
	if !h.operator.Can(auth.PermRulesView) || h.operator.Can(auth.PermRulesManage) {
		t.Fatalf("operator permissions = %v", h.operator.Permissions)
	}
}
