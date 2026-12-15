package jellyfin

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

const (
	testKey      = "k3y-SECRET-0123456789abcdef"
	testDeviceID = "waywatch-instance-0001"
)

type recorded struct {
	Method string
	Path   string
	Query  string
	Body   string
	Auth   string
}

// fakeServer is a Jellyfin stand-in. Every path except /System/Info/Public
// requires the MediaBrowser Authorization header with testKey, like a 12.x
// server with legacy authorization disabled.
type fakeServer struct {
	t      *testing.T
	srv    *httptest.Server
	mu     sync.Mutex
	reqs   []recorded
	routes map[string]http.HandlerFunc // "METHOD /path"
}

func newFakeServer(t *testing.T) *fakeServer {
	t.Helper()
	fs := &fakeServer{t: t, routes: map[string]http.HandlerFunc{}}
	fs.srv = httptest.NewServer(http.HandlerFunc(fs.serve))
	t.Cleanup(fs.srv.Close)
	return fs
}

func (fs *fakeServer) serve(w http.ResponseWriter, r *http.Request) {
	if strings.Contains(r.URL.String(), testKey) {
		fs.t.Errorf("API key leaked into URL: %s", r.URL.Path)
	}
	for _, legacy := range []string{"X-Emby-Token", "X-MediaBrowser-Token", "X-Emby-Authorization"} {
		if r.Header.Get(legacy) != "" {
			fs.t.Errorf("legacy auth header %s sent", legacy)
		}
	}
	body, _ := io.ReadAll(r.Body)
	fs.mu.Lock()
	fs.reqs = append(fs.reqs, recorded{r.Method, r.URL.Path, r.URL.RawQuery, string(body), r.Header.Get("Authorization")})
	fs.mu.Unlock()

	if r.URL.Path != "/System/Info/Public" {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "MediaBrowser ") || !strings.Contains(auth, `Token="`+testKey+`"`) {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
	}
	h, ok := fs.routes[r.Method+" "+r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	h(w, r)
}

func (fs *fakeServer) handle(route string, h http.HandlerFunc) { fs.routes[route] = h }

func (fs *fakeServer) json(route, body string) {
	fs.handle(route, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = io.WriteString(w, body)
	})
}

func (fs *fakeServer) fixture(route, name string) { fs.json(route, readFixture(fs.t, name)) }

func (fs *fakeServer) noContent(route string) {
	fs.handle(route, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
}

func (fs *fakeServer) requests(method, path string) []recorded {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	var out []recorded
	for _, r := range fs.reqs {
		if r.Method == method && r.Path == path {
			out = append(out, r)
		}
	}
	return out
}

func readFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func newTestProvider(t *testing.T, fs *fakeServer, key string) *Provider {
	t.Helper()
	p, err := newProvider(providers.Config{
		ServerID:   1,
		BaseURL:    fs.srv.URL + "/",
		Credential: providers.Credential{APIKey: key},
		HTTP:       fs.srv.Client(),
		ClientName: "Waywatch",
		DeviceID:   testDeviceID,
		Version:    "0.1.0",
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func ptr[T any](v T) *T { return &v }
