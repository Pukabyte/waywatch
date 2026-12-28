package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/people"
	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// personRecentLimit is how many recent plays a person's page shows.
const personRecentLimit = 25

func (s *Server) getPeopleSettings(w http.ResponseWriter, r *http.Request) error {
	st := s.peopleStore()
	return ok(w, map[string]any{"auto_link": st.AutoLinkEnabled(r.Context()), "server_emails": st.ServerEmailsEnabled(r.Context())})
}

func (s *Server) updatePeopleSettings(w http.ResponseWriter, r *http.Request) error {
	if err := requireUnscoped(principal(r)); err != nil {
		return err
	}
	var body struct {
		AutoLink     *bool `json:"auto_link"`
		ServerEmails *bool `json:"server_emails"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.AutoLink == nil && body.ServerEmails == nil {
		return badRequest("auto_link or server_emails is required.")
	}
	linked := 0
	if body.AutoLink != nil {
		n, err := s.setAutoLink(r, *body.AutoLink)
		if err != nil {
			return err
		}
		linked = n
	}
	emails, failed := 0, []emailFailure{}
	if body.ServerEmails != nil {
		n, f, err := s.setServerEmails(r, *body.ServerEmails)
		if err != nil {
			return err
		}
		emails, failed = n, f
	}
	st := s.peopleStore()
	return ok(w, map[string]any{"auto_link": st.AutoLinkEnabled(r.Context()), "linked": linked,
		"server_emails": st.ServerEmailsEnabled(r.Context()), "emails": emails, "email_failures": failed})
}

// setAutoLink changes automatic linking and returns how many accounts it linked.
func (s *Server) setAutoLink(r *http.Request, on bool) (int, error) {
	st := s.peopleStore()
	was := st.AutoLinkEnabled(r.Context())
	if err := st.SetAutoLinkEnabled(r.Context(), on); err != nil {
		return 0, err
	}
	s.audit(r, "people.settings_updated", "", map[string]any{"auto_link_from": was, "auto_link_to": on})
	if !on {
		return 0, nil
	}
	changes, err := st.AutoLink(r.Context())
	if err != nil {
		return 0, err
	}
	for _, c := range changes {
		if c.Created {
			s.audit(r, "person.auto_created", c.PersonName, map[string]any{"person_id": c.PersonID})
		}
		s.audit(r, "person.auto_linked", c.PersonName, map[string]any{"person_id": c.PersonID, "user_id": c.Account.ID, "user_name": c.Account.Name, "server_id": c.Account.ServerID})
	}
	return len(changes), nil
}

// emailFailure is a server whose addresses could not be read.
type emailFailure struct {
	ServerName string `json:"server_name"`
	Message    string `json:"message"`
}

// emailReadTimeout bounds reading the addresses while the browser waits.
const emailReadTimeout = 25 * time.Second

// setServerEmails changes whether addresses are read from the servers.
// Turning it on reads every connected server at once, so an administrator
// sees which ones could not be read; the inventory sync repeats it.
func (s *Server) setServerEmails(r *http.Request, on bool) (int, []emailFailure, error) {
	st := s.peopleStore()
	failed := []emailFailure{}
	was := st.ServerEmailsEnabled(r.Context())
	if err := st.SetServerEmailsEnabled(r.Context(), on); err != nil {
		return 0, nil, err
	}
	s.audit(r, "people.settings_updated", "", map[string]any{"server_emails_from": was, "server_emails_to": on})
	if !on {
		return 0, failed, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), emailReadTimeout)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	total := 0
	for _, snap := range s.Tracker.Snapshots() {
		wg.Go(func() {
			n := 0
			prov, err := s.Tracker.Provider(snap.ServerID)
			if err == nil {
				n, err = st.SyncEmails(ctx, snap.ServerID, prov)
			}
			mu.Lock()
			defer mu.Unlock()
			total += n
			if err != nil {
				msg := err.Error()
				var pe *providers.Error
				if errors.As(err, &pe) && pe.Hint != "" {
					msg = pe.Hint
				}
				failed = append(failed, emailFailure{ServerName: snap.ServerName, Message: msg})
			}
		})
	}
	wg.Wait()
	slices.SortFunc(failed, func(a, b emailFailure) int { return strings.Compare(a.ServerName, b.ServerName) })
	return total, failed, nil
}

func (s *Server) setUserEmail(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	name, serverID, err := s.mediaUserName(r.Context(), id)
	if err != nil {
		return err
	}
	if !principal(r).CanServer(serverID) {
		return notFound("User not found.")
	}
	var body struct {
		Email *string `json:"email"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.Email == nil {
		return badRequest("email is required; send an empty one to remove the address.")
	}
	addr, err := s.peopleStore().SetEmail(r.Context(), id, *body.Email)
	if err != nil {
		return peopleErr(err, "User")
	}
	// The address itself stays out of the audit log, which outlives it.
	s.audit(r, "media_user.email_set", name, map[string]any{"user_id": id, "server_id": serverID, "removed": addr == ""})
	return ok(w, map[string]any{"email": addr})
}

// visibleEmails returns the addresses of accounts for callers who manage
// users, and none for everyone else.
func (s *Server) visibleEmails(r *http.Request, userIDs ...int64) ([]people.Email, error) {
	if !principal(r).Can(auth.PermUsersManage) {
		return []people.Email{}, nil
	}
	return s.peopleStore().Emails(r.Context(), userIDs...)
}

func (s *Server) peopleDirectory(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	scope := p.ServerScope
	if v := r.URL.Query().Get("server_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return badRequest("invalid server_id")
		}
		if p.CanServer(n) {
			scope = []int64{n}
		} else {
			scope = []int64{}
		}
	}
	label, _, err := parseID(r, "label_id")
	if err != nil {
		return err
	}
	limit := clampInt(r.URL.Query().Get("limit"), 50, 1, 500)
	offset := clampInt(r.URL.Query().Get("offset"), 0, 0, 1_000_000)
	items, total, err := s.peopleStore().Directory(r.Context(), scope, strings.TrimSpace(r.URL.Query().Get("q")), p.Can(auth.PermUsersManage), label, r.URL.Query().Get("sort"), limit, offset)
	if errors.Is(err, people.ErrSort) {
		return badRequest(err.Error())
	}
	if err != nil {
		return err
	}
	if items == nil {
		items = []people.DirectoryEntry{}
	}
	return ok(w, map[string]any{"total": total, "items": items})
}

func (s *Server) personProfile(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	p := principal(r)
	pr, err := s.peopleStore().Profile(r.Context(), id, p.ServerScope)
	if err != nil {
		return peopleErr(err, "Person")
	}
	recent := []HistoryRow{}
	ids := make([]int64, 0, len(pr.Person.Accounts))
	for _, a := range pr.Person.Accounts {
		ids = append(ids, a.ID)
	}
	emails, err := s.visibleEmails(r, ids...)
	if err != nil {
		return err
	}
	if len(ids) > 0 {
		slices.Sort(ids)
		ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
		args := make([]any, len(ids))
		for i, v := range ids {
			args[i] = v
		}
		rows, err := s.DB.R.QueryContext(r.Context(), `SELECT `+historyCols+` FROM plays p JOIN servers s ON s.id=p.server_id
			WHERE p.media_user_id IN (`+ph+`) AND p.state='ended' ORDER BY p.started_at DESC LIMIT `+strconv.Itoa(personRecentLimit), args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		ip := s.ipView(r)
		for rows.Next() {
			h, err := scanHistory(rows, ip)
			if err != nil {
				return err
			}
			recent = append(recent, h)
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	whmcs, err := s.peopleStore().WHMCSClientLink(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"profile": pr, "recent": recent, "whmcs_link": whmcs, "emails": emails})
}
