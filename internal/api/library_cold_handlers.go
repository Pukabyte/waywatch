package api

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/library"
)

// coldQuery reads the cold content parameters.
func coldQuery(r *http.Request, limit int) library.ColdQuery {
	q := r.URL.Query()
	return library.ColdQuery{Days: clampInt(q.Get("days"), 90, 1, 3650), Type: q.Get("type"), LibraryID: q.Get("library_id"), Sort: q.Get("sort"), Limit: limit}
}

func (s *Server) libraryCold(w http.ResponseWriter, r *http.Request) error {
	svc, err := s.libraryService()
	if err != nil {
		return err
	}
	f, err := libraryFilter(r, false)
	if err != nil {
		return err
	}
	cq := coldQuery(r, clampInt(r.URL.Query().Get("limit"), 50, 1, 200))
	if len(cq.LibraryID) > 200 {
		return badRequest("query too long")
	}
	res, err := svc.Cold(r.Context(), f, cq)
	if err != nil {
		return libraryErr(err)
	}
	return ok(w, res)
}

// libraryColdExport streams every cold item as CSV. Sizes the server did not
// report are left empty, never zero.
func (s *Server) libraryColdExport(w http.ResponseWriter, r *http.Request) error {
	svc, err := s.libraryService()
	if err != nil {
		return err
	}
	f, err := libraryFilter(r, false)
	if err != nil {
		return err
	}
	cq := coldQuery(r, 0)
	if len(cq.LibraryID) > 200 {
		return badRequest("query too long")
	}
	res, err := svc.Cold(r.Context(), f, cq)
	if err != nil {
		return libraryErr(err)
	}
	p := principal(r)
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "library.cold_exported", "csv", map[string]any{"query": r.URL.RawQuery, "items": len(res.Items)})
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="waywatch-cold-content-`+time.Now().UTC().Format("20060102-150405")+`.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"server", "library", "type", "title", "series", "season", "episode", "year", "added_at_utc", "size_bytes",
		"plays", "watched_s", "last_played_utc", "completion_pct", "resolution", "video_codec", "container"})
	for _, it := range res.Items {
		_ = cw.Write([]string{csvSafe(it.ServerName), csvSafe(it.LibraryName), csvSafe(it.Type), csvSafe(it.Title), csvSafe(it.ParentTitle),
			optInt(it.SeasonNumber), optInt(it.EpisodeNumber), optInt(it.Year), isoMS(it.AddedAt), optInt(it.SizeBytes),
			fmt.Sprint(it.Plays), fmt.Sprint(it.WatchedMS / 1000), isoMS(it.LastPlayedAt), optFloat(it.Completion),
			csvSafe(it.Resolution), csvSafe(it.VideoCodec), csvSafe(it.Container)})
	}
	cw.Flush()
	return nil
}

func (s *Server) libraryStats(w http.ResponseWriter, r *http.Request) error {
	svc, err := s.libraryService()
	if err != nil {
		return err
	}
	f, err := libraryFilter(r, true)
	if err != nil {
		return err
	}
	res, err := svc.LibraryStats(r.Context(), f, clampInt(r.URL.Query().Get("days"), 90, 1, 3650))
	if err != nil {
		return libraryErr(err)
	}
	return ok(w, res)
}
