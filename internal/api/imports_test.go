package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	"github.com/TaakoOfficial/waywatch/internal/imports"
	"github.com/TaakoOfficial/waywatch/internal/notify"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
	"github.com/TaakoOfficial/waywatch/internal/shortplays"
)

// newImportEnv is newEnv with the import service wired in.
func newImportEnv(t *testing.T) *env {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	dir := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(dir, "w.db"))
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
	im := imports.NewService(db, st, dir, log)
	for _, start := range []func(context.Context) error{nt.Start, tr.Start, im.Start} {
		if err := start(ctx); err != nil {
			t.Fatal(err)
		}
	}
	h := New(Deps{Config: &config.Config{}, DB: db, Auth: auth.NewService(db, box), Analytics: analytics.New(db), Backups: backup.New(db, t.TempDir()), Servers: st,
		Tracker: tr, Hub: hub, Notify: nt, Imports: im, Log: log, Version: "test"})
	srv := httptest.NewServer(h)
	t.Cleanup(func() {
		srv.Close()
		cancel()
		tr.Wait()
		nt.Wait()
		im.Wait()
		db.Close()
	})
	fake.mu.Lock()
	fake.sessions, fake.stopped = nil, nil
	fake.mu.Unlock()
	return &env{t: t, srv: srv, db: db, tracker: tr, hub: hub}
}

// sendRaw sends a non-JSON body.
func (c *client) sendRaw(method, path, body string, out any) int {
	c.e.t.Helper()
	req, _ := http.NewRequest(method, c.e.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/octet-stream")
	if c.csrf != "" {
		req.Header.Set("X-CSRF-Token", c.csrf)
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

func (c *client) waitImport(id int64, status string) imports.Import {
	c.e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var imp imports.Import
	for time.Now().Before(deadline) {
		imp = imports.Import{}
		if code := c.do("GET", "/api/v1/imports/"+itoa(id), nil, &imp); code != 200 {
			c.e.t.Fatalf("get import: %d", code)
		}
		if imp.Status == status && imp.Progress == nil {
			return imp
		}
		time.Sleep(20 * time.Millisecond)
	}
	c.e.t.Fatalf("import %d is %s (%s), want %s", id, imp.Status, imp.Message, status)
	return imp
}

func roleID(c *client, name string) int64 {
	var roles struct {
		Roles []struct {
			ID   int64
			Name string
		}
	}
	c.do("GET", "/api/v1/roles", nil, &roles)
	for _, r := range roles.Roles {
		if r.Name == name {
			return r.ID
		}
	}
	return 0
}

// TestImportRoundTrip exports history as JSON, imports it into another
// server and rolls it back.
func TestImportRoundTrip(t *testing.T) {
	e := newImportEnv(t)
	a := e.admin()
	home := e.addServer(a, "Home")
	other := e.addServer(a, "Other")

	fake.mu.Lock()
	fake.sessions = []providers.Session{liveSession(60_000, false)}
	fake.mu.Unlock()
	e.pollAndWait(home, 1)
	e.pollAndWait(other, 1)
	fake.mu.Lock()
	fake.sessions = nil
	fake.mu.Unlock()
	e.pollAndWait(home, 0)
	e.pollAndWait(other, 0)

	req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/history/export?format=json&server_id="+itoa(home), nil)
	resp, err := a.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	export, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(export), "waywatch.history.v1") {
		t.Fatalf("export: %s", export)
	}

	var src struct {
		Sources      []imports.SourceInfo
		NotSupported []imports.Unsupported `json:"not_supported"`
		Servers      []struct{ ID int64 }
	}
	if code := a.do("GET", "/api/v1/imports/sources", nil, &src); code != 200 || len(src.Sources) == 0 || len(src.NotSupported) == 0 || len(src.Servers) != 2 {
		t.Fatalf("sources %d %+v", code, src)
	}

	var imp imports.Import
	if code := a.sendRaw("POST", "/api/v1/imports/upload?kind=waywatch_json&name="+url.QueryEscape("history.json"), string(export), &imp); code != 201 {
		t.Fatalf("upload: %d", code)
	}
	if code := a.do("POST", "/api/v1/imports/"+itoa(imp.ID)+"/analyze", map[string]any{}, nil); code != 202 {
		t.Fatalf("analyze: %d", code)
	}
	imp = a.waitImport(imp.ID, imports.StatusReady)
	if imp.Summary.Staged != 1 || imp.ErrorCount != 0 {
		t.Fatalf("summary %+v errors %v", imp.Summary, imp.Errors)
	}

	var pv imports.Preview
	a.do("GET", "/api/v1/imports/"+itoa(imp.ID)+"/preview", nil, &pv)
	if len(pv.Servers) != 1 || pv.Servers[0].SuggestedID == nil || *pv.Servers[0].SuggestedID != home || pv.Servers[0].SuggestedBy != "name" {
		t.Fatalf("preview servers %+v", pv.Servers)
	}
	if pv.CanCreateUsers || len(pv.Users) != 1 || pv.Users[0].UserName != "=cmd|evil" {
		t.Fatalf("preview users %+v", pv.Users)
	}

	// Importing into the same server finds the play already recorded.
	m := pv.Mapping
	m.Servers = []imports.ServerDecision{{ServerKey: pv.Servers[0].ServerKey, TargetServerID: &home}}
	m.DefaultUserAction = imports.ActionUnlinked
	if code := a.do("POST", "/api/v1/imports/"+itoa(imp.ID)+"/mapping", m, nil); code != 200 {
		t.Fatalf("mapping: %d", code)
	}
	var dup imports.Duplicates
	a.do("GET", "/api/v1/imports/"+itoa(imp.ID)+"/duplicates", nil, &dup)
	if dup.Probable != 1 {
		t.Fatalf("duplicates %+v", dup)
	}
	if code := a.do("POST", "/api/v1/imports/"+itoa(imp.ID)+"/mapping", map[string]any{"servers": []any{}, "surprise": 1}, nil); code != 400 {
		t.Fatalf("unknown mapping field: %d", code)
	}

	// The fake adapter reports the session on every server, so "Other" has
	// the play too: importing it anyway needs probable duplicates kept.
	m.Servers[0].TargetServerID = &other
	m.SkipProbableDuplicates = false
	if code := a.do("POST", "/api/v1/imports/"+itoa(imp.ID)+"/mapping", m, nil); code != 200 {
		t.Fatalf("mapping: %d", code)
	}
	if code := a.do("POST", "/api/v1/imports/"+itoa(imp.ID)+"/commit", map[string]any{}, nil); code != 400 {
		t.Fatalf("unconfirmed commit: %d", code)
	}
	if code := a.do("POST", "/api/v1/imports/"+itoa(imp.ID)+"/commit", map[string]any{"confirm": true}, nil); code != 202 {
		t.Fatalf("commit: %d", code)
	}
	imp = a.waitImport(imp.ID, imports.StatusCommitted)
	if imp.Summary.Result == nil || imp.Summary.Result.Imported != 1 {
		t.Fatalf("result %+v", imp.Summary.Result)
	}

	var hist struct {
		Total int64
		Items []HistoryRow
	}
	a.do("GET", "/api/v1/history?server_id="+itoa(other), nil, &hist)
	if len(hist.Items) == 2 && hist.Items[0].Source == "live" {
		hist.Items = hist.Items[1:]
	}
	if hist.Total != 2 || hist.Items[0].Source != "import:waywatch-export" || hist.Items[0].Title != "A Film" || hist.Items[0].IPAddress != "" {
		t.Fatalf("imported history %+v", hist)
	}
	if hist.Items[0].SourceResolution != "" {
		t.Errorf("an export carries resolution labels only; dimensions must stay unknown: %q", hist.Items[0].SourceResolution)
	}
	var prov struct {
		Imported bool
		Source   string
		Details  map[string]any
		Import   struct {
			ID       int64
			Kind     string
			FileName string `json:"file_name"`
		}
	}
	if code := a.do("GET", "/api/v1/history/"+itoa(hist.Items[0].ID)+"/provenance", nil, &prov); code != 200 {
		t.Fatalf("provenance: %d", code)
	}
	if !prov.Imported || prov.Import.ID != imp.ID || prov.Import.Kind != "waywatch_json" || prov.Import.FileName != "history.json" || prov.Details["source_kind"] != "waywatch_json" {
		t.Fatalf("provenance %+v", prov)
	}
	var live struct{ Items []HistoryRow }
	a.do("GET", "/api/v1/history?server_id="+itoa(home), nil, &live)
	var liveProv struct{ Imported bool }
	if code := a.do("GET", "/api/v1/history/"+itoa(live.Items[0].ID)+"/provenance", nil, &liveProv); code != 200 || liveProv.Imported {
		t.Fatalf("live provenance %d %+v", code, liveProv)
	}

	if code := a.do("DELETE", "/api/v1/imports/"+itoa(imp.ID), nil, nil); code != 409 {
		t.Fatalf("delete committed: %d", code)
	}
	if code := a.do("POST", "/api/v1/imports/"+itoa(imp.ID)+"/rollback", map[string]any{}, nil); code != 400 {
		t.Fatalf("unconfirmed rollback: %d", code)
	}
	if code := a.do("POST", "/api/v1/imports/"+itoa(imp.ID)+"/rollback", map[string]any{"confirm": true}, nil); code != 202 {
		t.Fatalf("rollback: %d", code)
	}
	a.waitImport(imp.ID, imports.StatusRolledBack)
	a.do("GET", "/api/v1/history?server_id="+itoa(other), nil, &hist)
	if hist.Total != 1 {
		t.Fatalf("%d plays after rollback", hist.Total)
	}

	var audit struct {
		Entries []struct{ Action string }
	}
	a.do("GET", "/api/v1/audit", nil, &audit)
	seen := map[string]bool{}
	for _, it := range audit.Entries {
		seen[it.Action] = true
	}
	for _, want := range []string{"import.uploaded", "import.committed", "import.rolled_back"} {
		if !seen[want] {
			t.Errorf("audit log lacks %s", want)
		}
	}
}

func TestImportPermissionsAndErrors(t *testing.T) {
	e := newImportEnv(t)
	a := e.admin()
	srv := e.addServer(a, "Home")

	for _, role := range []string{"viewer", "operator"} {
		if code := a.do("POST", "/api/v1/accounts", map[string]any{"username": role, "password": role + "-password", "role_id": roleID(a, role)}, nil); code != 201 {
			t.Fatalf("create %s: %d", role, code)
		}
		c := e.client()
		c.login(role, role+"-password")
		if code := c.do("GET", "/api/v1/imports", nil, nil); code != 403 {
			t.Errorf("%s lists imports: %d", role, code)
		}
		if code := c.sendRaw("POST", "/api/v1/imports/upload?kind=jellystat", "[]", nil); code != 403 {
			t.Errorf("%s uploads: %d", role, code)
		}
	}

	// Uploads need the CSRF token like every other session request.
	noCSRF := e.client()
	noCSRF.login("admin", "admin-password-1")
	noCSRF.csrf = ""
	if code := noCSRF.sendRaw("POST", "/api/v1/imports/upload?kind=jellystat", "[]", nil); code != 403 {
		t.Errorf("upload without CSRF: %d", code)
	}

	if code := a.sendRaw("POST", "/api/v1/imports/upload?kind=tracearr", "x", nil); code != 400 {
		t.Errorf("unknown kind: %d", code)
	}
	// The fake Jellyfin adapter has no history reader.
	var apiErr struct{ Error struct{ Message string } }
	if code := a.do("POST", "/api/v1/imports/pull", map[string]any{"server_id": srv, "time_zone": "UTC"}, &apiErr); code != 400 || !strings.Contains(apiErr.Error.Message, "cannot read history") {
		t.Errorf("pull from a server without history: %d %q", code, apiErr.Error.Message)
	}
	if code := a.do("POST", "/api/v1/imports/pull", map[string]any{"server_id": 999, "time_zone": "UTC"}, nil); code != 404 {
		t.Errorf("pull from an unknown server: %d", code)
	}
	if code := a.do("GET", "/api/v1/imports/999", nil, nil); code != 404 {
		t.Errorf("unknown import: %d", code)
	}
	if code := a.do("POST", "/api/v1/imports/999/cancel", nil, nil); code != 409 {
		t.Errorf("cancel without a job: %d", code)
	}
	if code := a.do("GET", "/api/v1/history/999/provenance", nil, nil); code != 404 {
		t.Errorf("unknown play: %d", code)
	}
	if code := a.do("GET", "/api/v1/imports/targets/"+itoa(srv)+"/users?q=a", nil, nil); code != 200 {
		t.Errorf("target users: %d", code)
	}

	// Without the service the endpoints answer 503, not a crash.
	plain := newEnv(t)
	pa := plain.admin()
	if code := pa.do("GET", "/api/v1/imports", nil, nil); code != 503 {
		t.Errorf("imports disabled: %d", code)
	}
}
