package api

import (
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/incidents"
)

func (s *Server) incidentsRoutes() []route {
	return []route{
		{"GET", "/api/v1/incidents", "Incidents", "Incidents, newest first (status=open|resolved, server_id, from, to, before, limit)", false, P(auth.PermIncidentsView), s.listIncidents},
		{"POST", "/api/v1/incidents", "Incidents", "Open a manual incident", false, P(auth.PermIncidentsManage), s.createIncident},
		{"GET", "/api/v1/incidents/{id}", "Incidents", "One incident with its timeline and evidence", false, P(auth.PermIncidentsView), s.getIncident},
		{"PATCH", "/api/v1/incidents/{id}", "Incidents", "Change title, severity, affected servers or public visibility", false, P(auth.PermIncidentsManage), s.updateIncident},
		{"DELETE", "/api/v1/incidents/{id}", "Incidents", "Delete an incident and its timeline (?confirm=true)", false, P(auth.PermIncidentsManage), s.deleteIncident},
		{"POST", "/api/v1/incidents/{id}/updates", "Incidents", "Add a timeline update; resolve=true resolves, reopen=true reopens", false, P(auth.PermIncidentsManage), s.addIncidentUpdate},
		{"GET", "/api/v1/uptime", "Incidents", "Availability per server for 24h, 7d, 30d and 90d plus daily bars (days=1-90), measured from the Waywatch host", false, P(auth.PermIncidentsView), s.listUptime},
		{"GET", "/api/v1/maintenance", "Incidents", "Maintenance windows (scope=upcoming for active and scheduled, or all; limit)", false, P(auth.PermIncidentsView), s.listMaintenance},
		{"POST", "/api/v1/maintenance", "Incidents", "Schedule a maintenance window (server_ids null = every server)", false, P(auth.PermIncidentsManage), s.createMaintenance},
		{"PATCH", "/api/v1/maintenance/{id}", "Incidents", "Replace a maintenance window", false, P(auth.PermIncidentsManage), s.updateMaintenance},
		{"DELETE", "/api/v1/maintenance/{id}", "Incidents", "Delete a maintenance window (?confirm=true)", false, P(auth.PermIncidentsManage), s.deleteMaintenance},
		{"GET", "/api/v1/status-page", "Incidents", "Public status page configuration", false, P(auth.PermSettingsManage), s.getStatusPage},
		{"PATCH", "/api/v1/status-page", "Incidents", "Replace the public status page configuration", false, P(auth.PermSettingsManage), s.saveStatusPage},
		{"GET", "/api/v1/public/status", "Incidents", "Public status document (only when the status page is enabled; never contains users, addresses or internal details)", true, nil, s.publicStatus},
	}
}

var errIncidentsOff = &apiError{Status: http.StatusServiceUnavailable, Code: "unavailable", Message: "Incident tracking is not running."}

// publicStatusLimiter bounds unauthenticated status requests per client IP.
// Responses are cached for 30 seconds, so this only stops abuse.
var publicStatusLimiter = newRateLimiter(120, time.Minute)

func incidentErr(err error, what string) error {
	var ve *incidents.ValidationError
	switch {
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, incidents.ErrNotFound):
		return notFound(what + " not found.")
	}
	return err
}

// Server-scoped accounts see incidents without servers and incidents that
// touch one of their servers. They may only manage incidents and windows
// whose servers all lie within their scope; global ones need an unscoped
// account.
func scopeSees(p *auth.Principal, ids []int64) bool {
	if p.ServerScope == nil || len(ids) == 0 {
		return true
	}
	return slices.ContainsFunc(ids, p.CanServer)
}

func scopeManages(p *auth.Principal, ids []int64) bool {
	if p.ServerScope == nil {
		return true
	}
	if len(ids) == 0 {
		return false
	}
	for _, id := range ids {
		if !p.CanServer(id) {
			return false
		}
	}
	return true
}

var errScopeManage = forbidden("Accounts restricted to specific servers can only manage incidents and maintenance of those servers.")

func (s *Server) visibleIncident(r *http.Request) (*incidents.Incident, error) {
	if s.Incidents == nil {
		return nil, errIncidentsOff
	}
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	inc, err := s.Incidents.Store.Get(r.Context(), id, time.Now().UnixMilli())
	if err == nil && !scopeSees(principal(r), inc.ServerIDs) {
		err = incidents.ErrNotFound
	}
	if err != nil {
		return nil, incidentErr(err, "Incident")
	}
	return inc, nil
}

func (s *Server) listIncidents(w http.ResponseWriter, r *http.Request) error {
	if s.Incidents == nil {
		return errIncidentsOff
	}
	q := r.URL.Query()
	status := q.Get("status")
	if status != "" && status != incidents.StatusOpen && status != incidents.StatusResolved {
		return badRequest("status must be open or resolved")
	}
	p := principal(r)
	f := incidents.Filter{Status: status, ServerID: queryInt(r, "server_id"), Scope: p.ServerScope,
		From: queryInt(r, "from"), To: queryInt(r, "to"), Before: queryInt(r, "before"),
		Limit: clampInt(q.Get("limit"), 50, 1, 200)}
	if f.ServerID > 0 && !p.CanServer(f.ServerID) {
		return notFound("Server not found.")
	}
	list, err := s.Incidents.Store.List(r.Context(), f, time.Now().UnixMilli())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"incidents": list})
}

func (s *Server) getIncident(w http.ResponseWriter, r *http.Request) error {
	inc, err := s.visibleIncident(r)
	if err != nil {
		return err
	}
	return ok(w, inc)
}

func (s *Server) createIncident(w http.ResponseWriter, r *http.Request) error {
	if s.Incidents == nil {
		return errIncidentsOff
	}
	p := principal(r)
	var in incidents.CreateInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if !scopeManages(p, in.ServerIDs) {
		return errScopeManage
	}
	inc, err := s.Incidents.CreateManual(r.Context(), in, p.Username)
	if err != nil {
		return incidentErr(err, "Server")
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "incident.created", inc.Title,
		map[string]any{"incident_id": inc.ID, "severity": inc.Severity, "server_ids": inc.ServerIDs, "public": inc.Public})
	writeJSON(w, http.StatusCreated, inc)
	return nil
}

func (s *Server) updateIncident(w http.ResponseWriter, r *http.Request) error {
	cur, err := s.visibleIncident(r)
	if err != nil {
		return err
	}
	p := principal(r)
	if !scopeManages(p, cur.ServerIDs) {
		return errScopeManage
	}
	var in incidents.Patch
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.ServerIDs != nil && !scopeManages(p, *in.ServerIDs) {
		return errScopeManage
	}
	inc, err := s.Incidents.UpdateIncident(r.Context(), cur.ID, in)
	if err != nil {
		return incidentErr(err, "Incident")
	}
	details := map[string]any{"incident_id": inc.ID}
	if in.Public != nil {
		details["public"] = *in.Public
	}
	if in.ServerIDs != nil {
		details["server_ids"] = inc.ServerIDs
	}
	if in.Severity != nil {
		details["severity"] = inc.Severity
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "incident.updated", inc.Title, details)
	return ok(w, inc)
}

func (s *Server) deleteIncident(w http.ResponseWriter, r *http.Request) error {
	cur, err := s.visibleIncident(r)
	if err != nil {
		return err
	}
	p := principal(r)
	if !scopeManages(p, cur.ServerIDs) {
		return errScopeManage
	}
	if r.URL.Query().Get("confirm") != "true" {
		return badRequest("Deleting an incident removes its timeline and evidence. Repeat the request with ?confirm=true.")
	}
	if err := s.Incidents.DeleteIncident(r.Context(), cur.ID); err != nil {
		return incidentErr(err, "Incident")
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "incident.deleted", cur.Title, map[string]any{"incident_id": cur.ID, "origin": cur.Origin})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) addIncidentUpdate(w http.ResponseWriter, r *http.Request) error {
	cur, err := s.visibleIncident(r)
	if err != nil {
		return err
	}
	p := principal(r)
	if !scopeManages(p, cur.ServerIDs) {
		return errScopeManage
	}
	var in incidents.NoteInput
	if err := decode(r, &in); err != nil {
		return err
	}
	inc, err := s.Incidents.AddNote(r.Context(), cur.ID, in, p.Username)
	if err != nil {
		return incidentErr(err, "Incident")
	}
	action := "incident.note"
	switch {
	case in.Resolve:
		action = "incident.resolved"
	case in.Reopen:
		action = "incident.reopened"
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), action, inc.Title, map[string]any{"incident_id": inc.ID, "public": in.Public})
	return ok(w, inc)
}

// ---------------------------------------------------------------- uptime

func (s *Server) listUptime(w http.ResponseWriter, r *http.Request) error {
	if s.Incidents == nil {
		return errIncidentsOff
	}
	p := principal(r)
	days := clampInt(r.URL.Query().Get("days"), 90, 1, 90)
	list, err := s.Servers.List(r.Context())
	if err != nil {
		return err
	}
	type openIncident struct {
		ID        int64  `json:"id"`
		Title     string `json:"title"`
		Severity  string `json:"severity"`
		StartedAt int64  `json:"started_at"`
	}
	type serverUptime struct {
		ServerID int64             `json:"server_id"`
		Name     string            `json:"name"`
		Enabled  bool              `json:"enabled"`
		Status   string            `json:"status"`
		Uptime   *incidents.Uptime `json:"uptime"`
		Open     *openIncident     `json:"open_incident"`
	}
	open, err := s.Incidents.Store.List(r.Context(), incidents.Filter{Status: incidents.StatusOpen, Scope: p.ServerScope, Limit: 200}, time.Now().UnixMilli())
	if err != nil {
		return err
	}
	out := []serverUptime{}
	for _, sv := range list {
		if !p.CanServer(sv.ID) {
			continue
		}
		u, err := s.Incidents.ServerUptime(r.Context(), sv.ID, days)
		if err != nil {
			return err
		}
		row := serverUptime{ServerID: sv.ID, Name: sv.Name, Enabled: sv.Enabled, Status: sv.Status, Uptime: u}
		for _, inc := range open {
			if slices.Contains(inc.ServerIDs, sv.ID) {
				row.Open = &openIncident{ID: inc.ID, Title: inc.Title, Severity: inc.Severity, StartedAt: inc.StartedAt}
				break
			}
		}
		out = append(out, row)
	}
	return ok(w, map[string]any{"servers": out, "days": days, "observed_from": "Waywatch host",
		"definition": "Share of monitored time the server answered Waywatch's polls. Each poll counts until the next one (at most 5 minutes); longer gaps are no data, and maintenance windows are excluded."})
}

// ---------------------------------------------------------------- maintenance

func (s *Server) listMaintenance(w http.ResponseWriter, r *http.Request) error {
	if s.Incidents == nil {
		return errIncidentsOff
	}
	p := principal(r)
	now := time.Now()
	since := int64(0)
	switch r.URL.Query().Get("scope") {
	case "", "upcoming":
		since = now.UnixMilli()
	case "all":
	default:
		return badRequest("scope must be upcoming or all")
	}
	list, err := s.Incidents.Store.Windows(r.Context(), since, clampInt(r.URL.Query().Get("limit"), 100, 1, 500), now.UnixMilli())
	if err != nil {
		return err
	}
	out := list[:0]
	for _, mw := range list {
		if mw.ServerIDs == nil || scopeSees(p, mw.ServerIDs) {
			out = append(out, mw)
		}
	}
	return ok(w, map[string]any{"windows": out})
}

func (s *Server) visibleWindow(r *http.Request) (*incidents.Window, error) {
	if s.Incidents == nil {
		return nil, errIncidentsOff
	}
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	mw, err := s.Incidents.Store.Window(r.Context(), id, time.Now().UnixMilli())
	if err == nil && mw.ServerIDs != nil && !scopeSees(principal(r), mw.ServerIDs) {
		err = incidents.ErrNotFound
	}
	if err != nil {
		return nil, incidentErr(err, "Maintenance window")
	}
	return mw, nil
}

func windowManageable(p *auth.Principal, ids *[]int64) bool {
	if p.ServerScope == nil {
		return true
	}
	return ids != nil && scopeManages(p, *ids)
}

func (s *Server) createMaintenance(w http.ResponseWriter, r *http.Request) error {
	if s.Incidents == nil {
		return errIncidentsOff
	}
	p := principal(r)
	var in incidents.WindowInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if !windowManageable(p, in.ServerIDs) {
		return errScopeManage
	}
	mw, err := s.Incidents.CreateWindow(r.Context(), in, p.Username)
	if err != nil {
		return incidentErr(err, "Server")
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "maintenance.created", mw.Title,
		map[string]any{"window_id": mw.ID, "starts_at": mw.StartsAt, "ends_at": mw.EndsAt, "server_ids": mw.ServerIDs})
	writeJSON(w, http.StatusCreated, mw)
	return nil
}

func (s *Server) updateMaintenance(w http.ResponseWriter, r *http.Request) error {
	cur, err := s.visibleWindow(r)
	if err != nil {
		return err
	}
	p := principal(r)
	var in incidents.WindowInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if !windowManageable(p, &cur.ServerIDs) || !windowManageable(p, in.ServerIDs) {
		return errScopeManage
	}
	mw, err := s.Incidents.UpdateWindow(r.Context(), cur.ID, in)
	if err != nil {
		return incidentErr(err, "Maintenance window")
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "maintenance.updated", mw.Title,
		map[string]any{"window_id": mw.ID, "starts_at": mw.StartsAt, "ends_at": mw.EndsAt, "server_ids": mw.ServerIDs})
	return ok(w, mw)
}

func (s *Server) deleteMaintenance(w http.ResponseWriter, r *http.Request) error {
	cur, err := s.visibleWindow(r)
	if err != nil {
		return err
	}
	p := principal(r)
	if !windowManageable(p, &cur.ServerIDs) {
		return errScopeManage
	}
	if r.URL.Query().Get("confirm") != "true" {
		return badRequest("Repeat the request with ?confirm=true to delete this maintenance window.")
	}
	if err := s.Incidents.DeleteWindow(r.Context(), cur.ID); err != nil {
		return incidentErr(err, "Maintenance window")
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "maintenance.deleted", cur.Title, map[string]any{"window_id": cur.ID})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// ---------------------------------------------------------------- status page

func (s *Server) getStatusPage(w http.ResponseWriter, r *http.Request) error {
	if s.Incidents == nil {
		return errIncidentsOff
	}
	cfg, err := s.Incidents.StatusPageConfig(r.Context())
	if err != nil {
		return err
	}
	return ok(w, cfg)
}

func (s *Server) saveStatusPage(w http.ResponseWriter, r *http.Request) error {
	if s.Incidents == nil {
		return errIncidentsOff
	}
	p := principal(r)
	if p.ServerScope != nil {
		return forbidden("Accounts restricted to specific servers cannot change the public status page.")
	}
	var in incidents.StatusPageConfig
	if err := decode(r, &in); err != nil {
		return err
	}
	cfg, err := s.Incidents.SaveStatusPageConfig(r.Context(), in)
	if err != nil {
		return incidentErr(err, "Server")
	}
	ids := make([]int64, len(cfg.Components))
	for i, c := range cfg.Components {
		ids[i] = c.ServerID
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "status_page.updated", "status page",
		map[string]any{"enabled": cfg.Enabled, "server_ids": ids, "publish_automatic": cfg.PublishAutomatic})
	return ok(w, cfg)
}

func (s *Server) publicStatus(w http.ResponseWriter, r *http.Request) error {
	if allowed, retry := publicStatusLimiter.allow(s.clientIP(r)); !allowed {
		tooMany(w, retry)
		return nil
	}
	if s.Incidents == nil {
		return notFound("There is no public status page.")
	}
	doc, err := s.Incidents.PublicStatus(r.Context())
	if errors.Is(err, incidents.ErrStatusPageDisabled) {
		return notFound("There is no public status page.")
	}
	if err != nil {
		return err
	}
	return ok(w, doc)
}
