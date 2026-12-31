package silo

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func TestImageUsesSignedPosterURL(t *testing.T) {
	f, srv := newFakeSilo(t)
	f.json("/api/v2/admin/catalog/items", []byte(`{"items":[{"content_id":"c1","type":"movie","title":"T","added_at":"2026-01-01T00:00:00Z","poster_url":"/api/v2/item-posters/c1?exp=1&sig=abc"}]}`))
	f.routes["/api/v2/item-posters/c1"] = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("PNGDATA"))
	}
	publicPaths["/api/v2/item-posters/c1"] = true // signed route: no bearer token
	t.Cleanup(func() { delete(publicPaths, "/api/v2/item-posters/c1") })
	p := newTestProvider(t, srv, testKey)

	body, _, err := p.Image(context.Background(), "c1", "primary", 200)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	b, _ := io.ReadAll(body)
	if string(b) != "PNGDATA" {
		t.Fatalf("body %q", b)
	}
	if q := f.last("/api/v2/item-posters/c1").URL.Query(); q.Get("sig") != "abc" || q.Get("exp") != "1" {
		t.Fatalf("query %v", q)
	}
	if f.last("/api/v2/item-posters/c1").Header.Get("Authorization") != "" {
		t.Fatal("poster fetch must not send the API key")
	}
}

func TestImageRejectsForeignPosterURL(t *testing.T) {
	f, srv := newFakeSilo(t)
	f.json("/api/v2/admin/catalog/items", []byte(`{"items":[{"content_id":"c1","type":"movie","title":"T","added_at":"2026-01-01T00:00:00Z","poster_url":"https://evil.example/x.png"}]}`))
	p := newTestProvider(t, srv, testKey)
	if _, _, err := p.Image(context.Background(), "c1", "primary", 200); err == nil {
		t.Fatal("expected an error")
	}
}

func TestImageBackdropAndLogoFromItemDetail(t *testing.T) {
	f, srv := newFakeSilo(t)
	f.json("/api/v2/profiles", []byte(`{"items":[{"id":"9","is_primary":false},{"id":"4","is_primary":true}]}`))
	f.json("/api/v2/catalog/items/ep1", []byte(`{"content_id":"ep1","type":"episode","backdrop_url":"/api/v2/artwork/still.webp?sig=s","series_backdrop_url":"/api/v2/artwork/series.webp?exp=1&sig=b"}`))
	f.json("/api/v2/catalog/items/direct", []byte(`{"content_id":"direct","backdrop_url":"https://bucket.example/x.webp"}`))
	const art = "/api/v2/artwork/series.webp"
	f.routes[art] = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/webp")
		_, _ = w.Write([]byte("BACKDROP"))
	}
	publicPaths[art] = true // signed route: no bearer token
	t.Cleanup(func() { delete(publicPaths, art) })
	p := newTestProvider(t, srv, testKey)
	ctx := context.Background()

	body, _, err := p.Image(ctx, "ep1", "backdrop", 600)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if b, _ := io.ReadAll(body); string(b) != "BACKDROP" {
		t.Fatalf("body %q", b)
	}
	if got := f.last("/api/v2/catalog/items/ep1").Header.Get("X-Profile-Id"); got != "4" {
		t.Fatalf("read as profile %q, want the primary one", got)
	}
	if r := f.last(art); r.URL.Query().Get("sig") != "b" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Profile-Id") != "" {
		t.Fatalf("artwork request %s %v", r.URL, r.Header)
	}

	// No logo, and that is known from the same answer. Another host is never followed.
	before := len(f.requests)
	if _, _, err := p.Image(ctx, "ep1", "logo", 600); providers.KindOf(err) != providers.ErrNotFound {
		t.Fatalf("logo err = %v", err)
	}
	if len(f.requests) != before {
		t.Fatal("asked Silo again for a logo it does not have")
	}
	if _, _, err := p.Image(ctx, "direct", "backdrop", 600); providers.KindOf(err) != providers.ErrNotFound {
		t.Fatalf("foreign backdrop err = %v", err)
	}
}

// A monitoring key may not read profiles: posters only, asked once.
func TestImageBackdropWithMonitoringKey(t *testing.T) {
	f, srv := newFakeSilo(t)
	f.forbidden["/api/v2/profiles"] = true
	p := newTestProvider(t, srv, testKey)
	for _, id := range []string{"a", "b"} {
		if _, _, err := p.Image(context.Background(), id, "backdrop", 600); providers.KindOf(err) != providers.ErrNotFound {
			t.Fatalf("err = %v", err)
		}
	}
	if n := len(f.requests); n != 1 {
		t.Fatalf("%d requests, want 1", n)
	}
	caps, err := p.DetectCapabilities(context.Background())
	if err != nil || !strings.HasPrefix(caps[providers.CapImages].Note, "Posters only.") {
		t.Fatalf("note %q err %v", caps[providers.CapImages].Note, err)
	}
}
