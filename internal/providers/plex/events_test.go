package plex

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// serveNotifications installs the websocket route; it plays script and closes.
func serveNotifications(t *testing.T, f *fakePlex, script []string, code websocket.StatusCode) chan http.Header {
	t.Helper()
	hdrs := make(chan http.Header, 4)
	f.routes[wsPath] = func(w http.ResponseWriter, r *http.Request) {
		hdrs <- r.Header.Clone()
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("accept: %v", err)
			return
		}
		defer c.CloseNow()
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		for _, m := range script {
			if err := c.Write(ctx, websocket.MessageText, []byte(m)); err != nil {
				return
			}
		}
		_ = c.Close(code, "")
	}
	return hdrs
}

func TestStreamPlayingNotifications(t *testing.T) {
	f, srv := newFakePlex(t)
	hdrs := serveNotifications(t, f, []string{
		`{"NotificationContainer":{"type":"activity","size":1,"ActivityNotification":[{"event":"updated"}]}}`,
		`{"NotificationContainer":{"type":"playing","size":1,"PlaySessionStateNotification":[{"sessionKey":"11","state":"playing","viewOffset":1000}]}}`,
		`{"NotificationContainer":{"type":"playing","size":1,"PlaySessionStateNotification":[{"sessionKey":11,"state":"paused"}]}}`,
		`not json`,
		`{"NotificationContainer":{"type":"playing","size":1,"PlaySessionStateNotification":[{"sessionKey":"11","state":"stopped"}]}}`,
	}, websocket.StatusNormalClosure)
	var kinds []providers.EventKind
	err := newTestProvider(t, srv, testToken).Stream(context.Background(), func(e providers.Event) {
		kinds = append(kinds, e.Kind)
		if e.Sessions != nil {
			t.Error("events must not carry sessions")
		}
	})
	if err != nil {
		t.Fatalf("normal close should return nil, got %v", err)
	}
	want := []providers.EventKind{providers.EventConnected, providers.EventSessionsChanged, providers.EventSessionsChanged, providers.EventPlaybackStopped}
	if len(kinds) != len(want) {
		t.Fatalf("kinds = %v", kinds)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("kinds = %v, want %v", kinds, want)
		}
	}
	h := <-hdrs
	if h.Get("X-Plex-Token") != testToken || h.Get("X-Plex-Client-Identifier") != "dev-1" {
		t.Errorf("handshake headers = %v", h)
	}
}

// After a close the caller reconnects by calling Stream again; each call
// opens a fresh socket.
func TestStreamReconnect(t *testing.T) {
	f, srv := newFakePlex(t)
	serveNotifications(t, f, nil, websocket.StatusGoingAway)
	p := newTestProvider(t, srv, testToken)
	for i := range 3 {
		connected := 0
		if err := p.Stream(context.Background(), func(e providers.Event) {
			if e.Kind == providers.EventConnected {
				connected++
			}
		}); err != nil {
			t.Fatalf("attempt %d: %v", i, err)
		}
		if connected != 1 {
			t.Fatalf("attempt %d connected %d times", i, connected)
		}
	}
	if n := f.count(wsPath); n != 3 {
		t.Fatalf("handshakes = %d", n)
	}
}

func TestStreamAbnormalCloseIsError(t *testing.T) {
	f, srv := newFakePlex(t)
	serveNotifications(t, f, nil, websocket.StatusInternalError)
	err := newTestProvider(t, srv, testToken).Stream(context.Background(), func(providers.Event) {})
	if err == nil {
		t.Fatal("internal error close returned nil")
	}
}

func TestStreamUnauthorized(t *testing.T) {
	_, srv := newFakePlex(t)
	err := newTestProvider(t, srv, "bad").Stream(context.Background(), func(providers.Event) {})
	if providers.KindOf(err) != providers.ErrUnauthorized {
		t.Fatalf("err = %v", err)
	}
	assertNoToken(t, err)
}

func TestStreamRespectsContext(t *testing.T) {
	f, srv := newFakePlex(t)
	f.routes[wsPath] = func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		_, _, _ = c.Read(r.Context())
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- newTestProvider(t, srv, testToken).Stream(ctx, func(e providers.Event) {
			if e.Kind == providers.EventConnected {
				cancel()
			}
		})
	}()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Stream did not return after cancel")
	}
}

func TestWSURL(t *testing.T) {
	for in, want := range map[string]string{"https://a:32400": "wss://a:32400", "http://b": "ws://b", "x": "x"} {
		if got := wsURL(in); got != want {
			t.Errorf("wsURL(%q) = %q", in, got)
		}
	}
}

// The path is spelled out here on purpose: a test that reuses wsPath would
// still pass if the constant were wrong. A live Plex server answers
// /:/websocket/notifications with 404 and accepts only the plural form.
func TestStreamUsesThePluralNotificationsPath(t *testing.T) {
	f, srv := newFakePlex(t)
	var got []string
	f.routes["/:/websockets/notifications"] = func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.Path)
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("accept: %v", err)
			return
		}
		_ = c.Close(websocket.StatusNormalClosure, "")
	}
	if err := newTestProvider(t, srv, testToken).Stream(context.Background(), func(providers.Event) {}); err != nil {
		t.Fatalf("stream: %v", err)
	}
	if len(got) != 1 || got[0] != "/:/websockets/notifications" {
		t.Fatalf("requested paths = %v, want the plural /:/websockets/notifications", got)
	}
	if wsPath != "/:/websockets/notifications" {
		t.Fatalf("wsPath = %q", wsPath)
	}
}
