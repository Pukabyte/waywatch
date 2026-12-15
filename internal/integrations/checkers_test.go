package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// Fixtures in testdata are derived from each service's documented schema,
// not captured from live instances (see testdata/README.md).
func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// newChecker builds a checker of kind against base with the real
// policy-enforcing client (loopback is allowed for administrators).
func newChecker(t *testing.T, kind Kind, base string, settings, secrets map[string]string) Checker {
	t.Helper()
	def, ok := Lookup(kind)
	if !ok {
		t.Fatalf("kind %s not registered", kind)
	}
	hc, err := HTTPClient(false, "")
	if err != nil {
		t.Fatal(err)
	}
	if settings == nil {
		settings = map[string]string{}
	}
	if secrets == nil {
		secrets = map[string]string{}
	}
	c, err := def.New(Config{BaseURL: base, Settings: settings, Secrets: secrets, HTTP: hc, UserAgent: "Waywatch/test"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func check(t *testing.T, c Checker) *Result {
	t.Helper()
	r, err := c.Check(context.Background())
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	r.finish()
	return r
}

func wantStat(t *testing.T, r *Result, k StatKey, want float64) {
	t.Helper()
	got, ok := r.Stats[k]
	if !ok {
		t.Fatalf("stat %s missing (stats %v)", k, r.Stats)
	}
	if got != want {
		t.Fatalf("stat %s = %v, want %v", k, got, want)
	}
}

func jsonHandler(body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}
}

// ---------------------------------------------------------------- Servarr

func servarrServer(t *testing.T, prefix, appName string, prowlarr bool) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	status := strings.Replace(string(fixture(t, "servarr_system_status.json")), `"appName":"Sonarr"`, `"appName":"`+appName+`"`, 1)
	mux.Handle("GET "+prefix+"/system/status", jsonHandler([]byte(status)))
	mux.Handle("GET "+prefix+"/health", jsonHandler(fixture(t, "servarr_health.json")))
	if prowlarr {
		mux.Handle("GET "+prefix+"/indexer", jsonHandler(fixture(t, "prowlarr_indexer.json")))
		mux.Handle("GET "+prefix+"/indexerstatus", jsonHandler(fixture(t, "prowlarr_indexerstatus.json")))
	} else {
		mux.Handle("GET "+prefix+"/queue/status", jsonHandler(fixture(t, "servarr_queue_status.json")))
		mux.Handle("GET "+prefix+"/diskspace", jsonHandler(fixture(t, "servarr_diskspace.json")))
		mux.HandleFunc("GET "+prefix+"/wanted/missing", func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			if q.Get("pageSize") != "1" || q.Get("monitored") != "true" {
				t.Errorf("wanted/missing query %q", r.URL.RawQuery)
			}
			jsonHandler(fixture(t, "servarr_wanted_missing.json"))(w, r)
		})
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "secret-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestServarrApps(t *testing.T) {
	for _, app := range servarrApps {
		t.Run(app.name, func(t *testing.T) {
			srv := servarrServer(t, app.prefix, app.appName, app.prowlarr)
			r := check(t, newChecker(t, app.kind, srv.URL, nil, map[string]string{"api_key": "secret-key"}))
			if r.Version != "4.0.20.3014" || r.Health != HealthWarning {
				t.Fatalf("version %q health %q", r.Version, r.Health)
			}
			// notice-level health entries are not issues.
			if len(r.Issues) != 1 || r.Issues[0].Source != "IndexerStatusCheck" {
				t.Fatalf("issues %+v", r.Issues)
			}
			wantStat(t, r, StatHealthWarnings, 1)
			wantStat(t, r, StatHealthErrors, 0)
			if app.prowlarr {
				wantStat(t, r, StatIndexers, 3)
				wantStat(t, r, StatIndexersEnabled, 2)
				wantStat(t, r, StatIndexersFailing, 1)
				return
			}
			wantStat(t, r, StatQueueItems, 5)
			wantStat(t, r, StatQueueErrors, 0)
			wantStat(t, r, StatQueueWarnings, 1)
			wantStat(t, r, StatMissingItems, 42)
			wantStat(t, r, StatDiskFreeMinBytes, 20000000000) // entries with zero total are skipped
			if r.Message != "1 warning" {
				t.Fatalf("message %q", r.Message)
			}
		})
	}
}

func TestServarrWrongKeyAndWrongApp(t *testing.T) {
	srv := servarrServer(t, "/api/v3", "Radarr", false)
	_, err := newChecker(t, "sonarr", srv.URL, nil, map[string]string{"api_key": "wrong"}).Check(context.Background())
	var e *Error
	if !errors.As(err, &e) || e.Kind != ErrUnauthorized {
		t.Fatalf("want unauthorized, got %v", err)
	}
	_, err = newChecker(t, "sonarr", srv.URL, nil, map[string]string{"api_key": "secret-key"}).Check(context.Background())
	if err == nil || !strings.Contains(Message(err), "belongs to Radarr") {
		t.Fatalf("want wrong-app error, got %v", err)
	}
}

func TestServarrOptionalEndpointFailureIsAWarning(t *testing.T) {
	mux := http.NewServeMux()
	mux.Handle("GET /api/v3/system/status", jsonHandler(fixture(t, "servarr_system_status.json")))
	mux.Handle("GET /api/v3/health", jsonHandler([]byte(`[]`)))
	mux.Handle("GET /api/v3/queue/status", jsonHandler(fixture(t, "servarr_queue_status.json")))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	r := check(t, newChecker(t, "sonarr", srv.URL, nil, map[string]string{"api_key": "k"}))
	if r.Health != HealthWarning {
		t.Fatalf("health %q", r.Health)
	}
	if _, ok := r.Stats[StatMissingItems]; ok {
		t.Fatal("missing items must be absent when the endpoint failed")
	}
	wantStat(t, r, StatQueueItems, 5)
}

// ---------------------------------------------------------------- Seerr

func TestSeerr(t *testing.T) {
	for _, tc := range []struct {
		name, counts string
		completed    bool
	}{{"seerr", "seerr_request_count.json", true}, {"overseerr", "overseerr_request_count.json", false}} {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.Handle("GET /api/v1/status", jsonHandler(fixture(t, "seerr_status.json")))
			mux.HandleFunc("GET /api/v1/request/count", func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Api-Key") != "k" {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				jsonHandler(fixture(t, tc.counts))(w, r)
			})
			mux.Handle("GET /api/v1/issue/count", jsonHandler(fixture(t, "seerr_issue_count.json")))
			srv := httptest.NewServer(mux)
			defer srv.Close()
			r := check(t, newChecker(t, "seerr", srv.URL, nil, map[string]string{"api_key": "k"}))
			if r.Version != "3.5.2" || r.Health != HealthOK {
				t.Fatalf("version %q health %q", r.Version, r.Health)
			}
			if tc.completed {
				wantStat(t, r, StatRequestsTotal, 120)
				wantStat(t, r, StatRequestsPending, 3)
				wantStat(t, r, StatRequestsCompleted, 98)
			} else {
				wantStat(t, r, StatRequestsTotal, 12)
				if _, ok := r.Stats[StatRequestsCompleted]; ok {
					t.Fatal("completed must be absent for Overseerr")
				}
			}
			wantStat(t, r, StatIssuesOpen, 4)
			wantStat(t, r, StatUpdateAvailable, 0)

			_, err := newChecker(t, "seerr", srv.URL, nil, map[string]string{"api_key": "bad"}).Check(context.Background())
			var e *Error
			if !errors.As(err, &e) || e.Kind != ErrUnauthorized {
				t.Fatalf("want unauthorized, got %v", err)
			}
		})
	}
}

// ---------------------------------------------------------------- SABnzbd

func TestSABnzbd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/sabnzbd/api" || q.Get("mode") != "queue" || q.Get("output") != "json" || q.Get("limit") != "1" {
			t.Errorf("unexpected request %s?%s", r.URL.Path, r.URL.RawQuery)
		}
		if q.Get("apikey") != "sab-secret" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, "API Key Incorrect")
			return
		}
		jsonHandler(fixture(t, "sabnzbd_queue.json"))(w, r)
	}))
	defer srv.Close()
	r := check(t, newChecker(t, "sabnzbd", srv.URL+"/sabnzbd", nil, map[string]string{"api_key": "sab-secret"}))
	if r.Version != "5.2.0" || r.Extra["state"] != "Downloading" {
		t.Fatalf("version %q extra %v", r.Version, r.Extra)
	}
	wantStat(t, r, StatDownloadsTotal, 2)
	wantStat(t, r, StatPaused, 0)
	wantStat(t, r, StatDownloadRate, 1296.02*1024)
	wantStat(t, r, StatRemainingBytes, 1271.58*1024*1024)

	// A wrong key must never appear in the error text (it travels in the query string).
	_, err := newChecker(t, "sabnzbd", srv.URL+"/sabnzbd", nil, map[string]string{"api_key": "wrong-key-value"}).Check(context.Background())
	if err == nil || strings.Contains(Message(err), "wrong-key-value") || !strings.Contains(Message(err), "HTTP 403") {
		t.Fatalf("error %q", Message(err))
	}
}

func TestQueryStringKeyNotInTransportErrors(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // connection refused from now on
	_, err := newChecker(t, "sabnzbd", url, nil, map[string]string{"api_key": "very-secret-key"}).Check(context.Background())
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "very-secret-key") || strings.Contains(Message(err), "very-secret-key") {
		t.Fatalf("key leaked: %q", Message(err))
	}
}

// ---------------------------------------------------------------- NZBGet

func TestNZBGet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "nzbget" || p != "pw" {
			w.Header().Set("WWW-Authenticate", `Basic realm="NZBGet"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/jsonrpc" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		var req struct {
			Method string `json:"method"`
			Params []any  `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.Method {
		case "version":
			jsonHandler([]byte(`{"version":"1.1","id":1,"result":"26.3"}`))(w, r)
		case "status":
			jsonHandler(fixture(t, "nzbget_status.json"))(w, r)
		case "listgroups":
			if len(req.Params) != 1 {
				t.Errorf("listgroups params %v", req.Params)
			}
			jsonHandler(fixture(t, "nzbget_listgroups.json"))(w, r)
		default:
			jsonHandler([]byte(`{"version":"1.1","error":{"name":"JSONRPCError","code":1,"message":"Invalid procedure"}}`))(w, r)
		}
	}))
	defer srv.Close()
	r := check(t, newChecker(t, "nzbget", srv.URL, map[string]string{"username": "nzbget"}, map[string]string{"password": "pw"}))
	if r.Version != "26.3" || r.Extra["state"] != "downloading" {
		t.Fatalf("version %q extra %v", r.Version, r.Extra)
	}
	wantStat(t, r, StatDownloadRate, 1048576)
	wantStat(t, r, StatRemainingBytes, 1332215808)
	wantStat(t, r, StatDownloadsTotal, 4)
	wantStat(t, r, StatDownloadsActive, 1)
	wantStat(t, r, StatDownloadsPaused, 1)
	wantStat(t, r, StatPaused, 0)

	_, err := newChecker(t, "nzbget", srv.URL, map[string]string{"username": "nzbget"}, map[string]string{"password": "bad"}).Check(context.Background())
	var e *Error
	if !errors.As(err, &e) || e.Kind != ErrUnauthorized {
		t.Fatalf("want unauthorized, got %v", err)
	}
}

func TestNZBGetHiLo(t *testing.T) {
	hi, lo := int64(1), int64(-1) // lo is sent as a signed 32-bit int
	v, ok := hiLo(&hi, &lo)
	if !ok || v != float64(uint64(1)<<32|0xFFFFFFFF) {
		t.Fatalf("hiLo = %v", v)
	}
}

// ---------------------------------------------------------------- qBittorrent

// qbServer imitates the WebUI API. modern selects the 5.2+ sign-in (204,
// QBT_SID_<port> cookie); otherwise 200 "Ok." with SID.
func qbServer(t *testing.T, modern bool, logins *atomic.Int32) *httptest.Server {
	t.Helper()
	cookie := "SID"
	if modern {
		cookie = "QBT_SID_8080"
	}
	const session = "session-123"
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v2/auth/login", func(w http.ResponseWriter, r *http.Request) {
		logins.Add(1)
		if r.Header.Get("Referer") != "" || r.Header.Get("Origin") != "" {
			t.Error("Referer/Origin must not be sent")
		}
		_ = r.ParseForm()
		if r.PostForm.Get("username") != "admin" || r.PostForm.Get("password") != "pw" {
			if modern {
				w.WriteHeader(http.StatusUnauthorized)
			} else {
				_, _ = io.WriteString(w, "Fails.")
			}
			return
		}
		http.SetCookie(w, &http.Cookie{Name: cookie, Value: session, Path: "/", HttpOnly: true})
		if modern {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = io.WriteString(w, "Ok.")
	})
	authed := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			c, err := r.Cookie(cookie)
			bearer := r.Header.Get("Authorization") == "Bearer qbt_testkey"
			if !bearer && (err != nil || c.Value != session) {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /api/v2/app/version", authed(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "v5.3.1") }))
	mux.HandleFunc("GET /api/v2/transfer/info", authed(jsonHandler(fixture(t, "qbittorrent_transfer_info.json"))))
	mux.HandleFunc("GET /api/v2/torrents/count", authed(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "12") }))
	mux.HandleFunc("GET /api/v2/torrents/info", authed(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("filter") {
		case "downloading":
			jsonHandler(fixture(t, "qbittorrent_torrents_downloading.json"))(w, r)
		case "errored":
			jsonHandler(fixture(t, "qbittorrent_torrents_errored.json"))(w, r)
		default:
			t.Errorf("unexpected filter %q", r.URL.Query().Get("filter"))
		}
	}))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestQBittorrent(t *testing.T) {
	for _, modern := range []bool{false, true} {
		var logins atomic.Int32
		srv := qbServer(t, modern, &logins)
		c := newChecker(t, "qbittorrent", srv.URL, map[string]string{"username": "admin"}, map[string]string{"password": "pw"})
		r := check(t, c)
		if r.Version != "5.3.1" || r.Extra["connection"] != "connected" {
			t.Fatalf("modern=%v version %q extra %v", modern, r.Version, r.Extra)
		}
		wantStat(t, r, StatDownloadRate, 2097152)
		wantStat(t, r, StatUploadRate, 65536)
		wantStat(t, r, StatDownloadsTotal, 12)
		wantStat(t, r, StatDownloadsActive, 2) // downloading + stalledDL
		wantStat(t, r, StatDownloadsPaused, 1) // stoppedDL
		wantStat(t, r, StatDownloadsErrored, 1)
		if r.Health != HealthWarning {
			t.Fatalf("errored torrents should warn, health %q", r.Health)
		}
		// The session cookie is reused by the next check.
		check(t, c)
		if n := logins.Load(); n != 1 {
			t.Fatalf("modern=%v: %d sign-ins, want 1", modern, n)
		}
		_, err := newChecker(t, "qbittorrent", srv.URL, map[string]string{"username": "admin"}, map[string]string{"password": "bad"}).Check(context.Background())
		var e *Error
		if !errors.As(err, &e) || e.Kind != ErrUnauthorized {
			t.Fatalf("modern=%v: want unauthorized, got %v", modern, err)
		}
	}
}

func TestQBittorrentAPIKey(t *testing.T) {
	var logins atomic.Int32
	srv := qbServer(t, true, &logins)
	check(t, newChecker(t, "qbittorrent", srv.URL, nil, map[string]string{"api_key": "qbt_testkey"}))
	if logins.Load() != 0 {
		t.Fatal("API key must not sign in")
	}
	_, err := newChecker(t, "qbittorrent", srv.URL, nil, map[string]string{"api_key": "qbt_wrong"}).Check(context.Background())
	if err == nil || !strings.Contains(Message(err), "API key") {
		t.Fatalf("want API key error, got %v", err)
	}
}

// ---------------------------------------------------------------- Transmission

func transmissionServer(t *testing.T, jsonRPC bool) *httptest.Server {
	t.Helper()
	const session = "sess-abc"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "tr" || p != "pw" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/transmission/rpc" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("X-Transmission-Session-Id") != session {
			w.Header().Set("X-Transmission-Session-Id", session)
			if jsonRPC {
				w.Header().Set("X-Transmission-Rpc-Version", "6.0.0")
			}
			w.WriteHeader(http.StatusConflict)
			return
		}
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		method, _ := req["method"].(string)
		if jsonRPC {
			if req["jsonrpc"] != "2.0" {
				t.Errorf("expected JSON-RPC 2.0 request, got %v", req)
			}
			switch method {
			case "session_get":
				jsonHandler([]byte(`{"jsonrpc":"2.0","result":{"version":"4.1.1 (abcdef1234)"},"id":1}`))(w, r)
			case "session_stats":
				jsonHandler(fixture(t, "transmission_session_stats_jsonrpc.json"))(w, r)
			case "torrent_get":
				jsonHandler([]byte(`{"jsonrpc":"2.0","result":{"torrents":[{"status":4,"error":0},{"status":6,"error":0},{"status":0,"error":3},{"status":0,"error":0}]},"id":1}`))(w, r)
			default:
				jsonHandler([]byte(`{"jsonrpc":"2.0","error":{"code":-32601,"message":"Method not found"},"id":1}`))(w, r)
			}
			return
		}
		if _, ok := req["jsonrpc"]; ok {
			t.Errorf("legacy server got a JSON-RPC request")
		}
		switch method {
		case "session-get":
			jsonHandler([]byte(`{"arguments":{"version":"4.0.6 (abcdef1234)"},"result":"success","tag":1}`))(w, r)
		case "session-stats":
			jsonHandler(fixture(t, "transmission_session_stats_legacy.json"))(w, r)
		case "torrent-get":
			jsonHandler([]byte(`{"arguments":{"torrents":[{"status":4,"error":0},{"status":6,"error":0},{"status":0,"error":3},{"status":0,"error":0}]},"result":"success","tag":1}`))(w, r)
		default:
			jsonHandler([]byte(`{"arguments":{},"result":"method name not recognized","tag":1}`))(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestTransmission(t *testing.T) {
	for _, jsonRPC := range []bool{false, true} {
		srv := transmissionServer(t, jsonRPC)
		r := check(t, newChecker(t, "transmission", srv.URL, map[string]string{"username": "tr"}, map[string]string{"password": "pw"}))
		wantVersion := "4.0.6 (abcdef1234)"
		if jsonRPC {
			wantVersion = "4.1.1 (abcdef1234)"
		}
		if r.Version != wantVersion {
			t.Fatalf("jsonRPC=%v version %q", jsonRPC, r.Version)
		}
		wantStat(t, r, StatDownloadRate, 1048576)
		wantStat(t, r, StatUploadRate, 65536)
		wantStat(t, r, StatDownloadsTotal, 5)
		wantStat(t, r, StatDownloadsActive, 1)
		wantStat(t, r, StatDownloadsSeeding, 1)
		wantStat(t, r, StatDownloadsPaused, 2)
		wantStat(t, r, StatDownloadsErrored, 1)
		if r.Health != HealthWarning {
			t.Fatalf("health %q", r.Health)
		}
	}
	srv := transmissionServer(t, false)
	_, err := newChecker(t, "transmission", srv.URL, map[string]string{"username": "tr"}, map[string]string{"password": "bad"}).Check(context.Background())
	var e *Error
	if !errors.As(err, &e) || e.Kind != ErrUnauthorized {
		t.Fatalf("want unauthorized, got %v", err)
	}
}

// ---------------------------------------------------------------- Uptime Kuma

func TestUptimeKumaMetrics(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, p, ok := r.BasicAuth(); !ok || p != "uk1_key" || r.URL.Path != "/metrics" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		_, _ = w.Write(fixture(t, "uptimekuma_metrics.txt"))
	}))
	defer srv.Close()
	r := check(t, newChecker(t, "uptimekuma", srv.URL, nil, map[string]string{"api_key": "uk1_key"}))
	wantStat(t, r, StatMonitorsUp, 2)
	wantStat(t, r, StatMonitorsDown, 1) // the group monitor is not counted
	wantStat(t, r, StatMonitorsPending, 0)
	wantStat(t, r, StatMonitorsMaint, 1)
	if r.Health != HealthWarning || r.Message != "1 monitor down" {
		t.Fatalf("health %q message %q", r.Health, r.Message)
	}
}

func TestUptimeKumaStatusPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/status-page/heartbeat/home" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"status":"fail","msg":"Status Page Not Found"}`)
			return
		}
		if r.Header.Get("Authorization") != "" {
			t.Error("status page requests carry no credentials")
		}
		jsonHandler(fixture(t, "uptimekuma_heartbeat.json"))(w, r)
	}))
	defer srv.Close()
	r := check(t, newChecker(t, "uptimekuma", srv.URL, map[string]string{"status_page": "home"}, nil))
	wantStat(t, r, StatMonitorsUp, 1)
	wantStat(t, r, StatMonitorsDown, 0)
	wantStat(t, r, StatMonitorsPending, 1)
	if r.Health != HealthOK {
		t.Fatalf("health %q", r.Health)
	}
	_, err := newChecker(t, "uptimekuma", srv.URL, map[string]string{"status_page": "nope"}, nil).Check(context.Background())
	if err == nil || !strings.Contains(Message(err), "no status page") {
		t.Fatalf("want missing page error, got %v", err)
	}
}

// ---------------------------------------------------------------- Cloudflare

func TestCloudflareTunnel(t *testing.T) {
	const acc, tun = "699d98642c564d2e855e9661899b7252", "f70ff985-a4ef-4643-bbbc-4a0ed4fc8415"
	base := "/client/v4/accounts/" + acc + "/cfd_tunnel/" + tun
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cf-token" {
			w.WriteHeader(http.StatusForbidden)
			jsonHandler([]byte(`{"success":false,"errors":[{"code":10000,"message":"Authentication error"}],"messages":[],"result":null}`))(w, r)
			return
		}
		switch r.URL.Path {
		case base:
			jsonHandler(fixture(t, "cloudflare_tunnel.json"))(w, r)
		case base + "/connections":
			jsonHandler(fixture(t, "cloudflare_connections.json"))(w, r)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	settings := map[string]string{"account_id": acc, "tunnel_id": tun}
	r := check(t, newChecker(t, "cloudflare_tunnel", srv.URL, settings, map[string]string{"api_token": "cf-token"}))
	if r.Health != HealthWarning || r.Extra["tunnel_status"] != "degraded" {
		t.Fatalf("health %q extra %v", r.Health, r.Extra)
	}
	wantStat(t, r, StatTunnelHealthy, 0)
	wantStat(t, r, StatTunnelConnectors, 1)
	wantStat(t, r, StatTunnelConnections, 2)

	_, err := newChecker(t, "cloudflare_tunnel", srv.URL, settings, map[string]string{"api_token": "bad"}).Check(context.Background())
	if err == nil || !strings.Contains(Message(err), "Authentication error") {
		t.Fatalf("want authentication error, got %v", err)
	}
}

func TestEveryKindDeclaresDocumentedStats(t *testing.T) {
	for _, d := range Definitions() {
		if d.APIReference == "" || d.Docs == "" || d.Description == "" || len(d.Stats) == 0 {
			t.Errorf("%s: incomplete definition", d.Kind)
		}
		if d.Verified {
			t.Errorf("%s: no integration has been verified against a live instance yet", d.Kind)
		}
	}
}
