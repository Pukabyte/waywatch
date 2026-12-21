package plex

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/httpx"
)

const (
	wsPath      = "/:/websockets/notifications"
	wsReadLimit = 4 << 20
	// maxConn bounds one connection so a silently dead socket is replaced.
	maxConn = 6 * time.Hour
)

// notification is the community-documented envelope of a websocket message.
// The reference documents the endpoint but not its payload.
type notification struct {
	NotificationContainer struct {
		Type                         string `json:"type"`
		PlaySessionStateNotification []struct {
			SessionKey flexString `json:"sessionKey"`
			State      string     `json:"state"`
		} `json:"PlaySessionStateNotification"`
	} `json:"NotificationContainer"`
}

// Stream opens GET /:/websockets/notifications with the token in the
// X-Plex-Token header (never in the URL). It emits EventConnected once the
// socket is open and, for each "playing" notification, EventPlaybackStopped
// when the state is "stopped" and EventSessionsChanged otherwise. Events carry
// no session list; the consumer re-polls Sessions. Every other notification
// type (library scans, activities) is ignored.
//
// Stream returns nil when the server closes the socket normally or the
// connection reaches maxConn, so the caller reconnects.
func (p *Provider) Stream(ctx context.Context, emit func(providers.Event)) error {
	const op = "WS " + wsPath
	ctx, cancel := context.WithTimeout(ctx, maxConn)
	defer cancel()
	hdr := http.Header{}
	hdr.Set("User-Agent", p.c.UserAgent)
	hdr.Set("Accept", "application/json")
	req, _ := http.NewRequest(http.MethodGet, "http://x/", nil)
	p.c.Auth(req)
	for k, v := range req.Header {
		hdr[k] = v
	}
	conn, resp, err := websocket.Dial(ctx, wsURL(p.cfg.BaseURL)+wsPath, &websocket.DialOptions{HTTPClient: p.cfg.HTTP, HTTPHeader: hdr})
	if err != nil {
		if resp != nil && resp.StatusCode != http.StatusSwitchingProtocols {
			if serr := httpx.CheckStatus(op, resp); serr != nil {
				return plexErr(serr)
			}
			return &providers.Error{Kind: providers.ErrProtocol, Op: op, StatusCode: resp.StatusCode, Err: errors.New("server did not upgrade to a websocket")}
		}
		return httpx.Classify(op, err)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(wsReadLimit)
	emit(providers.Event{Kind: providers.EventConnected, At: time.Now()})
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return streamEnd(ctx, op, err)
		}
		var n notification
		if json.Unmarshal(data, &n) != nil || n.NotificationContainer.Type != "playing" {
			continue
		}
		kind := providers.EventSessionsChanged
		for _, s := range n.NotificationContainer.PlaySessionStateNotification {
			if strings.EqualFold(s.State, "stopped") {
				kind = providers.EventPlaybackStopped
			}
		}
		emit(providers.Event{Kind: kind, At: time.Now()})
	}
}

func streamEnd(ctx context.Context, op string, err error) error {
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil // our lifetime bound: reconnect
		}
		return ctx.Err()
	}
	switch websocket.CloseStatus(err) {
	case websocket.StatusNormalClosure, websocket.StatusGoingAway:
		return nil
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
