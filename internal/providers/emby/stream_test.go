package emby

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func TestStreamSubscribesAndEmits(t *testing.T) {
	f := newFake(t)
	var pings atomic.Int32
	gotPing := make(chan struct{}, 1)
	serverErr := make(chan string, 1)
	sessions := fixture(t, "sessions.synthesized.json")

	f.raw["/embywebsocket"] = func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("api_key") != testKey || q.Get("deviceId") != testDevice {
			serverErr <- "bad query: " + r.URL.RawQuery
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{
			OnPingReceived: func(context.Context, []byte) bool {
				if pings.Add(1) == 1 {
					gotPing <- struct{}{}
				}
				return true
			},
		})
		if err != nil {
			serverErr <- err.Error()
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		_, data, err := c.Read(ctx)
		if err != nil {
			serverErr <- err.Error()
			return
		}
		var sub wsMessage
		_ = json.Unmarshal(data, &sub)
		if sub.MessageType != "SessionsStart" || string(sub.Data) != `"0,2000"` {
			serverErr <- "bad subscription: " + string(data)
			return
		}
		ctx = c.CloseRead(ctx) // keep answering control frames (pings)
		send := func(mt string, d json.RawMessage) {
			b, _ := json.Marshal(wsMessage{MessageType: mt, Data: d})
			_ = c.Write(ctx, websocket.MessageText, b)
		}
		send("Sessions", sessions)
		send("UserDataChanged", json.RawMessage(`{"UserId":"x"}`)) // ignored
		send("Sessions", json.RawMessage(`[]`))
		send("ServerRestarting", nil)
		send("ServerShuttingDown", nil)
		select {
		case <-gotPing:
		case <-time.After(5 * time.Second):
			serverErr <- "no ping received"
		}
		serverErr <- ""
		_ = c.Close(websocket.StatusNormalClosure, "")
	}

	p := f.provider(t, testKey)
	p.pingInterval = 20 * time.Millisecond
	var events []providers.Event
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := p.Stream(ctx, func(e providers.Event) { events = append(events, e) })
	select {
	case msg := <-serverErr:
		if msg != "" {
			t.Fatalf("server: %s", msg)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("server handler never finished; Stream returned %v", err)
	}
	if err != nil {
		t.Fatalf("Stream returned %v after a normal close, want nil", err)
	}

	var kinds []providers.EventKind
	for _, e := range events {
		kinds = append(kinds, e.Kind)
	}
	want := []providers.EventKind{
		providers.EventConnected, providers.EventSessionsChanged, providers.EventSessionsChanged,
		providers.EventServerRestarting, providers.EventServerShuttingDown,
	}
	if len(kinds) != len(want) {
		t.Fatalf("events = %v, want %v", kinds, want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("events = %v, want %v", kinds, want)
		}
	}
	if n := len(events[1].Sessions); n != 2 {
		t.Errorf("first Sessions event carried %d sessions, want 2 (idle excluded)", n)
	}
	if events[1].Sessions[1].Transcode == nil {
		t.Error("websocket sessions not fully mapped")
	}
	if events[2].Sessions == nil || len(events[2].Sessions) != 0 {
		t.Errorf("empty Sessions push should carry an empty, non-nil list: %#v", events[2].Sessions)
	}
	if pings.Load() == 0 {
		t.Error("client never pinged")
	}
}

func TestStreamDialErrorsHideKey(t *testing.T) {
	t.Run("401", func(t *testing.T) {
		f := newFake(t)
		f.raw["/embywebsocket"] = func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "denied for "+r.URL.RawQuery, http.StatusUnauthorized)
		}
		err := f.provider(t, testKey).Stream(context.Background(), func(providers.Event) { t.Error("unexpected event") })
		if providers.KindOf(err) != providers.ErrUnauthorized {
			t.Fatalf("err = %v, want unauthorized", err)
		}
		if strings.Contains(err.Error(), testKey) {
			t.Errorf("error leaks key: %v", err)
		}
	})

	t.Run("unreachable", func(t *testing.T) {
		f := newFake(t)
		p := f.provider(t, testKey)
		f.srv.Close()
		err := p.Stream(context.Background(), func(providers.Event) {})
		if providers.KindOf(err) != providers.ErrUnreachable {
			t.Fatalf("err = %v, want unreachable", err)
		}
		if strings.Contains(err.Error(), testKey) || strings.Contains(err.Error(), "api_key") {
			t.Errorf("error leaks URL or key: %v", err)
		}
	})

	t.Run("server drops connection", func(t *testing.T) {
		f := newFake(t)
		f.raw["/embywebsocket"] = func(w http.ResponseWriter, r *http.Request) {
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			_, _, _ = c.Read(r.Context())
			_ = c.Close(websocket.StatusInternalError, "boom")
		}
		err := f.provider(t, testKey).Stream(context.Background(), func(providers.Event) {})
		if err == nil || strings.Contains(err.Error(), testKey) {
			t.Fatalf("err = %v, want a non-nil error without the key", err)
		}
	})

	t.Run("context cancel", func(t *testing.T) {
		f := newFake(t)
		f.raw["/embywebsocket"] = func(w http.ResponseWriter, r *http.Request) {
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer c.CloseNow()
			_, _, _ = c.Read(r.Context())
			<-r.Context().Done()
		}
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(100*time.Millisecond, cancel)
		err := f.provider(t, testKey).Stream(ctx, func(providers.Event) {})
		if err != context.Canceled {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	})
}
