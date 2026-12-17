package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/notify"
)

// Browser push: each account manages its own subscribed browsers. Whether a
// browser receives a notification is decided at send time from the
// account's current permissions and server scope (see internal/notify/push.go).
func (s *Server) pushRoutes() []route {
	view := P(auth.PermNotificationsView)
	return []route{
		{"GET", "/api/v1/notifications/push", "Notifications", "Browser notification status for the current account: whether a Browser push channel exists, the VAPID public key and the account's subscribed browsers", false, view, s.pushStatus},
		{"POST", "/api/v1/notifications/push/subscriptions", "Notifications", "Subscribe this browser (body: PushSubscription.toJSON() plus an optional label); subscribing again refreshes it", false, view, s.pushSubscribe},
		{"POST", "/api/v1/notifications/push/unsubscribe", "Notifications", "Remove the current account's subscription for a push endpoint (body: endpoint)", false, view, s.pushUnsubscribe},
		{"DELETE", "/api/v1/notifications/push/subscriptions/{id}", "Notifications", "Remove one of the current account's subscribed browsers", false, view, s.pushDeleteDevice},
		{"POST", "/api/v1/notifications/push/subscriptions/{id}/test", "Notifications", "Send a labelled test notification to one of the current account's browsers", false, view, s.pushTestDevice},
	}
}

func pushErr(err error) error {
	switch {
	case errors.Is(err, notify.ErrPushUnavailable):
		return &apiError{Status: http.StatusConflict, Code: "push_unavailable", Message: "Browser notifications are not set up yet.",
			Hint: "An administrator needs to add a Browser push channel under Notifications > Channels."}
	case errors.Is(err, notify.ErrPushPaused):
		return &apiError{Status: http.StatusConflict, Code: "push_paused", Message: "Browser notifications are paused by an administrator.",
			Hint: "Every Browser push channel is turned off, so nothing is sent at the moment."}
	case errors.Is(err, notify.ErrPushDeviceLimit):
		return &apiError{Status: http.StatusConflict, Code: "push_device_limit", Message: err.Error()}
	case errors.Is(err, notify.ErrPushDeviceNotFound):
		return notFound("Browser not found.")
	}
	return notifyErr(err)
}

func (s *Server) pushStatus(w http.ResponseWriter, r *http.Request) error {
	st, err := s.Notify.PushStatus(r.Context(), principal(r).AccountID)
	if err != nil {
		return err
	}
	return ok(w, st)
}

func (s *Server) pushSubscribe(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	var in notify.PushSubscriptionInput
	if err := decode(r, &in); err != nil {
		return err
	}
	d, err := s.Notify.SubscribePush(r.Context(), p.AccountID, in)
	if err != nil {
		return pushErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "notification.push.subscribed", d.Label,
		map[string]any{"device_id": d.ID, "push_service": d.PushService})
	writeJSON(w, http.StatusCreated, d)
	return nil
}

func (s *Server) pushUnsubscribe(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	var in struct {
		Endpoint string `json:"endpoint"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Endpoint == "" {
		return badRequest("endpoint is required.")
	}
	d, err := s.Notify.Store.DeletePushEndpoint(r.Context(), p.AccountID, in.Endpoint)
	if err != nil {
		return err
	}
	if d != nil {
		auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "notification.push.unsubscribed", d.Label,
			map[string]any{"device_id": d.ID, "push_service": d.PushService})
	}
	return ok(w, map[string]bool{"ok": true, "removed": d != nil})
}

func (s *Server) pushDeleteDevice(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	d, err := s.Notify.Store.DeletePushDevice(r.Context(), p.AccountID, id)
	if err != nil {
		return pushErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "notification.push.unsubscribed", d.Label,
		map[string]any{"device_id": d.ID, "push_service": d.PushService})
	return ok(w, map[string]bool{"ok": true})
}

func (s *Server) pushTestDevice(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if allowed, retry := s.notifyTestLimiter.allow("push:" + strconv.FormatInt(p.AccountID, 10)); !allowed {
		tooMany(w, retry)
		return nil
	}
	res, err := s.Notify.TestPushDevice(r.Context(), p.AccountID, id)
	if err != nil {
		return pushErr(err)
	}
	return ok(w, res)
}
