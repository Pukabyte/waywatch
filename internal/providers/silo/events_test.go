package silo

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

const testTicket = "tkt_0123456789abcdef"

type wsCheck struct {
	offered    string
	channels   string
	authHeader string
	subscribe  map[string]any
}

// serveEvents installs a ws-ticket route and an events socket that plays
// script after the handshake, then closes with closeCode.
func serveEvents(t *testing.T, f *fakeSilo, requireSubscribe bool, script []string, closeCode websocket.StatusCode) chan wsCheck {
	t.Helper()
	checks := make(chan wsCheck, 1)
	f.routes["/api/v2/events/ws-ticket"] = func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ticket":"` + testTicket + `","expires_in":30,"max_connection_seconds":14400,"protocol":"silo.events.v2"}`))
	}
	f.routes["/api/v2/events/ws"] = func(w http.ResponseWriter, r *http.Request) {
		chk := wsCheck{
			offered:    r.Header.Get("Sec-WebSocket-Protocol"),
			channels:   r.URL.Query().Get("channels"),
			authHeader: r.Header.Get("Authorization"),
		}
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"silo.events.v2"}})
		if err != nil {
			t.Errorf("accept: %v", err)
			return
		}
		defer c.CloseNow()
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		action := "none"
		if requireSubscribe {
			action = "subscribe"
		}
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"hello","schema_version":1,"connection_id":"01J0000000000000000000000","available_channels":["sessions","catalog","downloads"],"required_action":"`+action+`"}`))
		if requireSubscribe {
			_, data, err := c.Read(ctx)
			if err != nil {
				t.Errorf("read subscribe: %v", err)
				return
			}
			_ = json.Unmarshal(data, &chk.subscribe)
			_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"subscribed","channels":["sessions"]}`))
		}
		checks <- chk
		for _, m := range script {
			if err := c.Write(ctx, websocket.MessageText, []byte(m)); err != nil {
				t.Errorf("write: %v", err)
				return
			}
		}
		_ = c.Close(closeCode, "")
	}
	return checks
}

func TestStreamSessionsChannel(t *testing.T) {
	f, srv := newFakeSilo(t)
	script := []string{
		`{"type":"snapshot","channel":"sessions","timestamp":"2026-12-14T20:00:00.000Z","data":null}`,
		`{"type":"event","channel":"sessions","event":"session.started","event_id":"playback-lifecycle:1","timestamp":"2026-12-14T20:00:01.000Z","data":{"session_id":"s1","seq":1,"at":"2026-12-14T20:00:01.000Z","state":"playing"}}`,
		`{"type":"event","channel":"catalog","event":"catalog.item.changed","event_id":"x","timestamp":"2026-12-14T20:00:02.000Z","data":{"content_id":"m1","change":"added"}}`,
		`{"type":"event","channel":"sessions","event":"session.paused","event_id":"playback-lifecycle:2","timestamp":"2026-12-14T20:00:03.000Z","data":{"session_id":"s1","seq":2,"at":"2026-12-14T20:00:03.000Z","state":"paused"}}`,
		`{"type":"event","channel":"sessions","event":"session.resumed","event_id":"playback-lifecycle:3","timestamp":"2026-12-14T20:00:04.000Z","data":{"session_id":"s1","seq":3,"at":"2026-12-14T20:00:04.000Z","state":"playing"}}`,
		`{"type":"event","channel":"sessions","event":"sessions.replaced","event_id":"r","timestamp":"2026-12-14T20:00:05.000Z","data":null}`,
		`{"type":"event","channel":"sessions","event":"session.stopped","event_id":"playback-lifecycle:4","timestamp":"2026-12-14T20:00:06.000Z","data":{"session_id":"s1","seq":4,"at":"2026-12-14T20:00:06.000Z","state":"stopped","end_reason":"stopped"}}`,
		`not json`,
	}
	checks := serveEvents(t, f, true, script, closeLifetimeEnded)
	p := newTestProvider(t, srv, testKey)

	var kinds []providers.EventKind
	var ats []time.Time
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := p.Stream(ctx, func(e providers.Event) {
		kinds = append(kinds, e.Kind)
		ats = append(ats, e.At)
		if e.Sessions != nil {
			t.Error("events must not carry a session list")
		}
	})
	if err != nil {
		t.Fatalf("Stream returned %v; a 4003 lifetime close should return nil", err)
	}
	chk := <-checks
	if chk.offered != "silo.events.v2,silo.ticket."+testTicket && chk.offered != "silo.events.v2, silo.ticket."+testTicket {
		t.Errorf("offered subprotocols = %q", chk.offered)
	}
	if chk.channels != "sessions" {
		t.Errorf("channels query = %q", chk.channels)
	}
	if chk.authHeader != "" {
		t.Error("the API key was sent on the websocket handshake")
	}
	if chk.subscribe["type"] != "subscribe" {
		t.Errorf("subscribe frame = %v", chk.subscribe)
	}
	if ch, _ := chk.subscribe["channels"].([]any); len(ch) != 1 || ch[0] != "sessions" {
		t.Errorf("subscribe channels = %v", chk.subscribe["channels"])
	}
	want := []providers.EventKind{
		providers.EventConnected,
		providers.EventSessionsChanged, // snapshot
		providers.EventPlaybackStarted,
		providers.EventSessionsChanged, // paused
		providers.EventSessionsChanged, // resumed
		providers.EventSessionsChanged, // replaced
		providers.EventPlaybackStopped,
	}
	if len(kinds) != len(want) {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("kinds = %v, want %v", kinds, want)
		}
	}
	if !ats[2].Equal(time.Date(2026, 12, 14, 20, 0, 1, 0, time.UTC)) {
		t.Errorf("started At = %v", ats[2])
	}
	// The ticket was minted with the bearer key.
	var minted bool
	for _, r := range f.requests {
		if r.URL.Path == "/api/v2/events/ws-ticket" && r.Method == http.MethodPost && r.Header.Get("Authorization") == "Bearer "+testKey {
			minted = true
		}
	}
	if !minted {
		t.Error("ticket not minted with the bearer key")
	}
}

func TestStreamDeclaredChannelsNoSubscribe(t *testing.T) {
	f, srv := newFakeSilo(t)
	checks := serveEvents(t, f, false, nil, websocket.StatusNormalClosure)
	var kinds []providers.EventKind
	err := newTestProvider(t, srv, testKey).Stream(context.Background(), func(e providers.Event) { kinds = append(kinds, e.Kind) })
	if err != nil {
		t.Fatal(err)
	}
	if chk := <-checks; chk.subscribe != nil {
		t.Error("subscribe frame sent although hello required none")
	}
	if len(kinds) != 1 || kinds[0] != providers.EventConnected {
		t.Fatalf("kinds = %v", kinds)
	}
}

func TestStreamCredentialInvalid(t *testing.T) {
	f, srv := newFakeSilo(t)
	serveEvents(t, f, false, nil, closeCredentialInvalid)
	err := newTestProvider(t, srv, testKey).Stream(context.Background(), func(providers.Event) {})
	if providers.KindOf(err) != providers.ErrUnauthorized {
		t.Fatalf("err = %v, want unauthorized", err)
	}
}

func TestStreamTicketForbidden(t *testing.T) {
	f, srv := newFakeSilo(t)
	serveEvents(t, f, false, nil, websocket.StatusNormalClosure)
	f.forbidden["/api/v2/events/ws-ticket"] = true
	err := newTestProvider(t, srv, testKey).Stream(context.Background(), func(providers.Event) {})
	if providers.KindOf(err) != providers.ErrUnauthorized {
		t.Fatalf("err = %v", err)
	}
	assertNoKey(t, err)
}

func TestStreamRejectsMissingSubprotocol(t *testing.T) {
	f, srv := newFakeSilo(t)
	f.routes["/api/v2/events/ws-ticket"] = func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ticket":"` + testTicket + `","expires_in":30,"max_connection_seconds":14400,"protocol":"silo.events.v2"}`))
	}
	f.routes["/api/v2/events/ws"] = func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil) // selects no subprotocol
		if err != nil {
			return
		}
		defer c.CloseNow()
		_, _, _ = c.Read(r.Context())
	}
	err := newTestProvider(t, srv, testKey).Stream(context.Background(), func(providers.Event) {})
	if providers.KindOf(err) != providers.ErrProtocol {
		t.Fatalf("err = %v, want protocol error", err)
	}
}

func TestStreamRespectsContext(t *testing.T) {
	f, srv := newFakeSilo(t)
	f.routes["/api/v2/events/ws-ticket"] = func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ticket":"` + testTicket + `","expires_in":30,"max_connection_seconds":14400,"protocol":"silo.events.v2"}`))
	}
	f.routes["/api/v2/events/ws"] = func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"silo.events.v2"}})
		if err != nil {
			return
		}
		defer c.CloseNow()
		_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"hello","required_action":"none"}`))
		_, _, _ = c.Read(r.Context()) // hold the connection open
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- newTestProvider(t, srv, testKey).Stream(ctx, func(e providers.Event) {
			if e.Kind == providers.EventConnected {
				cancel()
			}
		})
	}()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Stream did not return after cancel")
	}
}
