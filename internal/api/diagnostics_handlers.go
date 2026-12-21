package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/diagnostics"
)

func (s *Server) diagnosticsRoutes() []route {
	return append([]route{
		{"GET", "/api/v1/diagnostics/overview", "Diagnostics", "Playback findings for a range (from, to in Unix ms, at most 90 days; server_id). Each finding carries evidence and a confidence class", false, P(auth.PermDiagnosticsRun, auth.PermHistoryView), s.diagOverview},
		{"GET", "/api/v1/diagnostics/transcode-insights", "Diagnostics", "Ranked causes of transcoding for a range (from, to in Unix ms, at most 90 days; server_id): share over time, reasons in words, causes by client, conversion kind and source format, recommendations phrased as likely with their evidence counts, and a what-if for the top cause", false, P(auth.PermDiagnosticsRun, auth.PermHistoryView), s.diagTranscodeInsights},
		{"GET", "/api/v1/diagnostics/plays/{id}", "Diagnostics", "Findings and a correlated timeline (play events, Waywatch's polls, incidents, maintenance) for one play", false, P(auth.PermDiagnosticsRun, auth.PermHistoryView), s.diagPlay},
		{"GET", "/api/v1/diagnostics/limits", "Diagnostics", "Default and maximum limits for endpoint tests", false, P(auth.PermDiagnosticsRun), s.diagLimits},
		{"GET", "/api/v1/diagnostics/endpoints", "Diagnostics", "Configured test endpoints with their latest result (server_id)", false, P(auth.PermDiagnosticsRun), s.diagListEndpoints},
		{"POST", "/api/v1/diagnostics/endpoints", "Diagnostics", "Add a test endpoint. Private and loopback targets are only reachable when the caller also holds servers.manage", false, P(auth.PermDiagnosticsRun), s.diagCreateEndpoint},
		{"PATCH", "/api/v1/diagnostics/endpoints/{id}", "Diagnostics", "Replace a test endpoint", false, P(auth.PermDiagnosticsRun), s.diagUpdateEndpoint},
		{"DELETE", "/api/v1/diagnostics/endpoints/{id}", "Diagnostics", "Delete a test endpoint and its results (?confirm=true)", false, P(auth.PermDiagnosticsRun), s.diagDeleteEndpoint},
		{"POST", "/api/v1/diagnostics/endpoints/{id}/run", "Diagnostics", "Run a bounded test now (DNS, TCP, TLS, TTFB, headers, range, throughput) from the Waywatch host", false, P(auth.PermDiagnosticsRun), s.diagRunEndpoint},
		{"GET", "/api/v1/diagnostics/endpoints/{id}/results", "Diagnostics", "Stored results for an endpoint, newest first (limit)", false, P(auth.PermDiagnosticsRun), s.diagEndpointResults},
	}, s.comparisonRoutes()...)
}

var errDiagnosticsOff = &apiError{Status: http.StatusServiceUnavailable, Code: "unavailable", Message: "Diagnostics are not running."}

// diagErr maps diagnostics errors to API errors.
func diagErr(err error, what string) error {
	var ve *diagnostics.ValidationError
	switch {
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, diagnostics.ErrNotFound):
		return notFound(what + " not found.")
	case errors.Is(err, diagnostics.ErrBusy):
		return &apiError{Status: http.StatusConflict, Code: "busy", Message: "Another test is running. Try again when it finishes."}
	case errors.Is(err, diagnostics.ErrTooSoon):
		return &apiError{Status: http.StatusTooManyRequests, Code: "rate_limited", Message: "This endpoint was tested moments ago. Wait a little before testing it again."}
	}
	return err
}

// rangeParams reads from/to (Unix ms) with a default of the last `def` and a
// maximum span of `max`.
func rangeParams(r *http.Request, def, max time.Duration) (int64, int64, error) {
	q := r.URL.Query()
	to := time.Now().UnixMilli()
	if v := q.Get("to"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			return 0, 0, badRequest("invalid to")
		}
		to = n
	}
	from := to - def.Milliseconds()
	if v := q.Get("from"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			return 0, 0, badRequest("invalid from")
		}
		from = n
	}
	if from >= to {
		return 0, 0, badRequest("from must be before to")
	}
	if to-from > max.Milliseconds() {
		return 0, 0, badRequest("the range may span at most " + strconv.Itoa(int(max.Hours()/24)) + " days")
	}
	return from, to, nil
}

func (s *Server) diagOverview(w http.ResponseWriter, r *http.Request) error {
	if s.Diagnostics == nil {
		return errDiagnosticsOff
	}
	from, to, err := rangeParams(r, 7*24*time.Hour, 90*24*time.Hour)
	if err != nil {
		return err
	}
	p := principal(r)
	serverID := queryInt(r, "server_id")
	if serverID > 0 && !p.CanServer(serverID) {
		return notFound("Server not found.")
	}
	ov, err := s.Diagnostics.Overview(r.Context(), diagnostics.OverviewFilter{From: from, To: to, ServerID: serverID, Scope: p.ServerScope})
	if err != nil {
		return err
	}
	return ok(w, ov)
}

func (s *Server) diagPlay(w http.ResponseWriter, r *http.Request) error {
	if s.Diagnostics == nil {
		return errDiagnosticsOff
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	d, err := s.Diagnostics.DiagnosePlay(r.Context(), id, principal(r).ServerScope)
	if err != nil {
		return diagErr(err, "Play")
	}
	return ok(w, d)
}

func (s *Server) diagLimits(w http.ResponseWriter, r *http.Request) error {
	return ok(w, map[string]any{
		"default": diagnostics.DefaultLimits,
		"maximum": diagnostics.HardLimits,
		"kinds":   diagnostics.EndpointKinds,
		// Whether this caller's endpoints may target private or loopback
		// addresses (requires servers.manage).
		"private_targets_allowed": principal(r).Can(auth.PermServersManage),
		"observed_from":           "Waywatch host",
	})
}

// scopedEndpoint loads an endpoint the caller may see.
func (s *Server) scopedEndpoint(r *http.Request) (*diagnostics.Endpoint, error) {
	if s.Diagnostics == nil {
		return nil, errDiagnosticsOff
	}
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	e, err := s.Diagnostics.Endpoint(r.Context(), id)
	if err == nil && !principal(r).CanServer(e.ServerID) {
		err = diagnostics.ErrNotFound
	}
	if err != nil {
		return nil, diagErr(err, "Endpoint")
	}
	return e, nil
}

func (s *Server) diagListEndpoints(w http.ResponseWriter, r *http.Request) error {
	if s.Diagnostics == nil {
		return errDiagnosticsOff
	}
	p := principal(r)
	serverID := queryInt(r, "server_id")
	if serverID > 0 && !p.CanServer(serverID) {
		return notFound("Server not found.")
	}
	list, err := s.Diagnostics.Endpoints(r.Context(), serverID, p.ServerScope)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"endpoints": list})
}

func (s *Server) diagCreateEndpoint(w http.ResponseWriter, r *http.Request) error {
	if s.Diagnostics == nil {
		return errDiagnosticsOff
	}
	p := principal(r)
	var in diagnostics.EndpointInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.ServerID <= 0 || !p.CanServer(in.ServerID) {
		return badRequest("Choose a server you can access.")
	}
	e, err := s.Diagnostics.CreateEndpoint(r.Context(), in, p.Can(auth.PermServersManage))
	if err != nil {
		return diagErr(err, "Server")
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "diagnostics.endpoint.created", e.Label,
		map[string]any{"endpoint_id": e.ID, "server_id": e.ServerID, "url": e.URL, "allow_private": e.AllowPrivate})
	writeJSON(w, http.StatusCreated, e)
	return nil
}

func (s *Server) diagUpdateEndpoint(w http.ResponseWriter, r *http.Request) error {
	e, err := s.scopedEndpoint(r)
	if err != nil {
		return err
	}
	p := principal(r)
	var in diagnostics.EndpointInput
	if err := decode(r, &in); err != nil {
		return err
	}
	in.ServerID = e.ServerID // an endpoint cannot move between servers
	// Saving re-evaluates allow_private for the current caller, so an
	// account without servers.manage cannot keep a private target reachable.
	out, err := s.Diagnostics.UpdateEndpoint(r.Context(), e.ID, in, p.Can(auth.PermServersManage))
	if err != nil {
		return diagErr(err, "Endpoint")
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "diagnostics.endpoint.updated", out.Label,
		map[string]any{"endpoint_id": out.ID, "server_id": out.ServerID, "url": out.URL, "allow_private": out.AllowPrivate})
	return ok(w, out)
}

func (s *Server) diagDeleteEndpoint(w http.ResponseWriter, r *http.Request) error {
	e, err := s.scopedEndpoint(r)
	if err != nil {
		return err
	}
	if r.URL.Query().Get("confirm") != "true" {
		return badRequest("Deleting an endpoint removes its stored results. Repeat the request with ?confirm=true.")
	}
	if err := s.Diagnostics.DeleteEndpoint(r.Context(), e.ID); err != nil {
		return diagErr(err, "Endpoint")
	}
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "diagnostics.endpoint.deleted", e.Label, map[string]any{"endpoint_id": e.ID, "server_id": e.ServerID})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) diagRunEndpoint(w http.ResponseWriter, r *http.Request) error {
	e, err := s.scopedEndpoint(r)
	if err != nil {
		return err
	}
	res, err := s.Diagnostics.RunEndpoint(r.Context(), e.ID)
	if err != nil {
		return diagErr(err, "Endpoint")
	}
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "diagnostics.endpoint.tested", e.Label,
		map[string]any{"endpoint_id": e.ID, "server_id": e.ServerID, "ok": res.OK, "bytes": res.BytesTotal})
	return ok(w, res)
}

func (s *Server) diagEndpointResults(w http.ResponseWriter, r *http.Request) error {
	e, err := s.scopedEndpoint(r)
	if err != nil {
		return err
	}
	list, err := s.Diagnostics.Results(r.Context(), e.ID, clampInt(r.URL.Query().Get("limit"), 20, 1, 50))
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"results": list})
}

func (s *Server) diagTranscodeInsights(w http.ResponseWriter, r *http.Request) error {
	if s.Diagnostics == nil {
		return errDiagnosticsOff
	}
	from, to, err := rangeParams(r, 30*24*time.Hour, 90*24*time.Hour)
	if err != nil {
		return err
	}
	p := principal(r)
	serverID := queryInt(r, "server_id")
	if serverID > 0 && !p.CanServer(serverID) {
		return notFound("Server not found.")
	}
	in, err := s.Diagnostics.Insights(r.Context(), diagnostics.InsightsFilter{From: from, To: to, ServerID: serverID, Scope: p.ServerScope})
	if err != nil {
		return err
	}
	return ok(w, in)
}
