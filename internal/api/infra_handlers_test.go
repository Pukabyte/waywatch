package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
	"github.com/TaakoOfficial/waywatch/internal/analytics"
	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/backup"
	"github.com/TaakoOfficial/waywatch/internal/config"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/infra"
	"github.com/TaakoOfficial/waywatch/internal/notify"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
)

// newInfraEnv is newEnv with the infrastructure service wired in.
func newInfraEnv(t *testing.T) (*env, *infra.Service) {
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
	if err := nt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := tr.Start(ctx); err != nil {
		t.Fatal(err)
	}
	inf := infra.New(db, hub, log)
	h := New(Deps{Config: &config.Config{}, DB: db, Auth: auth.NewService(db, box), Analytics: analytics.New(db), Backups: backup.New(db, t.TempDir()), Servers: st,
		Tracker: tr, Hub: hub, Notify: nt, Infra: inf, Log: log, Version: "test"})
	srv := httptest.NewServer(h)
	t.Cleanup(func() {
		srv.Close()
		cancel()
		tr.Wait()
		nt.Wait()
		db.Close()
	})
	return &env{t: t, srv: srv, db: db, tracker: tr, hub: hub}, inf
}

// agentCall sends a request with an agent credential.
func agentCall(t *testing.T, e *env, method, path, cred string, body any, out any) int {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = strings.NewReader(string(b))
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, r)
	req.Header.Set("Content-Type", "application/json")
	if cred != "" {
		req.Header.Set("Authorization", "Bearer "+cred)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if out != nil && resp.StatusCode < 300 {
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatalf("decode %s: %v", b, err)
		}
	}
	return resp.StatusCode
}

func enrollAgent(t *testing.T, e *env, admin *client, roles []string, location string) agentproto.EnrollResponse {
	t.Helper()
	var created struct {
		Token string `json:"token"`
	}
	if code := admin.do("POST", "/api/v1/agents/enrollments", map[string]any{"name": "", "roles": roles, "location": location}, &created); code != 201 {
		t.Fatalf("create enrollment: %d", code)
	}
	if !strings.HasPrefix(created.Token, agentproto.EnrollTokenPrefix) {
		t.Fatalf("token %q", created.Token)
	}
	var resp agentproto.EnrollResponse
	if code := agentCall(t, e, "POST", "/api/v1/agent/enroll", "", agentproto.EnrollRequest{Token: created.Token, Hostname: "media-host", OS: "linux", Arch: "amd64", Version: "test"}, &resp); code != 201 {
		t.Fatalf("enroll: %d", code)
	}
	// Single use.
	if code := agentCall(t, e, "POST", "/api/v1/agent/enroll", "", agentproto.EnrollRequest{Token: created.Token}, nil); code != 401 {
		t.Fatalf("second enroll with the same token: %d", code)
	}
	return resp
}

func TestAgentEnrollReportRevoke(t *testing.T) {
	e, _ := newInfraEnv(t)
	admin := e.admin()
	sub := e.hub.Subscribe(64, func(ev events.Event) bool { return ev.Topic == events.TopicAgentStatus })
	defer sub.Close()

	ag := enrollAgent(t, e, admin, []string{"metrics"}, "Home")
	if ag.Name != "media-host" || !strings.HasPrefix(ag.Credential, agentproto.CredentialPrefix) {
		t.Fatalf("%+v", ag)
	}
	select {
	case ev := <-sub.C:
		if ev.Data.(infra.AgentStatusEvent).Status != "enrolled" {
			t.Fatalf("%+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no agent.status event")
	}

	now := time.Now().UnixMilli()
	rep := agentproto.Report{Version: "1.0", Hostname: "media-host", OS: "linux", Arch: "amd64", Roles: []string{"metrics"},
		Capabilities: []agentproto.Capability{{ID: "cpu", Supported: true, Source: "/proc/stat"}},
		Samples: []agentproto.Sample{
			{TS: now - 30_000, Values: []agentproto.Value{{Metric: agentproto.CPUPercent, Value: 10}, {Metric: agentproto.DiskPercent, Label: "/", Value: 50}}},
			{TS: now, Values: []agentproto.Value{{Metric: agentproto.CPUPercent, Value: 30}, {Metric: "made.up_metric", Value: 1}}},
			{TS: now - 48*3600_000, Values: []agentproto.Value{{Metric: agentproto.CPUPercent, Value: 99}}}, // outside the clock window
		}}
	var rr agentproto.ReportResponse
	if code := agentCall(t, e, "POST", "/api/v1/agent/report", ag.Credential, rep, &rr); code != 200 {
		t.Fatalf("report: %d", code)
	}
	if rr.Accepted != 2 || rr.IntervalSeconds != 30 || rr.ProbesRevision == "" {
		t.Fatalf("%+v", rr)
	}

	var list struct {
		Agents []struct {
			infra.Agent
			Latest []infra.LatestValue `json:"latest"`
		} `json:"agents"`
	}
	if code := admin.do("GET", "/api/v1/agents", nil, &list); code != 200 || len(list.Agents) != 1 {
		t.Fatalf("list: %d %+v", code, list)
	}
	a := list.Agents[0]
	if a.Status != "online" || a.Location != "Home" || a.Version != "1.0" || len(a.Capabilities) != 1 || len(a.Latest) != 1 || a.Latest[0].Value != 30 {
		t.Fatalf("%+v", a)
	}
	var series infra.SeriesResult
	if code := admin.do("GET", fmt.Sprintf("/api/v1/agents/%d/metrics?metric=cpu.percent&from=%d", ag.AgentID, now-3600_000), nil, &series); code != 200 {
		t.Fatalf("metrics: %d", code)
	}
	if series.Resolution != 0 || len(series.Series) != 1 || len(series.Series[0].Points) != 2 {
		t.Fatalf("%+v", series)
	}

	// The agent credential is not a user API token, and a user token is not
	// an agent credential.
	userTok := e.client()
	userTok.tok = ag.Credential
	if code := userTok.do("GET", "/api/v1/agents", nil, nil); code != 401 {
		t.Fatalf("agent credential accepted as user token: %d", code)
	}
	var tok struct{ Token string }
	if code := admin.do("POST", "/api/v1/auth/tokens", map[string]any{"name": "t", "scopes": []string{"infrastructure.manage"}}, &tok); code != 201 {
		t.Fatalf("token: %d", code)
	}
	if code := agentCall(t, e, "POST", "/api/v1/agent/report", tok.Token, rep, nil); code != 401 {
		t.Fatalf("user token accepted as agent credential: %d", code)
	}
	// A session cookie is not an agent credential either.
	if code := admin.do("POST", "/api/v1/agent/report", rep, nil); code != 401 {
		t.Fatalf("session accepted on agent endpoint: %d", code)
	}

	// Metrics-only agents cannot fetch work or post probe results.
	var as agentproto.ProbeAssignments
	if code := agentCall(t, e, "GET", "/api/v1/agent/probes", ag.Credential, nil, &as); code != 200 || len(as.Checks) != 0 {
		t.Fatalf("assignments: %d %+v", code, as)
	}
	if code := agentCall(t, e, "POST", "/api/v1/agent/probe-results", ag.Credential, agentproto.ProbeResults{}, nil); code != 403 {
		t.Fatalf("probe results without probe role: %d", code)
	}

	// Oversized bodies are refused.
	huge := agentproto.Report{Hostname: strings.Repeat("x", agentproto.MaxReportBytes+10)}
	if code := agentCall(t, e, "POST", "/api/v1/agent/report", ag.Credential, huge, nil); code != 413 {
		t.Fatalf("oversized report: %d", code)
	}

	// Revoke requires confirmation, then the credential stops working.
	path := fmt.Sprintf("/api/v1/agents/%d/revoke", ag.AgentID)
	if code := admin.do("POST", path, map[string]any{"confirm": false}, nil); code != 400 {
		t.Fatalf("revoke without confirm: %d", code)
	}
	if code := admin.do("POST", path, map[string]any{"confirm": true}, nil); code != 200 {
		t.Fatalf("revoke: %d", code)
	}
	if code := agentCall(t, e, "POST", "/api/v1/agent/report", ag.Credential, agentproto.Report{}, nil); code != 401 {
		t.Fatalf("revoked agent accepted: %d", code)
	}
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-sub.C:
			if ev.Data.(infra.AgentStatusEvent).Status == "revoked" {
				goto deleted
			}
		case <-deadline:
			t.Fatal("no revoked event")
		}
	}
deleted:
	if code := admin.do("DELETE", fmt.Sprintf("/api/v1/agents/%d?confirm=wrong", ag.AgentID), nil, nil); code != 400 {
		t.Fatalf("delete without confirmation: %d", code)
	}
	if code := admin.do("DELETE", fmt.Sprintf("/api/v1/agents/%d?confirm=media-host", ag.AgentID), nil, nil); code != 200 {
		t.Fatalf("delete: %d", code)
	}
}

func TestEnrollmentExpiryAndPermissions(t *testing.T) {
	e, inf := newInfraEnv(t)
	admin := e.admin()
	// A viewer without infrastructure.manage is refused.
	var roles struct {
		Roles []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"roles"`
	}
	admin.do("GET", "/api/v1/roles", nil, &roles)
	var viewer int64
	for _, r := range roles.Roles {
		if r.Name == "viewer" {
			viewer = r.ID
		}
	}
	if viewer != 0 {
		admin.do("POST", "/api/v1/accounts", map[string]any{"username": "view", "password": "viewer-password-1", "role_id": viewer}, nil)
		v := e.client()
		v.login("view", "viewer-password-1")
		if code := v.do("GET", "/api/v1/agents", nil, nil); code != 403 {
			t.Fatalf("viewer listed agents: %d", code)
		}
	}
	if code := admin.do("POST", "/api/v1/agents/enrollments", map[string]any{"roles": []string{"root"}}, nil); code != 400 {
		t.Fatalf("bad role accepted: %d", code)
	}
	raw, _, err := inf.CreateEnrollment(context.Background(), 0, infra.EnrollmentInput{Roles: []string{"probe"}, TTLMinutes: 5})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.W.Exec(`UPDATE infra_enrollments SET expires_at = 1`); err != nil {
		t.Fatal(err)
	}
	if code := agentCall(t, e, "POST", "/api/v1/agent/enroll", "", agentproto.EnrollRequest{Token: raw}, nil); code != 401 {
		t.Fatalf("expired token accepted: %d", code)
	}
}

func TestProbeChecksRegionsAndScope(t *testing.T) {
	e, _ := newInfraEnv(t)
	admin := e.admin()
	us := enrollAgent(t, e, admin, []string{"probe"}, "United States")
	eu := enrollAgent(t, e, admin, []string{"probe", "metrics"}, "Europe")
	sub := e.hub.Subscribe(64, func(ev events.Event) bool {
		return ev.Topic == events.TopicProbeStatus || ev.Topic == events.TopicProbeResult
	})
	defer sub.Close()

	var kinds struct {
		Kinds []infra.ProbeKindInfo `json:"kinds"`
	}
	admin.do("GET", "/api/v1/probes/kinds", nil, &kinds)
	route := false
	for _, k := range kinds.Kinds {
		if k.Kind == "route" && !k.Available && k.Reason != "" {
			route = true
		}
	}
	if !route {
		t.Fatal("route diagnostics must be listed as unavailable with a reason")
	}

	if code := admin.do("POST", "/api/v1/probes", map[string]any{"name": "Big download", "kind": "throughput", "target": "https://cdn.example.com/f", "config": map[string]any{"max_bytes": 1 << 40}}, nil); code != 400 {
		t.Fatalf("unbounded throughput accepted: %d", code)
	}
	var chk infra.ProbeCheck
	if code := admin.do("POST", "/api/v1/probes", map[string]any{"name": "Jellyfin health", "kind": "http", "target": "https://media.example.com/health"}, &chk); code != 201 {
		t.Fatalf("create: %d", code)
	}
	var only infra.ProbeCheck
	if code := admin.do("POST", "/api/v1/probes", map[string]any{"name": "EU only", "kind": "tcp", "target": "media.example.com:443", "agent_ids": []int64{eu.AgentID}}, &only); code != 201 {
		t.Fatalf("create scoped: %d", code)
	}

	var as agentproto.ProbeAssignments
	agentCall(t, e, "GET", "/api/v1/agent/probes", us.Credential, nil, &as)
	if len(as.Checks) != 1 || as.Checks[0].ID != chk.ID || as.Checks[0].Config.Method != "GET" {
		t.Fatalf("US assignments: %+v", as)
	}
	agentCall(t, e, "GET", "/api/v1/agent/probes", eu.Credential, nil, &as)
	if len(as.Checks) != 2 {
		t.Fatalf("EU assignments: %+v", as)
	}

	now := time.Now().UnixMilli()
	lat := 42.0
	post := func(cred string, results ...agentproto.ProbeResult) agentproto.ProbeResultsResponse {
		var out agentproto.ProbeResultsResponse
		if code := agentCall(t, e, "POST", "/api/v1/agent/probe-results", cred, agentproto.ProbeResults{Results: results}, &out); code != 200 {
			t.Fatalf("results: %d", code)
		}
		return out
	}
	// The US agent may not report for the EU-only check.
	r := post(us.Credential, agentproto.ProbeResult{CheckID: chk.ID, TS: now, OK: true, LatencyMS: &lat},
		agentproto.ProbeResult{CheckID: only.ID, TS: now, OK: false})
	if r.Accepted != 1 || r.Rejected != 1 {
		t.Fatalf("%+v", r)
	}
	post(eu.Credential, agentproto.ProbeResult{CheckID: chk.ID, TS: now, OK: false, Error: "timed out"})

	var view struct {
		Status  string               `json:"status"`
		Regions []infra.RegionStatus `json:"regions"`
	}
	admin.do("GET", fmt.Sprintf("/api/v1/probes/%d", chk.ID), nil, &view)
	if view.Status != infra.CheckPartial || len(view.Regions) != 2 {
		t.Fatalf("regional failure should be partial: %+v", view)
	}
	for _, reg := range view.Regions {
		want := map[string]string{"Europe": infra.CheckDown, "United States": infra.CheckOK}[reg.Location]
		if reg.Status != want {
			t.Fatalf("region %s = %s, want %s", reg.Location, reg.Status, want)
		}
	}
	// Both regions failing is a full outage.
	post(us.Credential, agentproto.ProbeResult{CheckID: chk.ID, TS: now + 1000, OK: false, Error: "connection refused"})
	admin.do("GET", fmt.Sprintf("/api/v1/probes/%d", chk.ID), nil, &view)
	if view.Status != infra.CheckDown {
		t.Fatalf("all regions failing: %+v", view)
	}

	sawPartial, sawDown, results := false, false, 0
	timeout := time.After(2 * time.Second)
	for !(sawPartial && sawDown) {
		select {
		case ev := <-sub.C:
			switch d := ev.Data.(type) {
			case infra.ProbeStatusEvent:
				if d.Status == infra.CheckPartial && len(d.FailingLocations) == 1 && d.FailingLocations[0] == "Europe" {
					sawPartial = true
				}
				if d.Status == infra.CheckDown {
					sawDown = true
				}
			case infra.ProbeResultEvent:
				results++
			}
		case <-timeout:
			t.Fatalf("events: partial=%v down=%v results=%d", sawPartial, sawDown, results)
		}
	}

	var res struct {
		Results []infra.ProbeResultRow `json:"results"`
	}
	admin.do("GET", fmt.Sprintf("/api/v1/probes/%d/results", chk.ID), nil, &res)
	if len(res.Results) != 3 || res.Results[0].Location == "" {
		t.Fatalf("%+v", res)
	}
	if code := admin.do("DELETE", fmt.Sprintf("/api/v1/probes/%d", chk.ID), nil, nil); code != 200 {
		t.Fatalf("delete: %d", code)
	}
}

func TestAgentEndpointsRateLimitBadCredentials(t *testing.T) {
	e, _ := newInfraEnv(t)
	got429 := false
	for range 40 {
		code := agentCall(t, e, "POST", "/api/v1/agent/report", "wwa_not-a-real-credential", agentproto.Report{}, nil)
		if code == 429 {
			got429 = true
			break
		}
		if code != 401 {
			t.Fatalf("unexpected %d", code)
		}
	}
	if !got429 {
		t.Fatal("repeated bad credentials were never rate limited")
	}
}

func TestAgentServerLinkAndRuleTargets(t *testing.T) {
	e, _ := newInfraEnv(t)
	admin := e.admin()
	for _, q := range []string{
		`INSERT INTO servers(id,name,provider,url,credential_enc,capabilities,status,created_at,updated_at) VALUES(1,'Home','jellyfin','http://192.0.2.1',x'00','{}','online',0,0)`,
		`INSERT INTO servers(id,name,provider,url,credential_enc,capabilities,status,created_at,updated_at) VALUES(2,'Cabin','emby','http://192.0.2.2',x'00','{}','online',0,0)`,
	} {
		if _, err := e.db.W.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	linked := enrollAgent(t, e, admin, []string{"metrics"}, "Home")
	enrollAgent(t, e, admin, []string{"metrics"}, "Elsewhere")
	path := fmt.Sprintf("/api/v1/agents/%d", linked.AgentID)

	if code := admin.do("PATCH", path, map[string]any{"server_id": 99}, nil); code != 400 {
		t.Fatalf("unknown server accepted: %d", code)
	}
	var a infra.Agent
	if code := admin.do("PATCH", path, map[string]any{"server_id": 1}, &a); code != 200 || a.ServerID == nil || *a.ServerID != 1 {
		t.Fatalf("link: %d %+v", code, a.ServerID)
	}
	// Absent keeps the link; null removes it.
	if code := admin.do("PATCH", path, map[string]any{"location": "Rack"}, &a); code != 200 || a.ServerID == nil {
		t.Fatalf("absent server_id cleared the link: %d %+v", code, a.ServerID)
	}
	var detail struct {
		ServerName string `json:"server_name"`
		Servers    []struct{ ID int64 }
	}
	if code := admin.do("GET", path, nil, &detail); code != 200 || detail.ServerName != "Home" || len(detail.Servers) != 2 {
		t.Fatalf("detail: %d %+v", code, detail)
	}

	var meta struct {
		Agents []infraTarget `json:"agents"`
		Checks []infraTarget `json:"checks"`
	}
	if code := admin.do("GET", "/api/v1/notifications/triggers", nil, &meta); code != 200 || len(meta.Agents) != 2 || meta.Checks == nil {
		t.Fatalf("admin targets: %d %+v", code, meta)
	}
	// A notification manager limited to the Home server only sees the
	// agent linked to it.
	scoped := e.account(admin, "homeonly", "admin", []int64{1})
	meta.Agents = nil
	if code := scoped.do("GET", "/api/v1/notifications/triggers", nil, &meta); code != 200 || len(meta.Agents) != 1 || meta.Agents[0].ID != linked.AgentID {
		t.Fatalf("scoped targets: %d %+v", code, meta.Agents)
	}

	if code := admin.do("PATCH", path, map[string]any{"server_id": nil}, &a); code != 200 || a.ServerID != nil {
		t.Fatalf("unlink: %d %+v", code, a.ServerID)
	}
	meta.Agents = nil
	if code := scoped.do("GET", "/api/v1/notifications/triggers", nil, &meta); code != 200 || len(meta.Agents) != 0 {
		t.Fatalf("scoped targets after unlink: %d %+v", code, meta.Agents)
	}
}
