package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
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
	"github.com/TaakoOfficial/waywatch/internal/diagnostics"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/incidents"
	"github.com/TaakoOfficial/waywatch/internal/notify"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
)

// newOpsEnv is newEnv plus the incidents and diagnostics services.
func newOpsEnv(t *testing.T) *env {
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
	tr := sessions.NewTracker(st, store, hub, log, sessions.DefaultConfig(), time.Hour, 4)
	inc := incidents.NewService(db, hub, st, log, incidents.Options{})
	diag := diagnostics.NewService(db, hub, st, log, "test", diagnostics.Options{})
	nt := notify.NewService(db, box, hub, st, log, notify.Options{TLSCheckDelay: -1, Maintenance: inc})
	if err := nt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := inc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	diag.Start(ctx)
	if err := tr.Start(ctx); err != nil {
		t.Fatal(err)
	}
	h := New(Deps{Config: &config.Config{}, DB: db, Auth: auth.NewService(db, box), Analytics: analytics.New(db), Backups: backup.New(db, t.TempDir()), Servers: st,
		Tracker: tr, Hub: hub, Notify: nt, Log: log, Version: "test", Incidents: inc, Diagnostics: diag})
	srv := httptest.NewServer(h)
	t.Cleanup(func() {
		srv.Close()
		cancel()
		tr.Wait()
		nt.Wait()
		inc.Wait()
		diag.Wait()
		db.Close()
	})
	return &env{t: t, srv: srv, db: db, tracker: tr, hub: hub}
}

func (e *env) account(a *client, name, role string, scope []int64) *client {
	e.t.Helper()
	body := map[string]any{"username": name, "password": name + "-password-1", "role_id": e.roleID(a, role)}
	if scope != nil {
		body["server_scope"] = scope
	}
	if code := a.do("POST", "/api/v1/accounts", body, nil); code != 201 {
		e.t.Fatalf("create %s: %d", name, code)
	}
	c := e.client()
	c.login(name, name+"-password-1")
	return c
}

func (e *env) raw(path string) (int, string) {
	e.t.Helper()
	resp, err := http.Get(e.srv.URL + path)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestPublicStatusPageOptInAndNoLeaks(t *testing.T) {
	e := newOpsEnv(t)
	a := e.admin()
	sid := e.addServer(a, "Basement NAS")

	// Disabled by default: the public endpoint does not exist.
	if code, _ := e.raw("/api/v1/public/status"); code != 404 {
		t.Fatalf("disabled status page: %d", code)
	}

	// One private incident with internal details, one public incident.
	var priv, pub incidents.Incident
	if code := a.do("POST", "/api/v1/incidents", map[string]any{"title": "Disk array fault on 192.168.1.5", "severity": "major",
		"server_ids": []int64{sid}, "body": "secret notes: admin rebooted http://192.168.1.5:8096"}, &priv); code != 201 {
		t.Fatalf("create private incident: %d", code)
	}
	if code := a.do("POST", "/api/v1/incidents", map[string]any{"title": "Transcoder overload on Basement NAS", "severity": "minor",
		"server_ids": []int64{sid}, "body": "internal: ffmpeg pegged at 100%", "public": true, "public_title": "Slow playback"}, &pub); code != 201 {
		t.Fatalf("create public incident: %d", code)
	}
	if code := a.do("POST", "/api/v1/incidents/"+itoa(pub.ID)+"/updates", map[string]any{"body": "We are adding capacity.", "public": true}, nil); code != 200 {
		t.Fatalf("public update: %d", code)
	}
	if code := a.do("POST", "/api/v1/incidents/"+itoa(pub.ID)+"/updates", map[string]any{"body": "private: user alice complained"}, nil); code != 200 {
		t.Fatalf("private update: %d", code)
	}

	cfg := map[string]any{"enabled": true, "title": "Family streaming", "components": []map[string]any{{"server_id": sid, "display_name": "Movies"}},
		"show_uptime": true, "history_days": 14, "accent_color": "#3366ff"}
	if code := a.do("PATCH", "/api/v1/status-page", cfg, nil); code != 200 {
		t.Fatalf("save status page: %d", code)
	}
	code, body := e.raw("/api/v1/public/status")
	if code != 200 {
		t.Fatalf("enabled status page: %d %s", code, body)
	}
	for _, want := range []string{"Family streaming", "Movies", "Slow playback", "We are adding capacity."} {
		if !strings.Contains(body, want) {
			t.Errorf("public status lacks %q: %s", want, body)
		}
	}
	for _, leak := range []string{"Basement", "192.168", "8096", "secret", "Disk array", "Transcoder overload", "ffmpeg", "alice",
		"admin", "server_id", `"id"`, "evidence", "author", "http://"} {
		if strings.Contains(body, leak) {
			t.Errorf("public status leaks %q: %s", leak, body)
		}
	}
	// The response must be plain JSON the static page can fetch.
	var doc map[string]any
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}

	// Unauthenticated callers cannot reach the administrative endpoints.
	if code, _ := e.raw("/api/v1/incidents"); code != 401 {
		t.Fatalf("incidents without session: %d", code)
	}
	if code, _ := e.raw("/api/v1/status-page"); code != 401 {
		t.Fatalf("status page config without session: %d", code)
	}

	cfg["enabled"] = false
	if code := a.do("PATCH", "/api/v1/status-page", cfg, nil); code != 200 {
		t.Fatalf("disable status page: %d", code)
	}
	if code, _ := e.raw("/api/v1/public/status"); code != 404 {
		t.Fatalf("status page after disabling: %d", code)
	}

	// Invalid configurations are rejected.
	bad := map[string]any{"enabled": true, "title": "x", "components": []map[string]any{{"server_id": 999, "display_name": "Ghost"}}, "history_days": 14}
	if code := a.do("PATCH", "/api/v1/status-page", bad, nil); code != 400 {
		t.Fatalf("unknown server on status page: %d", code)
	}
}

func TestIncidentPermissionsAndConfirmation(t *testing.T) {
	e := newOpsEnv(t)
	a := e.admin()
	s1 := e.addServer(a, "One")
	s2 := e.addServer(a, "Two")
	viewer := e.account(a, "viewer", "viewer", nil)
	op := e.account(a, "operator", "operator", nil)
	scoped := e.account(a, "scoped", "operator", []int64{s2})

	if code := viewer.do("GET", "/api/v1/incidents", nil, nil); code != 200 {
		t.Fatalf("viewer list incidents: %d", code)
	}
	if code := viewer.do("GET", "/api/v1/uptime", nil, nil); code != 200 {
		t.Fatalf("viewer uptime: %d", code)
	}
	if code := viewer.do("POST", "/api/v1/incidents", map[string]any{"title": "x", "severity": "minor"}, nil); code != 403 {
		t.Fatalf("viewer create incident: %d", code)
	}
	if code := op.do("GET", "/api/v1/status-page", nil, nil); code != 403 {
		t.Fatalf("operator reads status page config: %d", code)
	}

	var inc incidents.Incident
	if code := op.do("POST", "/api/v1/incidents", map[string]any{"title": "Router swap", "severity": "minor", "server_ids": []int64{s1}}, &inc); code != 201 {
		t.Fatalf("operator create incident: %d", code)
	}
	var global incidents.Incident
	if code := op.do("POST", "/api/v1/incidents", map[string]any{"title": "ISP outage", "severity": "critical"}, &global); code != 201 {
		t.Fatalf("operator create global incident: %d", code)
	}

	// Scoped accounts see global incidents and their own servers' only.
	if code := scoped.do("GET", "/api/v1/incidents/"+itoa(inc.ID), nil, nil); code != 404 {
		t.Fatalf("scoped sees other server's incident: %d", code)
	}
	if code := scoped.do("GET", "/api/v1/incidents/"+itoa(global.ID), nil, nil); code != 200 {
		t.Fatalf("scoped reads global incident: %d", code)
	}
	if code := scoped.do("POST", "/api/v1/incidents/"+itoa(global.ID)+"/updates", map[string]any{"body": "hi"}, nil); code != 403 {
		t.Fatalf("scoped updates global incident: %d", code)
	}
	if code := scoped.do("POST", "/api/v1/incidents", map[string]any{"title": "Mine", "severity": "minor", "server_ids": []int64{s1}}, nil); code != 403 {
		t.Fatalf("scoped creates incident for another server: %d", code)
	}
	var list struct{ Incidents []incidents.Incident }
	scoped.do("GET", "/api/v1/incidents", nil, &list)
	if len(list.Incidents) != 1 || list.Incidents[0].ID != global.ID {
		t.Fatalf("scoped list: %+v", list.Incidents)
	}
	var up struct {
		Servers []struct {
			ServerID int64 `json:"server_id"`
		}
	}
	scoped.do("GET", "/api/v1/uptime", nil, &up)
	if len(up.Servers) != 1 || up.Servers[0].ServerID != s2 {
		t.Fatalf("scoped uptime: %+v", up.Servers)
	}

	// Resolve, then delete only with confirmation.
	var res incidents.Incident
	if code := op.do("POST", "/api/v1/incidents/"+itoa(inc.ID)+"/updates", map[string]any{"body": "Done.", "resolve": true}, &res); code != 200 || res.Status != incidents.StatusResolved {
		t.Fatalf("resolve: %d %s", code, res.Status)
	}
	if code := op.do("DELETE", "/api/v1/incidents/"+itoa(inc.ID), nil, nil); code != 400 {
		t.Fatalf("delete without confirm: %d", code)
	}
	if code := viewer.do("DELETE", "/api/v1/incidents/"+itoa(inc.ID)+"?confirm=true", nil, nil); code != 403 {
		t.Fatalf("viewer delete: %d", code)
	}
	if code := op.do("DELETE", "/api/v1/incidents/"+itoa(inc.ID)+"?confirm=true", nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code := op.do("GET", "/api/v1/incidents/"+itoa(inc.ID), nil, nil); code != 404 {
		t.Fatalf("deleted incident still there: %d", code)
	}

	// Maintenance windows.
	now := time.Now().UnixMilli()
	var mw incidents.Window
	if code := op.do("POST", "/api/v1/maintenance", map[string]any{"title": "Upgrade", "starts_at": now, "ends_at": now + 3600_000, "server_ids": []int64{s1}}, &mw); code != 201 {
		t.Fatalf("create window: %d", code)
	}
	if mw.State != "active" {
		t.Fatalf("window state %q", mw.State)
	}
	if code := scoped.do("POST", "/api/v1/maintenance", map[string]any{"title": "All", "starts_at": now, "ends_at": now + 3600_000, "server_ids": nil}, nil); code != 403 {
		t.Fatalf("scoped creates window for every server: %d", code)
	}
	if code := op.do("POST", "/api/v1/maintenance", map[string]any{"title": "Bad", "starts_at": now + 10, "ends_at": now}, nil); code != 400 {
		t.Fatalf("window ending before start: %d", code)
	}
	var wins struct{ Windows []incidents.Window }
	viewer.do("GET", "/api/v1/maintenance", nil, &wins)
	if len(wins.Windows) != 1 {
		t.Fatalf("windows: %+v", wins.Windows)
	}
	if code := op.do("DELETE", "/api/v1/maintenance/"+itoa(mw.ID), nil, nil); code != 400 {
		t.Fatalf("delete window without confirm: %d", code)
	}
	if code := op.do("DELETE", "/api/v1/maintenance/"+itoa(mw.ID)+"?confirm=true", nil, nil); code != 204 {
		t.Fatalf("delete window: %d", code)
	}

	// Every action is audited.
	var n int
	_ = e.db.R.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action LIKE 'incident.%' OR action LIKE 'maintenance.%'`).Scan(&n)
	if n < 5 {
		t.Fatalf("audit entries: %d", n)
	}
}

func TestEndpointPrivateTargetNeedsServersManage(t *testing.T) {
	content := bytes.Repeat([]byte("0123456789abcdef"), 4096) // 64 KiB
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "probe.bin", time.Unix(0, 0), bytes.NewReader(content))
	}))
	defer target.Close()

	e := newOpsEnv(t)
	a := e.admin()
	sid := e.addServer(a, "One")
	op := e.account(a, "operator", "operator", nil)
	viewer := e.account(a, "viewer", "viewer", nil)

	in := map[string]any{"server_id": sid, "label": "Loopback", "kind": "origin", "url": target.URL, "test_path": "/probe.bin",
		"limits": map[string]any{"max_bytes": 256 << 10, "max_seconds": 4, "parallel": 2, "max_mbps": 200}}
	if code := viewer.do("POST", "/api/v1/diagnostics/endpoints", in, nil); code != 403 {
		t.Fatalf("viewer creates endpoint: %d", code)
	}
	var opEp, adminEp diagnostics.Endpoint
	if code := op.do("POST", "/api/v1/diagnostics/endpoints", in, &opEp); code != 201 {
		t.Fatalf("operator creates endpoint: %d", code)
	}
	if opEp.AllowPrivate {
		t.Fatal("an account without servers.manage must not reach private targets")
	}
	var res diagnostics.Result
	if code := op.do("POST", "/api/v1/diagnostics/endpoints/"+itoa(opEp.ID)+"/run", nil, &res); code != 200 {
		t.Fatalf("run: %d", code)
	}
	if res.OK || res.Connect == nil || !res.Connect.Blocked {
		t.Fatalf("loopback target was not blocked: %+v", res.Connect)
	}
	if res.ObservedFrom != "Waywatch host" {
		t.Fatalf("observed_from %q", res.ObservedFrom)
	}
	// A second run right away is refused.
	if code := op.do("POST", "/api/v1/diagnostics/endpoints/"+itoa(opEp.ID)+"/run", nil, nil); code != 429 {
		t.Fatalf("immediate rerun: %d", code)
	}

	in["label"] = "Loopback (admin)"
	if code := a.do("POST", "/api/v1/diagnostics/endpoints", in, &adminEp); code != 201 || !adminEp.AllowPrivate {
		t.Fatalf("admin creates endpoint: %d %v", code, adminEp.AllowPrivate)
	}
	res = diagnostics.Result{}
	if code := a.do("POST", "/api/v1/diagnostics/endpoints/"+itoa(adminEp.ID)+"/run", nil, &res); code != 200 {
		t.Fatalf("admin run: %d", code)
	}
	if !res.OK || res.HTTP == nil || (res.HTTP.Status != 200 && res.HTTP.Status != 206) || res.BytesTotal > 256<<10+2*64<<10 {
		t.Fatalf("admin run result: ok=%v http=%+v bytes=%d errors=%v", res.OK, res.HTTP, res.BytesTotal, res.Errors)
	}

	// An operator saving the admin's endpoint drops private access.
	var saved diagnostics.Endpoint
	if code := op.do("PATCH", "/api/v1/diagnostics/endpoints/"+itoa(adminEp.ID), in, &saved); code != 200 || saved.AllowPrivate {
		t.Fatalf("operator save: %d allow_private=%v", code, saved.AllowPrivate)
	}

	var results struct{ Results []diagnostics.ResultSummary }
	op.do("GET", "/api/v1/diagnostics/endpoints/"+itoa(opEp.ID)+"/results", nil, &results)
	if len(results.Results) != 1 {
		t.Fatalf("results: %d", len(results.Results))
	}

	// Limits above the hard maximum are rejected.
	in["limits"] = map[string]any{"max_bytes": 1 << 40, "max_seconds": 4, "parallel": 2, "max_mbps": 200}
	if code := op.do("POST", "/api/v1/diagnostics/endpoints", in, nil); code != 400 {
		t.Fatalf("unbounded limits accepted: %d", code)
	}

	if code := op.do("DELETE", "/api/v1/diagnostics/endpoints/"+itoa(opEp.ID), nil, nil); code != 400 {
		t.Fatalf("delete without confirm: %d", code)
	}
	if code := op.do("DELETE", "/api/v1/diagnostics/endpoints/"+itoa(opEp.ID)+"?confirm=true", nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
}

func TestDiagnosticsOverviewAndPlay(t *testing.T) {
	e := newOpsEnv(t)
	a := e.admin()
	sid := e.addServer(a, "One")
	viewer := e.account(a, "viewer", "viewer", nil)
	if code := viewer.do("GET", "/api/v1/diagnostics/overview", nil, nil); code != 403 {
		t.Fatalf("viewer overview: %d", code)
	}
	var ov diagnostics.Overview
	if code := a.do("GET", "/api/v1/diagnostics/overview?server_id="+itoa(sid), nil, &ov); code != 200 {
		t.Fatalf("overview: %d", code)
	}
	if ov.ObservedFrom == "" || ov.Summary.Plays != 0 || ov.Findings == nil || ov.Flagged == nil {
		t.Fatalf("overview: %+v", ov)
	}
	if code := a.do("GET", "/api/v1/diagnostics/overview?from=10&to=5", nil, nil); code != 400 {
		t.Fatalf("inverted range: %d", code)
	}
	if code := a.do("GET", "/api/v1/diagnostics/overview?from=0&to="+itoa(100*24*3600_000), nil, nil); code != 400 {
		t.Fatalf("range over 90 days: %d", code)
	}
	if code := a.do("GET", "/api/v1/diagnostics/plays/12345", nil, nil); code != 404 {
		t.Fatalf("unknown play: %d", code)
	}
}

func TestOpenAPIListsOpsRoutes(t *testing.T) {
	e := newOpsEnv(t)
	a := e.admin()
	var doc struct {
		Paths map[string]map[string]map[string]any `json:"paths"`
	}
	a.do("GET", "/api/v1/openapi.json", nil, &doc)
	for _, p := range []string{"/api/v1/diagnostics/overview", "/api/v1/diagnostics/endpoints/{id}/run", "/api/v1/incidents/{id}/updates",
		"/api/v1/uptime", "/api/v1/maintenance", "/api/v1/status-page", "/api/v1/public/status"} {
		if doc.Paths[p] == nil {
			t.Errorf("openapi lacks %s", p)
		}
	}
	if sec, ok := doc.Paths["/api/v1/public/status"]["get"]["security"].([]any); !ok || len(sec) != 0 {
		t.Errorf("public status should need no authentication: %v", doc.Paths["/api/v1/public/status"]["get"]["security"])
	}
}
