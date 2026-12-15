package api

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/privacy"
	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// raw performs a GET and returns the status and body.
func (c *client) raw(path string) (int, string) {
	c.e.t.Helper()
	req, _ := http.NewRequest("GET", c.e.srv.URL+path, nil)
	if c.tok != "" {
		req.Header.Set("Authorization", "Bearer "+c.tok)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// firstSessionsEvent reads the SSE stream until the initial sessions
// snapshot and returns its data line.
func (c *client) firstSessionsEvent() string {
	c.e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", c.e.srv.URL+"/api/v1/stream", nil)
	req.Header.Set("Authorization", "Bearer "+c.tok)
	resp, err := c.http.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	sawEvent := false
	for sc.Scan() {
		line := sc.Text()
		if line == "event: sessions" {
			sawEvent = true
		} else if sawEvent && strings.HasPrefix(line, "data: ") {
			return line
		}
	}
	c.e.t.Fatal("no sessions event on the stream")
	return ""
}

func (e *env) token(a *client, scopes ...string) *client {
	e.t.Helper()
	var tok struct{ Token string }
	if code := a.do("POST", "/api/v1/auth/tokens", map[string]any{"name": strings.Join(scopes, " "), "scopes": scopes}, &tok); code != 201 {
		e.t.Fatalf("create token: %d", code)
	}
	c := e.client()
	c.tok = tok.Token
	return c
}

// Every response that carries an IP address honours users.view_ip and the
// masking setting: live sessions, the SSE snapshot, history list, detail and
// both export formats, the user profile and the audit log.
func TestIPMaskingOnEveryEndpoint(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	id := e.addServer(a, "Home")
	full := e.token(a, "activity.view", "history.view", "users.view", "audit.view", "users.view_ip")
	restricted := e.token(a, "activity.view", "history.view", "users.view", "audit.view")

	type endpoint struct {
		name string
		get  func(c *client) string
		ip   string
	}
	get := func(path string) func(c *client) string {
		return func(c *client) string {
			code, body := c.raw(path)
			if code != 200 {
				t.Fatalf("%s: %d %s", path, code, body)
			}
			return body
		}
	}
	check := func(eps []endpoint) {
		t.Helper()
		for _, mode := range []string{privacy.MaskHidden, privacy.MaskNetwork} {
			if code := a.do("PATCH", "/api/v1/privacy/settings", map[string]string{"ip_storage": "full", "ip_masking": mode}, nil); code != 200 {
				t.Fatalf("set masking: %d", code)
			}
			for _, ep := range eps {
				if body := ep.get(full); !strings.Contains(body, ep.ip) {
					t.Errorf("%s (%s): caller with users.view_ip does not see %s", ep.name, mode, ep.ip)
				}
				body := ep.get(restricted)
				if strings.Contains(body, ep.ip) {
					t.Errorf("%s (%s): leaks %s to a caller without users.view_ip", ep.name, mode, ep.ip)
				}
				net := privacy.Network(ep.ip)
				if mode == privacy.MaskNetwork && !strings.Contains(body, net) {
					t.Errorf("%s: network mode should show %s", ep.name, net)
				}
				if mode == privacy.MaskHidden && strings.Contains(body, net) {
					t.Errorf("%s: hidden mode shows %s", ep.name, net)
				}
			}
		}
	}

	// Live: the sessions list and the stream's initial snapshot.
	fake.mu.Lock()
	fake.sessions = []providers.Session{liveSession(60_000, false)}
	fake.mu.Unlock()
	e.pollAndWait(id, 1)
	check([]endpoint{
		{"sessions", get("/api/v1/sessions"), "203.0.113.9"},
		{"stream", func(c *client) string { return c.firstSessionsEvent() }, "203.0.113.9"},
	})

	// History once the play has finished.
	fake.mu.Lock()
	fake.sessions = nil
	fake.mu.Unlock()
	e.pollAndWait(id, 0)
	var hist struct{ Items []HistoryRow }
	a.do("GET", "/api/v1/history", nil, &hist)
	if len(hist.Items) != 1 || hist.Items[0].MediaUserID == nil {
		t.Fatalf("history %+v", hist)
	}
	play, user := itoa(hist.Items[0].ID), itoa(*hist.Items[0].MediaUserID)
	check([]endpoint{
		{"history", get("/api/v1/history"), "203.0.113.9"},
		{"history detail", get("/api/v1/history/" + play), "203.0.113.9"},
		{"export csv", get("/api/v1/history/export?format=csv"), "203.0.113.9"},
		{"export json", get("/api/v1/history/export?format=json"), "203.0.113.9"},
		{"user profile", get("/api/v1/users/" + user), "203.0.113.9"},
		// Sign-in addresses in the audit log (the test server is on loopback).
		{"audit log", get("/api/v1/audit"), "127.0.0.1"},
	})
}

func TestPrivacySettingsAndStorageNeedSettingsManage(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	viewer := e.token(a, "history.view", "users.view_ip")
	for _, path := range []string{"/api/v1/privacy/settings", "/api/v1/privacy/storage", "/api/v1/retention"} {
		if code, _ := viewer.raw(path); code != 403 {
			t.Fatalf("%s without settings.manage: %d", path, code)
		}
	}
	if code := a.do("PATCH", "/api/v1/privacy/settings", map[string]string{"ip_storage": "all", "ip_masking": "hidden"}, nil); code != 400 {
		t.Fatalf("invalid settings: %d", code)
	}
	var got struct {
		Settings    privacy.Settings
		Geolocation bool
	}
	a.do("GET", "/api/v1/privacy/settings", nil, &got)
	if got.Settings != privacy.Defaults() || got.Geolocation {
		t.Fatalf("settings %+v", got)
	}
	var st struct {
		DatabaseBytes int64 `json:"database_bytes"`
		Tables        []struct {
			Name string
			Rows int64
		}
	}
	a.do("GET", "/api/v1/privacy/storage", nil, &st)
	found := false
	for _, tb := range st.Tables {
		found = found || tb.Name == "plays"
	}
	if st.DatabaseBytes <= 0 || !found {
		t.Fatalf("storage %+v", st)
	}
	if code := a.do("POST", "/api/v1/privacy/storage/compact", map[string]any{}, nil); code != 400 {
		t.Fatalf("unconfirmed compact: %d", code)
	}
	if code := a.do("POST", "/api/v1/privacy/storage/compact", map[string]any{"confirm": true}, nil); code != 200 {
		t.Fatalf("compact: %d", code)
	}
}

func seedPlays(t *testing.T, e *env, server int64, user any, startedAgo ...time.Duration) {
	t.Helper()
	for _, d := range startedAgo {
		ts := time.Now().Add(-d).UnixMilli()
		res, err := e.db.W.Exec(`INSERT INTO plays(server_id,media_user_id,started_at,last_seen_at,state,ip_address,title) VALUES(?,?,?,?,'ended','203.0.113.9','x')`,
			server, user, ts, ts)
		if err != nil {
			t.Fatal(err)
		}
		pid, _ := res.LastInsertId()
		if _, err := e.db.W.Exec(`INSERT INTO play_events(play_id,ts,kind) VALUES(?,?,'start')`, pid, ts); err != nil {
			t.Fatal(err)
		}
	}
}

func countRows(t *testing.T, e *env, q string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := e.db.R.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRetentionChangeNeedsConfirmation(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	sid := e.addServer(a, "Home")
	seedPlays(t, e, sid, nil, 60*24*time.Hour, 50*24*time.Hour, time.Hour)

	var conflict struct {
		Error   struct{ Code string }
		Changes []struct {
			Key     string
			Due     int64
			Shorter bool
		}
	}
	if code := a.do("PATCH", "/api/v1/retention", map[string]any{"policies": map[string]int{"plays": 30}}, &conflict); code != 409 {
		t.Fatalf("unconfirmed shortening: %d", code)
	}
	if conflict.Error.Code != "confirmation_required" || len(conflict.Changes) != 1 || conflict.Changes[0].Due != 2 || !conflict.Changes[0].Shorter {
		t.Fatalf("conflict body %+v", conflict)
	}
	if n := countRows(t, e, `SELECT COUNT(*) FROM plays`); n != 3 {
		t.Fatal("rows deleted before confirmation")
	}
	var preview struct{ Changes []struct{ Due int64 } }
	if code := a.do("POST", "/api/v1/retention/preview", map[string]any{"policies": map[string]int{"plays": 55}}, &preview); code != 200 || preview.Changes[0].Due != 1 {
		t.Fatalf("preview: %d %+v", code, preview)
	}
	if code := a.do("PATCH", "/api/v1/retention", map[string]any{"policies": map[string]int{"plays": 30}, "confirm": true}, nil); code != 200 {
		t.Fatalf("confirmed: %d", code)
	}
	var list struct {
		Policies []struct {
			Key  string
			Days int
			Due  *int64
		}
	}
	a.do("GET", "/api/v1/retention", nil, &list)
	for _, p := range list.Policies {
		if p.Key == "plays" && (p.Days != 30 || p.Due == nil || *p.Due != 2) {
			t.Fatalf("plays policy %+v", p)
		}
	}
	var rep struct {
		Results []struct {
			Key      string
			Affected int64
		}
	}
	if code := a.do("POST", "/api/v1/retention/run", map[string]any{}, &rep); code != 200 {
		t.Fatalf("run: %d", code)
	}
	if n := countRows(t, e, `SELECT COUNT(*) FROM plays`); n != 1 {
		t.Fatalf("plays left after run: %d", n)
	}
	if n := countRows(t, e, `SELECT COUNT(*) FROM audit_log WHERE action IN ('retention.updated','retention.run')`); n != 2 {
		t.Fatalf("audit entries: %d", n)
	}
	if code := a.do("PATCH", "/api/v1/retention", map[string]any{"policies": map[string]int{"auth_sessions": 1}, "confirm": true}, nil); code != 400 {
		t.Fatalf("fixed policy change: %d", code)
	}
}

func TestSelectiveHistoryDeletion(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	s1 := e.addServer(a, "One")
	s2 := e.addServer(a, "Two")
	seedPlays(t, e, s1, nil, 10*24*time.Hour, 5*24*time.Hour, time.Hour)
	seedPlays(t, e, s2, nil, 5*24*time.Hour)

	noDelete := e.token(a, "history.view")
	if code := noDelete.do("POST", "/api/v1/privacy/history/preview", map[string]any{"server_id": s1}, nil); code != 403 {
		t.Fatalf("preview without history.delete: %d", code)
	}
	if code := a.do("POST", "/api/v1/privacy/history/preview", map[string]any{}, nil); code != 400 {
		t.Fatalf("no criteria: %d", code)
	}
	to := time.Now().Add(-2 * 24 * time.Hour).UnixMilli()
	body := map[string]any{"server_id": s1, "to": to}
	var pv privacy.HistoryCounts
	if code := a.do("POST", "/api/v1/privacy/history/preview", body, &pv); code != 200 || pv.Plays != 2 || pv.Events != 2 || pv.WithIP != 2 {
		t.Fatalf("preview: %d %+v", code, pv)
	}
	if code := a.do("POST", "/api/v1/privacy/history/delete", body, nil); code != 400 {
		t.Fatalf("unconfirmed delete: %d", code)
	}
	body["confirm"] = true
	body["expected_plays"] = 1
	if code := a.do("POST", "/api/v1/privacy/history/delete", body, nil); code != 409 {
		t.Fatalf("stale preview: %d", code)
	}
	body["expected_plays"] = pv.Plays
	var done privacy.HistoryCounts
	if code := a.do("POST", "/api/v1/privacy/history/delete", body, &done); code != 200 || done.Plays != 2 || done.Events != 2 {
		t.Fatalf("delete: %d %+v", code, done)
	}
	if n := countRows(t, e, `SELECT COUNT(*) FROM plays`); n != 2 {
		t.Fatalf("plays left %d, want 2", n)
	}
	if n := countRows(t, e, `SELECT COUNT(*) FROM audit_log WHERE action='history.bulk_deleted'`); n != 1 {
		t.Fatal("no audit entry")
	}
}

func TestForgetUserEndpoint(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	sid := e.addServer(a, "Home")
	res, err := e.db.W.Exec(`INSERT INTO media_users(server_id,remote_id,name,first_seen_at,last_seen_at) VALUES(?,'x','carol',0,0)`, sid)
	if err != nil {
		t.Fatal(err)
	}
	uid, _ := res.LastInsertId()
	seedPlays(t, e, sid, uid, time.Hour, 2*time.Hour)
	seedPlays(t, e, sid, nil, time.Hour)

	var pv privacy.ForgetCounts
	if code := a.do("GET", "/api/v1/privacy/users/"+itoa(uid)+"/forget", nil, &pv); code != 200 || pv.Plays != 2 || pv.UserName != "carol" {
		t.Fatalf("preview: %d %+v", code, pv)
	}
	if code := a.do("POST", "/api/v1/privacy/users/"+itoa(uid)+"/forget", map[string]any{}, nil); code != 400 {
		t.Fatalf("unconfirmed: %d", code)
	}
	if code := a.do("POST", "/api/v1/privacy/users/999/forget", map[string]any{"confirm": true}, nil); code != 404 {
		t.Fatalf("unknown user: %d", code)
	}
	var done privacy.ForgetCounts
	if code := a.do("POST", "/api/v1/privacy/users/"+itoa(uid)+"/forget", map[string]any{"confirm": true}, &done); code != 200 || done.Plays != 2 {
		t.Fatalf("forget: %d %+v", code, done)
	}
	if n := countRows(t, e, `SELECT COUNT(*) FROM plays`); n != 1 {
		t.Fatalf("plays left %d", n)
	}
	if code := a.do("GET", "/api/v1/users/"+itoa(uid), nil, nil); code != 200 {
		t.Fatalf("user entry should remain: %d", code)
	}
}
