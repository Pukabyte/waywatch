package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/integrations"
	"github.com/TaakoOfficial/waywatch/internal/metrics"
	"github.com/TaakoOfficial/waywatch/internal/promtext"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

// withIntegrations attaches an integration manager and a metrics collector
// to the test server.
func (e *env) withIntegrations() *integrations.Manager {
	e.t.Helper()
	s := e.srv.Config.Handler.(*Server)
	box, _ := security.NewSecretBox(make([]byte, 32))
	ctx, cancel := context.WithCancel(context.Background())
	m := integrations.NewManager(integrations.NewStore(e.db, box), e.hub, s.Log, integrations.Options{StartJitter: -1})
	if err := m.Start(ctx); err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { cancel(); m.Wait() })
	s.Integrations = m
	s.Metrics = metrics.New(metrics.Options{DB: e.db, Servers: s.Servers, Tracker: e.tracker, Integrations: m.Store(), Log: s.Log, Version: "test", StartedAt: time.Now()})
	return m
}

// raw performs a request and returns the status, a header and the body.
func (c *client) raw(method, path string) (int, http.Header, string) {
	c.e.t.Helper()
	req, _ := http.NewRequest(method, c.e.srv.URL+path, nil)
	if c.tok != "" {
		req.Header.Set("Authorization", "Bearer "+c.tok)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(b)
}

func (e *env) token(a *client, scopes ...string) *client {
	e.t.Helper()
	var tok struct{ Token string }
	if code := a.do("POST", "/api/v1/auth/tokens", map[string]any{"name": "prometheus", "scopes": scopes}, &tok); code != 201 {
		e.t.Fatalf("create token: %d", code)
	}
	c := e.client()
	c.tok = tok.Token
	return c
}

func TestMetricsEndpoint(t *testing.T) {
	e := newEnv(t)
	e.withIntegrations()
	a := e.admin()

	// Disabled by default: the endpoint does not exist.
	if code, _, _ := e.client().raw("GET", "/metrics"); code != 404 {
		t.Fatalf("disabled: %d", code)
	}
	var st struct {
		Enabled              bool `json:"enabled"`
		AllowUnauthenticated bool `json:"allow_unauthenticated"`
	}
	if code := a.do("GET", "/api/v1/settings/metrics", nil, &st); code != 200 || st.Enabled {
		t.Fatalf("settings: %d %+v", code, st)
	}
	if code := a.do("PATCH", "/api/v1/settings/metrics", map[string]any{"enabled": true}, nil); code != 200 {
		t.Fatalf("enable: %d", code)
	}

	// Enabled: a token holding metrics.view is required.
	if code, h, _ := e.client().raw("GET", "/metrics"); code != 401 || !strings.HasPrefix(h.Get("WWW-Authenticate"), "Bearer") {
		t.Fatalf("anonymous: %d", code)
	}
	if code, _, _ := e.token(a, "stats.view").raw("GET", "/metrics"); code != 403 {
		t.Fatalf("token without metrics.view: %d", code)
	}

	// Live data from a transcoding session.
	sid := e.addServer(a, "Home")
	fake.mu.Lock()
	fake.sessions = []providers.Session{liveSession(1000, false)}
	fake.mu.Unlock()
	e.pollAndWait(sid, 1)

	scraper := e.token(a, "metrics.view")
	code, h, body := scraper.raw("GET", "/metrics")
	if code != 200 || h.Get("Content-Type") != promtext.ContentType {
		t.Fatalf("scrape: %d %q", code, h.Get("Content-Type"))
	}
	samples, _, err := promtext.Parse(strings.NewReader(body), true, 0)
	if err != nil {
		t.Fatalf("invalid exposition: %v\n%s", err, body)
	}
	found := map[string]float64{}
	for _, s := range samples {
		if s.Label("server_name") == "Home" || s.Label("server_name") == "" {
			found[s.Name+"|"+s.Label("state")+"|"+s.Label("method")] = s.Value
		}
	}
	if found["waywatch_streams|playing|transcode"] != 1 || found["waywatch_streams|paused|transcode"] != 0 {
		t.Fatalf("streams: %v", found)
	}
	if found["waywatch_stream_bandwidth_bits_per_second||"] != 40_000_000 || found["waywatch_server_up||"] != 1 {
		t.Fatalf("bandwidth/up: %v", found)
	}
	// Never per-user, per-IP or per-item information.
	for _, leak := range []string{"=cmd|evil", "203.0.113.9", "A Film", "Living room"} {
		if strings.Contains(body, leak) {
			t.Fatalf("metrics contain %q", leak)
		}
	}

	// Unauthenticated scraping only after an explicit opt-in.
	if code := a.do("PATCH", "/api/v1/settings/metrics", map[string]any{"enabled": true, "allow_unauthenticated": true}, nil); code != 200 {
		t.Fatalf("opt in: %d", code)
	}
	if code, _, _ := e.client().raw("GET", "/metrics"); code != 200 {
		t.Fatalf("unauthenticated after opt-in: %d", code)
	}
	// Disabling again hides the endpoint and resets the opt-in.
	a.do("PATCH", "/api/v1/settings/metrics", map[string]any{"enabled": false, "allow_unauthenticated": true}, &st)
	if st.AllowUnauthenticated {
		t.Fatal("unauthenticated scraping must be off while the endpoint is disabled")
	}
	if code, _, _ := scraper.raw("GET", "/metrics"); code != 404 {
		t.Fatalf("disabled again: %d", code)
	}

	// Only settings.manage may change the endpoint.
	a.do("POST", "/api/v1/accounts", map[string]any{"username": "op", "password": "operator-password", "role_id": e.roleID(a, "operator")}, nil)
	op := e.client()
	op.login("op", "operator-password")
	if code := op.do("PATCH", "/api/v1/settings/metrics", map[string]any{"enabled": true}, nil); code != 403 {
		t.Fatalf("operator changed metrics settings: %d", code)
	}
}

func TestIntegrationsAPI(t *testing.T) {
	e := newEnv(t)
	e.withIntegrations()
	a := e.admin()

	// A Sonarr-like service (responses follow the documented schema).
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "sonarr-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v3/system/status":
			_, _ = io.WriteString(w, `{"appName":"Sonarr","instanceName":"Sonarr","version":"4.0.20.3014"}`)
		case "/api/v3/health":
			_, _ = io.WriteString(w, `[]`)
		case "/api/v3/queue/status":
			_, _ = io.WriteString(w, `{"totalCount":3,"count":3,"unknownCount":0,"errors":false,"warnings":false}`)
		case "/api/v3/wanted/missing":
			_, _ = io.WriteString(w, `{"page":1,"pageSize":1,"totalRecords":7,"records":[]}`)
		case "/api/v3/diskspace":
			_, _ = io.WriteString(w, `[{"path":"/tv","freeSpace":1000,"totalSpace":5000}]`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer svc.Close()

	var kinds struct {
		Kinds []struct {
			Kind     string `json:"kind"`
			Verified bool   `json:"verified"`
		} `json:"kinds"`
		NotImplemented []struct{ Name string } `json:"not_implemented"`
	}
	if code := a.do("GET", "/api/v1/integrations/kinds", nil, &kinds); code != 200 || len(kinds.Kinds) != 11 || len(kinds.NotImplemented) == 0 {
		t.Fatalf("kinds: %d %+v", code, kinds)
	}

	// Test before saving: a wrong key is a failed test, not an API error.
	var res struct {
		OK     bool   `json:"ok"`
		Error  string `json:"error"`
		Result *struct {
			Stats map[string]float64 `json:"stats"`
		} `json:"result"`
	}
	in := map[string]any{"kind": "sonarr", "name": "TV", "url": svc.URL, "secrets": map[string]string{"api_key": "wrong-key"}}
	if code := a.do("POST", "/api/v1/integrations/test", in, &res); code != 200 || res.OK || !strings.Contains(res.Error, "401") || strings.Contains(res.Error, "wrong-key") {
		t.Fatalf("bad key test: %d %+v", code, res)
	}
	in["secrets"] = map[string]string{"api_key": "sonarr-key"}
	if code := a.do("POST", "/api/v1/integrations/test", in, &res); code != 200 || !res.OK || res.Result.Stats["queue_items"] != 3 {
		t.Fatalf("good test: %d %+v", code, res)
	}

	var it struct {
		ID           int64    `json:"id"`
		SecretFields []string `json:"secret_fields"`
		State        struct {
			Status    string             `json:"status"`
			Up        bool               `json:"up"`
			Stats     map[string]float64 `json:"stats"`
			CheckedAt *int64             `json:"checked_at"`
		} `json:"state"`
	}
	if code := a.do("POST", "/api/v1/integrations", in, &it); code != 201 || len(it.SecretFields) != 1 {
		t.Fatalf("create: %d %+v", code, it)
	}
	id := it.ID
	// The first check runs right away in the background.
	deadline := time.Now().Add(5 * time.Second)
	for it.State.CheckedAt == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		a.do("GET", "/api/v1/integrations/"+idPath(id), nil, &it)
	}
	if !it.State.Up || it.State.Status != "ok" || it.State.Stats["missing_items"] != 7 {
		t.Fatalf("state %+v", it.State)
	}

	// Secrets never come back, and an empty secret on update keeps the key.
	_, _, body := a.raw("GET", "/api/v1/integrations")
	if strings.Contains(body, "sonarr-key") {
		t.Fatal("secret in list response")
	}
	upd := map[string]any{"name": "TV shows", "url": svc.URL, "poll_interval_seconds": 300}
	if code := a.do("PATCH", "/api/v1/integrations/"+idPath(id), upd, nil); code != 200 {
		t.Fatalf("update: %d", code)
	}
	if code := a.do("POST", "/api/v1/integrations/"+idPath(id)+"/check", nil, &it); code != 200 || !it.State.Up {
		t.Fatalf("check now: %d %+v", code, it.State)
	}
	_, _, audit := a.raw("GET", "/api/v1/audit")
	if !strings.Contains(audit, "integration.created") || strings.Contains(audit, "sonarr-key") {
		t.Fatal("audit log missing entry or containing the key")
	}

	// Viewers may look but not change anything.
	a.do("POST", "/api/v1/accounts", map[string]any{"username": "viewer", "password": "viewer-password", "role_id": e.roleID(a, "viewer")}, nil)
	v := e.client()
	v.login("viewer", "viewer-password")
	if code := v.do("GET", "/api/v1/integrations", nil, nil); code != 200 {
		t.Fatalf("viewer list: %d", code)
	}
	for _, req := range []struct{ method, path string }{
		{"POST", "/api/v1/integrations"}, {"POST", "/api/v1/integrations/test"},
		{"PATCH", "/api/v1/integrations/" + idPath(id)}, {"DELETE", "/api/v1/integrations/" + idPath(id)},
		{"POST", "/api/v1/integrations/" + idPath(id) + "/check"},
	} {
		if code := v.do(req.method, req.path, in, nil); code != 403 {
			t.Fatalf("viewer %s %s: %d", req.method, req.path, code)
		}
	}

	if code := a.do("DELETE", "/api/v1/integrations/"+idPath(id), nil, nil); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	if code := a.do("GET", "/api/v1/integrations/"+idPath(id), nil, nil); code != 404 {
		t.Fatalf("get deleted: %d", code)
	}
	if code := a.do("POST", "/api/v1/integrations", map[string]any{"kind": "sonarr", "name": "x", "url": "file:///etc"}, nil); code != 400 {
		t.Fatalf("invalid URL: %d", code)
	}
}

func idPath(n int64) string { return strconv.FormatInt(n, 10) }
