package silo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/httpx"
)

const (
	eventsProtocol = "silo.events.v2"
	ticketPrefix   = "silo.ticket."
	wsReadLimit    = 4 << 20
	// defaultMaxConn is used when the ticket does not state a lifetime.
	defaultMaxConn = 4 * time.Hour
)

// Close codes Silo uses on the events socket.
const (
	closeAccessChanged     websocket.StatusCode = 4001
	closeCredentialInvalid websocket.StatusCode = 4002
	closeLifetimeEnded     websocket.StatusCode = 4003
	closeAuthorityDown     websocket.StatusCode = 4004
)

type wsFrame struct {
	Type           string          `json:"type"`
	Channel        string          `json:"channel,omitempty"`
	Event          string          `json:"event,omitempty"`
	Timestamp      string          `json:"timestamp,omitempty"`
	Code           string          `json:"code,omitempty"`
	Message        string          `json:"message,omitempty"`
	RequiredAction string          `json:"required_action,omitempty"`
	Channels       []string        `json:"channels,omitempty"`
	Rejected       []wsRejected    `json:"rejected,omitempty"`
	Data           json.RawMessage `json:"data,omitempty"`
}

type wsRejected struct {
	Channel string `json:"channel"`
	Code    string `json:"code"`
}

type wsSubscribe struct {
	Type     string   `json:"type"`
	Channels []string `json:"channels"`
}

// Stream mints a single-use ticket (POST /api/v2/events/ws-ticket), opens
// the events socket with the subprotocols "silo.events.v2" and
// "silo.ticket.<ticket>" and subscribes to the sessions channel.
//
// It emits EventConnected on the server's hello, EventPlaybackStarted for
// session.started, EventPlaybackStopped for session.stopped and
// EventSessionsChanged for pause, resume, sessions.replaced and the
// subscribe snapshot. Events carry no session list: Silo delivers at most
// once and never pushes positions, so the consumer re-polls Sessions.
//
// Stream returns nil when the server ends the connection in a way that calls
// for an immediate reconnect (lifetime reached, access changed, normal
// close), including Silo's 4-hour API-key connection limit.
func (p *Provider) Stream(ctx context.Context, emit func(providers.Event)) error {
	const ticketOp = "POST " + apiPrefix + "/events/ws-ticket"
	var t wsTicket
	if err := p.c.Do(ctx, http.MethodPost, apiPrefix+"/events/ws-ticket", nil, nil, &t); err != nil {
		return forbidden(err, "The events socket requires the admin:monitor:read scope on an administrator's key")
	}
	if t.Ticket == "" {
		return &providers.Error{Kind: providers.ErrProtocol, Op: ticketOp, Err: errors.New("empty ticket")}
	}
	if t.Protocol != "" && t.Protocol != eventsProtocol {
		return &providers.Error{Kind: providers.ErrUnsupported, Op: ticketOp, Err: fmt.Errorf("unsupported events protocol %q", t.Protocol), Hint: "This Silo server speaks a newer events protocol than Waywatch supports."}
	}

	lifetime := defaultMaxConn
	if t.MaxConnectionSeconds > 0 {
		lifetime = time.Duration(t.MaxConnectionSeconds) * time.Second
	}
	// Our own bound slightly past the server's: if the server's close is
	// lost, stop waiting and let the caller reconnect.
	ctx, cancel := context.WithTimeout(ctx, lifetime+time.Minute)
	defer cancel()

	const op = "WS " + apiPrefix + "/events/ws"
	hdr := http.Header{}
	hdr.Set("User-Agent", p.c.UserAgent)
	conn, resp, err := websocket.Dial(ctx, wsURL(p.cfg.BaseURL)+apiPrefix+"/events/ws?channels=sessions", &websocket.DialOptions{
		HTTPClient:   p.cfg.HTTP,
		HTTPHeader:   hdr,
		Subprotocols: []string{eventsProtocol, ticketPrefix + t.Ticket},
	})
	if err != nil {
		if resp != nil && resp.StatusCode != http.StatusSwitchingProtocols {
			if serr := httpx.CheckStatus(op, resp); serr != nil {
				return serr
			}
			return &providers.Error{Kind: providers.ErrProtocol, Op: op, StatusCode: resp.StatusCode, Err: errors.New("server did not upgrade to a websocket")}
		}
		// A subprotocol mismatch error echoes what the server selected; if
		// that is the credential-bearing entry, keep the ticket out of it.
		if strings.Contains(err.Error(), t.Ticket) {
			err = errors.New("websocket handshake failed: unexpected subprotocol")
		}
		return httpx.Classify(op, err)
	}
	defer conn.CloseNow()
	if conn.Subprotocol() != eventsProtocol {
		_ = conn.Close(websocket.StatusProtocolError, "unexpected subprotocol")
		return &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: fmt.Errorf("server selected subprotocol %q", conn.Subprotocol())}
	}
	conn.SetReadLimit(wsReadLimit)

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return streamEnd(ctx, op, err)
		}
		var f wsFrame
		if err := json.Unmarshal(data, &f); err != nil {
			continue // tolerate frames we cannot parse
		}
		at := parseTime(f.Timestamp)
		switch f.Type {
		case "hello":
			if f.RequiredAction == "subscribe" {
				b, _ := json.Marshal(wsSubscribe{Type: "subscribe", Channels: []string{"sessions"}})
				if err := conn.Write(ctx, websocket.MessageText, b); err != nil {
					return streamEnd(ctx, op, err)
				}
			}
			emit(providers.Event{Kind: providers.EventConnected, At: time.Now()})
		case "subscribed":
			for _, rj := range f.Rejected {
				if rj.Channel == "sessions" {
					_ = conn.Close(websocket.StatusNormalClosure, "")
					return &providers.Error{Kind: providers.ErrUnauthorized, Op: op, Err: fmt.Errorf("sessions channel rejected (%s)", rj.Code), Hint: "The sessions event channel requires the admin:monitor:read scope on an administrator's API key."}
				}
			}
		case "snapshot":
			if f.Channel == "sessions" {
				emit(providers.Event{Kind: providers.EventSessionsChanged, At: at})
			}
		case "event":
			if f.Channel != "sessions" {
				continue
			}
			if k, ok := sessionEventKind(f.Event); ok {
				emit(providers.Event{Kind: k, At: at})
			}
		case "access_changed":
			// The server follows with close 4001; reconnect with a new ticket.
			_ = conn.Close(websocket.StatusNormalClosure, "")
			return nil
		case "error":
			_ = conn.Close(websocket.StatusNormalClosure, "")
			return &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: fmt.Errorf("server error frame: %s", f.Code)}
		}
	}
}

func sessionEventKind(name string) (providers.EventKind, bool) {
	switch name {
	case "session.started":
		return providers.EventPlaybackStarted, true
	case "session.stopped":
		return providers.EventPlaybackStopped, true
	case "session.paused", "session.resumed", "sessions.replaced":
		return providers.EventSessionsChanged, true
	}
	if strings.HasPrefix(name, "session.") || strings.HasPrefix(name, "sessions.") {
		return providers.EventSessionsChanged, true
	}
	return "", false
}

// streamEnd turns a read/write failure into Stream's return value.
func streamEnd(ctx context.Context, op string, err error) error {
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil // our lifetime bound: reconnect
		}
		return ctx.Err()
	}
	switch websocket.CloseStatus(err) {
	case websocket.StatusNormalClosure, websocket.StatusGoingAway, closeAccessChanged, closeLifetimeEnded:
		return nil
	case closeCredentialInvalid:
		return &providers.Error{Kind: providers.ErrUnauthorized, Op: op, Err: errors.New("credential_invalid"), Hint: "Silo closed the event stream because the API key was deleted or its account disabled. Create a new key."}
	case closeAuthorityDown:
		return &providers.Error{Kind: providers.ErrServer, Op: op, Err: errors.New("authority_unavailable"), Hint: "Silo could not recheck the API key; retrying with backoff."}
	case -1:
		return httpx.Classify(op, err)
	}
	return &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: err}
}

func wsURL(base string) string {
	switch {
	case strings.HasPrefix(base, "https://"):
		return "wss://" + strings.TrimPrefix(base, "https://")
	case strings.HasPrefix(base, "http://"):
		return "ws://" + strings.TrimPrefix(base, "http://")
	}
	return base
}

func parseTime(s string) time.Time {
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t
	}
	return time.Now()
}
