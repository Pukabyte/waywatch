package plex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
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

const testToken = "plex-test-token-SECRET-value"

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fakePlex is an httptest Plex Media Server. /identity is public; every other
// route requires the token header. forbidden paths answer 403.
type fakePlex struct {
	t         *testing.T
	mu        sync.Mutex
	routes    map[string]http.HandlerFunc
	forbidden map[string]bool
	requests  []*http.Request
}

func newFakePlex(t *testing.T) (*fakePlex, *httptest.Server) {
	f := &fakePlex{t: t, routes: map[string]http.HandlerFunc{}, forbidden: map[string]bool{}}
	f.json("/identity", fixture(t, "identity.synthesized.json"))
	f.json("/", fixture(t, "root.synthesized.json"))
	f.json("/status/sessions", fixture(t, "sessions.synthesized.json"))
	f.json("/library/metadata/4001", fixture(t, "metadata_4001.synthesized.json"))
	f.json("/library/sections/all", fixture(t, "sections.synthesized.json"))
	f.json("/status/sessions/history/all", fixture(t, "history.synthesized.json"))
	f.json("/butler", []byte(`{"ButlerTasks":{"ButlerTask":[
		{"name":"BackupDatabase","title":"Backup Database","description":"Create a backup copy of the server's database","interval":3,"scheduleRandomized":false,"enabled":true},
		{"name":"DeepMediaAnalysis","title":"Deep Media Analysis","interval":1,"enabled":false}]}}`))
	f.json("/activities", []byte(`{"MediaContainer":{"size":1,"Activity":[{"uuid":"a1","type":"library.update.section","title":"Scanning Movies","subtitle":"Example Movie","progress":37,"cancellable":false,"userID":1}]}}`))
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakePlex) json(path string, body []byte) {
	f.routes[path] = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}
}

func (f *fakePlex) count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests {
		if r.URL.Path == path {
			n++
		}
	}
	return n
}

func (f *fakePlex) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.Clone(context.Background()))
	f.mu.Unlock()
	if strings.Contains(r.URL.RawQuery, testToken) {
		f.t.Errorf("token sent in the URL of %s", r.URL.Path)
	}
	if r.URL.Path != "/identity" && r.Header.Get("X-Plex-Token") != testToken {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`<html><body>401 Unauthorized</body></html>`))
		return
	}
	if r.Header.Get("X-Plex-Client-Identifier") == "" || r.Header.Get("X-Plex-Product") == "" {
		f.t.Errorf("identification headers missing on %s", r.URL.Path)
	}
	if f.forbidden[r.URL.Path] {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	h, ok := f.routes[r.URL.Path]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	h(w, r)
}

func newTestProvider(t *testing.T, srv *httptest.Server, token string) *Provider {
	t.Helper()
	pr, err := New(providers.Config{BaseURL: srv.URL + "/", Credential: providers.Credential{APIKey: token}, HTTP: srv.Client(), ClientName: "Waywatch", DeviceID: "dev-1", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return pr.(*Provider)
}

func assertNoToken(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		return
	}
	var pe *providers.Error
	s := err.Error()
	if errors.As(err, &pe) {
		s += pe.Hint
	}
	if strings.Contains(s, testToken) {
		t.Fatalf("error exposes the token: %s", s)
	}
}

func TestNewRequiresToken(t *testing.T) {
	_, err := New(providers.Config{BaseURL: "http://plex.example:32400", HTTP: http.DefaultClient})
	if providers.KindOf(err) != providers.ErrUnauthorized {
		t.Fatalf("err = %v", err)
	}
	if _, err := New(providers.Config{BaseURL: "", HTTP: http.DefaultClient, Credential: providers.Credential{APIKey: "x"}}); err == nil {
		t.Fatal("empty base URL accepted")
	}
}

func TestIdentify(t *testing.T) {
	_, srv := newFakePlex(t)
	info, ok, err := Identify(context.Background(), srv.Client(), srv.URL)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if info.ID != "0123456789abcdef0123456789abcdef01234567" || info.Version != "1.43.6.9999-abcdef012" || info.Product != productName {
		t.Errorf("info = %+v", info)
	}

	// A server without /identity (Jellyfin, Emby) is a plain non-match.
	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()
	if _, ok, err := Identify(context.Background(), other.Client(), other.URL); ok || err != nil {
		t.Fatalf("other server: ok=%v err=%v", ok, err)
	}
	// JSON without a machine identifier does not match.
	empty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"MediaContainer":{"size":0}}`))
	}))
	defer empty.Close()
	if _, ok, _ := Identify(context.Background(), empty.Client(), empty.URL); ok {
		t.Fatal("matched a container without machineIdentifier")
	}
	// Transport failures are errors.
	dead := httptest.NewServer(http.NotFoundHandler())
	url := dead.URL
	dead.Close()
	if _, ok, err := Identify(context.Background(), http.DefaultClient, url); ok || providers.KindOf(err) != providers.ErrUnreachable {
		t.Fatalf("dead server: ok=%v err=%v", ok, err)
	}
}

func TestInfo(t *testing.T) {
	f, srv := newFakePlex(t)
	p := newTestProvider(t, srv, testToken)
	info, err := p.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := providers.ServerInfo{ID: "0123456789abcdef0123456789abcdef01234567", Name: "Den Plex", Version: "1.43.6.9999-abcdef012", Product: productName, OperatingSystem: "Linux 6.8"}
	if info != want {
		t.Errorf("info = %+v", info)
	}
	r := f.requests[len(f.requests)-1]
	for h, v := range map[string]string{"X-Plex-Client-Identifier": "dev-1", "X-Plex-Product": "Waywatch", "X-Plex-Version": "test", "Accept": "application/json"} {
		if r.Header.Get(h) != v {
			t.Errorf("%s = %q, want %q", h, r.Header.Get(h), v)
		}
	}
}

func TestInfoBadToken(t *testing.T) {
	_, srv := newFakePlex(t)
	_, err := newTestProvider(t, srv, "wrong-token").Info(context.Background())
	if providers.KindOf(err) != providers.ErrUnauthorized {
		t.Fatalf("err = %v", err)
	}
	var pe *providers.Error
	if !errors.As(err, &pe) || !strings.Contains(pe.Hint, "temporary") {
		t.Errorf("hint = %q", pe.Hint)
	}
	assertNoToken(t, err)
}

// TestLiveUnclaimedServer replays what an unclaimed Plex Media Server
// 1.43.6.11212 answered on 2026-12-18: /identity is served without a token
// (with an apiVersion field the reference's older examples lack), and every
// other endpoint answers 401 with an HTML body even though JSON was asked for.
func TestLiveUnclaimedServer(t *testing.T) {
	f, srv := newFakePlex(t)
	f.json("/identity", fixture(t, "identity.live_unclaimed.json"))
	html := fixture(t, "root_401.live.html")
	f.routes["/"] = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write(html)
	}

	info, ok, err := Identify(context.Background(), srv.Client(), srv.URL)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if info.ID != "fedcba9876543210fedcba9876543210fedcba98" || info.Version != "1.43.6.11212-fa660d0cd" {
		t.Errorf("info = %+v", info)
	}

	_, err = newTestProvider(t, srv, testToken).Info(context.Background())
	if providers.KindOf(err) != providers.ErrUnauthorized {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "<html") {
		t.Errorf("error repeats the HTML body: %v", err)
	}
	assertNoToken(t, err)
}

func TestInfoWrongProduct(t *testing.T) {
	f, srv := newFakePlex(t)
	f.json("/", []byte(`{"MediaContainer":{"size":0}}`))
	_, err := newTestProvider(t, srv, testToken).Info(context.Background())
	if providers.KindOf(err) != providers.ErrWrongServer {
		t.Fatalf("err = %v", err)
	}
}

func TestMaintenanceMode(t *testing.T) {
	f, srv := newFakePlex(t)
	f.routes["/status/sessions"] = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"Response":{"code":503,"title":"Maintenance","state":"databaseMigration"}}`))
	}
	_, err := newTestProvider(t, srv, testToken).Sessions(context.Background())
	var pe *providers.Error
	if !errors.As(err, &pe) || pe.Kind != providers.ErrServer || !strings.Contains(pe.Hint, "maintenance") || pe.RetryAfter <= 0 {
		t.Fatalf("err = %#v", err)
	}
}

func TestTokenRedaction(t *testing.T) {
	cfg := providers.Config{BaseURL: "http://plex.example:32400", Credential: providers.Credential{APIKey: testToken}}
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("server", "config", cfg, "cred", cfg.Credential)
	if strings.Contains(buf.String(), testToken) {
		t.Fatalf("token logged: %s", buf.String())
	}
	if s := fmt.Sprintf("%v %+v %s", cfg, cfg, cfg.Credential); strings.Contains(s, testToken) {
		t.Fatalf("token formatted: %s", s)
	}
	// Errors from every failing call stay free of the token.
	_, srv := newFakePlex(t)
	p := newTestProvider(t, srv, testToken)
	for _, fn := range []func() error{
		func() error { return p.StopPlayback(context.Background(), "missing") },
		func() error { _, _, err := p.Image(context.Background(), "999", "primary", 300); return err },
		func() error { return p.Stream(context.Background(), func(providers.Event) {}) },
	} {
		assertNoToken(t, fn())
	}
}

func TestFlexTypes(t *testing.T) {
	var v struct {
		A, B, C flexInt
		D, E    flexBool
		F, G    flexString
		H       flexFloat
		I       flexBool
	}
	if err := json.Unmarshal([]byte(`{"A":12,"B":"34","C":"x","D":"1","E":true,"F":123,"G":"abc","H":"2.5","I":0}`), &v); err != nil {
		t.Fatal(err)
	}
	if v.A != 12 || v.B != 34 || v.C != 0 || !bool(v.D) || !bool(v.E) || v.F != "123" || v.G != "abc" || v.H != 2.5 || bool(v.I) {
		t.Fatalf("decoded %+v", v)
	}
}

func TestHTTPClientTimeoutClassified(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
	}))
	defer srv.Close()
	c := srv.Client()
	c.Timeout = 50 * time.Millisecond
	pr, _ := New(providers.Config{BaseURL: srv.URL, HTTP: c, Credential: providers.Credential{APIKey: testToken}})
	_, err := pr.Sessions(context.Background())
	if providers.KindOf(err) != providers.ErrUnreachable {
		t.Fatalf("err = %v", err)
	}
	assertNoToken(t, err)
}

// A live session's lowercase scalar "guid" must not collide with the
// uppercase "Guid" tag array (encoding/json matches names case-insensitively).
func TestMetadataDecodesScalarAndTagGuid(t *testing.T) {
	for name, body := range map[string]string{
		"scalar only":     `{"guid":"plex://movie/5d776b59ad5437001f79c6f8"}`,
		"scalar and tags": `{"guid":"plex://movie/5d776b59ad5437001f79c6f8","Guid":[{"id":"imdb://tt0088763"},{"id":"tmdb://105"}]}`,
	} {
		var m metadataDTO
		if err := json.Unmarshal([]byte(body), &m); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if m.SessionGUID != "plex://movie/5d776b59ad5437001f79c6f8" {
			t.Errorf("%s: guid = %q", name, m.SessionGUID)
		}
		if want := strings.Contains(body, "Guid"); want != (len(m.Guid) == 2) {
			t.Errorf("%s: tags = %+v", name, m.Guid)
		}
	}
}
