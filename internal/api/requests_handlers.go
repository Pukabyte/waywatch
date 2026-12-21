package api

import (
	"errors"
	"net/http"
	"strconv"
	"sync"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/requests"
)

// requestRoutes serve the Requests page: recent Seerr/Jellyseerr/Overseerr
// requests joined with the tracked library and playback history
// (docs/integrations.md#requests-and-whether-they-were-watched).
func (s *Server) requestRoutes() []route {
	return []route{
		{"GET", "/api/v1/requests", "Integrations", "Recent requests from Seerr, Jellyseerr or Overseerr with who asked, when they became available and whether anyone watched them (integration_id, filter=all|unwatched|watched|waiting, unwatched_days, limit)", false,
			P(auth.PermIntegrationsView, auth.PermLibrariesView, auth.PermHistoryView), s.listRequests},
	}
}

// requestServices holds one service per server so that Seerr answers are
// cached between page loads.
var requestServices sync.Map // *Server -> *requests.Service

func (s *Server) requestService() *requests.Service {
	if v, ok := requestServices.Load(s); ok {
		return v.(*requests.Service)
	}
	v, _ := requestServices.LoadOrStore(s, requests.New(s.DB, s.Integrations))
	return v.(*requests.Service)
}

func (s *Server) listRequests(w http.ResponseWriter, r *http.Request) error {
	if s.Integrations == nil {
		return &apiError{Status: 503, Code: "unavailable", Message: "Integrations are not running."}
	}
	q := r.URL.Query()
	qq := requests.Query{Scope: principal(r).ServerScope, Filter: q.Get("filter")}
	if v := q.Get("integration_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			return badRequest("invalid integration_id")
		}
		qq.IntegrationID = n
	}
	// Unparsable or out-of-range numbers fall back to the defaults.
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 {
		qq.Limit = n
	}
	if n, err := strconv.Atoi(q.Get("unwatched_days")); err == nil && n > 0 {
		qq.UnwatchedDays = min(n, 3650)
	}
	res, err := s.requestService().List(r.Context(), qq)
	if err != nil {
		var be *requests.BadRequestError
		if errors.As(err, &be) {
			return badRequest(be.Msg)
		}
		return err
	}
	return ok(w, res)
}
