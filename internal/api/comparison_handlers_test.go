package api

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
	"github.com/TaakoOfficial/waywatch/internal/analytics"
	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/backup"
	"github.com/TaakoOfficial/waywatch/internal/config"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/diagnostics"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/infra"
	"github.com/TaakoOfficial/waywatch/internal/notify"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
)

// newCompareEnv wires diagnostics with remote probes (infrastructure).
func newCompareEnv(t *testing.T) *env {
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
	tr := sessions.NewTracker(st, sessions.NewStore(db), hub, log, sessions.DefaultConfig(), time.Hour, 4)
	nt := notify.NewService(db, box, hub, st, log, notify.Options{TLSCheckDelay: -1})
	inf := infra.New(db, hub, log)
	diag := diagnostics.NewService(db, hub, st, log, "test", diagnostics.Options{ScheduleTick: -1})
	diag.UseProbes(inf)
	if err := nt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := tr.Start(ctx); err != nil {
		t.Fatal(err)
	}
	diag.Start(ctx)
	h := New(Deps{Config: &config.Config{}, DB: db, Auth: auth.NewService(db, box), Analytics: analytics.New(db), Backups: backup.New(db, t.TempDir()), Servers: st,
		Tracker: tr, Hub: hub, Notify: nt, Infra: inf, Log: log, Version: "test", Diagnostics: diag})
	srv := httptest.NewServer(h)
	t.Cleanup(func() {
		srv.Close()
		cancel()
		tr.Wait()
		nt.Wait()
		diag.Wait()
		db.Close()
	})
	return &env{t: t, srv: srv, db: db, tracker: tr, hub: hub}
}

func TestEndpointGroupsScopeAndPermissions(t *testing.T) {
	content := bytes.Repeat([]byte("0123456789abcdef"), 8192) // 128 KiB
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("CF-Ray", "8c1a2b3c4d5e6f70-AMS")
		w.Header().Set("CF-Cache-Status", "HIT")
		http.ServeContent(w, r, "probe.bin", time.Unix(0, 0), bytes.NewReader(content))
	}))
	defer target.Close()

	e := newCompareEnv(t)
	a := e.admin()
	sid := e.addServer(a, "One")
	other := e.addServer(a, "Two")
	op := e.account(a, "operator", "operator", nil)
	scoped := e.account(a, "scoped", "operator", []int64{other})
	viewer := e.account(a, "viewer", "viewer", nil)

	endpoint := func(label, kind string) int64 {
		var ep diagnostics.Endpoint
		in := map[string]any{"server_id": sid, "label": label, "kind": kind, "url": target.URL, "test_path": "/probe.bin",
			"limits": map[string]any{"max_bytes": 256 << 10, "max_seconds": 4, "parallel": 2, "max_mbps": 200}}
		if code := a.do("POST", "/api/v1/diagnostics/endpoints", in, &ep); code != 201 || !ep.AllowPrivate {
			t.Fatalf("endpoint: %d", code)
		}
		return ep.ID
	}
	cdn, origin := endpoint("CDN", "cdn"), endpoint("Origin", "origin")

	// A probe check linked to the server, with one result from an agent.
	ag := enrollAgent(t, e, a, []string{"probe"}, "Singapore")
	var chk infra.ProbeCheck
	if code := a.do("POST", "/api/v1/probes", map[string]any{"name": "Public URL", "kind": "http", "target": "https://media.example.com/health",
		"server_id": sid, "agent_ids": []int64{ag.AgentID}}, &chk); code != 201 {
		t.Fatalf("probe: %d", code)
	}
	lat := 120.0
	agentCall(t, e, "POST", "/api/v1/agent/probe-results", ag.Credential, agentproto.ProbeResults{Results: []agentproto.ProbeResult{
		{CheckID: chk.ID, TS: time.Now().UnixMilli(), OK: true, LatencyMS: &lat}}}, nil)

	in := map[string]any{"server_id": sid, "name": "Public paths", "endpoint_ids": []int64{cdn, origin}}
	if code := viewer.do("POST", "/api/v1/diagnostics/groups", in, nil); code != 403 {
		t.Fatalf("viewer creates group: %d", code)
	}
	if code := scoped.do("POST", "/api/v1/diagnostics/groups", in, nil); code != 400 {
		t.Fatalf("out-of-scope create: %d", code)
	}
	in["probe_check_ids"] = []int64{chk.ID}
	if code := op.do("POST", "/api/v1/diagnostics/groups", in, nil); code != 403 {
		t.Fatalf("operator attaches probes: %d", code)
	}
	var g diagnostics.Group
	if code := a.do("POST", "/api/v1/diagnostics/groups", in, &g); code != 201 || len(g.ProbeCheckIDs) != 1 {
		t.Fatalf("admin creates group: %d %+v", code, g)
	}
	gp := "/api/v1/diagnostics/groups/" + itoa(g.ID)

	// Probe options: only with infrastructure.manage.
	var opts struct{ Checks []map[string]any }
	op.do("GET", "/api/v1/diagnostics/probe-options?server_id="+itoa(sid), nil, &opts)
	if len(opts.Checks) != 0 {
		t.Fatalf("operator probe options: %+v", opts)
	}
	a.do("GET", "/api/v1/diagnostics/probe-options?server_id="+itoa(sid), nil, &opts)
	if len(opts.Checks) != 1 {
		t.Fatalf("admin probe options: %+v", opts)
	}

	// Out of scope: the group does not exist for the scoped account.
	for _, c := range []struct{ method, path string }{
		{"PATCH", gp}, {"DELETE", gp + "?confirm=true"}, {"POST", gp + "/compare"}, {"GET", gp + "/comparisons"}, {"GET", gp + "/trend"},
	} {
		if code := scoped.do(c.method, c.path, in, nil); code != 404 {
			t.Fatalf("scoped %s %s: %d", c.method, c.path, code)
		}
	}
	var list struct{ Groups []diagnostics.Group }
	scoped.do("GET", "/api/v1/diagnostics/groups", nil, &list)
	if len(list.Groups) != 0 {
		t.Fatalf("scoped list: %+v", list.Groups)
	}
	if code := scoped.do("GET", "/api/v1/diagnostics/groups?server_id="+itoa(sid), nil, nil); code != 404 {
		t.Fatalf("scoped list by server: %d", code)
	}

	// The operator may save the group as long as the probes stay.
	in["name"] = "Renamed"
	if code := op.do("PATCH", gp, in, &g); code != 200 || g.Name != "Renamed" {
		t.Fatalf("operator save: %d", code)
	}
	in["probe_check_ids"] = []int64{}
	if code := op.do("PATCH", gp, in, nil); code != 403 {
		t.Fatalf("operator detaches probes: %d", code)
	}

	var c diagnostics.Comparison
	if code := op.do("POST", gp+"/compare", nil, &c); code != 200 {
		t.Fatalf("compare: %d", code)
	}
	if len(c.Endpoints) != 2 || !c.RegionalHidden || len(c.Regional) != 0 || c.ObservedFrom != "Waywatch host" {
		t.Fatalf("operator comparison: %+v", c)
	}
	if code := op.do("POST", gp+"/compare", nil, nil); code != 429 {
		t.Fatalf("immediate rerun: %d", code)
	}
	var full diagnostics.Comparison
	a.do("GET", "/api/v1/diagnostics/comparisons/"+itoa(c.ID), nil, &full)
	if len(full.Regional) != 1 || full.Regional[0].Location != "Singapore" || full.RegionalNote == "" {
		t.Fatalf("admin regional rows: %+v", full.Regional)
	}
	if code := scoped.do("GET", "/api/v1/diagnostics/comparisons/"+itoa(c.ID), nil, nil); code != 404 {
		t.Fatalf("scoped comparison: %d", code)
	}
	var trend struct {
		Series []diagnostics.TrendSeries
	}
	if code := op.do("GET", gp+"/trend", nil, &trend); code != 200 || len(trend.Series) != 2 || len(trend.Series[0].Points) != 1 {
		t.Fatalf("trend: %+v", trend)
	}

	if code := op.do("DELETE", gp, nil, nil); code != 400 {
		t.Fatalf("delete without confirm: %d", code)
	}
	if code := op.do("DELETE", gp+"?confirm=true", nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
}
