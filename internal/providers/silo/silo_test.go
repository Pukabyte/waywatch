package silo

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

const testKey = "sa_test_secret_key_value"

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fakeSilo is an httptest Silo. Public routes need no auth; every other
// route requires the bearer key. forbidden lists paths that answer 403 (a
// key whose scope does not admit them).
type fakeSilo struct {
	t         *testing.T
	mu        sync.Mutex
	routes    map[string]http.HandlerFunc
	forbidden map[string]bool
	requests  []*http.Request
	bodies    map[string][]byte
}

var publicPaths = map[string]bool{
	"/api/v2/system/info":     true,
	"/api/v2/system/identity": true,
	"/api/v1/health":          true,
}

func newFakeSilo(t *testing.T) (*fakeSilo, *httptest.Server) {
	f := &fakeSilo{t: t, routes: map[string]http.HandlerFunc{}, forbidden: map[string]bool{}, bodies: map[string][]byte{}}
	f.json("/api/v2/system/info", fixture(t, "system_info.synthesized.json"))
	f.json("/api/v2/system/identity", fixture(t, "server_identity.synthesized.json"))
	f.json("/api/v1/health", []byte(`{"status":"ok","server_name":"Example Silo"}`))
	f.json("/api/v2/admin/sessions", fixture(t, "admin_sessions.synthesized.json"))
	f.json("/api/v2/admin/users", fixture(t, "admin_users.synthesized.json"))
	f.json("/api/v2/admin/sessions/capabilities", []byte(`{"available":true,"allowed":true,"lifecycle_events":true,"transcode_hw_accel":true,"state":"ready","revision":"r1"}`))
	f.json("/api/v2/admin/sessions/command-capabilities", []byte(`{"available":true,"allowed":true,"actions":["pause","resume","stop","message","terminate"],"sequenced_commands":true,"terminate_revokes_authority":true,"state":"ready","revision":"r1"}`))
	f.json("/api/v2/events/capabilities", []byte(`{"schema_version":1,"allowed":true,"channels":["sessions","catalog","downloads"],"state":"ready","revision":"r1"}`))
	f.json("/api/v2/admin/devices", []byte(`{"items":[{"device_id":"dev-1","device_name":"Living Room","device_platform":"android_tv","user_id":"2","username":"viewer-one","email":"","last_updated":"2026-12-14T20:00:00.000Z","override_count":0,"profile_count":1,"profiles":[]}],"page":{"has_more":false}}`))
	f.json("/api/v2/libraries", []byte(`{"items":[{"id":"1","name":"Films","type":"movies"},{"id":"2","name":"Shows","type":"series"},{"id":"3","name":"Reading","type":"ebooks"}]}`))
	f.json("/api/v2/admin/tasks", []byte(`{"items":[{"key":"library_scan","name":"Scan libraries","category":"library","state":"running","progress":42.5,"manual_only":false,"next_run_at":"2026-12-20T03:00:00.000Z","triggers":[{"type":"weekly","day_of_week":0,"time_of_day":"03:00"}],"execution_scope":"process","last_execution":{"task_key":"library_scan","started_at":"2026-12-13T03:00:00.000Z","completed_at":"2026-12-13T03:05:00.000Z","status":"completed","duration_ms":300000}},{"key":"cleanup","name":"Cleanup","category":"system","state":"idle","progress":0,"manual_only":true,"triggers":[],"execution_scope":"process"}]}`))
	f.json("/api/v2/admin/logs/audit", []byte(`{"items":[
		{"id":"7","timestamp":"2026-12-14T20:00:00.000Z","action":"user.update","method":"PATCH","path":"/api/v2/admin/users/2","path_pattern":"/api/v2/admin/users/{id}","status_code":200,"duration_ms":4,"client_ip":"203.0.113.7","user_id":"1","target_type":"user","target_id":"2","changes":[{"field":"role","before":"user","after":"admin"}]},
		{"id":"6","timestamp":"2026-12-14T19:00:00.000Z","method":"POST","path":"/api/v2/admin/tasks/x/run","status_code":500,"duration_ms":4,"client_ip":""}],
		"page":{"has_more":true,"next_cursor":"c2"}}`))
	f.json("/api/v2/admin/playback-history", []byte(`{"items":[],"page":{"has_more":false}}`))
	f.json("/api/v2/admin/catalog/items", []byte(`{"items":[
		{"content_id":"movie-a","type":"movie","title":"Older Movie","year":2020,"added_at":"2026-12-01T00:00:00.000Z","library_ids":["1"],"versions":[]},
		{"content_id":"series-b","type":"series","title":"A Series","added_at":"2026-12-10T00:00:00.000Z","library_ids":["2"],"versions":[]},
		{"content_id":"episode-c","type":"episode","title":"Pilot","added_at":"2026-12-12T00:00:00.000Z","library_ids":["2"],"series_id":"series-b","series_title":"A Series","season_number":1,"episode_number":1,"versions":[]},
		{"content_id":"movie-d","type":"movie","title":"Newest Movie","added_at":"2026-12-13T00:00:00.000Z","library_ids":["1"],"versions":[]}
	],"page":{"has_more":false}}`))
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeSilo) json(path string, body []byte) {
	f.routes[path] = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}
}

func (f *fakeSilo) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r)
	f.mu.Unlock()
	if !publicPaths[r.URL.Path] && !strings.HasPrefix(r.URL.Path, "/api/v2/events/ws") {
		if r.Header.Get("Authorization") != "Bearer "+testKey {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"type":"https://siloserver.org/docs/api/v2/problems/unauthenticated","status":401}`))
			return
		}
	}
	if r.URL.Path == "/api/v2/events/ws-ticket" && r.Header.Get("Authorization") != "Bearer "+testKey {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if f.forbidden[r.URL.Path] {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"type":"https://siloserver.org/docs/api/v2/problems/permission-denied","status":403}`))
		return
	}
	h, ok := f.routes[r.URL.Path]
	if !ok {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusNotFound)
		return
	}
	h(w, r)
}

func newTestProvider(t *testing.T, srv *httptest.Server, key string) *Provider {
	t.Helper()
	pr, err := New(providers.Config{BaseURL: srv.URL + "/", Credential: providers.Credential{APIKey: key}, HTTP: srv.Client(), ClientName: "Waywatch", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return pr.(*Provider)
}

func assertNoKey(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		return
	}
	var pe *providers.Error
	if strings.Contains(err.Error(), testKey) || (errors.As(err, &pe) && strings.Contains(pe.Hint, testKey)) {
		t.Fatalf("error leaks the API key: %v", err)
	}
}

func TestRegistered(t *testing.T) {
	for _, r := range providers.Registered() {
		if r.Kind == providers.KindSilo {
			if r.Priority != 20 || r.Name != "Silo" || r.New == nil || r.Identify == nil {
				t.Fatalf("bad registration: %+v", r)
			}
			return
		}
	}
	t.Fatal("silo not registered")
}

func TestIdentifySilo(t *testing.T) {
	_, srv := newFakeSilo(t)
	info, ok, err := Identify(context.Background(), srv.Client(), srv.URL)
	if err != nil || !ok {
		t.Fatalf("Identify = %v, %v", ok, err)
	}
	want := providers.ServerInfo{ID: "00000000-0000-4000-8000-0000000000a1", Name: "Example Silo", Version: "1a2b3c4d", Product: "Silo"}
	if info != want {
		t.Fatalf("info = %+v, want %+v", info, want)
	}
}

func TestIdentifyRejectsJellyfinShape(t *testing.T) {
	body := fixture(t, "../../jellyfin/testdata/system_info_public.json")
	// A server that answers every path with Jellyfin's public info (as an
	// SPA-style fallback would) must not be taken for Silo.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	_, ok, err := Identify(context.Background(), srv.Client(), srv.URL)
	if ok || err != nil {
		t.Fatalf("Identify = %v, %v; want no match, nil error", ok, err)
	}
}

func TestIdentifyRejects404(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	_, ok, err := Identify(context.Background(), srv.Client(), srv.URL)
	if ok || err != nil {
		t.Fatalf("Identify = %v, %v; want no match, nil error", ok, err)
	}
}

func TestIdentifyRejectsWrongDigest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"server_version":"x","api_major":2,"contract_digest":"not-hex","links":{"openapi":"/api/v2/openapi.json"}}`))
	}))
	defer srv.Close()
	if _, ok, _ := Identify(context.Background(), srv.Client(), srv.URL); ok {
		t.Fatal("matched a non-hex digest")
	}
}

func TestIdentifyNetworkErrorIsNotAMatch(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	_, ok, err := Identify(context.Background(), http.DefaultClient, url)
	if ok || err == nil {
		t.Fatalf("Identify = %v, %v; want no match with an error", ok, err)
	}
}

func TestNewRequiresKey(t *testing.T) {
	if _, err := New(providers.Config{BaseURL: "http://x", HTTP: http.DefaultClient}); providers.KindOf(err) != providers.ErrUnauthorized {
		t.Fatalf("err = %v", err)
	}
}

func TestInfoAuth(t *testing.T) {
	f, srv := newFakeSilo(t)
	p := newTestProvider(t, srv, testKey)
	info, err := p.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.Product != "Silo" || info.Version != "1a2b3c4d" || info.ID == "" {
		t.Fatalf("info = %+v", info)
	}
	// Every authenticated request carried the bearer key.
	for _, r := range f.requests {
		if !publicPaths[r.URL.Path] && r.Header.Get("Authorization") != "Bearer "+testKey {
			t.Fatalf("%s sent without bearer", r.URL.Path)
		}
	}

	bad := newTestProvider(t, srv, "sa_wrong")
	_, err = bad.Info(context.Background())
	if providers.KindOf(err) != providers.ErrUnauthorized {
		t.Fatalf("err = %v, want unauthorized", err)
	}
	assertNoKey(t, err)
	if strings.Contains(err.Error(), "sa_wrong") {
		t.Fatal("error leaks the key")
	}
}

func TestUsers(t *testing.T) {
	_, srv := newFakeSilo(t)
	users, err := newTestProvider(t, srv, testKey).Users(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 2 {
		t.Fatalf("got %d users", len(users))
	}
	u0, u1 := users[0], users[1]
	if u0.ID != "1" || u0.Name != "owner-admin" || !u0.IsAdmin || u0.IsDisabled || !u0.LastActivity.Equal(time.Date(2026, 12, 14, 20, 31, 10, 250e6, time.UTC)) {
		t.Fatalf("user0 = %+v", u0)
	}
	if u1.ID != "2" || u1.Name != "viewer-one" || u1.IsAdmin || u1.IsDisabled || !u1.LastActivity.IsZero() {
		t.Fatalf("user1 = %+v", u1)
	}
}

func TestDevices(t *testing.T) {
	_, srv := newFakeSilo(t)
	devs, err := newTestProvider(t, srv, testKey).Devices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(devs) != 1 || devs[0].ID != "dev-1" || devs[0].Name != "Living Room" || devs[0].Client != "android_tv" || devs[0].LastUserID != "2" || devs[0].LastUserName != "viewer-one" || devs[0].LastActivity.IsZero() {
		t.Fatalf("devices = %+v", devs)
	}
}

func TestLibrariesAndForbidden(t *testing.T) {
	f, srv := newFakeSilo(t)
	p := newTestProvider(t, srv, testKey)
	libs, err := p.Libraries(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []providers.Library{{ID: "1", Name: "Films", Kind: "movies"}, {ID: "2", Name: "Shows", Kind: "tvshows"}, {ID: "3", Name: "Reading", Kind: "books"}}
	if len(libs) != len(want) {
		t.Fatalf("libs = %+v", libs)
	}
	for i := range want {
		if libs[i].ID != want[i].ID || libs[i].Name != want[i].Name || libs[i].Kind != want[i].Kind || libs[i].ItemCount != nil {
			t.Fatalf("lib %d = %+v, want %+v", i, libs[i], want[i])
		}
	}
	f.forbidden["/api/v2/libraries"] = true
	_, err = p.Libraries(context.Background())
	var pe *providers.Error
	if !errors.As(err, &pe) || pe.StatusCode != 403 || !strings.Contains(pe.Hint, "unscoped") {
		t.Fatalf("err = %#v", err)
	}
	assertNoKey(t, err)
}

func TestScheduledTasks(t *testing.T) {
	_, srv := newFakeSilo(t)
	tasks, err := newTestProvider(t, srv, testKey).ScheduledTasks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 2 {
		t.Fatalf("tasks = %+v", tasks)
	}
	t0 := tasks[0]
	if t0.ID != "library_scan" || t0.Name != "Scan libraries" || t0.Category != "library" || t0.State != "running" || t0.Progress == nil || *t0.Progress != 42.5 || t0.LastStatus != "completed" || t0.LastStarted.IsZero() || t0.LastEnded.IsZero() {
		t.Fatalf("task0 = %+v", t0)
	}
	if t0.Schedule != "Every Sunday at 03:00" || t0.NextRun.IsZero() {
		t.Fatalf("task0 schedule = %+v", t0)
	}
	if tasks[1].Progress != nil || tasks[1].LastStatus != "" {
		t.Fatalf("task1 = %+v", tasks[1])
	}
}

func TestRecentlyAdded(t *testing.T) {
	f, srv := newFakeSilo(t)
	p := newTestProvider(t, srv, testKey)
	p.now = func() time.Time { return time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC) }
	items, err := p.RecentlyAdded(context.Background(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].ID != "movie-d" || items[1].ID != "episode-c" {
		t.Fatalf("items = %+v", items)
	}
	ep := items[1]
	if ep.Type != providers.ItemEpisode || ep.SeriesTitle != "A Series" || *ep.SeasonNumber != 1 || *ep.EpisodeNumber != 1 || ep.LibraryID != "2" || ep.AddedAt.IsZero() {
		t.Fatalf("episode = %+v", ep)
	}
	var sawAddedAfter bool
	for _, r := range f.requests {
		if r.URL.Path == "/api/v2/admin/catalog/items" && r.URL.Query().Get("added_after") == "2026-11-14T00:00:00Z" {
			sawAddedAfter = true
		}
	}
	if !sawAddedAfter {
		t.Fatal("added_after window not sent")
	}
}

func TestStopAndMessage(t *testing.T) {
	f, srv := newFakeSilo(t)
	var got []map[string]any
	var paths []string
	handler := func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		got = append(got, m)
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"command_id":"x","sequence":1,"outcome":"applied","delivery":"dispatched"}`))
	}
	f.routes["/api/v2/admin/sessions/sess-1/stop"] = handler
	f.routes["/api/v2/admin/sessions/sess-1/message"] = handler
	p := newTestProvider(t, srv, testKey)
	if err := p.StopPlayback(context.Background(), "sess-1"); err != nil {
		t.Fatal(err)
	}
	if err := p.SendMessage(context.Background(), "sess-1", "Notice", "Server restarting", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || paths[0] != "/api/v2/admin/sessions/sess-1/stop" || paths[1] != "/api/v2/admin/sessions/sess-1/message" {
		t.Fatalf("paths = %v", paths)
	}
	id, _ := got[0]["command_id"].(string)
	if len(id) != 36 || id[14] != '4' {
		t.Fatalf("command_id %q is not a UUIDv4", id)
	}
	if _, has := got[0]["message"]; has {
		t.Fatal("stop body carries message")
	}
	s0, s1 := got[0]["sequence"].(float64), got[1]["sequence"].(float64)
	if s0 < 1 || s1 <= s0 || s1 > maxSequence {
		t.Fatalf("sequences %v, %v", s0, s1)
	}
	if got[1]["message"] != "Server restarting" || got[1]["title"] != "Notice" || got[1]["command_id"] == got[0]["command_id"] {
		t.Fatalf("message body = %v", got[1])
	}

	f.forbidden["/api/v2/admin/sessions/sess-1/stop"] = true
	err := p.StopPlayback(context.Background(), "sess-1")
	var pe *providers.Error
	if !errors.As(err, &pe) || pe.StatusCode != 403 || !strings.Contains(pe.Hint, "admin:sessions:control") {
		t.Fatalf("err = %v", err)
	}
	assertNoKey(t, err)
}

func TestNextSequenceMonotonic(t *testing.T) {
	p := &Provider{seq: map[string]int64{}, now: func() time.Time { return time.UnixMilli(1000) }}
	a, _ := p.nextSequence("s")
	b, _ := p.nextSequence("s")
	c, _ := p.nextSequence("other")
	if a != 1000 || b != 1001 || c != 1000 {
		t.Fatalf("got %d %d %d", a, b, c)
	}
}

func TestUserEmails(t *testing.T) {
	_, srv := newFakeSilo(t)
	got, err := newTestProvider(t, srv, testKey).UserEmails(context.Background())
	if err != nil || len(got) != 1 || got["1"] != "owner@example.test" {
		t.Fatalf("emails = %v %v", got, err)
	}
}

func TestActivityLog(t *testing.T) {
	f, srv := newFakeSilo(t)
	page, err := newTestProvider(t, srv, testKey).ActivityLog(context.Background(), "c1", 25)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Entries) != 2 || page.Next != "c2" {
		t.Fatalf("page = %+v", page)
	}
	e := page.Entries[0]
	if e.Title != "user.update" || e.Severity != "info" || e.UserID != "1" || e.Address != "203.0.113.7" ||
		e.Detail != "user 2 · changed role · PATCH /api/v2/admin/users/{id} · HTTP 200" {
		t.Errorf("entry = %+v", e)
	}
	if e := page.Entries[1]; e.Title != "POST /api/v2/admin/tasks/x/run" || e.Severity != "error" || e.Detail != "HTTP 500" {
		t.Errorf("entry = %+v", e)
	}
	if q := f.requests[len(f.requests)-1].URL.Query(); q.Get("cursor") != "c1" || q.Get("limit") != "25" {
		t.Errorf("query = %v", q)
	}
}
