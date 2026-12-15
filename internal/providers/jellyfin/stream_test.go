package jellyfin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// wsServer is the /socket side of the fake server. script runs after the
// handshake with the accepted connection.
func wsServer(t *testing.T, fs *fakeServer, script func(ctx context.Context, c *websocket.Conn)) {
	fs.handle("GET /socket", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("accept: %v", err)
			return
		}
		defer c.CloseNow()
		c.SetReadLimit(1 << 20)
		script(r.Context(), c)
	})
}

func readMsg(ctx context.Context, t *testing.T, c *websocket.Conn) wsOutbound {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, b, err := c.Read(ctx)
	if err != nil {
		t.Errorf("server read: %v", err)
		return wsOutbound{}
	}
	var m wsOutbound
	if err := json.Unmarshal(b, &m); err != nil {
		t.Errorf("server got non-JSON %q", b)
	}
	return m
}

func send(ctx context.Context, c *websocket.Conn, s string) error {
	return c.Write(ctx, websocket.MessageText, []byte(s))
}

func collect(ctx context.Context, p *Provider) (<-chan providers.Event, <-chan error) {
	events := make(chan providers.Event, 32)
	done := make(chan error, 1)
	go func() { done <- p.Stream(ctx, func(e providers.Event) { events <- e }) }()
	return events, done
}

func nextEvent(t *testing.T, events <-chan providers.Event) providers.Event {
	t.Helper()
	select {
	case e := <-events:
		return e
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for event")
	}
	return providers.Event{}
}

func TestStreamSubscribesAndEmitsSessions(t *testing.T) {
	fs := newFakeServer(t)
	sessions := readFixture(t, "sessions.json")
	gotKeepAlive := make(chan struct{})
	wsServer(t, fs, func(ctx context.Context, c *websocket.Conn) {
		if m := readMsg(ctx, t, c); m.MessageType != "SessionsStart" || m.Data != "0,1500" {
			t.Errorf("first message = %+v, want SessionsStart 0,1500", m)
		}
		// Like the server: demand a keepalive right after connect.
		_ = send(ctx, c, `{"MessageType":"ForceKeepAlive","Data":60,"MessageId":"a1"}`)
		for {
			m := readMsg(ctx, t, c)
			if m.MessageType == "KeepAlive" {
				close(gotKeepAlive)
				break
			}
			if m.MessageType == "" {
				return
			}
		}
		_ = send(ctx, c, `{"MessageType":"KeepAlive","MessageId":"a2"}`)
		_ = send(ctx, c, `{"MessageType":"Sessions","Data":`+sessions+`,"MessageId":"a3"}`)
		_ = send(ctx, c, `{"MessageType":"ServerRestarting","MessageId":"a4"}`)
		// Drain until the client goes away.
		for {
			if _, _, err := c.Read(ctx); err != nil {
				return
			}
		}
	})

	p := newTestProvider(t, fs, testKey)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events, done := collect(ctx, p)

	if e := nextEvent(t, events); e.Kind != providers.EventConnected {
		t.Fatalf("first event = %s, want connected", e.Kind)
	}
	select {
	case <-gotKeepAlive:
	case <-time.After(5 * time.Second):
		t.Fatal("no KeepAlive sent")
	}
	e := nextEvent(t, events)
	if e.Kind != providers.EventSessionsChanged {
		t.Fatalf("event = %s, want sessions_changed", e.Kind)
	}
	if len(e.Sessions) != 2 || e.Sessions[0].UserName != "alice" || e.Sessions[1].Method != providers.MethodTranscode {
		t.Fatalf("sessions = %+v", e.Sessions)
	}
	if e := nextEvent(t, events); e.Kind != providers.EventServerRestarting {
		t.Fatalf("event = %s, want server_restarting", e.Kind)
	}

	r := fs.requests("GET", "/socket")
	if len(r) != 1 || r[0].Query != "" {
		t.Fatalf("socket requests = %+v", r)
	}

	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Stream returned %v after cancel", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Stream did not return after cancel")
	}
}

func TestStreamPeriodicKeepAlive(t *testing.T) {
	fs := newFakeServer(t)
	n := make(chan struct{}, 8)
	wsServer(t, fs, func(ctx context.Context, c *websocket.Conn) {
		for {
			_, b, err := c.Read(ctx)
			if err != nil {
				return
			}
			var m wsOutbound
			_ = json.Unmarshal(b, &m)
			if m.MessageType == "KeepAlive" {
				n <- struct{}{}
			}
		}
	})
	p := newTestProvider(t, fs, testKey)
	p.keepAliveEvery = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, done := collect(ctx, p)
	for i := 0; i < 3; i++ {
		select {
		case <-n:
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d keepalives", i)
		}
	}
	cancel()
	<-done
}

func TestStreamServerCloseReturnsNil(t *testing.T) {
	fs := newFakeServer(t)
	wsServer(t, fs, func(ctx context.Context, c *websocket.Conn) {
		readMsg(ctx, t, c)
		_ = c.Close(websocket.StatusNormalClosure, "bye")
	})
	_, done := collect(context.Background(), newTestProvider(t, fs, testKey))
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("normal close returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Stream did not return")
	}
}

func TestStreamUnauthorized(t *testing.T) {
	fs := newFakeServer(t)
	wsServer(t, fs, func(context.Context, *websocket.Conn) { t.Error("handshake should be refused") })
	err := newTestProvider(t, fs, "wrong").Stream(context.Background(), func(providers.Event) {
		t.Error("no events expected")
	})
	if providers.KindOf(err) != providers.ErrUnauthorized {
		t.Fatalf("err = %v", err)
	}
}

func TestStreamRefusesOldServers(t *testing.T) {
	fs := newFakeServer(t)
	fs.json("GET /System/Info", `{"ServerName":"x","Version":"10.10.7","ProductName":"Jellyfin Server","Id":"abc"}`)
	p := newTestProvider(t, fs, testKey)
	if _, err := p.Info(context.Background()); err != nil {
		t.Fatal(err)
	}
	err := p.Stream(context.Background(), func(providers.Event) {})
	if providers.KindOf(err) != providers.ErrUnsupported {
		t.Fatalf("err = %v", err)
	}
	if r := fs.requests("GET", "/socket"); len(r) != 0 {
		t.Fatal("dialed a 10.10 server")
	}
}
