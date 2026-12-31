package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/analytics"
	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/backup"
	"github.com/TaakoOfficial/waywatch/internal/config"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/library"
	"github.com/TaakoOfficial/waywatch/internal/notify"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
	"github.com/TaakoOfficial/waywatch/internal/shortplays"
)

// ---------------------------------------------------------------- fake provider

type fakeState struct {
	mu       sync.Mutex
	sessions []providers.Session
	stopped  []string
}

var fake = &fakeState{}

type fakeProvider struct{ cfg providers.Config }

func (f *fakeProvider) Kind() providers.Kind { return providers.KindJellyfin }
func (f *fakeProvider) Info(ctx context.Context) (providers.ServerInfo, error) {
	if f.cfg.Credential.APIKey != "good-key" {
		return providers.ServerInfo{}, &providers.Error{Kind: providers.ErrUnauthorized, Hint: "bad key"}
	}
	return providers.ServerInfo{ID: "srv1", Name: "Fake", Version: "12.4.0", Product: "Jellyfin"}, nil
}
func (f *fakeProvider) DetectCapabilities(ctx context.Context) (providers.Capabilities, error) {
	return providers.Capabilities{
		providers.CapSessions:     {Support: providers.SupportNative},
		providers.CapStopPlayback: {Support: providers.SupportNative},
		providers.CapSendMessage:  {Support: providers.SupportNative},
		// Kept only because the fake implements UserManager (people_api_test.go).
		providers.CapUserManagement: {Support: providers.SupportNative},
		providers.CapScheduledTasks: {Support: providers.SupportNative},
		providers.CapDevices:        {Support: providers.SupportNative},
		providers.CapActivityLog:    {Support: providers.SupportNative},
	}, nil
}
func (f *fakeProvider) Sessions(ctx context.Context) ([]providers.Session, error) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]providers.Session(nil), fake.sessions...), nil
}
func (f *fakeProvider) StopPlayback(ctx context.Context, id string) error {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.stopped = append(fake.stopped, id)
	return nil
}
func (f *fakeProvider) SendMessage(ctx context.Context, id, h, t string, d time.Duration) error {
	return nil
}

func init() {
	providers.Register(providers.Registration{
		Kind: providers.KindJellyfin, Name: "Fake",
		New: func(c providers.Config) (providers.Provider, error) { return &fakeProvider{cfg: c}, nil },
		Identify: func(ctx context.Context, c *http.Client, u string) (providers.ServerInfo, bool, error) {
			return providers.ServerInfo{Product: "Jellyfin", Version: "12.4.0"}, true, nil
		},
	})
}

// ---------------------------------------------------------------- harness

type env struct {
	t       *testing.T
	srv     *httptest.Server
	db      *database.DB
	tracker *sessions.Tracker
	hub     *events.Hub
	api     *Server
}

func newEnv(t *testing.T) *env {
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
	nt := notify.NewService(db, box, hub, st, log, notify.Options{TLSCheckDelay: -1, BackoffBase: 50 * time.Millisecond})
	if err := nt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := tr.Start(ctx); err != nil {
		t.Fatal(err)
	}
	h := New(Deps{Config: &config.Config{}, DB: db, Auth: auth.NewService(db, box), Analytics: analytics.New(db), Backups: backup.New(db, t.TempDir()), Servers: st,
		Tracker: tr, Hub: hub, Notify: nt, Log: log, Version: "test", Library: library.New(db, st, tr, hub, log, library.Options{})})
	srv := httptest.NewServer(h)
	t.Cleanup(func() {
		srv.Close()
		cancel()
		tr.Wait()
		nt.Wait()
		db.Close()
	})
	fake.mu.Lock()
	fake.sessions, fake.stopped = nil, nil
	fake.mu.Unlock()
	return &env{t: t, srv: srv, db: db, tracker: tr, hub: hub, api: h}
}

type client struct {
	e    *env
	http *http.Client
	csrf string
	tok  string
}

func (e *env) client() *client {
	jar, _ := cookiejar.New(nil)
	return &client{e: e, http: &http.Client{Jar: jar}}
}

func (c *client) do(method, path string, body any, out any) int {
	c.e.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = strings.NewReader(string(b))
	}
	req, _ := http.NewRequest(method, c.e.srv.URL+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.csrf != "" {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	if c.tok != "" {
		req.Header.Set("Authorization", "Bearer "+c.tok)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			c.e.t.Fatalf("%s %s: decode %q: %v", method, path, b, err)
		}
	}
	return resp.StatusCode
}

func (c *client) login(user, pw string) {
	var me struct {
		CSRF string `json:"csrf_token"`
	}
	if code := c.do("POST", "/api/v1/auth/login", map[string]string{"username": user, "password": pw}, &me); code != 200 {
		c.e.t.Fatalf("login %s: %d", user, code)
	}
	c.csrf = me.CSRF
}

func (e *env) admin() *client {
	c := e.client()
	var me struct {
		CSRF string `json:"csrf_token"`
	}
	if code := c.do("POST", "/api/v1/setup/admin", map[string]string{"username": "admin", "password": "admin-password-1"}, &me); code != 200 {
		e.t.Fatalf("setup: %d", code)
	}
	c.csrf = me.CSRF
	return c
}

func (e *env) addServer(c *client, name string) int64 {
	var sv struct{ ID int64 }
	code := c.do("POST", "/api/v1/servers", map[string]any{"name": name, "provider": "jellyfin", "url": "http://192.168.1.5:8096", "api_key": "good-key"}, &sv)
	if code != 201 {
		e.t.Fatalf("add server: %d", code)
	}
	return sv.ID
}

// pollAndWait forces a poll and waits for the resulting snapshot.
func (e *env) pollAndWait(serverID int64, wantSessions int) {
	e.t.Helper()
	sub := e.hub.Subscribe(16, func(ev events.Event) bool { return ev.Topic == events.TopicSessions && ev.ServerID == serverID })
	defer sub.Close()
	kicked := time.Now().UTC()
	e.tracker.PollNow(serverID)
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-sub.C:
			if snap, ok := ev.Data.(*sessions.ServerSnapshot); ok && !snap.ObservedAt.Before(kicked) && len(snap.Sessions) == wantSessions {
				return
			}
		case <-time.After(200 * time.Millisecond):
			e.tracker.PollNow(serverID)
		case <-deadline:
			e.t.Fatal("no snapshot after poll")
		}
	}
}

func liveSession(pos int64, paused bool) providers.Session {
	st := providers.StatePlaying
	if paused {
		st = providers.StatePaused
	}
	return providers.Session{ID: "sess1", UserID: "u1", UserName: "=cmd|evil", DeviceID: "d1", DeviceName: "Living room", Client: "Web",
		RemoteAddress: "203.0.113.9", Item: providers.MediaItem{ID: "item1", Type: providers.ItemMovie, Title: "A Film", DurationMS: 6_000_000},
		State: st, PositionMS: pos, Method: providers.MethodTranscode, Source: providers.StreamInfo{Width: 3840, Height: 2160, Bitrate: 40_000_000}}
}

// ---------------------------------------------------------------- tests

func TestSetupOnlyOnceAndLogin(t *testing.T) {
	e := newEnv(t)
	var st struct {
		SetupRequired bool `json:"setup_required"`
	}
	e.client().do("GET", "/api/v1/setup/status", nil, &st)
	if !st.SetupRequired {
		t.Fatal("setup should be required")
	}
	e.admin()
	if code := e.client().do("POST", "/api/v1/setup/admin", map[string]string{"username": "evil", "password": "another-password"}, nil); code != 409 {
		t.Fatalf("second setup: %d", code)
	}
	c := e.client()
	if code := c.do("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "wrong-password"}, nil); code != 401 {
		t.Fatalf("bad login: %d", code)
	}
	c.login("admin", "admin-password-1")
	if code := c.do("GET", "/api/v1/auth/me", nil, nil); code != 200 {
		t.Fatalf("me: %d", code)
	}
}

func TestUnauthenticatedAndCSRF(t *testing.T) {
	e := newEnv(t)
	if code := e.client().do("GET", "/api/v1/servers", nil, nil); code != 401 {
		t.Fatalf("anonymous: %d", code)
	}
	a := e.admin()
	csrf := a.csrf
	a.csrf = ""
	if code := a.do("POST", "/api/v1/servers/test", map[string]any{"url": "http://192.168.1.5"}, nil); code != 403 {
		t.Fatalf("missing csrf: %d", code)
	}
	a.csrf = "wrong"
	if code := a.do("POST", "/api/v1/servers/test", map[string]any{"url": "http://192.168.1.5"}, nil); code != 403 {
		t.Fatalf("wrong csrf: %d", code)
	}
	a.csrf = csrf
	if code := a.do("GET", "/api/v1/nope", nil, nil); code != 404 {
		t.Fatalf("unknown api path: %d", code)
	}
}

func TestServerTestBadKeyGivesHint(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	var res TestResult
	a.do("POST", "/api/v1/servers/test", map[string]any{"url": "http://192.168.1.5:8096", "api_key": "bad"}, &res)
	if res.OK || res.Provider != providers.KindJellyfin || !res.Detected {
		t.Fatalf("result %+v", res)
	}
	last := res.Steps[len(res.Steps)-1]
	if last.Name != "auth" || last.OK || last.Hint == "" {
		t.Fatalf("auth step %+v", last)
	}
	// Link-local / metadata destinations are refused.
	a.do("POST", "/api/v1/servers/test", map[string]any{"url": "http://169.254.169.254", "api_key": "good-key"}, &res)
	if res.OK {
		t.Fatal("metadata address accepted")
	}
	// Failed test blocks creation.
	if code := a.do("POST", "/api/v1/servers", map[string]any{"name": "x", "provider": "jellyfin", "url": "http://192.168.1.5", "api_key": "bad"}, nil); code != 422 {
		t.Fatalf("create with bad key: %d", code)
	}
}

func TestServerResponsesNeverContainAPIKey(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	id := e.addServer(a, "Home")
	for _, path := range []string{"/api/v1/servers", "/api/v1/servers/" + itoa(id)} {
		req, _ := http.NewRequest("GET", e.srv.URL+path, nil)
		resp, err := a.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if strings.Contains(string(b), "good-key") {
			t.Fatalf("%s leaked the API key", path)
		}
	}
	var audit struct {
		Entries []struct{ Details json.RawMessage }
	}
	a.do("GET", "/api/v1/audit", nil, &audit)
	for _, en := range audit.Entries {
		if strings.Contains(string(en.Details), "good-key") {
			t.Fatal("audit log contains the API key")
		}
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestLiveToHistoryPipelineAndRedaction(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	id := e.addServer(a, "Home")

	fake.mu.Lock()
	fake.sessions = []providers.Session{liveSession(60_000, false)}
	fake.mu.Unlock()
	e.pollAndWait(id, 1)

	var live struct {
		Servers []sessions.ServerSnapshot `json:"servers"`
	}
	a.do("GET", "/api/v1/sessions", nil, &live)
	if len(live.Servers) != 1 || len(live.Servers[0].Sessions) != 1 || live.Servers[0].Sessions[0].RemoteAddress != "203.0.113.9" {
		t.Fatalf("admin live view: %+v", live)
	}

	// A viewer must not see IP addresses.
	var roles struct {
		Roles []struct {
			ID   int64
			Name string
		}
	}
	a.do("GET", "/api/v1/roles", nil, &roles)
	var viewerRole int64
	for _, r := range roles.Roles {
		if r.Name == "viewer" {
			viewerRole = r.ID
		}
	}
	if code := a.do("POST", "/api/v1/accounts", map[string]any{"username": "viewer", "password": "viewer-password", "role_id": viewerRole}, nil); code != 201 {
		t.Fatalf("create viewer: %d", code)
	}
	v := e.client()
	v.login("viewer", "viewer-password")
	var vlive struct {
		Servers []sessions.ServerSnapshot `json:"servers"`
	}
	v.do("GET", "/api/v1/sessions", nil, &vlive)
	if len(vlive.Servers[0].Sessions) != 1 || vlive.Servers[0].Sessions[0].RemoteAddress != "" {
		t.Fatal("viewer sees IP address")
	}
	if code := v.do("POST", "/api/v1/sessions/"+itoa(id)+"/sess1/stop", map[string]any{"confirm": true}, nil); code != 403 {
		t.Fatalf("viewer stop: %d", code)
	}
	if code := v.do("POST", "/api/v1/servers", map[string]any{"name": "x", "provider": "jellyfin", "url": "http://192.168.1.6", "api_key": "good-key"}, nil); code != 403 {
		t.Fatalf("viewer add server: %d", code)
	}

	// Admin stop requires confirmation.
	if code := a.do("POST", "/api/v1/sessions/"+itoa(id)+"/sess1/stop", map[string]any{}, nil); code != 400 {
		t.Fatalf("unconfirmed stop: %d", code)
	}
	if code := a.do("POST", "/api/v1/sessions/"+itoa(id)+"/sess1/stop", map[string]any{"confirm": true}, nil); code != 200 {
		t.Fatalf("stop: %d", code)
	}
	fake.mu.Lock()
	stopped := append([]string(nil), fake.stopped...)
	fake.sessions = nil // playback ended
	fake.mu.Unlock()
	if len(stopped) != 1 || stopped[0] != "sess1" {
		t.Fatalf("stopped = %v", stopped)
	}
	e.pollAndWait(id, 0)

	var hist struct {
		Total int64
		Items []HistoryRow
	}
	a.do("GET", "/api/v1/history", nil, &hist)
	if hist.Total != 1 || hist.Items[0].Title != "A Film" || hist.Items[0].SourceResolution != "4K" || hist.Items[0].IPAddress == "" {
		t.Fatalf("history: %+v", hist)
	}
	var vhist struct{ Items []HistoryRow }
	v.do("GET", "/api/v1/history", nil, &vhist)
	if len(vhist.Items) != 1 || vhist.Items[0].IPAddress != "" {
		t.Fatal("viewer sees IP in history")
	}

	// CSV export escapes formula-like user names.
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/history/export?format=csv", nil)
	resp, err := a.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(b), "'=cmd|evil") {
		t.Fatalf("csv not escaped: %s", b)
	}

	var sum analytics.Summary
	a.do("GET", "/api/v1/stats/summary", nil, &sum)
	if sum.Plays != 1 || sum.Transcode != 1 {
		t.Fatalf("summary %+v", sum)
	}
}

func TestServerScopeIsolation(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	s1 := e.addServer(a, "One")
	s2 := e.addServer(a, "Two")
	fake.mu.Lock()
	fake.sessions = []providers.Session{liveSession(0, false)}
	fake.mu.Unlock()
	e.pollAndWait(s1, 1)
	e.pollAndWait(s2, 1)

	var roles struct {
		Roles []struct {
			ID   int64
			Name string
		}
	}
	a.do("GET", "/api/v1/roles", nil, &roles)
	var op int64
	for _, r := range roles.Roles {
		if r.Name == "operator" {
			op = r.ID
		}
	}
	a.do("POST", "/api/v1/accounts", map[string]any{"username": "scoped", "password": "scoped-password", "role_id": op, "server_scope": []int64{s2}}, nil)
	c := e.client()
	c.login("scoped", "scoped-password")

	var list struct{ Servers []servers.Server }
	c.do("GET", "/api/v1/servers", nil, &list)
	if len(list.Servers) != 1 || list.Servers[0].ID != s2 {
		t.Fatalf("scoped server list: %+v", list.Servers)
	}
	if code := c.do("GET", "/api/v1/servers/"+itoa(s1), nil, nil); code != 404 {
		t.Fatalf("out-of-scope server: %d", code)
	}
	var live struct{ Servers []sessions.ServerSnapshot }
	c.do("GET", "/api/v1/sessions", nil, &live)
	for _, s := range live.Servers {
		if s.ServerID != s2 {
			t.Fatalf("scoped user sees server %d", s.ServerID)
		}
	}
	if code := c.do("POST", "/api/v1/sessions/"+itoa(s1)+"/sess1/stop", map[string]any{"confirm": true}, nil); code != 404 {
		t.Fatalf("out-of-scope stop: %d", code)
	}
}

func TestAPITokenScopes(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	var tok struct{ Token string }
	if code := a.do("POST", "/api/v1/auth/tokens", map[string]any{"name": "grafana", "scopes": []string{"stats.view"}}, &tok); code != 201 {
		t.Fatalf("create token: %d", code)
	}
	c := e.client()
	c.tok = tok.Token
	if code := c.do("GET", "/api/v1/stats/summary", nil, nil); code != 200 {
		t.Fatalf("token stats: %d", code)
	}
	if code := c.do("GET", "/api/v1/servers", nil, nil); code != 403 {
		t.Fatalf("token out of scope: %d", code)
	}
	// Token requests need no CSRF but cannot mint tokens.
	if code := c.do("POST", "/api/v1/auth/tokens", map[string]any{"name": "x", "scopes": []string{"stats.view"}}, nil); code != 403 {
		t.Fatalf("token minting token: %d", code)
	}
}

func TestOpenAPIListsRoutes(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	var doc struct {
		Paths map[string]map[string]any
	}
	a.do("GET", "/api/v1/openapi.json", nil, &doc)
	if _, ok := doc.Paths["/api/v1/history"]["get"]; !ok || len(doc.Paths) < 20 {
		t.Fatalf("openapi paths: %d", len(doc.Paths))
	}
}

func TestBackupEndpoints(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	var info backup.Info
	if code := a.do("POST", "/api/v1/backups", map[string]any{}, &info); code != 201 || info.Name == "" {
		t.Fatalf("create backup: %d %+v", code, info)
	}
	if code := a.do("GET", "/api/v1/backups/..%2Fsecret.key", nil, nil); code != 404 {
		t.Fatalf("traversal: %d", code)
	}
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/backups/"+info.Name, nil)
	resp, err := a.http.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("download: %v %v", err, resp.StatusCode)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.HasPrefix(string(b), "SQLite format 3") {
		t.Fatal("download is not a database")
	}
}
