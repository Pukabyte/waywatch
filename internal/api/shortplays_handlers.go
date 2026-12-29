package api

import (
	"net/http"

	"github.com/TaakoOfficial/waywatch/internal/shortplays"
)

func (s *Server) getHistorySettings(w http.ResponseWriter, r *http.Request) error {
	v, err := s.ShortPlays.MinSeconds(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]int{"min_watch_seconds": v})
}

func (s *Server) updateHistorySettings(w http.ResponseWriter, r *http.Request) error {
	if principal(r).ServerScope != nil {
		return &apiError{Status: http.StatusForbidden, Code: "forbidden",
			Message: "Accounts restricted to specific servers cannot change this setting: it applies to every server."}
	}
	var body struct {
		MinWatchSeconds *int `json:"min_watch_seconds"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.MinWatchSeconds == nil || *body.MinWatchSeconds < 0 || *body.MinWatchSeconds > shortplays.MaxMinSeconds {
		return badRequest("min_watch_seconds must be between 0 and 3600.")
	}
	was, err := s.ShortPlays.MinSeconds(r.Context())
	if err != nil {
		return err
	}
	if err := s.ShortPlays.SetMinSeconds(r.Context(), *body.MinWatchSeconds); err != nil {
		return err
	}
	s.audit(r, "history.settings_updated", "", map[string]any{"min_watch_seconds_from": was, "min_watch_seconds_to": *body.MinWatchSeconds})
	return ok(w, map[string]int{"min_watch_seconds": *body.MinWatchSeconds})
}
