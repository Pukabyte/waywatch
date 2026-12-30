package api

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/analytics"
	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/backup"
	"github.com/TaakoOfficial/waywatch/internal/config"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/notify"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/rules"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
	"github.com/TaakoOfficial/waywatch/internal/shortplays"
)

// newRulesEnv is newEnv plus a running rules engine.
func newRulesEnv(t *testing.T) *env {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	box, _ := security.NewSecretBox(make([]byte, 32))
	hub := events.NewHub()
	st := servers.NewStore(db, box)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := sessions.NewStore(db)
	if err := shortplays.New(db, log).SetMinSeconds(ctx, 0); err != nil { // the fixtures' plays last moments
		t.Fatal(err)
	}
	tr := sessions.NewTracker(st, store, hub, log, sessions.DefaultConfig(), time.Hour, 4)
	nt := notify.NewService(db, box, hub, st, log, notify.Options{TLSCheckDelay: -1})
	as := auth.NewService(db, box)
	re := rules.New(db, hub, tr, st, nt, as, log, rules.Options{})
	for _, start := range []func(context.Context) error{nt.Start, re.Start, tr.Start} {
		if err := start(ctx); err != nil {
			t.Fatal(err)
		}
	}
	h := New(Deps{Config: &config.Config{}, DB: db, Auth: as, Analytics: analytics.New(db), Backups: backup.New(db, t.TempDir()), Servers: st,
		Tracker: tr, Hub: hub, Notify: nt, Rules: re, Log: log, Version: "test"})
	srv := httptest.NewServer(h)
	t.Cleanup(func() {
		srv.Close()
		cancel()
		tr.Wait()
		re.Wait()
		nt.Wait()
		db.Close()
	})
	fake.mu.Lock()
	fake.sessions, fake.stopped = nil, nil
	fake.mu.Unlock()
	return &env{t: t, srv: srv, db: db, tracker: tr, hub: hub}
}

func (e *env) accountWithPerms(admin *client, name string, perms []string, servers ...int64) *client {
	e.t.Helper()
	var role struct{ ID int64 }
	if _, err := e.db.W.Exec(`INSERT INTO roles(name,permissions) VALUES(?,?)`, name+"-role", `["`+strings.Join(perms, `","`)+`"]`); err != nil {
		e.t.Fatal(err)
	}
	_ = e.db.R.QueryRow(`SELECT id FROM roles WHERE name=?`, name+"-role").Scan(&role.ID)
	if code := admin.do("POST", "/api/v1/accounts", map[string]any{"username": name, "password": "a-long-password-9", "role_id": role.ID, "server_scope": servers}, nil); code != 201 && code != 200 {
		e.t.Fatalf("create account %s: %d", name, code)
	}
	c := e.client()
	c.login(name, "a-long-password-9")
	return c
}

type ruleOut struct {
	ID               int64  `json:"id"`
	DryRun           bool   `json:"dry_run"`
	Enforce          bool   `json:"enforce"`
	EnforceAccount   string `json:"enforce_account"`
	EnforceAccountID *int64 `json:"enforce_account_id"`
	Enabled          bool   `json:"enabled"`
}

func stopRule(enforce bool, channel int64) map[string]any {
	return map[string]any{"name": "Limit", "condition": "concurrent_streams", "params": map[string]any{"max_streams": 1},
		"enforce": enforce, "dry_run": false,
		"actions": []map[string]any{{"kind": "notify", "channel_ids": []int64{channel}}, {"kind": "stop", "text": "Over the limit"}}}
}

func TestRulesPermissionsAndDefaults(t *testing.T) {
	e := newRulesEnv(t)
	a := e.admin()
	var ch notify.Channel
	if code := a.do("POST", "/api/v1/notifications/channels", map[string]any{"name": "inbox", "kind": "inapp"}, &ch); code != 201 {
		t.Fatalf("channel: %d", code)
	}

	// A new rule with no dry_run given starts in dry-run mode, without enforcement.
	var r ruleOut
	if code := a.do("POST", "/api/v1/rules", map[string]any{"name": "x", "condition": "concurrent_streams",
		"actions": []map[string]any{{"kind": "stop"}}}, &r); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if !r.DryRun || r.Enforce || !r.Enabled {
		t.Fatalf("defaults = %+v", r)
	}

	// A viewer cannot see rules; an operator can see but not change them.
	viewer := e.accountWithPerms(a, "viewer1", []string{"activity.view"})
	if code := viewer.do("GET", "/api/v1/rules", nil, nil); code != 403 {
		t.Fatalf("viewer list: %d", code)
	}
	ops := e.client()
	if code := a.do("POST", "/api/v1/accounts", map[string]any{"username": "oper", "password": "a-long-password-9", "role_id": e.roleID(a, "operator")}, nil); code != 201 && code != 200 {
		t.Fatalf("operator: %d", code)
	}
	ops.login("oper", "a-long-password-9")
	if code := ops.do("GET", "/api/v1/rules", nil, nil); code != 200 {
		t.Fatalf("operator list: %d", code)
	}
	if code := ops.do("POST", "/api/v1/rules", stopRule(false, ch.ID), nil); code != 403 {
		t.Fatalf("operator create: %d", code)
	}

	// rules.manage alone may create non-enforcing rules but not enforcing ones.
	mgr := e.accountWithPerms(a, "mgr", []string{"rules.view", "rules.manage"})
	if code := mgr.do("POST", "/api/v1/rules", stopRule(false, ch.ID), nil); code != 201 {
		t.Fatalf("manager non-enforcing: %d", code)
	}
	var errBody struct{ Error struct{ Message string } }
	if code := mgr.do("POST", "/api/v1/rules", stopRule(true, ch.ID), &errBody); code != 403 || !strings.Contains(errBody.Error.Message, "streams.terminate") {
		t.Fatalf("manager enforcing: %d %s", code, errBody.Error.Message)
	}
	enf := e.accountWithPerms(a, "enf", []string{"rules.view", "rules.manage", "streams.terminate"})
	if code := enf.do("POST", "/api/v1/rules", stopRule(true, ch.ID), &r); code != 201 {
		t.Fatalf("enforcer: %d", code)
	}
	if !r.Enforce || r.EnforceAccount != "enf" {
		t.Fatalf("enforcing rule = %+v", r)
	}
	// Unknown channel.
	if code := a.do("POST", "/api/v1/rules", stopRule(false, 999), &errBody); code != 400 || !strings.Contains(errBody.Error.Message, "999") {
		t.Fatalf("unknown channel: %d", code)
	}
	// Editing an enforcing rule rebinds it to the editor, who must hold the permissions.
	if code := mgr.do("PATCH", "/api/v1/rules/"+itoa(r.ID), stopRule(true, ch.ID), nil); code != 403 {
		t.Fatalf("manager edit enforcing: %d", code)
	}
	if code := a.do("PATCH", "/api/v1/rules/"+itoa(r.ID), stopRule(true, ch.ID), &r); code != 200 || r.EnforceAccount != "admin" {
		t.Fatalf("admin edit: %d %+v", code, r)
	}

	// Every change is audited.
	var audit struct {
		Entries []struct{ Action string } `json:"entries"`
	}
	a.do("GET", "/api/v1/audit?limit=100", nil, &audit)
	got := map[string]int{}
	for _, x := range audit.Entries {
		got[x.Action]++
	}
	if got["rule.created"] != 3 || got["rule.updated"] != 1 {
		t.Fatalf("audit = %v", got)
	}
	if code := a.do("DELETE", "/api/v1/rules/"+itoa(r.ID), nil, nil); code != 200 {
		t.Fatalf("delete: %d", code)
	}
}

func TestRuleEnforcementSettings(t *testing.T) {
	e := newRulesEnv(t)
	a := e.admin()
	var st rules.Settings
	a.do("GET", "/api/v1/rules/settings", nil, &st)
	if st.AllowMessages || st.AllowStops {
		t.Fatal("enforcement on by default")
	}
	if code := a.do("PATCH", "/api/v1/rules/settings", map[string]any{"allow_stops": true}, nil); code != 400 {
		t.Fatalf("enable without confirm: %d", code)
	}
	mgr := e.accountWithPerms(a, "mgr", []string{"rules.view", "rules.manage", "streams.terminate"})
	if code := mgr.do("PATCH", "/api/v1/rules/settings", map[string]any{"allow_stops": true, "confirm": true}, nil); code != 403 {
		t.Fatalf("without settings.manage: %d", code)
	}
	// The switches are readable with rules.view or settings.manage, not otherwise.
	settingsOnly := e.accountWithPerms(a, "settingsonly", []string{"settings.manage"})
	if code := settingsOnly.do("GET", "/api/v1/rules/settings", nil, nil); code != 200 {
		t.Fatalf("settings.manage read: %d", code)
	}
	viewer := e.accountWithPerms(a, "viewer1", []string{"activity.view"})
	if code := viewer.do("GET", "/api/v1/rules/settings", nil, nil); code != 403 {
		t.Fatalf("viewer read: %d", code)
	}
	if code := a.do("PATCH", "/api/v1/rules/settings", map[string]any{"allow_stops": true, "confirm": true}, &st); code != 200 || !st.AllowStops || st.AllowMessages || st.UpdatedBy != "admin" {
		t.Fatalf("enable: %d %+v", code, st)
	}
	// Turning off needs no confirmation.
	if code := a.do("PATCH", "/api/v1/rules/settings", map[string]any{"allow_stops": false}, &st); code != 200 || st.AllowStops {
		t.Fatalf("disable: %d %+v", code, st)
	}
	var audit struct {
		Entries []struct{ Action string } `json:"entries"`
	}
	a.do("GET", "/api/v1/audit", nil, &audit)
	n := 0
	for _, x := range audit.Entries {
		if x.Action == "rules.enforcement.updated" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("settings audits = %d", n)
	}
}

// End to end: a live rule stops the newest stream on the fake provider only
// once every switch is on; before that it only records.
func TestRuleStopsStreamEndToEnd(t *testing.T) {
	e := newRulesEnv(t)
	a := e.admin()
	id := e.addServer(a, "Home")
	var ch notify.Channel
	a.do("POST", "/api/v1/notifications/channels", map[string]any{"name": "inbox", "kind": "inapp"}, &ch)
	var r ruleOut
	body := stopRule(true, ch.ID)
	body["cooldown_seconds"] = 0
	if code := a.do("POST", "/api/v1/rules", body, &r); code != 201 {
		t.Fatalf("create: %d", code)
	}
	s1 := liveSession(60_000, false)
	s2 := liveSession(30_000, false)
	s2.ID, s2.Item.ID = "sess2", "item2"
	fake.mu.Lock()
	fake.sessions = []providers.Session{s1}
	fake.mu.Unlock()
	e.pollAndWait(id, 1)
	fake.mu.Lock()
	fake.sessions = []providers.Session{s1, s2}
	fake.mu.Unlock()
	e.pollAndWait(id, 2)

	type logResp struct {
		Entries []rules.LogEntry `json:"entries"`
	}
	waitLog := func(n int) []rules.LogEntry {
		deadline := time.Now().Add(5 * time.Second)
		for {
			var l logResp
			a.do("GET", "/api/v1/rules/log", nil, &l)
			if len(l.Entries) >= n || time.Now().After(deadline) {
				return l.Entries
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	l := waitLog(1)
	if len(l) != 1 || l[0].Status != rules.StatusTriggered {
		t.Fatalf("log = %+v", l)
	}
	stop := l[0].Actions[1]
	if stop.Status != rules.ResSkipped || !strings.Contains(stop.Reason, "turned off globally") {
		t.Fatalf("stop with switches off = %+v", stop)
	}
	fake.mu.Lock()
	stopped := len(fake.stopped)
	fake.mu.Unlock()
	if stopped != 0 {
		t.Fatal("stopped with the global switch off")
	}

	// Turn the global switch on and start a new episode.
	a.do("PATCH", "/api/v1/rules/settings", map[string]any{"allow_stops": true, "confirm": true}, nil)
	fake.mu.Lock()
	fake.sessions = []providers.Session{s1}
	fake.mu.Unlock()
	e.pollAndWait(id, 1)
	fake.mu.Lock()
	fake.sessions = []providers.Session{s1, s2}
	fake.mu.Unlock()
	e.pollAndWait(id, 2)
	deadline := time.Now().Add(5 * time.Second)
	for {
		fake.mu.Lock()
		stopped = len(fake.stopped)
		var which string
		if stopped > 0 {
			which = fake.stopped[0]
		}
		fake.mu.Unlock()
		if stopped > 0 {
			if which != "sess2" {
				t.Fatalf("stopped %s, want the newest session", which)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stream was not stopped")
		}
		time.Sleep(20 * time.Millisecond)
	}
	var audit struct {
		Entries []struct{ Action, Actor string } `json:"entries"`
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		a.do("GET", "/api/v1/audit", nil, &audit)
		found := false
		for _, x := range audit.Entries {
			if x.Action == "rule.session.stopped" {
				found = true
			}
		}
		if found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no audit entry: %+v", audit.Entries)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Test endpoint: evaluates without acting.
	var res rules.TestResult
	if code := a.do("POST", "/api/v1/rules/test", map[string]any{"rule": body, "mode": "now"}, &res); code != 200 {
		t.Fatalf("test: %d", code)
	}
	if code := a.do("POST", "/api/v1/rules/test", map[string]any{"rule": body, "mode": "replay", "days": 1}, &res); code != 200 || res.Mode != "replay" {
		t.Fatalf("replay: %d", code)
	}
	var cat struct {
		Conditions []rules.ConditionDef `json:"conditions"`
		Servers    []struct {
			ID   int64 `json:"id"`
			Stop bool  `json:"stop"`
		} `json:"servers"`
	}
	a.do("GET", "/api/v1/rules/catalog", nil, &cat)
	if len(cat.Conditions) < 6 || len(cat.Servers) != 1 || !cat.Servers[0].Stop {
		t.Fatalf("catalog = %+v", cat)
	}
}

func TestInfrastructureRuleConditions(t *testing.T) {
	e := newRulesEnv(t)
	a := e.admin()
	var ch notify.Channel
	if code := a.do("POST", "/api/v1/notifications/channels", map[string]any{"name": "inbox", "kind": "inapp"}, &ch); code != 201 {
		t.Fatalf("channel: %d", code)
	}
	notifyOnly := []map[string]any{{"kind": "notify", "channel_ids": []int64{ch.ID}}}
	var cat struct {
		Conditions []struct {
			ID        string   `json:"id"`
			Available bool     `json:"available"`
			Filters   []string `json:"filters"`
		} `json:"conditions"`
		Agents []infraTarget `json:"agents"`
	}
	if code := a.do("GET", "/api/v1/rules/catalog", nil, &cat); code != 200 || cat.Agents == nil {
		t.Fatalf("catalog: %d %+v", code, cat.Agents)
	}
	avail := map[string]bool{}
	for _, c := range cat.Conditions {
		avail[c.ID] = c.Available
	}
	for _, k := range []string{"host_cpu", "host_memory", "host_gpu", "disk_space", "probe_failures"} {
		if !avail[k] {
			t.Fatalf("%s not available: %v", k, avail)
		}
	}
	if code := a.do("POST", "/api/v1/rules", map[string]any{"name": "cpu", "condition": "host_cpu", "params": map[string]any{"max_percent": 85},
		"hold_seconds": 300, "actions": notifyOnly}, nil); code != 201 {
		t.Fatalf("host cpu rule: %d", code)
	}
	if code := a.do("POST", "/api/v1/rules", map[string]any{"name": "cpu", "condition": "host_cpu", "actions": []map[string]any{{"kind": "stop"}}}, nil); code != 400 {
		t.Fatalf("stop action accepted: %d", code)
	}
	// Agent ids are checked against the infrastructure service.
	if code := a.do("POST", "/api/v1/rules", map[string]any{"name": "cpu", "condition": "host_cpu", "filters": map[string]any{"agent_ids": []int64{7}},
		"actions": notifyOnly}, nil); code != 400 {
		t.Fatalf("unknown agent accepted: %d", code)
	}
	if code := a.do("POST", "/api/v1/rules", map[string]any{"name": "disk", "condition": "disk_space", "params": map[string]any{"max_used_percent": 0},
		"actions": notifyOnly}, nil); code != 400 {
		t.Fatalf("disk rule without limits accepted: %d", code)
	}
}
