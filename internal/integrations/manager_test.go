package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

func newTestStore(t *testing.T) (*Store, *database.DB) {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	box, _ := security.NewSecretBox(make([]byte, 32))
	return NewStore(db, box), db
}

func ptr[T any](v T) *T { return &v }

func TestStoreSecretsNeverReturned(t *testing.T) {
	st, db := newTestStore(t)
	ctx := context.Background()
	id, err := st.Create(ctx, Input{Kind: "sonarr", Name: "TV", URL: "http://192.168.1.10:8989/", Secrets: map[string]string{"api_key": "top-secret"}})
	if err != nil {
		t.Fatal(err)
	}
	it, err := st.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(it)
	if strings.Contains(string(b), "top-secret") {
		t.Fatalf("secret in JSON: %s", b)
	}
	if it.URL != "http://192.168.1.10:8989" || it.PollIntervalSeconds != DefaultInterval || !it.Enabled || it.State.Status != HealthUnknown {
		t.Fatalf("unexpected %+v", it)
	}
	if len(it.SecretFields) != 1 || it.SecretFields[0] != "api_key" {
		t.Fatalf("secret fields %v", it.SecretFields)
	}
	// Encrypted at rest.
	var raw []byte
	_ = db.R.QueryRow(`SELECT secret_enc FROM integrations WHERE id=?`, id).Scan(&raw)
	if len(raw) == 0 || strings.Contains(string(raw), "top-secret") {
		t.Fatal("secret is not encrypted at rest")
	}

	// An empty secret on update keeps the stored one.
	if err := st.Update(ctx, id, Input{Name: "TV shows", URL: "http://192.168.1.10:8989", PollIntervalSeconds: 120}); err != nil {
		t.Fatal(err)
	}
	_, sec, _ := st.get(ctx, id)
	if sec["api_key"] != "top-secret" {
		t.Fatal("stored secret lost on update")
	}
	// Clearing a required secret is refused.
	err = st.Update(ctx, id, Input{Name: "TV", URL: "http://192.168.1.10:8989", ClearSecrets: []string{"api_key"}})
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("want validation error, got %v", err)
	}
	// The kind cannot change.
	if err := st.Update(ctx, id, Input{Kind: "radarr", Name: "TV", URL: "http://x"}); !errors.As(err, &ve) {
		t.Fatalf("want validation error, got %v", err)
	}
}

func TestStoreValidation(t *testing.T) {
	st, _ := newTestStore(t)
	ctx := context.Background()
	cases := []Input{
		{Kind: "nope", Name: "x", URL: "http://h"},
		{Kind: "sonarr", Name: "", URL: "http://h", Secrets: map[string]string{"api_key": "k"}},
		{Kind: "sonarr", Name: "x", URL: "ftp://h", Secrets: map[string]string{"api_key": "k"}},
		{Kind: "sonarr", Name: "x", URL: "http://user:pw@h", Secrets: map[string]string{"api_key": "k"}},
		{Kind: "sonarr", Name: "x", URL: "http://h"},                                                                                 // key required
		{Kind: "sonarr", Name: "x", URL: "http://h", Secrets: map[string]string{"api_key": "k"}, PollIntervalSeconds: 5},             // too frequent
		{Kind: "sonarr", Name: "x", URL: "http://h", Secrets: map[string]string{"api_key": "k"}, Settings: map[string]any{"x": "y"}}, // unknown setting
		{Kind: "sonarr", Name: "x", URL: "http://h", Secrets: map[string]string{"password": "k"}},                                    // unknown secret
		{Kind: "uptimekuma", Name: "x", URL: "http://h"},                                                                             // key or slug
		{Kind: "uptimekuma", Name: "x", URL: "http://h", Settings: map[string]any{"status_page": "../admin"}},
		{Kind: "cloudflare_tunnel", Name: "x", Settings: map[string]any{"account_id": "abc", "tunnel_id": "f70ff985-a4ef-4643-bbbc-4a0ed4fc8415"}, Secrets: map[string]string{"api_token": "t"}},
		{Kind: "transmission", Name: "x", URL: "http://h", Settings: map[string]any{"rpc_path": "rpc?x=1"}},
		{Kind: "nzbget", Name: "x", URL: "http://h", Settings: map[string]any{"username": 5}},
	}
	for i, in := range cases {
		var ve *ValidationError
		if _, err := st.Create(ctx, in); !errors.As(err, &ve) {
			t.Errorf("case %d: want validation error, got %v", i, err)
		}
	}
	// Cloudflare uses its fixed API URL whatever is submitted.
	id, err := st.Create(ctx, Input{Kind: "cloudflare_tunnel", Name: "Tunnel", URL: "http://192.168.1.1",
		Settings: map[string]any{"account_id": "699d98642c564d2e855e9661899b7252", "tunnel_id": "f70ff985-a4ef-4643-bbbc-4a0ed4fc8415"},
		Secrets:  map[string]string{"api_token": "t"}})
	if err != nil {
		t.Fatal(err)
	}
	if it, _ := st.Get(ctx, id); it.URL != "https://api.cloudflare.com" {
		t.Fatalf("url %q", it.URL)
	}
}

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestManagerDisabledCostsNothing(t *testing.T) {
	st, _ := newTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	for i := 0; i < 3; i++ {
		if _, err := st.Create(ctx, Input{Kind: "sonarr", Name: "TV", URL: srv.URL, Enabled: ptr(false), Secrets: map[string]string{"api_key": "k"}}); err != nil {
			t.Fatal(err)
		}
	}
	m := NewManager(st, events.NewHub(), quietLog(), Options{StartJitter: -1})
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if m.Running() != 0 {
		t.Fatalf("%d workers for disabled integrations", m.Running())
	}
	time.Sleep(100 * time.Millisecond)
	if hits.Load() != 0 {
		t.Fatalf("%d requests to a disabled integration", hits.Load())
	}
	cancel()
	m.Wait()
}

func TestManagerChecksPublishesAndStops(t *testing.T) {
	st, _ := newTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var healthy atomic.Bool
	healthy.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !healthy.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/api/v1/status":
			jsonHandler(fixture(t, "seerr_status.json"))(w, r)
		case "/api/v1/request/count":
			jsonHandler(fixture(t, "seerr_request_count.json"))(w, r)
		case "/api/v1/issue/count":
			jsonHandler(fixture(t, "seerr_issue_count.json"))(w, r)
		}
	}))
	defer srv.Close()
	hub := events.NewHub()
	sub := hub.Subscribe(16, func(e events.Event) bool { return e.Topic == TopicStatus })
	defer sub.Close()
	m := NewManager(st, hub, quietLog(), Options{StartJitter: -1})
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	id, err := st.Create(ctx, Input{Kind: "seerr", Name: "Requests", URL: srv.URL, Secrets: map[string]string{"api_key": "k"}})
	if err != nil {
		t.Fatal(err)
	}
	m.Reload(ctx, id)
	if m.Running() != 1 {
		t.Fatalf("running %d", m.Running())
	}
	ev := waitEvent(t, sub)
	if ev.Status != HealthOK || ev.Previous != HealthUnknown || ev.IntegrationID != id || !ev.Up {
		t.Fatalf("event %+v", ev)
	}
	it, _ := st.Get(ctx, id)
	if !it.State.Up || it.State.Version != "3.5.2" || it.State.Stats[StatRequestsTotal] != 120 || it.State.SuccessAt == nil {
		t.Fatalf("state %+v", it.State)
	}

	// A failing check keeps the last statistics but marks the integration down.
	healthy.Store(false)
	it, err = m.CheckNow(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if it.State.Up || it.State.Status != HealthError || it.State.Stats[StatRequestsTotal] != 120 || !strings.Contains(it.State.Message, "503") {
		t.Fatalf("state after failure %+v", it.State)
	}
	if ev := waitEvent(t, sub); ev.Status != HealthError || ev.Previous != HealthOK {
		t.Fatalf("event %+v", ev)
	}

	// Disabling stops the worker.
	if err := st.SetEnabled(ctx, id, false); err != nil {
		t.Fatal(err)
	}
	m.Reload(ctx, id)
	if m.Running() != 0 {
		t.Fatalf("running %d after disable", m.Running())
	}
	if err := m.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Get(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after delete: %v", err)
	}
	cancel()
	m.Wait()
}

func waitEvent(t *testing.T, sub *events.Subscription) StatusEvent {
	t.Helper()
	select {
	case e := <-sub.C:
		return e.Data.(StatusEvent)
	case <-time.After(5 * time.Second):
		t.Fatal("no integration.status event")
	}
	return StatusEvent{}
}

func TestManagerTestUsesStoredSecret(t *testing.T) {
	st, _ := newTestStore(t)
	ctx := context.Background()
	srv := servarrServer(t, "/api/v3", "Radarr", false)
	id, err := st.Create(ctx, Input{Kind: "radarr", Name: "Movies", URL: srv.URL, Enabled: ptr(false), Secrets: map[string]string{"api_key": "secret-key"}})
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(st, nil, quietLog(), Options{StartJitter: -1})
	res, _, err := m.Test(ctx, id, Input{Name: "Movies", URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stats[StatQueueItems] != 5 {
		t.Fatalf("stats %v", res.Stats)
	}
	_, _, err = m.Test(ctx, 0, Input{Kind: "radarr", Name: "Movies", URL: srv.URL, Secrets: map[string]string{"api_key": "bad"}})
	if !IsCheckFailure(err) {
		t.Fatalf("want a check failure, got %v", err)
	}
	// Nothing was stored by the tests.
	if it, _ := st.Get(ctx, id); it.State.CheckedAt != nil {
		t.Fatal("a test must not store a result")
	}
}

func TestNextDelayBacksOff(t *testing.T) {
	m := NewManager(nil, nil, quietLog(), Options{MaxBackoff: 10 * time.Minute})
	m.fails[1] = 0
	if d := m.nextDelay(1, time.Minute); d != time.Minute {
		t.Fatalf("no failures: %v", d)
	}
	m.fails[1] = 3
	if d := m.nextDelay(1, time.Minute); d != 4*time.Minute {
		t.Fatalf("3 failures: %v", d)
	}
	m.fails[1] = 20
	if d := m.nextDelay(1, time.Minute); d != 10*time.Minute {
		t.Fatalf("capped: %v", d)
	}
	if d := m.nextDelay(1, time.Hour); d != time.Hour {
		t.Fatalf("interval above the cap is kept: %v", d)
	}
}
