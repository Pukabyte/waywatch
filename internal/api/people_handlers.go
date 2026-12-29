package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/people"
	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// People, labels and server-side account enable/disable (docs/users.md).
//
// Scope rule: reading people and labels needs users.view and shows only
// accounts on servers in the caller's scope (a person with no account in
// scope does not exist for that caller). Creating, linking, unlinking,
// renaming and deleting people, and managing or assigning labels and groups,
// need users.manage and an account that is not restricted to specific
// servers: a person and a label span every server. Enabling or disabling an
// account on its media server needs users.manage and the account's server in
// scope.
func (s *Server) peopleRoutes() []route {
	view, manage := P(auth.PermUsersView), P(auth.PermUsersManage)
	return []route{
		{"GET", "/api/v1/people", "Users", "Linked people with their accounts and combined totals (accounts in the caller's server scope only). With q or limit: one page (q, limit, offset), closest match first; without them everyone, by name", false, view, s.listPeople},
		{"POST", "/api/v1/people", "Users", "Create a person and link accounts to it (unscoped accounts only)", false, manage, s.createPerson},
		{"GET", "/api/v1/people/suggestions", "Users", "Accounts with the same name on different servers, as link suggestions to confirm (unscoped accounts only)", false, manage, s.personSuggestions},
		{"GET", "/api/v1/people/settings", "Users", "Whether accounts with the same name on different servers are linked automatically, and whether account email addresses are read from the media servers", false, view, s.getPeopleSettings},
		{"PUT", "/api/v1/people/settings", "Users", "Turn automatic linking (auto_link) or reading account email addresses from the media servers (server_emails) on or off (unscoped accounts only). Turning one on applies it now; turning server_emails off deletes the addresses that were read", false, manage, s.updatePeopleSettings},
		{"GET", "/api/v1/people/directory", "Users", "The users list: one entry per person (with its accounts) plus one per unlinked account (server_id, q, label_id, sort=activity|plays|watched|name with _asc or _desc, limit, offset)", false, view, s.peopleDirectory},
		{"GET", "/api/v1/people/{id}/profile", "Users", "A person's combined activity: totals, per-server breakdown, devices, clients, types, genres and recent plays (accounts in the caller's server scope only)", false, view, s.personProfile},
		{"GET", "/api/v1/people/{id}/addresses", "Users", "IP addresses a linked person played from across their accounts in the caller's server scope; same fields and masking as for one account", false, view, s.personAddresses},
		{"GET", "/api/v1/people/{id}/shared-addresses", "Users", "Accounts of other people that ever played from the same addresses as this person. Needs users.view_ip, otherwise available=false", false, view, s.personNeighbours},
		{"GET", "/api/v1/people/{id}", "Users", "One person with its accounts and combined totals", false, view, s.getPerson},
		{"PATCH", "/api/v1/people/{id}", "Users", "Rename a person or change its notes (unscoped accounts only)", false, manage, s.updatePerson},
		{"DELETE", "/api/v1/people/{id}", "Users", "Delete a person; its accounts are unlinked, never deleted (unscoped accounts only)", false, manage, s.deletePerson},
		{"POST", "/api/v1/people/{id}/accounts", "Users", "Link an account to a person (body: user_id; unscoped accounts only)", false, manage, s.linkAccount},
		{"DELETE", "/api/v1/people/{id}/accounts/{user}", "Users", "Unlink an account from a person (unscoped accounts only)", false, manage, s.unlinkAccount},

		{"GET", "/api/v1/labels", "Users", "Labels and groups with member counts (in the caller's server scope)", false, view, s.listLabels},
		{"POST", "/api/v1/labels", "Users", "Create a label or group (unscoped accounts only)", false, manage, s.createLabel},
		{"PATCH", "/api/v1/labels/{id}", "Users", "Change a label or group (unscoped accounts only)", false, manage, s.updateLabel},
		{"DELETE", "/api/v1/labels/{id}", "Users", "Delete a label or group; accounts keep everything else (unscoped accounts only)", false, manage, s.deleteLabel},
		{"PUT", "/api/v1/users/{id}/labels", "Users", "Replace an account's labels and group (body: label_ids; unscoped accounts only)", false, manage, s.setUserLabels},

		{"PUT", "/api/v1/users/{id}/email", "Users", "Set an account's email address in Waywatch (body: email; empty removes the typed address)", false, manage, s.setUserEmail},
		{"POST", "/api/v1/users/{id}/disable", "Users", "Disable the account on its media server (body: confirm=true; needs the user_management capability)", false, manage, s.disableMediaUser},
		{"POST", "/api/v1/users/{id}/enable", "Users", "Enable the account on its media server again (body: confirm=true; needs the user_management capability)", false, manage, s.enableMediaUser},
	}
}

func (s *Server) peopleStore() *people.Store { return people.New(s.DB) }

// requireUnscoped refuses accounts restricted to specific servers.
func requireUnscoped(p *auth.Principal) error {
	if p.ServerScope != nil {
		return &apiError{Status: http.StatusForbidden, Code: "forbidden",
			Message: "Accounts restricted to specific servers cannot change people, labels or groups: they span every server.",
			Hint:    "Ask an administrator whose account is not limited to specific servers."}
	}
	return nil
}

// peopleErr maps store errors to API errors.
func peopleErr(err error, what string) error {
	var le *people.LinkedError
	switch {
	case errors.As(err, &le):
		return &apiError{Status: http.StatusConflict, Code: "already_linked", Message: "This account is already linked to " + le.PersonName + ".",
			Hint: "Unlink it from that person first."}
	case errors.Is(err, people.ErrNotFound):
		return notFound(what + " not found.")
	case errors.Is(err, people.ErrInvalid):
		msg := strings.TrimPrefix(err.Error(), people.ErrInvalid.Error()+": ")
		return badRequest(strings.ToUpper(msg[:1]) + msg[1:] + ".")
	}
	return err
}

func (s *Server) audit(r *http.Request, action, target string, details map[string]any) {
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), action, target, details)
}

func (s *Server) auditLinks(r *http.Request, action string, personID int64, personName string, accounts []people.LinkedAccount) {
	for _, a := range accounts {
		s.audit(r, action, personName, map[string]any{"person_id": personID, "user_id": a.ID, "user_name": a.Name, "server_id": a.ServerID})
	}
}

// ---------------------------------------------------------------- people

func (s *Server) listPeople(w http.ResponseWriter, r *http.Request) error {
	p, query := principal(r), r.URL.Query()
	if !query.Has("q") && !query.Has("limit") {
		list, err := s.peopleStore().List(r.Context(), p.ServerScope)
		if err != nil {
			return err
		}
		return ok(w, map[string]any{"total": len(list), "items": list})
	}
	limit := clampInt(query.Get("limit"), 50, 1, 500)
	offset := clampInt(query.Get("offset"), 0, 0, 1_000_000)
	list, total, err := s.peopleStore().Search(r.Context(), p.ServerScope, query.Get("q"), p.Can(auth.PermUsersManage), limit, offset)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"total": total, "items": list})
}

func (s *Server) getPerson(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	p, err := s.peopleStore().Get(r.Context(), id, principal(r).ServerScope)
	if err != nil {
		return peopleErr(err, "Person")
	}
	return ok(w, p)
}

func (s *Server) createPerson(w http.ResponseWriter, r *http.Request) error {
	if err := requireUnscoped(principal(r)); err != nil {
		return err
	}
	var body struct {
		Name    string  `json:"name"`
		Notes   string  `json:"notes"`
		UserIDs []int64 `json:"user_ids"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	st := s.peopleStore()
	id, linked, err := st.Create(r.Context(), body.Name, body.Notes, body.UserIDs)
	if err != nil {
		return peopleErr(err, "User")
	}
	p, err := st.Get(r.Context(), id, nil)
	if err != nil {
		return err
	}
	s.audit(r, "person.created", p.Name, map[string]any{"person_id": id})
	s.auditLinks(r, "person.linked", id, p.Name, linked)
	writeJSON(w, http.StatusCreated, p)
	return nil
}

func (s *Server) updatePerson(w http.ResponseWriter, r *http.Request) error {
	if err := requireUnscoped(principal(r)); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var body struct {
		Name  *string `json:"name"`
		Notes *string `json:"notes"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	st := s.peopleStore()
	old, err := st.Name(r.Context(), id)
	if err != nil {
		return peopleErr(err, "Person")
	}
	if err := st.Update(r.Context(), id, body.Name, body.Notes); err != nil {
		return peopleErr(err, "Person")
	}
	p, err := st.Get(r.Context(), id, nil)
	if err != nil {
		return err
	}
	details := map[string]any{"person_id": id}
	if p.Name != old {
		details["old_name"] = old
	}
	if body.Notes != nil {
		details["notes_changed"] = true
	}
	s.audit(r, "person.updated", p.Name, details)
	return ok(w, p)
}

func (s *Server) deletePerson(w http.ResponseWriter, r *http.Request) error {
	if err := requireUnscoped(principal(r)); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	st := s.peopleStore()
	name, err := st.Name(r.Context(), id)
	if err != nil {
		return peopleErr(err, "Person")
	}
	unlinked, err := st.Delete(r.Context(), id)
	if err != nil {
		return peopleErr(err, "Person")
	}
	s.auditLinks(r, "person.unlinked", id, name, unlinked)
	s.audit(r, "person.deleted", name, map[string]any{"person_id": id, "unlinked_accounts": len(unlinked)})
	return ok(w, map[string]any{"ok": true, "unlinked": len(unlinked)})
}

func (s *Server) linkAccount(w http.ResponseWriter, r *http.Request) error {
	if err := requireUnscoped(principal(r)); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var body struct {
		UserID int64 `json:"user_id"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.UserID <= 0 {
		return badRequest("user_id is required.")
	}
	st := s.peopleStore()
	a, err := st.Link(r.Context(), id, body.UserID)
	if errors.Is(err, people.ErrNotFound) {
		return notFound("Person or user not found.")
	}
	if err != nil {
		return peopleErr(err, "Person")
	}
	p, err := st.Get(r.Context(), id, nil)
	if err != nil {
		return err
	}
	s.auditLinks(r, "person.linked", id, p.Name, []people.LinkedAccount{a})
	return ok(w, p)
}

func (s *Server) unlinkAccount(w http.ResponseWriter, r *http.Request) error {
	if err := requireUnscoped(principal(r)); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	uid, err := pathID(r, "user")
	if err != nil {
		return err
	}
	st := s.peopleStore()
	name, err := st.Name(r.Context(), id)
	if err != nil {
		return peopleErr(err, "Person")
	}
	a, err := st.Unlink(r.Context(), id, uid)
	if err != nil {
		return peopleErr(err, "Linked account")
	}
	s.auditLinks(r, "person.unlinked", id, name, []people.LinkedAccount{a})
	p, err := st.Get(r.Context(), id, nil)
	if err != nil {
		return err
	}
	return ok(w, p)
}

func (s *Server) personSuggestions(w http.ResponseWriter, r *http.Request) error {
	if err := requireUnscoped(principal(r)); err != nil {
		return err
	}
	list, err := s.peopleStore().Suggestions(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"items": list, "limit": people.MaxSuggestions})
}

// ---------------------------------------------------------------- labels

func (s *Server) listLabels(w http.ResponseWriter, r *http.Request) error {
	list, err := s.peopleStore().Labels(r.Context(), principal(r).ServerScope)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"items": list})
}

func (s *Server) createLabel(w http.ResponseWriter, r *http.Request) error {
	if err := requireUnscoped(principal(r)); err != nil {
		return err
	}
	var in people.LabelInput
	if err := decode(r, &in); err != nil {
		return err
	}
	st := s.peopleStore()
	id, err := st.CreateLabel(r.Context(), in)
	if err != nil {
		return peopleErr(err, "Label")
	}
	l, err := st.GetLabel(r.Context(), id, nil)
	if err != nil {
		return err
	}
	s.audit(r, "label.created", l.Name, map[string]any{"label_id": id, "kind": l.Kind})
	writeJSON(w, http.StatusCreated, l)
	return nil
}

func (s *Server) updateLabel(w http.ResponseWriter, r *http.Request) error {
	if err := requireUnscoped(principal(r)); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in people.LabelInput
	if err := decode(r, &in); err != nil {
		return err
	}
	st := s.peopleStore()
	old, err := st.GetLabel(r.Context(), id, nil)
	if err != nil {
		return peopleErr(err, "Label")
	}
	if err := st.UpdateLabel(r.Context(), id, in); err != nil {
		return peopleErr(err, "Label")
	}
	l, err := st.GetLabel(r.Context(), id, nil)
	if err != nil {
		return err
	}
	details := map[string]any{"label_id": id, "kind": l.Kind}
	if l.Name != old.Name {
		details["old_name"] = old.Name
	}
	if l.Kind != old.Kind {
		details["old_kind"] = old.Kind
	}
	s.audit(r, "label.updated", l.Name, details)
	return ok(w, l)
}

func (s *Server) deleteLabel(w http.ResponseWriter, r *http.Request) error {
	if err := requireUnscoped(principal(r)); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	l, members, err := s.peopleStore().DeleteLabel(r.Context(), id)
	if err != nil {
		return peopleErr(err, "Label")
	}
	s.audit(r, "label.deleted", l.Name, map[string]any{"label_id": id, "kind": l.Kind, "members": members})
	return ok(w, map[string]any{"ok": true, "members": members})
}

func (s *Server) setUserLabels(w http.ResponseWriter, r *http.Request) error {
	if err := requireUnscoped(principal(r)); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var body struct {
		LabelIDs []int64 `json:"label_ids"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	name, serverID, err := s.mediaUserName(r.Context(), id)
	if err != nil {
		return err
	}
	before, after, err := s.peopleStore().SetUserLabels(r.Context(), id, body.LabelIDs)
	if err != nil {
		return peopleErr(err, "User")
	}
	names := func(ls []people.LabelRef) []string {
		out := make([]string, len(ls))
		for i, l := range ls {
			out[i] = l.Name
		}
		return out
	}
	s.audit(r, "media_user.labels_set", name, map[string]any{"user_id": id, "server_id": serverID, "before": names(before), "after": names(after)})
	return ok(w, map[string]any{"labels": after})
}

func (s *Server) mediaUserName(ctx context.Context, id int64) (string, int64, error) {
	var name string
	var serverID int64
	err := s.DB.R.QueryRowContext(ctx, `SELECT name, server_id FROM media_users WHERE id=?`, id).Scan(&name, &serverID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, notFound("User not found.")
	}
	return name, serverID, err
}

// ---------------------------------------------------------------- server-side enable/disable

func (s *Server) disableMediaUser(w http.ResponseWriter, r *http.Request) error {
	return s.setMediaUserDisabled(w, r, true)
}

func (s *Server) enableMediaUser(w http.ResponseWriter, r *http.Request) error {
	return s.setMediaUserDisabled(w, r, false)
}

// Management says whether an account can be enabled or disabled on its
// media server from Waywatch, and if not, why.
type Management struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	Note      string `json:"note,omitempty"`
}

// userManagement reports the user_management capability of a server.
func (s *Server) userManagement(ctx context.Context, serverID int64, isAdmin bool) Management {
	sv, err := s.Servers.Get(ctx, serverID)
	if err != nil {
		return Management{Reason: "The server could not be read."}
	}
	st, known := sv.Capabilities[providers.CapUserManagement]
	if !known || !st.Support.Available() {
		reason := st.Note
		if reason == "" {
			reason = "This server does not support enabling or disabling accounts from Waywatch."
		}
		return Management{Reason: reason}
	}
	if isAdmin {
		return Management{Available: false, Reason: "Administrator accounts are never disabled from Waywatch.", Note: st.Note}
	}
	return Management{Available: true, Note: st.Note}
}

func (s *Server) setMediaUserDisabled(w http.ResponseWriter, r *http.Request, disabled bool) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	p := principal(r)
	var serverID int64
	var remoteID, name string
	var isAdmin, isDisabled bool
	err = s.DB.R.QueryRowContext(r.Context(), `SELECT server_id, remote_id, name, is_admin, is_disabled FROM media_users WHERE id=?`, id).
		Scan(&serverID, &remoteID, &name, &isAdmin, &isDisabled)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !p.CanServer(serverID)) {
		return notFound("User not found.")
	}
	if err != nil {
		return err
	}
	var body struct {
		Confirm bool `json:"confirm"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	verb := "Enabling"
	if disabled {
		verb = "Disabling"
	}
	if !body.Confirm {
		return badRequest(verb + " an account on its media server must be confirmed (confirm: true).")
	}
	m := s.userManagement(r.Context(), serverID, isAdmin && disabled)
	if !m.Available {
		return &apiError{Status: http.StatusConflict, Code: "unsupported", Message: m.Reason}
	}
	prov, err := s.Tracker.Provider(serverID)
	if err != nil {
		return &apiError{Status: http.StatusServiceUnavailable, Code: "unavailable", Message: err.Error()}
	}
	um, okm := prov.(providers.UserManager)
	if !okm {
		return &apiError{Status: http.StatusConflict, Code: "unsupported", Message: "This server does not support enabling or disabling accounts from Waywatch."}
	}
	if err := um.SetUserDisabled(r.Context(), remoteID, disabled); err != nil {
		var pe *providers.Error
		if errors.As(err, &pe) && pe.Kind == providers.ErrUnsupported {
			msg := pe.Hint
			if msg == "" {
				msg = "The media server refused the change."
			}
			return &apiError{Status: http.StatusConflict, Code: "refused", Message: msg}
		}
		hint := ""
		if errors.As(err, &pe) {
			hint = pe.Hint
		}
		return &apiError{Status: http.StatusBadGateway, Code: "provider_error", Message: "The media server rejected the request: " + err.Error(), Hint: hint}
	}
	if _, err := s.DB.W.ExecContext(r.Context(), `UPDATE media_users SET is_disabled=? WHERE id=?`, disabled, id); err != nil {
		return err
	}
	action := "media_user.enabled"
	if disabled {
		action = "media_user.disabled"
	}
	s.audit(r, action, name, map[string]any{"user_id": id, "server_id": serverID, "was_disabled": isDisabled})
	return ok(w, map[string]any{"ok": true, "is_disabled": disabled})
}

// parseID parses an optional positive id query parameter.
func parseID(r *http.Request, name string) (int64, bool, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return 0, false, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return 0, false, badRequest("invalid " + name)
	}
	return n, true, nil
}
