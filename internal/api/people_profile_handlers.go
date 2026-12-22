package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/people"
)

// personRecentLimit is how many recent plays a person's page shows.
const personRecentLimit = 25

func (s *Server) getPeopleSettings(w http.ResponseWriter, r *http.Request) error {
	return ok(w, map[string]any{"auto_link": s.peopleStore().AutoLinkEnabled(r.Context())})
}

func (s *Server) updatePeopleSettings(w http.ResponseWriter, r *http.Request) error {
	if err := requireUnscoped(principal(r)); err != nil {
		return err
	}
	var body struct {
		AutoLink *bool `json:"auto_link"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.AutoLink == nil {
		return badRequest("auto_link is required.")
	}
	st := s.peopleStore()
	was := st.AutoLinkEnabled(r.Context())
	if err := st.SetAutoLinkEnabled(r.Context(), *body.AutoLink); err != nil {
		return err
	}
	s.audit(r, "people.settings_updated", "", map[string]any{"auto_link_from": was, "auto_link_to": *body.AutoLink})
	linked := 0
	if *body.AutoLink {
		changes, err := st.AutoLink(r.Context())
		if err != nil {
			return err
		}
		for _, c := range changes {
			if c.Created {
				s.audit(r, "person.auto_created", c.PersonName, map[string]any{"person_id": c.PersonID})
			}
			s.audit(r, "person.auto_linked", c.PersonName, map[string]any{"person_id": c.PersonID, "user_id": c.Account.ID, "user_name": c.Account.Name, "server_id": c.Account.ServerID})
		}
		linked = len(changes)
	}
	return ok(w, map[string]any{"auto_link": *body.AutoLink, "linked": linked})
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
	items, total, err := s.peopleStore().Directory(r.Context(), scope, strings.TrimSpace(r.URL.Query().Get("q")), label, r.URL.Query().Get("sort"), limit, offset)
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
	if len(pr.Person.Accounts) > 0 {
		ids := make([]int64, 0, len(pr.Person.Accounts))
		for _, a := range pr.Person.Accounts {
			ids = append(ids, a.ID)
		}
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
	return ok(w, map[string]any{"profile": pr, "recent": recent})
}
