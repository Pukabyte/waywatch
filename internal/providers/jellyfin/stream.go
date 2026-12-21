package jellyfin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/httpx"
)

// readTimeout is how long the socket may stay silent before it is treated as
// dead. The server answers every KeepAlive (sent every 30 s), so 75 s of
// silence means the connection is gone.
const readTimeout = 75 * time.Second

type wsOutbound struct {
	MessageType string `json:"MessageType"`
	Data        string `json:"Data,omitempty"`
}

type wsInbound struct {
	MessageType string          `json:"MessageType"`
	Data        json.RawMessage `json:"Data"`
}

// Stream opens the Jellyfin WebSocket (ws(s)://host/base/socket), subscribes
// to session pushes and emits events until ctx is cancelled or the connection
// fails. The caller reconnects with backoff.
//
// Behavior that follows the server (research §6):
//   - Auth is the same Authorization header as REST; the key is never put in
//     the URL.
//   - SessionsStart "0,1500" subscribes. The server sends no snapshot on
//     subscribe, so EventConnected is emitted first and the consumer should
//     fetch Sessions(); every later "Sessions" push becomes
//     EventSessionsChanged carrying the full mapped list (filtered exactly
//     like Sessions(), so Waywatch's own socket session is excluded).
//   - There are no PlaybackStart/Stopped messages; starts and stops come from
//     diffing session lists.
//   - KeepAlive is sent every 30 s and immediately on ForceKeepAlive; the
//     server drops sockets silent for 60 s.
//   - On Jellyfin 10.10 an API-key socket cannot subscribe, so Stream refuses
//     when Info has reported such a version.
func (p *Provider) Stream(ctx context.Context, emit func(providers.Event)) error {
	const op = "WEBSOCKET /socket"
	if v := p.knownVersion(); v.known() && !v.atLeast(10, 11) {
		return &providers.Error{Kind: providers.ErrUnsupported, Op: op,
			Hint: "Requires Jellyfin 10.11+ for API-key WebSocket session updates. Polling is used instead."}
	}

	hdr := http.Header{}
	hdr.Set("Authorization", p.auth)
	hdr.Set("User-Agent", userAgent(p.cfg.Version))
	conn, resp, err := websocket.Dial(ctx, p.cfg.BaseURL+"/socket", &websocket.DialOptions{
		HTTPClient: p.cfg.HTTP, // Waywatch's network policy applies to the socket too
		HTTPHeader: hdr,
	})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if resp != nil && resp.StatusCode != http.StatusSwitchingProtocols {
			if se := httpx.CheckStatus(op, resp); se != nil {
				return se
			}
			return &providers.Error{Kind: providers.ErrProtocol, Op: op, StatusCode: resp.StatusCode, Err: err,
				Hint: "The server did not accept a WebSocket connection. A reverse proxy may need WebSocket support enabled."}
		}
		return httpx.Classify(op, err)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(httpx.MaxBody)

	if err := writeWS(ctx, conn, wsOutbound{MessageType: "SessionsStart", Data: "0,1500"}); err != nil {
		return wsErr(ctx, op, err)
	}
	emit(providers.Event{Kind: providers.EventConnected, At: time.Now()})

	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
	}()

	kick := make(chan struct{}, 1)
	kaErr := make(chan error, 1)
	wg.Go(func() {
		every := p.keepAliveEvery
		if every <= 0 {
			every = 30 * time.Second
		}
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			if err := writeWS(ctx, conn, wsOutbound{MessageType: "KeepAlive"}); err != nil {
				if ctx.Err() == nil {
					kaErr <- err
					cancel()
				}
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			case <-kick:
			}
		}
	})

	for {
		rctx, rcancel := context.WithTimeout(ctx, readTimeout)
		typ, data, err := conn.Read(rctx)
		timedOut := rctx.Err() == context.DeadlineExceeded
		rcancel()
		if err != nil {
			// A clean close wins over a KeepAlive write that failed because
			// the connection was closing at the same moment.
			if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
				return nil
			}
			select {
			case kerr := <-kaErr:
				return wsErr(context.Background(), op, kerr)
			default:
			}
			if timedOut && ctx.Err() == nil {
				return &providers.Error{Kind: providers.ErrUnreachable, Op: op, Err: err,
					Hint: "The server stopped answering on the WebSocket; reconnecting."}
			}
			return wsErr(ctx, op, err)
		}
		if typ != websocket.MessageText {
			continue
		}
		var msg wsInbound
		if err := json.Unmarshal(data, &msg); err != nil {
			return protoErr(op, errors.New("message is not a JSON envelope"))
		}
		switch msg.MessageType {
		case "Sessions":
			var raw []sessionDTO
			ev := providers.Event{Kind: providers.EventSessionsChanged, At: time.Now()}
			if err := json.Unmarshal(msg.Data, &raw); err == nil {
				ev.Sessions = p.mapSessions(raw)
				ev.Complete = true
			} // else: leave Sessions nil so the consumer polls
			emit(ev)
		case "ForceKeepAlive":
			select {
			case kick <- struct{}{}:
			default:
			}
		case "ServerRestarting":
			emit(providers.Event{Kind: providers.EventServerRestarting, At: time.Now()})
		case "ServerShuttingDown":
			emit(providers.Event{Kind: providers.EventServerShuttingDown, At: time.Now()})
		case "LibraryChanged":
			// Not delivered to API-key sockets today; handled if that changes.
			emit(providers.Event{Kind: providers.EventLibraryChanged, At: time.Now()})
		}
	}
}

func writeWS(ctx context.Context, conn *websocket.Conn, m wsOutbound) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return conn.Write(wctx, websocket.MessageText, b)
}

// wsErr converts a socket error. A normal close by the server returns nil
// (per the EventStreamer contract); a cancelled ctx returns ctx.Err().
func wsErr(ctx context.Context, op string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
		return nil
	}
	return &providers.Error{Kind: providers.ErrUnreachable, Op: op, Err: err,
		Hint: "The WebSocket connection to the server was lost; reconnecting."}
}
