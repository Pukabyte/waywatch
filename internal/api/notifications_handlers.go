package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/notify"
)

// notifyErr maps notification store errors to API errors.
func notifyErr(err error) error {
	var ve *notify.ValidationError
	switch {
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, notify.ErrChannelNotFound):
		return notFound("Notification channel not found.")
	case errors.Is(err, notify.ErrRuleNotFound):
		return notFound("Notification rule not found.")
	}
	return err
}

// requireGlobal refuses server-scoped accounts: rules and channels are
// global, so a scoped account could otherwise route other servers' events to
// a destination it controls.
func requireGlobal(p *auth.Principal) error {
	if p.ServerScope != nil {
		return forbidden("Accounts restricted to specific servers cannot change notification settings.")
	}
	return nil
}

func queryInt(r *http.Request, name string) int64 {
	v, _ := strconv.ParseInt(r.URL.Query().Get(name), 10, 64)
	return v
}

func (s *Server) notifTriggers(w http.ResponseWriter, r *http.Request) error {
	out := map[string]any{"triggers": notify.Triggers(), "template_functions": notify.FuncNames}
	if infraTargetsAllowed(principal(r)) {
		agents, checks, err := s.infraTargetsFor(r)
		if err != nil {
			return err
		}
		out["agents"], out["checks"] = agents, checks
	}
	return ok(w, out)
}

func (s *Server) notifKinds(w http.ResponseWriter, r *http.Request) error {
	return ok(w, map[string]any{"channel_kinds": notify.Kinds()})
}

// ---------------------------------------------------------------- channels

func (s *Server) listNotifChannels(w http.ResponseWriter, r *http.Request) error {
	list, err := s.Notify.Store.ListChannels(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"channels": list})
}

func (s *Server) getNotifChannel(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	ch, err := s.Notify.Store.GetChannel(r.Context(), id)
	if err != nil {
		return notifyErr(err)
	}
	return ok(w, ch)
}

func (s *Server) createNotifChannel(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := requireGlobal(p); err != nil {
		return err
	}
	var in notify.ChannelInput
	if err := decode(r, &in); err != nil {
		return err
	}
	id, err := s.Notify.Store.CreateChannel(r.Context(), in)
	if err != nil {
		return notifyErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "notification.channel.created", in.Name, map[string]any{"channel_id": id, "kind": in.Kind})
	if err := s.Notify.Reload(r.Context()); err != nil {
		return err
	}
	ch, err := s.Notify.Store.GetChannel(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, ch)
	return nil
}

func (s *Server) updateNotifChannel(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := requireGlobal(p); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in notify.ChannelInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.Notify.Store.UpdateChannel(r.Context(), id, in); err != nil {
		return notifyErr(err)
	}
	changed := []string{}
	for k, v := range in.Secret {
		if v != "" {
			changed = append(changed, k)
		}
	}
	slices.Sort(changed)
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "notification.channel.updated", in.Name,
		map[string]any{"channel_id": id, "secret_fields_changed": changed, "secret_fields_cleared": in.ClearSecrets})
	if err := s.Notify.Reload(r.Context()); err != nil {
		return err
	}
	ch, err := s.Notify.Store.GetChannel(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, ch)
}

func (s *Server) deleteNotifChannel(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := requireGlobal(p); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	ch, err := s.Notify.Store.GetChannel(r.Context(), id)
	if err != nil {
		return notifyErr(err)
	}
	if err := s.Notify.Store.DeleteChannel(r.Context(), id); err != nil {
		return notifyErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "notification.channel.deleted", ch.Name, map[string]any{"channel_id": id, "kind": ch.Kind})
	if err := s.Notify.Reload(r.Context()); err != nil {
		return err
	}
	return ok(w, map[string]bool{"ok": true})
}

func (s *Server) testNotifChannel(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := requireGlobal(p); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in notify.TestInput
	if r.ContentLength != 0 {
		if err := decode(r, &in); err != nil {
			return err
		}
	}
	if allowed, retry := s.notifyTestLimiter.allow(strconv.FormatInt(id, 10)); !allowed {
		tooMany(w, retry)
		return nil
	}
	res, err := s.Notify.SendTest(r.Context(), id, in)
	if err != nil {
		return notifyErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "notification.channel.tested", strconv.FormatInt(id, 10),
		map[string]any{"channel_id": id, "ok": res.OK, "trigger": in.Trigger})
	return ok(w, res)
}

// ---------------------------------------------------------------- rules

// ruleVisible reports whether a server-scoped account may see a rule: only
// rules restricted to servers it can access.
func ruleVisible(p *auth.Principal, rule *notify.Rule) bool {
	if p.ServerScope == nil {
		return true
	}
	if rule.ServerIDs == nil {
		return false
	}
	for _, id := range rule.ServerIDs {
		if !p.CanServer(id) {
			return false
		}
	}
	return true
}

func (s *Server) listNotifRules(w http.ResponseWriter, r *http.Request) error {
	list, err := s.Notify.Store.ListRules(r.Context())
	if err != nil {
		return err
	}
	p := principal(r)
	out := []*notify.Rule{}
	for _, rule := range list {
		if ruleVisible(p, rule) {
			out = append(out, rule)
		}
	}
	return ok(w, map[string]any{"rules": out})
}

func (s *Server) getNotifRule(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	rule, err := s.Notify.Store.GetRule(r.Context(), id)
	if err != nil {
		return notifyErr(err)
	}
	if !ruleVisible(principal(r), rule) {
		return notFound("Notification rule not found.")
	}
	return ok(w, rule)
}

func (s *Server) createNotifRule(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := requireGlobal(p); err != nil {
		return err
	}
	var in notify.RuleInput
	if err := decode(r, &in); err != nil {
		return err
	}
	id, err := s.Notify.Store.CreateRule(r.Context(), in)
	if err != nil {
		return notifyErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "notification.rule.created", in.Name, map[string]any{"rule_id": id, "trigger": in.Trigger})
	if err := s.Notify.Reload(r.Context()); err != nil {
		return err
	}
	rule, err := s.Notify.Store.GetRule(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, rule)
	return nil
}

func (s *Server) updateNotifRule(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := requireGlobal(p); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in notify.RuleInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.Notify.Store.UpdateRule(r.Context(), id, in); err != nil {
		return notifyErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "notification.rule.updated", in.Name, map[string]any{"rule_id": id, "trigger": in.Trigger})
	if err := s.Notify.Reload(r.Context()); err != nil {
		return err
	}
	rule, err := s.Notify.Store.GetRule(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, rule)
}

func (s *Server) deleteNotifRule(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := requireGlobal(p); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	rule, err := s.Notify.Store.GetRule(r.Context(), id)
	if err != nil {
		return notifyErr(err)
	}
	if err := s.Notify.Store.DeleteRule(r.Context(), id); err != nil {
		return notifyErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "notification.rule.deleted", rule.Name, map[string]any{"rule_id": id})
	if err := s.Notify.Reload(r.Context()); err != nil {
		return err
	}
	return ok(w, map[string]bool{"ok": true})
}

// ---------------------------------------------------------------- preview, log, inbox

func (s *Server) previewNotif(w http.ResponseWriter, r *http.Request) error {
	var in notify.PreviewInput
	if err := decode(r, &in); err != nil {
		return err
	}
	res, err := s.Notify.Preview(r.Context(), in)
	if err != nil {
		return notifyErr(err)
	}
	return ok(w, res)
}

func (s *Server) listNotifDeliveries(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	status := q.Get("status")
	switch status {
	case "", notify.StatusQueued, notify.StatusRetrying, notify.StatusSent, notify.StatusFailed, notify.StatusSuppressed, notify.StatusDropped:
	default:
		return badRequest("status must be queued, retrying, sent, failed, suppressed or dropped")
	}
	list, err := s.Notify.Store.ListDeliveries(r.Context(), notify.DeliveryFilter{
		RuleID: queryInt(r, "rule_id"), ChannelID: queryInt(r, "channel_id"), Status: status,
		Before: queryInt(r, "before"), Limit: int(queryInt(r, "limit")), Scope: principal(r).ServerScope,
	})
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"deliveries": list})
}

func (s *Server) listInbox(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	unreadOnly := r.URL.Query().Get("unread") == "1" || r.URL.Query().Get("unread") == "true"
	list, unread, err := s.Notify.Store.ListInbox(r.Context(), notify.InboxFilter{AccountID: p.AccountID, Scope: p.ServerScope,
		UnreadOnly: unreadOnly, Before: queryInt(r, "before"), Limit: int(queryInt(r, "limit"))})
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"notifications": list, "unread": unread})
}

func (s *Server) markInboxRead(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	var in struct {
		IDs []int64 `json:"ids"`
		All bool    `json:"all"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if !in.All && len(in.IDs) == 0 {
		return badRequest("Give ids or all: true.")
	}
	n, err := s.Notify.Store.MarkRead(r.Context(), p.AccountID, p.ServerScope, in.IDs, in.All)
	if err != nil {
		return notifyErr(err)
	}
	return ok(w, map[string]any{"ok": true, "marked": n})
}
