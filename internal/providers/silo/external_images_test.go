package silo

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"
)

func TestArtworkURLPolicy(t *testing.T) {
	p := &Provider{now: func() time.Time { return testNow }}
	for _, raw := range []string{"/api/art?sig=secret", "https://image.tmdb.org/a?sig=secret", "https://img.mediux.io/a", "https://artworks.thetvdb.com:443/a"} {
		if _, ok := p.signedPath(raw); !ok {
			t.Errorf("allowed artwork URL rejected: %s", raw)
		}
	}
	for _, raw := range []string{"//image.tmdb.org/a", "http://image.tmdb.org/a", "https://image.tmdb.org:444/a", "https://image.tmdb.org:/a", "https://image.tmdb.org.evil/a", "https://u:p@image.tmdb.org/a", "https://image.tmdb.org/a#secret", "https://127.0.0.1/a", "https://169.254.169.254/a", "https://image.tmdb.org./a", "/api/a#x"} {
		if _, ok := p.signedPath(raw); ok {
			t.Errorf("unsafe artwork URL accepted: %s", raw)
		}
	}
}

type artworkTransport func(*http.Request) (*http.Response, error)

func (f artworkTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestExternalArtworkCredentiallessRedirectsAndSanitizedErrors(t *testing.T) {
	for _, location := range []string{"https://image.tmdb.org/next?sig=secret", "https://evil.test/next?sig=secret", "http://image.tmdb.org/next", "https://127.0.0.1/next", "https://image.tmdb.org:444/a"} {
		t.Run(location, func(t *testing.T) {
			p := &Provider{}
			jar, _ := cookiejar.New(nil)
			start, _ := http.NewRequest("GET", "https://image.tmdb.org/start?sig=secret", nil)
			jar.SetCookies(start.URL, []*http.Cookie{{Name: "secret", Value: "cookie"}})
			requests := 0
			p.cfg.ExternalHTTP = &http.Client{Jar: jar, Transport: artworkTransport(func(r *http.Request) (*http.Response, error) {
				requests++
				for _, header := range []string{"Authorization", "X-Profile-Id", "Cookie", "Referer", "X-Plex-Token"} {
					if r.Header.Get(header) != "" {
						t.Errorf("credential header %s leaked", header)
					}
				}
				if requests == 1 {
					return &http.Response{StatusCode: 302, Header: http.Header{"Location": {location}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/png"}}, Body: io.NopCloser(strings.NewReader("PNG")), Request: r}, nil
			})}
			response, err := p.artworkResponse(context.Background(), posterEntry{path: start.URL.String()})
			if strings.HasPrefix(location, "https://image.tmdb.org/next") {
				if err != nil {
					t.Fatal(err)
				}
				response.Body.Close()
				if requests != 2 {
					t.Fatal(requests)
				}
			} else {
				if err == nil || strings.Contains(err.Error(), "secret") {
					t.Fatal("unsafe redirect accepted or signed URL leaked")
				}
				if requests != 1 {
					t.Fatal("followed rejected redirect")
				}
			}
		})
	}
	p := &Provider{}
	p.cfg.ExternalHTTP = &http.Client{Transport: artworkTransport(func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("https://image.tmdb.org/private?sig=secret")
	})}
	_, err := p.artworkResponse(context.Background(), posterEntry{path: "https://image.tmdb.org/a?sig=secret"})
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("signed transport error leaked")
	}
}

func TestExternalArtworkKindsCacheExpiryAndMIME(t *testing.T) {
	f, srv := newFakeSilo(t)
	f.json("/api/v2/profiles", []byte(`{"items":[{"id":"4","is_primary":true}]}`))
	f.json("/api/v2/admin/catalog/items", []byte(`{"items":[{"content_id":"c1","poster_url":"https://image.tmdb.org/poster?sig=secret"}]}`))
	f.json("/api/v2/catalog/items/c1", []byte(`{"backdrop_url":"https://img.mediux.io/backdrop","logo_url":"https://artworks.thetvdb.com/logo"}`))
	p := newTestProvider(t, srv, testKey)
	now := testNow
	p.now = func() time.Time { return now }
	paths := []string{}
	mime := "image/png"
	size := int64(-1)
	p.cfg.ExternalHTTP = &http.Client{Transport: artworkTransport(func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.URL.Path)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {mime}}, ContentLength: size, Body: io.NopCloser(strings.NewReader("PNG")), Request: r}, nil
	})}
	for _, kind := range []string{"primary", "backdrop", "logo"} {
		body, _, err := p.Image(context.Background(), "c1", kind, 200)
		if err != nil {
			t.Fatal(kind, err)
		}
		body.Close()
	}
	if strings.Join(paths, ",") != "/poster,/backdrop,/logo" {
		t.Fatal("artwork kinds collided", paths)
	}
	requests := len(f.requests)
	body, _, err := p.Image(context.Background(), "c1", "logo", 200)
	if err != nil {
		t.Fatal(err)
	}
	body.Close()
	if len(f.requests) != requests {
		t.Fatal("cache was not used")
	}
	now = now.Add(posterCacheTTL + time.Second)
	body, _, err = p.Image(context.Background(), "c1", "logo", 200)
	if err != nil {
		t.Fatal(err)
	}
	body.Close()
	if len(f.requests) == requests {
		t.Fatal("expired cache was reused")
	}
	mime = "text/html"
	if _, _, err = p.Image(context.Background(), "c1", "logo", 200); err == nil {
		t.Fatal("non-image MIME accepted")
	}
	mime = "image/png"
	size = maxImageBytes + 1
	if _, _, err = p.Image(context.Background(), "c1", "logo", 200); err == nil {
		t.Fatal("oversized content accepted")
	}
}

type failedArtworkBody struct{}

func (failedArtworkBody) Read([]byte) (int, error) {
	return 0, errors.New("https://image.tmdb.org/a?sig=secret")
}
func (failedArtworkBody) Close() error { return errors.New("https://image.tmdb.org/a?sig=secret") }
func TestExternalArtworkBodyErrorsAndMissingTransport(t *testing.T) {
	p := &Provider{}
	if _, err := p.artworkResponse(context.Background(), posterEntry{path: "https://image.tmdb.org/a"}); err == nil {
		t.Fatal("missing public transport must fail closed")
	}
	b := &artworkBody{ReadCloser: failedArtworkBody{}}
	if _, err := b.Read(make([]byte, 1)); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("body read error leaked URL")
	}
	if err := b.Close(); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("body close error leaked URL")
	}
}

func TestExternalArtworkUnknownLengthBodyBound(t *testing.T) {
	f, srv := newFakeSilo(t)
	f.json("/api/v2/admin/catalog/items", []byte(`{"items":[{"content_id":"c1","poster_url":"https://image.tmdb.org/poster"}]}`))
	p := newTestProvider(t, srv, testKey)
	p.cfg.ExternalHTTP = &http.Client{Transport: artworkTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/png"}}, ContentLength: -1, Body: io.NopCloser(io.LimitReader(zeroArtwork{}, maxImageBytes+1024)), Request: r}, nil
	})}
	body, _, err := p.Image(context.Background(), "c1", "primary", 200)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	n, err := io.Copy(io.Discard, body)
	if err != nil || n != maxImageBytes {
		t.Fatalf("body bound=%d err=%v", n, err)
	}
}

type zeroArtwork struct{}

func (zeroArtwork) Read(b []byte) (int, error) { clear(b); return len(b), nil }
