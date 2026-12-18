package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/diagnostics"
)

// Endpoint groups and comparisons (CDN, origin, proxy side by side). Every
// route needs diagnostics.run and is limited to the caller's servers.
// Attaching remote probe checks to a group, and seeing their results in a
// comparison, also needs infrastructure.manage, like the probe pages.
func (s *Server) comparisonRoutes() []route {
	d := P(auth.PermDiagnosticsRun)
	return []route{
		{"GET", "/api/v1/diagnostics/groups", "Diagnostics", "Endpoint groups with their latest comparison and the group limits (server_id)", false, d, s.listGroups},
		{"POST", "/api/v1/diagnostics/groups", "Diagnostics", "Create an endpoint group: 2 to 6 endpoints of one server, optional probe checks linked to it (needs infrastructure.manage) and an optional schedule (schedule_minutes 0 or 30-1440)", false, d, s.createGroup},
		{"PATCH", "/api/v1/diagnostics/groups/{id}", "Diagnostics", "Replace an endpoint group", false, d, s.updateGroup},
		{"DELETE", "/api/v1/diagnostics/groups/{id}", "Diagnostics", "Delete an endpoint group and its comparisons (?confirm=true); the endpoints stay", false, d, s.deleteGroup},
		{"POST", "/api/v1/diagnostics/groups/{id}/compare", "Diagnostics", "Test every endpoint of the group now, one after another, from the Waywatch host, and store the comparison", false, d, s.compareGroup},
		{"GET", "/api/v1/diagnostics/groups/{id}/comparisons", "Diagnostics", "Stored comparisons of a group, newest first, with headline numbers (limit, before)", false, d, s.listComparisons},
		{"GET", "/api/v1/diagnostics/groups/{id}/trend", "Diagnostics", "Per-endpoint history of a group's comparisons (from, to in Unix ms, at most 90 days)", false, d, s.groupTrend},
		{"GET", "/api/v1/diagnostics/comparisons/{id}", "Diagnostics", "One stored comparison with every endpoint's full result and the regional probe rows", false, d, s.getComparison},
		{"GET", "/api/v1/diagnostics/probe-options", "Diagnostics", "Probe checks linked to a server that can be attached to its endpoint groups (server_id; needs infrastructure.manage, otherwise empty)", false, d, s.probeOptions},
	}
}

// scopedGroup loads the {id} group if the caller may see its server.
func (s *Server) scopedGroup(r *http.Request) (*diagnostics.Group, error) {
	if s.Diagnostics == nil {
		return nil, errDiagnosticsOff
	}
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	g, err := s.Diagnostics.Group(r.Context(), id)
	if err == nil && !principal(r).CanServer(g.ServerID) {
		err = diagnostics.ErrNotFound
	}
	if err != nil {
		return nil, diagErr(err, "Endpoint group")
	}
	return g, nil
}

func (s *Server) listGroups(w http.ResponseWriter, r *http.Request) error {
	if s.Diagnostics == nil {
		return errDiagnosticsOff
	}
	p := principal(r)
	serverID := queryInt(r, "server_id")
	if serverID > 0 && !p.CanServer(serverID) {
		return notFound("Server not found.")
	}
	list, err := s.Diagnostics.Groups(r.Context(), serverID, p.ServerScope)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{
		"groups":              list,
		"limits":              s.Diagnostics.GroupLimitsInfo(),
		"metrics":             diagnostics.CDNMetrics,
		"probes_allowed":      p.Can(auth.PermInfraManage) && s.Infra != nil,
		"observed_from":       diagnostics.ObservedFrom,
		"regional_probe_note": "Remote probe results measure the probe agent's network at its location, not a viewer's.",
	})
}

// checkProbeChange refuses changes of the attached probe checks by callers
// who cannot manage infrastructure.
func checkProbeChange(p *auth.Principal, old, next []int64) error {
	if p.Can(auth.PermInfraManage) {
		return nil
	}
	a, b := slices.Clone(old), slices.Clone(next)
	slices.Sort(a)
	slices.Sort(b)
	if slices.Equal(a, b) || (len(a) == 0 && len(b) == 0) {
		return nil
	}
	return forbidden("Attaching remote probe checks needs the infrastructure.manage permission.")
}

func auditGroup(g *diagnostics.Group) map[string]any {
	return map[string]any{"group_id": g.ID, "server_id": g.ServerID, "endpoint_ids": g.EndpointIDs,
		"probe_check_ids": g.ProbeCheckIDs, "schedule_minutes": g.ScheduleMinutes}
}

func (s *Server) createGroup(w http.ResponseWriter, r *http.Request) error {
	if s.Diagnostics == nil {
		return errDiagnosticsOff
	}
	p := principal(r)
	var in diagnostics.GroupInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.ServerID <= 0 || !p.CanServer(in.ServerID) {
		return badRequest("Choose a server you can access.")
	}
	if err := checkProbeChange(p, nil, in.ProbeCheckIDs); err != nil {
		return err
	}
	g, err := s.Diagnostics.CreateGroup(r.Context(), in)
	if err != nil {
		return diagErr(err, "Server")
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "diagnostics.group.created", g.Name, auditGroup(g))
	writeJSON(w, http.StatusCreated, g)
	return nil
}

func (s *Server) updateGroup(w http.ResponseWriter, r *http.Request) error {
	g, err := s.scopedGroup(r)
	if err != nil {
		return err
	}
	p := principal(r)
	var in diagnostics.GroupInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := checkProbeChange(p, g.ProbeCheckIDs, in.ProbeCheckIDs); err != nil {
		return err
	}
	out, err := s.Diagnostics.UpdateGroup(r.Context(), g.ID, in)
	if err != nil {
		return diagErr(err, "Endpoint group")
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "diagnostics.group.updated", out.Name, auditGroup(out))
	return ok(w, out)
}

func (s *Server) deleteGroup(w http.ResponseWriter, r *http.Request) error {
	g, err := s.scopedGroup(r)
	if err != nil {
		return err
	}
	if r.URL.Query().Get("confirm") != "true" {
		return badRequest("Deleting an endpoint group removes its stored comparisons. Repeat the request with ?confirm=true.")
	}
	if err := s.Diagnostics.DeleteGroup(r.Context(), g.ID); err != nil {
		return diagErr(err, "Endpoint group")
	}
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "diagnostics.group.deleted", g.Name, map[string]any{"group_id": g.ID, "server_id": g.ServerID})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// redactRegional removes probe results the caller may not see.
func redactRegional(p *auth.Principal, c *diagnostics.Comparison) {
	if !p.Can(auth.PermInfraManage) && len(c.Regional) > 0 {
		c.Regional, c.RegionalHidden = []diagnostics.RegionalRow{}, true
	}
}

func (s *Server) compareGroup(w http.ResponseWriter, r *http.Request) error {
	g, err := s.scopedGroup(r)
	if err != nil {
		return err
	}
	c, err := s.Diagnostics.RunComparison(r.Context(), g.ID, diagnostics.SourceManual)
	if err != nil {
		switch {
		case errors.Is(err, diagnostics.ErrTooSoon):
			w.Header().Set("Retry-After", strconv.Itoa(s.Diagnostics.GroupLimitsInfo().CompareCooldownSeconds))
			return &apiError{Status: http.StatusTooManyRequests, Code: "rate_limited", Message: "This group was compared moments ago. Wait a little before comparing it again."}
		case errors.Is(err, diagnostics.ErrBusy):
			return &apiError{Status: http.StatusConflict, Code: "busy", Message: "This group or one of its endpoints is being tested, or both test slots are in use. Try again when it finishes."}
		}
		return diagErr(err, "Endpoint group")
	}
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "diagnostics.group.compared", g.Name,
		map[string]any{"group_id": g.ID, "server_id": g.ServerID, "comparison_id": c.ID, "bytes": c.BytesTotal})
	redactRegional(principal(r), c)
	return ok(w, c)
}

func (s *Server) listComparisons(w http.ResponseWriter, r *http.Request) error {
	g, err := s.scopedGroup(r)
	if err != nil {
		return err
	}
	list, err := s.Diagnostics.Comparisons(r.Context(), g.ID, clampInt(r.URL.Query().Get("limit"), 20, 1, 100), queryInt(r, "before"))
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"comparisons": list})
}

func (s *Server) groupTrend(w http.ResponseWriter, r *http.Request) error {
	g, err := s.scopedGroup(r)
	if err != nil {
		return err
	}
	from, to, err := rangeParams(r, 7*24*time.Hour, 90*24*time.Hour)
	if err != nil {
		return err
	}
	series, err := s.Diagnostics.Trend(r.Context(), g.ID, from, to)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"from": from, "to": to, "series": series, "observed_from": diagnostics.ObservedFrom})
}

func (s *Server) getComparison(w http.ResponseWriter, r *http.Request) error {
	if s.Diagnostics == nil {
		return errDiagnosticsOff
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	c, err := s.Diagnostics.GetComparison(r.Context(), id)
	p := principal(r)
	if err == nil && !p.CanServer(c.ServerID) {
		err = diagnostics.ErrNotFound
	}
	if err != nil {
		return diagErr(err, "Comparison")
	}
	redactRegional(p, c)
	return ok(w, c)
}

func (s *Server) probeOptions(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	serverID := queryInt(r, "server_id")
	if serverID <= 0 || !p.CanServer(serverID) {
		return notFound("Server not found.")
	}
	out := []map[string]any{}
	if s.Infra != nil && p.Can(auth.PermInfraManage) {
		checks, err := s.Infra.ListChecks(r.Context())
		if err != nil {
			return err
		}
		for _, c := range checks {
			if c.ServerID != nil && *c.ServerID == serverID {
				out = append(out, map[string]any{"id": c.ID, "name": c.Name, "kind": c.Kind, "target": c.Target, "enabled": c.Enabled})
			}
		}
	}
	return ok(w, map[string]any{"checks": out})
}
