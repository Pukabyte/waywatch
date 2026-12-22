package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/library"
)

// libraryRoutes serve per-item library tracking (docs/library.md). Reads
// are limited to the caller's servers; analytics that use playback history
// also need stats.view.
func (s *Server) libraryRoutes() []route {
	lib := P(auth.PermLibrariesView)
	plays := P(auth.PermLibrariesView, auth.PermStatsView)
	return []route{
		{"GET", "/api/v1/library/status", "Library", "Library item sync status per server (server_id)", false, lib, s.libraryStatus},
		{"GET", "/api/v1/library/overview", "Library", "Totals, storage, format distributions, growth and recently added (server_id, months)", false, lib, s.libraryOverview},
		{"GET", "/api/v1/library/items", "Library", "Tracked items (server_id, library_id, type, q, removed, sort=added|title|size|runtime|removed with _asc or _desc, limit, offset)", false, lib, s.libraryItems},
		{"GET", "/api/v1/library/changes", "Library", "Additions, removals and restorations, newest first (server_id, kind, before, limit)", false, lib, s.libraryChanges},
		{"GET", "/api/v1/library/duplicates", "Library", "Duplicate candidates within each server (server_id, limit)", false, lib, s.libraryDuplicates},
		{"GET", "/api/v1/library/watch", "Library", "Most, least or never watched items (kind, type, min_age_days, from, to, server_id, sort=plays|watched|last_played|completion|title, or size|added|title for never, with _asc or _desc; limit)", false, plays, s.libraryWatch},
		{"GET", "/api/v1/library/cold", "Library", "Present items with no play for N days, with reclaimable storage (days, type, library_id, server_id, sort=size|added|title with _asc or _desc, limit)", false, plays, s.libraryCold},
		{"GET", "/api/v1/library/cold/export", "Library", "Cold content as CSV (days, type, library_id, server_id)", false, plays, s.libraryColdExport},
		{"GET", "/api/v1/library/stats", "Library", "Per library: plays, watch time, completion, most watched item, never watched and cold content (days, from, to, server_id)", false, plays, s.libraryStats},
		{"GET", "/api/v1/library/popular", "Library", "Genres or actors by plays (kind=genre|actor, from, to, server_id, limit)", false, plays, s.libraryPopular},
		{"GET", "/api/v1/library/transcoding", "Library", "Transcoding frequency per item and per format (from, to, server_id, limit)", false, plays, s.libraryTranscoding},
		{"GET", "/api/v1/library/recommendations", "Library", "Format recommendations for items usually transcoded; advice only (from, to, server_id, min_plays, limit)", false, plays, s.libraryRecommendations},
		{"PATCH", "/api/v1/library/sync/{id}", "Library", "Turn a server's library sync on or off ({enabled})", false, P(auth.PermServersManage), s.librarySetSync},
		{"POST", "/api/v1/library/sync/{id}/run", "Library", "Start a library sync of a server now", false, P(auth.PermServersManage), s.libraryRunSync},
	}
}

func (s *Server) libraryService() (*library.Service, error) {
	if s.Library == nil {
		return nil, notFound("Library tracking is not available.")
	}
	return s.Library, nil
}

// libraryFilter is the caller's server scope, narrowed by server_id, with
// the play range of statsFilter.
func libraryFilter(r *http.Request, withRange bool) (library.Filter, error) {
	f := library.Filter{Scope: principal(r).ServerScope}
	if withRange {
		sf, err := statsFilter(r)
		if err != nil {
			return f, err
		}
		f.ServerID, f.From, f.To = sf.ServerID, sf.From, sf.To
		return f, nil
	}
	if v := r.URL.Query().Get("server_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			return f, badRequest("invalid server_id")
		}
		f.ServerID = n
	}
	return f, nil
}

func libraryErr(err error) error {
	if errors.Is(err, library.ErrBadRequest) {
		return badRequest(strings.TrimPrefix(err.Error(), "bad request: "))
	}
	return err
}

func (s *Server) libraryStatus(w http.ResponseWriter, r *http.Request) error {
	svc, err := s.libraryService()
	if err != nil {
		return err
	}
	f, err := libraryFilter(r, false)
	if err != nil {
		return err
	}
	list, err := svc.Status(r.Context(), f)
	if err != nil {
		return err
	}
	var interval int64
	if d := svc.Interval(); d > 0 {
		interval = d.Milliseconds()
	}
	return ok(w, map[string]any{"servers": list, "interval_ms": interval})
}

func (s *Server) libraryOverview(w http.ResponseWriter, r *http.Request) error {
	svc, err := s.libraryService()
	if err != nil {
		return err
	}
	f, err := libraryFilter(r, false)
	if err != nil {
		return err
	}
	o, err := svc.Overview(r.Context(), f, clampInt(r.URL.Query().Get("months"), 24, 1, 120))
	if err != nil {
		return libraryErr(err)
	}
	return ok(w, o)
}

func (s *Server) libraryItems(w http.ResponseWriter, r *http.Request) error {
	svc, err := s.libraryService()
	if err != nil {
		return err
	}
	f, err := libraryFilter(r, false)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	iq := library.ItemQuery{LibraryID: q.Get("library_id"), Type: q.Get("type"), Q: q.Get("q"), Removed: q.Get("removed") == "true",
		Sort: q.Get("sort"), Limit: clampInt(q.Get("limit"), 50, 1, 200), Offset: clampInt(q.Get("offset"), 0, 0, 1_000_000)}
	if len(iq.Q) > 200 || len(iq.LibraryID) > 200 {
		return badRequest("query too long")
	}
	items, total, err := svc.Items(r.Context(), f, iq)
	if err != nil {
		return libraryErr(err)
	}
	return ok(w, map[string]any{"items": items, "total": total})
}

func (s *Server) libraryChanges(w http.ResponseWriter, r *http.Request) error {
	svc, err := s.libraryService()
	if err != nil {
		return err
	}
	f, err := libraryFilter(r, false)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	var before int64
	if v := q.Get("before"); v != "" {
		if before, err = strconv.ParseInt(v, 10, 64); err != nil || before < 0 {
			return badRequest("invalid before")
		}
	}
	list, err := svc.Changes(r.Context(), f, q.Get("kind"), before, clampInt(q.Get("limit"), 50, 1, 200))
	if err != nil {
		return libraryErr(err)
	}
	return ok(w, list)
}

func (s *Server) libraryDuplicates(w http.ResponseWriter, r *http.Request) error {
	svc, err := s.libraryService()
	if err != nil {
		return err
	}
	f, err := libraryFilter(r, false)
	if err != nil {
		return err
	}
	d, err := svc.Duplicates(r.Context(), f, clampInt(r.URL.Query().Get("limit"), 100, 1, 200))
	if err != nil {
		return libraryErr(err)
	}
	return ok(w, d)
}

func (s *Server) libraryWatch(w http.ResponseWriter, r *http.Request) error {
	svc, err := s.libraryService()
	if err != nil {
		return err
	}
	f, err := libraryFilter(r, true)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	res, err := svc.Watch(r.Context(), f, library.WatchQuery{Kind: q.Get("kind"), Type: q.Get("type"),
		MinAgeDays: clampInt(q.Get("min_age_days"), 30, 0, 3650), Sort: q.Get("sort"), Limit: clampInt(q.Get("limit"), 25, 1, 100)})
	if err != nil {
		return libraryErr(err)
	}
	return ok(w, res)
}

func (s *Server) libraryPopular(w http.ResponseWriter, r *http.Request) error {
	svc, err := s.libraryService()
	if err != nil {
		return err
	}
	f, err := libraryFilter(r, true)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	res, err := svc.Popular(r.Context(), f, q.Get("kind"), clampInt(q.Get("limit"), 20, 1, 100))
	if err != nil {
		return libraryErr(err)
	}
	return ok(w, res)
}

func (s *Server) libraryTranscoding(w http.ResponseWriter, r *http.Request) error {
	svc, err := s.libraryService()
	if err != nil {
		return err
	}
	f, err := libraryFilter(r, true)
	if err != nil {
		return err
	}
	res, err := svc.Transcoding(r.Context(), f, clampInt(r.URL.Query().Get("limit"), 25, 1, 100))
	if err != nil {
		return libraryErr(err)
	}
	return ok(w, res)
}

func (s *Server) libraryRecommendations(w http.ResponseWriter, r *http.Request) error {
	svc, err := s.libraryService()
	if err != nil {
		return err
	}
	f, err := libraryFilter(r, true)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	res, err := svc.Recommendations(r.Context(), f, clampInt(q.Get("min_plays"), 3, 1, 1000), clampInt(q.Get("limit"), 25, 1, 100))
	if err != nil {
		return libraryErr(err)
	}
	return ok(w, res)
}

func (s *Server) librarySetSync(w http.ResponseWriter, r *http.Request) error {
	svc, err := s.libraryService()
	if err != nil {
		return err
	}
	sv, err := s.scopedServer(r)
	if err != nil {
		return err
	}
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Enabled == nil {
		return badRequest("enabled is required")
	}
	if err := svc.SetEnabled(r.Context(), sv.ID, *in.Enabled); err != nil {
		return err
	}
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "library.sync_changed", sv.Name, map[string]any{"server_id": sv.ID, "enabled": *in.Enabled})
	list, err := svc.Status(r.Context(), library.Filter{ServerID: sv.ID})
	if err != nil || len(list) == 0 {
		return err
	}
	return ok(w, list[0])
}

func (s *Server) libraryRunSync(w http.ResponseWriter, r *http.Request) error {
	svc, err := s.libraryService()
	if err != nil {
		return err
	}
	sv, err := s.scopedServer(r)
	if err != nil {
		return err
	}
	list, err := svc.Status(r.Context(), library.Filter{ServerID: sv.ID})
	if err != nil {
		return err
	}
	if len(list) == 0 || !list[0].Supported {
		reason := "This server cannot list library items."
		if len(list) > 0 && list[0].Reason != "" {
			reason = list[0].Reason
		}
		return &apiError{Status: http.StatusConflict, Code: "unsupported", Message: reason}
	}
	if !list[0].Sync.Enabled {
		return &apiError{Status: http.StatusConflict, Code: "disabled", Message: "Library sync is turned off for this server."}
	}
	svc.RunNow(sv.ID)
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "library.sync_started", sv.Name, map[string]any{"server_id": sv.ID})
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "queued_at": time.Now().UnixMilli()})
	return nil
}
