package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/notify"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
)

// redactSnapshot returns a copy of snap fit for the caller: IP addresses are
// hidden or reduced to their network unless the caller may view them.
func (s *Server) redactSnapshot(r *http.Request, p *auth.Principal, snap *sessions.ServerSnapshot) *sessions.ServerSnapshot {
	if p.Can(auth.PermUsersViewIP) {
		return snap
	}
	ip := s.Privacy.Viewer(r.Context(), false)
	c := *snap
	c.Sessions = make([]sessions.LiveSession, len(snap.Sessions))
	for i, ls := range snap.Sessions {
		ls.RemoteAddress = ip(ls.RemoteAddress)
		c.Sessions[i] = ls
	}
	return &c
}

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	out := []*sessions.ServerSnapshot{}
	for _, snap := range s.Tracker.Snapshots() {
		if p.Can(auth.PermActivityView) && p.CanServer(snap.ServerID) {
			out = append(out, s.redactSnapshot(r, p, snap))
		}
	}
	return ok(w, map[string]any{"servers": out, "generated_at": time.Now().UTC()})
}

func (s *Server) sessionController(r *http.Request, capability providers.Capability) (providers.SessionController, int64, string, error) {
	serverID, err := pathID(r, "server")
	if err != nil {
		return nil, 0, "", err
	}
	sessionID := r.PathValue("session")
	if sessionID == "" || len(sessionID) > 200 {
		return nil, 0, "", badRequest("invalid session id")
	}
	if !principal(r).CanServer(serverID) {
		return nil, 0, "", notFound("Server not found.")
	}
	sv, err := s.Servers.Get(r.Context(), serverID)
	if err != nil {
		return nil, 0, "", err
	}
	if !sv.Capabilities.Has(capability) {
		return nil, 0, "", &apiError{Status: 409, Code: "unsupported", Message: "This server does not support this action."}
	}
	prov, err := s.Tracker.Provider(serverID)
	if err != nil {
		return nil, 0, "", &apiError{Status: 503, Code: "unavailable", Message: err.Error()}
	}
	ctl, okc := prov.(providers.SessionController)
	if !okc {
		return nil, 0, "", &apiError{Status: 409, Code: "unsupported", Message: "This server does not support this action."}
	}
	return ctl, serverID, sessionID, nil
}

func (s *Server) stopSession(w http.ResponseWriter, r *http.Request) error {
	ctl, serverID, sessionID, err := s.sessionController(r, providers.CapStopPlayback)
	if err != nil {
		return err
	}
	var body struct {
		Confirm bool   `json:"confirm"`
		Message string `json:"message"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if !body.Confirm {
		return badRequest("Stopping a stream must be confirmed (confirm: true).")
	}
	if len(body.Message) > 500 {
		return badRequest("message is too long")
	}
	if body.Message != "" {
		// Best effort: show the reason before stopping.
		_ = ctl.SendMessage(r.Context(), sessionID, "Waywatch", body.Message, 10*time.Second)
	}
	if err := ctl.StopPlayback(r.Context(), sessionID); err != nil {
		return providerFailure(err)
	}
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "session.stopped", sessionID,
		map[string]any{"server_id": serverID, "message": body.Message})
	s.Tracker.PollNow(serverID)
	return ok(w, map[string]bool{"ok": true})
}

func (s *Server) messageSession(w http.ResponseWriter, r *http.Request) error {
	ctl, serverID, sessionID, err := s.sessionController(r, providers.CapSendMessage)
	if err != nil {
		return err
	}
	var body struct {
		Header    string `json:"header"`
		Text      string `json:"text"`
		TimeoutMS int    `json:"timeout_ms"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	body.Text = strings.TrimSpace(body.Text)
	if body.Text == "" || len(body.Text) > 500 || len(body.Header) > 100 {
		return badRequest("Message text must be 1 to 500 characters and the header at most 100.")
	}
	if body.Header == "" {
		body.Header = "Message from the server administrator"
	}
	timeout := time.Duration(body.TimeoutMS) * time.Millisecond
	if timeout <= 0 || timeout > time.Minute {
		timeout = 10 * time.Second
	}
	if err := ctl.SendMessage(r.Context(), sessionID, body.Header, body.Text, timeout); err != nil {
		return providerFailure(err)
	}
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "session.messaged", sessionID,
		map[string]any{"server_id": serverID, "text": body.Text})
	return ok(w, map[string]bool{"ok": true})
}

// activityTopics are the hub topics forwarded to activity.view holders. The
// hub also carries incident, infrastructure, probe and integration events;
// those are guarded by other permissions and are never forwarded here, so a
// new topic stays private until it is added deliberately.
var activityTopics = map[string]bool{
	events.TopicSessions:     true,
	events.TopicPlayStarted:  true,
	events.TopicPlayStopped:  true,
	events.TopicPlayPaused:   true,
	events.TopicPlayResumed:  true,
	events.TopicServerStatus: true,
	events.TopicServerChange: true,
	events.TopicServerTLS:    true,
	events.TopicUserNew:      true,
	events.TopicDeviceNew:    true,
}

// streamTopicAllowed reports whether a principal may receive a hub event.
// Activity topics need activity.view; the notification topic needs
// notifications.view. Both are limited to the principal's servers, and a
// notification not tied to a server reaches a server-scoped account only
// when it is a test message. Every other topic, including the
// infrastructure topics, is never streamed.
func streamTopicAllowed(p *auth.Principal, e events.Event) bool {
	switch {
	case e.Topic == events.TopicNotification:
		if !p.Can(auth.PermNotificationsView) {
			return false
		}
		if e.ServerID == 0 && p.ServerScope != nil {
			// Notifications not tied to a server reach scoped accounts
			// only when they are test messages (as in the inbox).
			n, ok := e.Data.(*notify.InApp)
			return ok && n.Test
		}
	case activityTopics[e.Topic]:
		if !p.Can(auth.PermActivityView) {
			return false
		}
	default:
		return false
	}
	return e.ServerID == 0 || p.CanServer(e.ServerID)
}

func canStream(p *auth.Principal) bool {
	return p.Can(auth.PermActivityView) || p.Can(auth.PermNotificationsView)
}

// stream serves Server-Sent Events. On connect it sends the current
// snapshots (with activity.view), then forwards hub events the caller may see.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if !canStream(p) {
		return forbidden("The live stream needs the activity.view or notifications.view permission.")
	}
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no") // disable nginx buffering
	w.WriteHeader(http.StatusOK)

	sub := s.Hub.Subscribe(64, func(e events.Event) bool { return streamTopicAllowed(p, e) })
	defer sub.Close()

	send := func(topic string, data any) error {
		b, err := json.Marshal(data)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", topic, b); err != nil {
			return err
		}
		return rc.Flush()
	}
	// Flush right away so the client sees the stream open even when there
	// is nothing to send yet (no servers, or a notifications-only account).
	if _, err := fmt.Fprint(w, "retry: 3000\n\n"); err != nil {
		return nil
	}
	if err := rc.Flush(); err != nil {
		return nil
	}
	for _, snap := range s.Tracker.Snapshots() {
		if p.Can(auth.PermActivityView) && p.CanServer(snap.ServerID) {
			if err := send(events.TopicSessions, s.redactSnapshot(r, p, snap)); err != nil {
				return nil
			}
		}
	}
	keepalive := time.NewTicker(25 * time.Second)
	defer keepalive.Stop()
	// Re-validate the session periodically so revoked logins stop streaming.
	recheck := time.NewTicker(time.Minute)
	defer recheck.Stop()
	for {
		select {
		case <-r.Context().Done():
			return nil
		case <-recheck.C:
			// A revoked login ends the stream here. So does a changed role or
			// server scope: the browser reconnects with the new one.
			if np, err := s.authenticate(r); err != nil || !canStream(np) ||
				!slices.Equal(np.Permissions, p.Permissions) || (np.ServerScope == nil) != (p.ServerScope == nil) || !slices.Equal(np.ServerScope, p.ServerScope) {
				return nil
			}
		case <-keepalive.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return nil
			}
			if err := rc.Flush(); err != nil {
				return nil
			}
		case e, okc := <-sub.C:
			if !okc {
				return nil
			}
			data := e.Data
			if snap, isSnap := data.(*sessions.ServerSnapshot); isSnap {
				data = s.redactSnapshot(r, p, snap)
			}
			if err := send(e.Topic, map[string]any{"server_id": e.ServerID, "at": e.At, "data": data}); err != nil {
				return nil
			}
		}
	}
}

// image proxies artwork so the browser never sees server credentials.
func (s *Server) image(w http.ResponseWriter, r *http.Request) error {
	serverID, err := pathID(r, "server")
	if err != nil {
		return err
	}
	itemID := r.PathValue("item")
	if itemID == "" || len(itemID) > 128 || strings.ContainsAny(itemID, "/?#\\") {
		return badRequest("invalid item id")
	}
	if !principal(r).CanServer(serverID) {
		return notFound("Server not found.")
	}
	kind := r.URL.Query().Get("kind")
	switch kind {
	case "", "primary":
		kind = "primary"
	case "backdrop", "thumb", "logo":
	default:
		return badRequest("kind must be primary, backdrop, thumb or logo")
	}
	width := clampInt(r.URL.Query().Get("w"), 300, 32, 1280)
	prov, err := s.Tracker.Provider(serverID)
	if err != nil {
		return notFound("Server not connected.")
	}
	fetcher, okf := prov.(providers.ImageFetcher)
	if !okf {
		return notFound("This server does not provide images.")
	}
	data, ctype, err := s.artwork.get(r.Context(), artKey{from: fetcher, id: itemID, kind: kind, width: width})
	if err != nil {
		return notFound("Image not available.")
	}
	if !strings.HasPrefix(ctype, "image/") || strings.Contains(ctype, "svg") {
		return notFound("Image not available.")
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	_, _ = w.Write(data)
	return nil
}

// providerFailure reports a media server command that failed. It carries the
// provider's hint, for example that a Silo API key lacks the scope for stop and
// message, so the page can tell the administrator how to fix it.
func providerFailure(err error) *apiError {
	e := &apiError{Status: 502, Code: "provider_error", Message: "The media server rejected the request: " + err.Error()}
	var pe *providers.Error
	if errors.As(err, &pe) {
		e.Hint = pe.Hint
		if e.Hint == "" {
			e.Hint = commandStatusHint(pe.StatusCode)
		}
	}
	return e
}

// commandStatusHint explains the statuses a media server commonly answers a
// stop or message command with when the provider gave no hint of its own.
func commandStatusHint(status int) string {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return "The media server refused the command for this API key or token. Use an administrator key (on Silo, one with the admin:sessions:control scope) and check it has not been revoked."
	case http.StatusNotFound:
		return "The session has probably already ended."
	}
	return ""
}
