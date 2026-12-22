package httpx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

type observations struct {
	values []providers.OperationObservation
}

func (o *observations) Observe(v providers.OperationObservation) { o.values = append(o.values, v) }

func client(t *testing.T, h http.HandlerFunc) *Client {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	hc, _ := security.NewHTTPClient(security.ClientOptions{Policy: security.DestPolicy{AllowLoopback: true}})
	return &Client{HTTP: hc, BaseURL: srv.URL, Auth: func(r *http.Request) { r.Header.Set("X-Test", "1") }}
}

func TestStatusClassification(t *testing.T) {
	cases := map[int]providers.ErrorKind{401: providers.ErrUnauthorized, 403: providers.ErrUnauthorized, 404: providers.ErrNotFound,
		429: providers.ErrRateLimited, 502: providers.ErrServer, 400: providers.ErrProtocol}
	for code, kind := range cases {
		c := client(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(code)
		})
		err := c.Do(context.Background(), "GET", "/x", nil, nil, nil)
		if providers.KindOf(err) != kind {
			t.Errorf("%d: got %v", code, err)
		}
		if code == 429 {
			if pe := err.(*providers.Error); pe.RetryAfter.Seconds() != 7 {
				t.Errorf("retry-after %v", pe.RetryAfter)
			}
		}
	}
}

func TestDoObservesAttemptWithoutLeakingPathOrQuery(t *testing.T) {
	o := &observations{}
	c := client(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	c.Observer = o
	if err := c.Do(context.Background(), http.MethodGet, "/Items/opaque-id", map[string][]string{"token": {"secret"}}, nil, nil); err == nil {
		t.Fatal("expected error")
	}
	if len(o.values) != 1 {
		t.Fatalf("observations=%+v", o.values)
	}
	v := o.values[0]
	if v.Success || v.Source != providers.OperationSourceAPI || v.Operation != "item_detail" || v.Duration < 0 || v.Duration > time.Second {
		t.Fatalf("observation=%+v", v)
	}
}

func TestDecodeAndAuth(t *testing.T) {
	c := client(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Test") != "1" {
			w.WriteHeader(401)
			return
		}
		w.Write([]byte(`{"Name":"srv"}`))
	})
	var out struct{ Name string }
	if err := c.Do(context.Background(), "GET", "/x", nil, nil, &out); err != nil || out.Name != "srv" {
		t.Fatalf("%v %+v", err, out)
	}
}

func TestHTMLResponseHint(t *testing.T) {
	c := client(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<html>login</html>`))
	})
	var out map[string]any
	err := c.Do(context.Background(), "GET", "/x", nil, nil, &out)
	pe, ok := err.(*providers.Error)
	if !ok || pe.Kind != providers.ErrProtocol || pe.Hint == "" {
		t.Fatalf("%v", err)
	}
}

func TestLogicalOperationsUseStaticShapes(t *testing.T) {
	for path, want := range map[string]string{
		"/status/sessions/history/all":                     "history",
		"/Sessions/opaque-session/Message":                 "playback_control",
		"/Sessions/opaque/Playing/Stop":                    "playback_control",
		"/status/sessions/terminate":                       "playback_control",
		"/library/sections/all":                            "libraries",
		"/library/sections/10/all":                         "library_items",
		"/Users/session-report-secret/Policy":              "users",
		"/api/v2/admin/playback-history":                   "history",
		"/api/v2/admin/catalog/items/artist-report-secret": "item_detail",
		"/unknown/user-session-secret":                     "other",
	} {
		if got := logicalOperation(path); got != want {
			t.Errorf("logicalOperation(%q)=%q,want %q", path, got, want)
		}
	}
}
