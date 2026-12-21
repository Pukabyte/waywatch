package emby

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/httpx"
)

const wsOp = "websocket"

// Stream implements providers.EventStreamer over Emby's WebSocket.
//
// It dials {base}/embywebsocket?api_key=..&deviceId=.. (the path Emby's own
// Kodi add-on uses) through cfg.HTTP so Waywatch's network policy applies,
// subscribes with {"MessageType":"SessionsStart","Data":"0,2000"} and maps:
//
//   - "Sessions" -> EventSessionsChanged carrying the mapped session list.
//     The first one also emits EventConnected (once). EventConnected is
//     deliberately deferred until Emby proves the subscription works; until
//     then the tracker keeps polling. Emby 4.10.3 accepted an API key and
//     SessionsStart, but an idle server pushes nothing, so the first event
//     can come late.
//   - "ServerRestarting" / "ServerShuttingDown" -> the matching events.
//   - "LibraryChanged" -> EventLibraryChanged.
//
// Emby has no PlaybackStart/PlaybackStopped messages and no app-level
// KeepAlive; a WebSocket ping is sent every pingInterval instead.
//
// The API key must travel in the query string here. It is never logged, and
// every returned error is rebuilt without the URL and scrubbed of the key.
func (p *Provider) Stream(ctx context.Context, emit func(providers.Event)) error {
	wsURL, err := p.wsURL()
	if err != nil {
		return p.redact(&providers.Error{Kind: providers.ErrProtocol, Op: wsOp, Err: errors.New("cannot build websocket URL from the server base URL")})
	}
	conn, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: p.cfg.HTTP})
	if err != nil {
		return p.dialError(ctx, resp, err)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(httpx.MaxBody)

	sub, _ := json.Marshal(wsMessage{MessageType: "SessionsStart", Data: json.RawMessage(`"0,2000"`)})
	if err := conn.Write(ctx, websocket.MessageText, sub); err != nil {
		return p.streamError(ctx, err, nil)
	}

	pingCtx, stopPing := context.WithCancel(ctx)
	defer stopPing()
	var pingErr error
	var pingMu sync.Mutex
	go func() {
		t := time.NewTicker(p.pingInterval)
		defer t.Stop()
		for {
			select {
			case <-pingCtx.Done():
				return
			case <-t.C:
				pctx, cancel := context.WithTimeout(pingCtx, 15*time.Second)
				err := conn.Ping(pctx)
				cancel()
				if err != nil && pingCtx.Err() == nil {
					pingMu.Lock()
					pingErr = err
					pingMu.Unlock()
					conn.CloseNow()
					return
				}
			}
		}
	}()

	connected := false
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			pingMu.Lock()
			pe := pingErr
			pingMu.Unlock()
			return p.streamError(ctx, err, pe)
		}
		var msg wsMessage
		if json.Unmarshal(data, &msg) != nil {
			continue // ignore malformed frames rather than drop the stream
		}
		now := p.now()
		switch msg.MessageType {
		case "Sessions":
			if !connected {
				connected = true
				emit(providers.Event{Kind: providers.EventConnected, At: now})
			}
			ev := providers.Event{Kind: providers.EventSessionsChanged, At: now}
			if raw, ok := decodeSessionsData(msg.Data); ok {
				ev.Sessions = p.mapSessions(raw)
				ev.Complete = true
			}
			emit(ev)
		case "ServerRestarting":
			emit(providers.Event{Kind: providers.EventServerRestarting, At: now})
		case "ServerShuttingDown":
			emit(providers.Event{Kind: providers.EventServerShuttingDown, At: now})
		case "LibraryChanged":
			emit(providers.Event{Kind: providers.EventLibraryChanged, At: now})
		}
	}
}

// decodeSessionsData accepts Data as a SessionInfo array, or as a JSON string
// containing one (tolerance for envelope variants). On failure the event is
// still emitted without sessions so the consumer polls.
func decodeSessionsData(d json.RawMessage) ([]sessionInfo, bool) {
	var raw []sessionInfo
	if json.Unmarshal(d, &raw) == nil {
		return raw, true
	}
	var s string
	if json.Unmarshal(d, &s) == nil && json.Unmarshal([]byte(s), &raw) == nil {
		return raw, true
	}
	return nil, false
}

func (p *Provider) wsURL() (string, error) {
	u, err := url.Parse(p.base)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	default:
		return "", errors.New("unsupported scheme")
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/embywebsocket"
	u.RawPath = ""
	q := url.Values{}
	q.Set("api_key", p.cfg.Credential.APIKey)
	if p.cfg.DeviceID != "" {
		q.Set("deviceId", p.cfg.DeviceID)
	}
	u.RawQuery = q.Encode()
	u.Fragment = ""
	return u.String(), nil
}

// dialError classifies a failed handshake without ever exposing the URL.
func (p *Provider) dialError(ctx context.Context, resp *http.Response, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if resp != nil && resp.StatusCode != 0 && resp.StatusCode != http.StatusSwitchingProtocols {
		if resp.Body == nil {
			resp.Body = http.NoBody
		}
		if e := httpx.CheckStatus(wsOp+" connect", resp); e != nil {
			var pe *providers.Error
			if errors.As(e, &pe) && pe.Kind == providers.ErrUnauthorized {
				pe.Hint = "Emby refused the WebSocket. Emby 4.10.3 accepts a dashboard API key here, so check the key and any reverse proxy's WebSocket support; Waywatch keeps polling sessions instead."
			}
			return p.redact(e)
		}
	}
	return p.redact(httpx.Classify(wsOp+" connect", stripURL(err)))
}

// streamError converts a read/write/ping failure into the EventStreamer
// contract: ctx errors pass through, a normal close returns nil.
func (p *Provider) streamError(ctx context.Context, err, pingErr error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// A clean close from the server wins over a ping that failed because the
	// connection was closing at the same moment.
	switch websocket.CloseStatus(err) {
	case websocket.StatusNormalClosure, websocket.StatusGoingAway:
		return nil
	}
	if pingErr != nil {
		return p.redact(&providers.Error{Kind: providers.ErrUnreachable, Op: wsOp, Err: errors.New("ping failed: " + stripURL(pingErr).Error()),
			Hint: "The Emby server stopped answering WebSocket pings."})
	}
	return p.redact(&providers.Error{Kind: providers.ErrUnreachable, Op: wsOp, Err: stripURL(err)})
}

// stripURL replaces an error chain containing a *url.Error (whose message
// includes the full request URL, and so the api_key) with the inner cause.
func stripURL(err error) error {
	var ue *url.Error
	for errors.As(err, &ue) {
		err = ue.Err
	}
	return err
}

// redact is the final safety net: if the key still appears anywhere in the
// error text, the text is scrubbed and the original chain dropped.
func (p *Provider) redact(err error) error {
	key := p.cfg.Credential.APIKey
	if err == nil || key == "" {
		return err
	}
	scrub := func(s string) string {
		s = strings.ReplaceAll(s, key, "[redacted]")
		return strings.ReplaceAll(s, url.QueryEscape(key), "[redacted]")
	}
	msg := err.Error()
	if scrub(msg) == msg {
		return err
	}
	var pe *providers.Error
	if errors.As(err, &pe) {
		out := *pe
		out.Op = scrub(pe.Op)
		out.Hint = scrub(pe.Hint)
		if pe.Err != nil {
			out.Err = errors.New(scrub(pe.Err.Error()))
		}
		return &out
	}
	return &providers.Error{Kind: providers.ErrUnreachable, Op: wsOp, Err: errors.New(scrub(msg))}
}
