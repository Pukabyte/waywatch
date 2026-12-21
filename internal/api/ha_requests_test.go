package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func TestHomeAssistantSummary(t *testing.T) {
	e := newEnv(t)
	a := e.admin()

	// No servers yet: the summary is zeroed, not an error, and the play
	// fields are null.
	var empty map[string]any
	if code := a.do("GET", "/api/v1/ha/summary", nil, &empty); code != 200 {
		t.Fatalf("empty: %d", code)
	}
	if empty["streams"] != float64(0) || empty["last_played_title"] != nil || empty["offline_servers"] != "" {
		t.Fatalf("empty summary: %v", empty)
	}

	sid := e.addServer(a, "Home")
	second := liveSession(500, true)
	second.ID, second.Method, second.Source.Bitrate = "sess2", providers.MethodDirectPlay, 0
	first := liveSession(1000, false)
	fake.mu.Lock()
	fake.sessions = []providers.Session{first, second}
	fake.mu.Unlock()
	e.pollAndWait(sid, 2)

	ha := e.token(a, "activity.view", "servers.view", "history.view")
	var sum struct {
		Streams               int             `json:"streams"`
		StreamsPlaying        int             `json:"streams_playing"`
		StreamsPaused         int             `json:"streams_paused"`
		DirectPlay            int             `json:"direct_play"`
		DirectStream          int             `json:"direct_stream"`
		Transcodes            int             `json:"transcodes"`
		BandwidthBPS          int64           `json:"bandwidth_bps"`
		BandwidthMbps         float64         `json:"bandwidth_mbps"`
		StreamsBitrateUnknown int             `json:"streams_bitrate_unknown"`
		ServerOnline          map[string]bool `json:"server_online"`
		Servers               []struct {
			Name    string `json:"name"`
			Status  string `json:"status"`
			Online  bool   `json:"online"`
			Streams int    `json:"streams"`
		} `json:"servers"`
		LastPlayedTitle *string `json:"last_played_title"`
		LastPlayedUser  *string `json:"last_played_user"`
		LastPlayedAt    *int64  `json:"last_played_at"`
	}
	code, h, body := ha.rawReq("GET", "/api/v1/ha/summary")
	if code != 200 || !strings.HasPrefix(h.Get("Content-Type"), "application/json") {
		t.Fatalf("summary: %d %s", code, body)
	}
	if c := ha.do("GET", "/api/v1/ha/summary", nil, &sum); c != 200 {
		t.Fatalf("summary: %d", c)
	}
	if sum.Streams != 2 || sum.StreamsPlaying != 1 || sum.StreamsPaused != 1 || sum.Transcodes != 1 || sum.DirectPlay != 1 || sum.DirectStream != 0 {
		t.Fatalf("streams: %+v", sum)
	}
	if sum.BandwidthBPS != 40_000_000 || sum.BandwidthMbps != 40 || sum.StreamsBitrateUnknown != 1 {
		t.Fatalf("bandwidth: %+v", sum)
	}
	if len(sum.Servers) != 1 || sum.Servers[0].Name != "Home" || sum.Servers[0].Streams != 2 || sum.Servers[0].Online != (sum.Servers[0].Status == "online") {
		t.Fatalf("servers: %+v", sum.Servers)
	}
	if sum.ServerOnline["Home"] != sum.Servers[0].Online {
		t.Fatalf("server_online: %v", sum.ServerOnline)
	}
	if sum.LastPlayedTitle == nil || *sum.LastPlayedTitle != "A Film" || sum.LastPlayedUser == nil || sum.LastPlayedAt == nil {
		t.Fatalf("last played: %+v", sum)
	}
	// Every documented key is present in the flat object.
	var raw map[string]any
	_ = ha.do("GET", "/api/v1/ha/summary", nil, &raw)
	for _, k := range []string{"generated_at", "streams", "streams_playing", "streams_paused", "direct_play", "direct_stream", "transcodes",
		"bandwidth_bps", "bandwidth_mbps", "streams_bitrate_unknown", "servers_total", "servers_online", "servers_offline", "servers_unknown",
		"offline_servers", "server_online", "servers", "last_played_title", "last_played_user", "last_played_server", "last_played_at"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("missing key %q", k)
		}
	}

	// Permissions: each of the three is needed; anonymous callers get 401.
	for _, scopes := range [][]string{{"activity.view", "servers.view"}, {"servers.view", "history.view"}, {"activity.view", "history.view"}} {
		if code, _, _ := e.token(a, scopes...).rawReq("GET", "/api/v1/ha/summary"); code != 403 {
			t.Fatalf("%v: %d", scopes, code)
		}
	}
	if code, _, _ := e.client().rawReq("GET", "/api/v1/ha/summary"); code != 401 {
		t.Fatalf("anonymous: %d", code)
	}

	// A scoped account sees only its servers and plays.
	fake.mu.Lock()
	fake.sessions = nil
	fake.mu.Unlock()
	other := e.addServer(a, "Other")
	scoped := e.account(a, "scopedha", "admin", []int64{other})
	var s2 struct {
		ServersTotal    int     `json:"servers_total"`
		LastPlayedTitle *string `json:"last_played_title"`
	}
	if c := scoped.do("GET", "/api/v1/ha/summary", nil, &s2); c != 200 || s2.LastPlayedTitle != nil {
		t.Fatalf("scoped: %d %+v", c, s2)
	}
}

func TestRequestsEndpoint(t *testing.T) {
	e := newEnv(t)
	e.withIntegrations()
	a := e.admin()

	// A Seerr-like service; answers follow seerr-api.yml.
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "seerr-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/status":
			_, _ = io.WriteString(w, `{"version":"3.5.2"}`)
		case "/api/v1/request/count":
			_, _ = io.WriteString(w, `{"total":1,"pending":0,"approved":1,"declined":0,"processing":0,"available":1}`)
		case "/api/v1/issue/count":
			_, _ = io.WriteString(w, `{"open":0}`)
		case "/api/v1/request":
			_, _ = io.WriteString(w, `{"pageInfo":{"pages":1,"pageSize":50,"results":1,"page":1},"results":[{"id":9,"status":2,"type":"movie",
			"createdAt":"2026-01-01T10:00:00.000Z","media":{"tmdbId":603,"status":5,"mediaAddedAt":"2026-01-02T10:00:00.000Z"},
			"requestedBy":{"id":1,"displayName":"Alex Q","username":"alexq","email":"alex@example.invalid"}}]}`)
		case "/api/v1/movie/603":
			_, _ = io.WriteString(w, `{"title":"The Matrix","releaseDate":"1999-03-30"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer svc.Close()
	var it struct{ ID int64 }
	if code := a.do("POST", "/api/v1/integrations", map[string]any{"kind": "seerr", "name": "Seerr", "url": svc.URL,
		"secrets": map[string]string{"api_key": "seerr-key"}}, &it); code != 201 {
		t.Fatalf("create integration: %d", code)
	}

	sid := e.addServer(a, "Home")
	now := time.Now().UnixMilli()
	for _, q := range []string{
		`INSERT INTO library_items(server_id,remote_id,item_type,title,year,added_at,tmdb_id,first_seen_at,last_seen_at) VALUES(?,'m1','movie','The Matrix',1999,?, '603',?,?)`,
	} {
		if _, err := e.db.W.Exec(q, sid, now-86400000*30, now, now); err != nil {
			t.Fatal(err)
		}
	}

	var res struct {
		Requests []struct {
			ID             int64  `json:"id"`
			Title          string `json:"title"`
			RequesterName  string `json:"requester_name"`
			Match          string `json:"match"`
			Tracked        bool   `json:"tracked"`
			Watched        bool   `json:"watched"`
			Unwatched      bool   `json:"unwatched_overdue"`
			RequesterEmail string `json:"email"`
		} `json:"requests"`
		Sources []struct {
			OK bool `json:"ok"`
		} `json:"sources"`
		Summary struct {
			Total int `json:"total"`
		} `json:"summary"`
	}
	if code := a.do("GET", "/api/v1/requests", nil, &res); code != 200 || len(res.Requests) != 1 || !res.Sources[0].OK {
		t.Fatalf("requests: %d %+v", code, res)
	}
	r0 := res.Requests[0]
	if r0.ID != 9 || r0.Title != "The Matrix" || r0.RequesterName != "Alex Q" || r0.Match != "tmdb" || !r0.Tracked || r0.Watched || !r0.Unwatched {
		t.Fatalf("request: %+v", r0)
	}
	_, _, raw := a.rawReq("GET", "/api/v1/requests?filter=unwatched&unwatched_days=7&limit=10")
	if strings.Contains(raw, "alex@example.invalid") || !strings.Contains(raw, `"unwatched_days":7`) {
		t.Fatalf("response: %s", raw)
	}
	if code := a.do("GET", "/api/v1/requests?filter=nope", nil, nil); code != 400 {
		t.Fatalf("bad filter: %d", code)
	}
	if code := a.do("GET", "/api/v1/requests?integration_id=abc", nil, nil); code != 400 {
		t.Fatalf("bad integration_id: %d", code)
	}
	if code, _, _ := e.token(a, "integrations.view", "libraries.view").rawReq("GET", "/api/v1/requests"); code != 403 {
		t.Fatalf("missing history.view: %d", code)
	}
}

// TestHomeAssistantDocsMatchTheEndpoint keeps docs/home-assistant.md honest:
// the sample JSON has exactly the endpoint's keys, and every field the YAML
// reads (value_json.x, json_attributes) exists in the real output.
func TestHomeAssistantDocsMatchTheEndpoint(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	sid := e.addServer(a, "Home")
	fake.mu.Lock()
	fake.sessions = []providers.Session{liveSession(1000, false)}
	fake.mu.Unlock()
	e.pollAndWait(sid, 1)
	var live map[string]any
	if code := e.token(a, "activity.view", "servers.view", "history.view").do("GET", "/api/v1/ha/summary", nil, &live); code != 200 {
		t.Fatalf("summary: %d", code)
	}

	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "home-assistant.md"))
	if err != nil {
		t.Fatal(err)
	}
	// Windows checkouts may convert the doc to CRLF.
	doc := strings.ReplaceAll(string(b), "\r\n", "\n")

	m := regexp.MustCompile("(?s)```json\n(.*?)```").FindStringSubmatch(doc)
	if m == nil {
		t.Fatal("no JSON sample in docs/home-assistant.md")
	}
	var sample map[string]any
	if err := json.Unmarshal([]byte(m[1]), &sample); err != nil {
		t.Fatalf("sample is not valid JSON: %v", err)
	}
	for k := range live {
		if _, ok := sample[k]; !ok {
			t.Errorf("endpoint returns %q but the documented sample does not", k)
		}
	}
	for k := range sample {
		if _, ok := live[k]; !ok {
			t.Errorf("documented sample has %q which the endpoint does not return", k)
		}
	}

	used := map[string]bool{}
	for _, mm := range regexp.MustCompile(`value_json\.([a-z_]+)`).FindAllStringSubmatch(doc, -1) {
		used[mm[1]] = true
	}
	inAttrs := false
	for _, line := range strings.Split(doc, "\n") {
		trim := strings.TrimSpace(line)
		switch {
		case trim == "json_attributes:":
			inAttrs = true
		case inAttrs && strings.HasPrefix(trim, "- "):
			used[strings.TrimPrefix(trim, "- ")] = true
		default:
			inAttrs = false
		}
	}
	if len(used) < 10 {
		t.Fatalf("found only %d fields in the YAML: %v", len(used), used)
	}
	for k := range used {
		if _, ok := live[k]; !ok {
			t.Errorf("docs/home-assistant.md reads %q, which the endpoint does not return", k)
		}
	}
}
