package silo

import (
	"context"
	"io"
	"net/http"
	"testing"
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
	if _, _, err := p.Image(context.Background(), "c1", "backdrop", 200); err == nil {
		t.Fatal("backdrop should be unsupported")
	}
}
