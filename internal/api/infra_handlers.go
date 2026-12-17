package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/infra"
)

// infraRoutes are the infrastructure agent and probe endpoints. Agent-facing
// routes (/api/v1/agent/...) are registered as public because they do not use
// browser sessions; agentAuthed enforces the agent credential instead.
func (s *Server) infraRoutes() []route {
	m := P(auth.PermInfraManage)
	return []route{
		{"GET", "/api/v1/agents", "Infrastructure", "List monitoring agents with status, version and capabilities", false, m, s.listAgents},
		{"GET", "/api/v1/agents/metrics-catalog", "Infrastructure", "Metric names, units and groups agents can report", false, m, s.agentMetricCatalog},
		{"GET", "/api/v1/agents/enrollments", "Infrastructure", "Enrollment tokens created in the last 7 days (secrets are never returned)", false, m, s.listEnrollments},
		{"POST", "/api/v1/agents/enrollments", "Infrastructure", "Create a single-use, expiring enrollment token (shown once)", false, m, s.createEnrollment},
		{"DELETE", "/api/v1/agents/enrollments/{id}", "Infrastructure", "Delete an enrollment token", false, m, s.deleteEnrollment},
		{"GET", "/api/v1/agents/{id}", "Infrastructure", "One agent with its latest sample, linked server name and the servers it can be linked to", false, m, s.getAgent},
		{"PATCH", "/api/v1/agents/{id}", "Infrastructure", "Rename an agent, set its location label, roles, report interval or linked media server (server_id, null to unlink)", false, m, s.updateAgent},
		{"POST", "/api/v1/agents/{id}/revoke", "Infrastructure", "Revoke an agent's credential (body: confirm=true); data is kept", false, m, s.revokeAgent},
		{"DELETE", "/api/v1/agents/{id}", "Infrastructure", "Delete an agent with its metrics and probe results (?confirm=<agent name>)", false, m, s.deleteAgent},
		{"GET", "/api/v1/agents/{id}/metrics", "Infrastructure", "Metric series (metric=name, repeatable; from, to in Unix ms); resolution is chosen from the range", false, m, s.agentMetrics},

		{"GET", "/api/v1/probes/kinds", "Infrastructure", "Probe check kinds, targets and limits; unsupported kinds carry a reason", false, m, s.probeKinds},
		{"GET", "/api/v1/probes", "Infrastructure", "Probe checks with overall and per-location status", false, m, s.listProbes},
		{"POST", "/api/v1/probes", "Infrastructure", "Create a probe check", false, m, s.createProbe},
		{"GET", "/api/v1/probes/{id}", "Infrastructure", "One probe check with per-location status", false, m, s.getProbe},
		{"PATCH", "/api/v1/probes/{id}", "Infrastructure", "Replace a probe check's settings", false, m, s.updateProbe},
		{"DELETE", "/api/v1/probes/{id}", "Infrastructure", "Delete a probe check and its results", false, m, s.deleteProbe},
		{"GET", "/api/v1/probes/{id}/results", "Infrastructure", "Probe results, newest first (agent_id, from, to, limit)", false, m, s.probeResults},

		{"POST", "/api/v1/agent/enroll", "Agent", "Agent: exchange an enrollment token for a credential (rate limited per IP)", true, nil, s.agentEnroll},
		{"POST", "/api/v1/agent/report", "Agent", "Agent: heartbeat, capabilities and metric samples. Requires Authorization: Bearer wwa_...", true, nil, s.agentAuthed(s.agentReport)},
		{"GET", "/api/v1/agent/probes", "Agent", "Agent: probe checks assigned to this agent. Requires Authorization: Bearer wwa_...", true, nil, s.agentAuthed(s.agentProbes)},
		{"POST", "/api/v1/agent/probe-results", "Agent", "Agent: results of assigned probe checks. Requires Authorization: Bearer wwa_...", true, nil, s.agentAuthed(s.agentProbeResults)},
	}
}

// infraErr maps infrastructure errors to API errors.
func infraErr(err error) error {
	var ve *infra.ValidationError
	switch {
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, infra.ErrNotFound):
		return notFound("Not found.")
	case errors.Is(err, infra.ErrRole):
		return forbidden("This agent is not enabled for that role.")
	}
	return err
}

// infraRequireGlobal refuses server-scoped accounts: agents and probes are
// global infrastructure.
func infraRequireGlobal(p *auth.Principal) error {
	if p.ServerScope != nil {
		return forbidden("Accounts restricted to specific servers cannot change infrastructure settings.")
	}
	return nil
}

func infraQueryInt(r *http.Request, name string) int64 {
	v, _ := strconv.ParseInt(r.URL.Query().Get(name), 10, 64)
	return v
}

// ---------------------------------------------------------------- agents

func (s *Server) listAgents(w http.ResponseWriter, r *http.Request) error {
	list, err := s.Infra.ListAgents(r.Context())
	if err != nil {
		return err
	}
	type withLatest struct {
		infra.Agent
		LatestAt int64               `json:"latest_at"`
		Latest   []infra.LatestValue `json:"latest"`
	}
	out := make([]withLatest, 0, len(list))
	for _, a := range list {
		at, vals, err := s.Infra.Latest(r.Context(), a.ID)
		if err != nil {
			return err
		}
		out = append(out, withLatest{Agent: a, LatestAt: at, Latest: vals})
	}
	return ok(w, map[string]any{"agents": out})
}

func (s *Server) agentMetricCatalog(w http.ResponseWriter, r *http.Request) error {
	return ok(w, map[string]any{"metrics": agentproto.Catalog})
}

func (s *Server) getAgent(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	a, err := s.Infra.GetAgent(r.Context(), id)
	if err != nil {
		return infraErr(err)
	}
	at, vals, err := s.Infra.Latest(r.Context(), id)
	if err != nil {
		return infraErr(err)
	}
	// The media servers the agent can be linked to (for notification and
	// rule routing), with the linked server's name.
	names, servers, err := s.probeServerNames(r)
	if err != nil {
		return err
	}
	linked := ""
	if a.ServerID != nil {
		linked = names[*a.ServerID]
	}
	return ok(w, map[string]any{"agent": a, "latest_at": at, "latest": vals, "servers": servers, "server_name": linked})
}

func (s *Server) updateAgent(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := infraRequireGlobal(p); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in infra.AgentUpdate
	if err := decode(r, &in); err != nil {
		return err
	}
	a, err := s.Infra.UpdateAgent(r.Context(), id, in)
	if err != nil {
		return infraErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "infra.agent_updated", a.Name, map[string]any{"agent_id": id, "location": a.Location, "roles": a.Roles, "server_id": a.ServerID})
	return ok(w, a)
}

func (s *Server) revokeAgent(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := infraRequireGlobal(p); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var body struct {
		Confirm bool `json:"confirm"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if !body.Confirm {
		return badRequest("Revoking stops the agent from reporting immediately. Send confirm=true to proceed.")
	}
	a, err := s.Infra.RevokeAgent(r.Context(), id)
	if err != nil {
		return infraErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "infra.agent_revoked", a.Name, map[string]any{"agent_id": id})
	return ok(w, a)
}

func (s *Server) deleteAgent(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := infraRequireGlobal(p); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	a, err := s.Infra.GetAgent(r.Context(), id)
	if err != nil {
		return infraErr(err)
	}
	if r.URL.Query().Get("confirm") != a.Name {
		return badRequest("Deleting an agent also deletes its metrics and probe results. Repeat the agent name in ?confirm= to proceed.")
	}
	if err := s.Infra.DeleteAgent(r.Context(), id); err != nil {
		return infraErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "infra.agent_deleted", a.Name, map[string]any{"agent_id": id})
	return ok(w, map[string]bool{"ok": true})
}

func (s *Server) agentMetrics(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	q := r.URL.Query()
	var metrics []string
	for _, m := range q["metric"] {
		for _, x := range strings.Split(m, ",") {
			if x = strings.TrimSpace(x); x != "" {
				metrics = append(metrics, x)
			}
		}
	}
	if len(metrics) > 40 {
		return badRequest("at most 40 metrics per request")
	}
	res, err := s.Infra.QuerySeries(r.Context(), id, metrics, infraQueryInt(r, "from"), infraQueryInt(r, "to"))
	if err != nil {
		return infraErr(err)
	}
	return ok(w, res)
}

// ---------------------------------------------------------------- enrollment

func (s *Server) listEnrollments(w http.ResponseWriter, r *http.Request) error {
	list, err := s.Infra.ListEnrollments(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"enrollments": list})
}

func (s *Server) createEnrollment(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := infraRequireGlobal(p); err != nil {
		return err
	}
	if p.ViaToken {
		return forbidden("API tokens cannot create agent enrollment tokens.")
	}
	var in infra.EnrollmentInput
	if err := decode(r, &in); err != nil {
		return err
	}
	raw, e, err := s.Infra.CreateEnrollment(r.Context(), p.AccountID, in)
	if err != nil {
		return infraErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "infra.enrollment_created", e.Name, map[string]any{"enrollment_id": e.ID, "roles": e.Roles, "expires_at": e.ExpiresAt})
	writeJSON(w, http.StatusCreated, map[string]any{
		"token":      raw,
		"enrollment": e,
		"server_url": strings.TrimRight(s.Config.BaseURL, "/"),
		"note":       "Copy this token now. It will not be shown again. It can be used once.",
	})
	return nil
}

func (s *Server) deleteEnrollment(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := infraRequireGlobal(p); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := s.Infra.DeleteEnrollment(r.Context(), id); err != nil {
		return infraErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "infra.enrollment_deleted", "", map[string]any{"enrollment_id": id})
	return ok(w, map[string]bool{"ok": true})
}

// ---------------------------------------------------------------- probes

func (s *Server) probeKinds(w http.ResponseWriter, r *http.Request) error {
	return ok(w, map[string]any{"kinds": infra.ProbeKindList()})
}

type probeView struct {
	infra.ProbeCheck
	ServerName string               `json:"server_name"`
	Status     string               `json:"status"`
	Regions    []infra.RegionStatus `json:"regions"`
}

func (s *Server) probeServerNames(r *http.Request) (map[int64]string, []map[string]any, error) {
	p := principal(r)
	rows, err := s.DB.R.QueryContext(r.Context(), `SELECT id, name FROM servers ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	names := map[int64]string{}
	list := []map[string]any{}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, nil, err
		}
		if p.CanServer(id) {
			names[id] = name
			list = append(list, map[string]any{"id": id, "name": name})
		}
	}
	return names, list, rows.Err()
}

func (s *Server) probeViews(r *http.Request, checks []infra.ProbeCheck) ([]probeView, []map[string]any, error) {
	statuses, err := s.Infra.CheckStatuses(r.Context(), checks)
	if err != nil {
		return nil, nil, err
	}
	names, servers, err := s.probeServerNames(r)
	if err != nil {
		return nil, nil, err
	}
	out := make([]probeView, 0, len(checks))
	for _, c := range checks {
		v := probeView{ProbeCheck: c, Status: statuses[c.ID].Status, Regions: statuses[c.ID].Regions}
		if c.ServerID != nil {
			v.ServerName = names[*c.ServerID]
		}
		out = append(out, v)
	}
	return out, servers, nil
}

// probeVisible hides checks tied to a media server outside the caller's
// scope; checks without a server are global infrastructure.
func probeVisible(p *auth.Principal, c infra.ProbeCheck) bool {
	return c.ServerID == nil || p.CanServer(*c.ServerID)
}

// visibleProbe loads the {id} check if the caller may see it.
func (s *Server) visibleProbe(r *http.Request) (infra.ProbeCheck, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return infra.ProbeCheck{}, err
	}
	c, err := s.Infra.GetCheck(r.Context(), id)
	if err == nil && !probeVisible(principal(r), c) {
		err = infra.ErrNotFound
	}
	if err != nil {
		return infra.ProbeCheck{}, infraErr(err)
	}
	return c, nil
}

func (s *Server) listProbes(w http.ResponseWriter, r *http.Request) error {
	all, err := s.Infra.ListChecks(r.Context())
	if err != nil {
		return err
	}
	p := principal(r)
	checks := make([]infra.ProbeCheck, 0, len(all))
	for _, c := range all {
		if probeVisible(p, c) {
			checks = append(checks, c)
		}
	}
	views, servers, err := s.probeViews(r, checks)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"checks": views, "servers": servers})
}

func (s *Server) getProbe(w http.ResponseWriter, r *http.Request) error {
	c, err := s.visibleProbe(r)
	if err != nil {
		return err
	}
	views, _, err := s.probeViews(r, []infra.ProbeCheck{c})
	if err != nil {
		return err
	}
	return ok(w, views[0])
}

func (s *Server) createProbe(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := infraRequireGlobal(p); err != nil {
		return err
	}
	var in infra.ProbeCheckInput
	if err := decode(r, &in); err != nil {
		return err
	}
	c, err := s.Infra.CreateCheck(r.Context(), in)
	if err != nil {
		return infraErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "infra.probe_created", c.Name, map[string]any{"probe_id": c.ID, "kind": c.Kind, "target": c.Target})
	writeJSON(w, http.StatusCreated, c)
	return nil
}

func (s *Server) updateProbe(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := infraRequireGlobal(p); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in infra.ProbeCheckInput
	if err := decode(r, &in); err != nil {
		return err
	}
	c, err := s.Infra.UpdateCheck(r.Context(), id, in)
	if err != nil {
		return infraErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "infra.probe_updated", c.Name, map[string]any{"probe_id": c.ID, "kind": c.Kind, "target": c.Target})
	return ok(w, c)
}

func (s *Server) deleteProbe(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := infraRequireGlobal(p); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	c, err := s.Infra.GetCheck(r.Context(), id)
	if err != nil {
		return infraErr(err)
	}
	if err := s.Infra.DeleteCheck(r.Context(), id); err != nil {
		return infraErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "infra.probe_deleted", c.Name, map[string]any{"probe_id": id})
	return ok(w, map[string]bool{"ok": true})
}

func (s *Server) probeResults(w http.ResponseWriter, r *http.Request) error {
	c, err := s.visibleProbe(r)
	if err != nil {
		return err
	}
	list, err := s.Infra.ListResults(r.Context(), c.ID, infraQueryInt(r, "agent_id"), infraQueryInt(r, "from"), infraQueryInt(r, "to"), int(infraQueryInt(r, "limit")))
	if err != nil {
		return infraErr(err)
	}
	return ok(w, map[string]any{"results": list})
}

// ---------------------------------------------------------------- agent-facing

type agentHandler func(w http.ResponseWriter, r *http.Request, a *infra.AgentIdentity) error

// agentAuthed authenticates an agent credential (never a session or a user
// API token), applies per-IP failure and per-agent request limits, and
// records the agent as seen.
func (s *Server) agentAuthed(h agentHandler) handlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		ip := s.clientIP(r)
		if s.Infra.AuthFailuresExceeded(ip) {
			tooMany(w, time.Minute)
			return nil
		}
		tok, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		a, err := s.Infra.Authenticate(r.Context(), strings.TrimSpace(tok))
		if !found || errors.Is(err, infra.ErrUnauthorized) {
			s.Infra.AllowAuthFailure(ip)
			writeError(w, http.StatusUnauthorized, "agent_unauthorized", "Agent credential is missing, invalid or revoked.",
				"Enroll the agent again with a new enrollment token.")
			return nil
		}
		if err != nil {
			return err
		}
		if allowed, retry := s.Infra.AllowAgent(a.ID); !allowed {
			tooMany(w, retry)
			return nil
		}
		return h(w, r, a)
	}
}

// agentDecode reads a JSON body of at most limit bytes. Unknown fields are
// tolerated so newer agents keep working with older servers.
func agentDecode(w http.ResponseWriter, r *http.Request, limit int64, v any) error {
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "application/json") {
		return &apiError{Status: 415, Code: "unsupported_media_type", Message: "Content-Type must be application/json."}
	}
	body := http.MaxBytesReader(w, r.Body, limit)
	if err := json.NewDecoder(body).Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return &apiError{Status: http.StatusRequestEntityTooLarge, Code: "too_large", Message: "Request body is too large."}
		}
		return badRequest("Invalid JSON body.")
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 1))
	return nil
}

func (s *Server) agentEnroll(w http.ResponseWriter, r *http.Request) error {
	ip := s.clientIP(r)
	if allowed, retry := s.Infra.AllowEnroll(ip); !allowed {
		tooMany(w, retry)
		return nil
	}
	var req agentproto.EnrollRequest
	if err := agentDecode(w, r, agentproto.MaxEnrollBytes, &req); err != nil {
		return err
	}
	resp, err := s.Infra.Enroll(r.Context(), req, ip)
	if errors.Is(err, infra.ErrTokenInvalid) {
		writeError(w, http.StatusUnauthorized, "enrollment_invalid", "The enrollment token is invalid, expired or already used.",
			"Create a new enrollment token on the Infrastructure page.")
		return nil
	}
	if err != nil {
		return err
	}
	s.Log.Info("agent enrolled", "agent_id", resp.AgentID, "name", resp.Name, "ip", ip)
	auth.Audit(r.Context(), s.DB, nil, ip, "infra.agent_enrolled", resp.Name, map[string]any{"agent_id": resp.AgentID, "roles": resp.Roles})
	writeJSON(w, http.StatusCreated, resp)
	return nil
}

func (s *Server) agentReport(w http.ResponseWriter, r *http.Request, a *infra.AgentIdentity) error {
	var rep agentproto.Report
	if err := agentDecode(w, r, agentproto.MaxReportBytes, &rep); err != nil {
		return err
	}
	resp, err := s.Infra.IngestReport(r.Context(), a, rep, s.clientIP(r))
	if err != nil {
		return infraErr(err)
	}
	return ok(w, resp)
}

func (s *Server) agentProbes(w http.ResponseWriter, r *http.Request, a *infra.AgentIdentity) error {
	if err := s.Infra.Touch(r.Context(), a, s.clientIP(r)); err != nil {
		return err
	}
	as, err := s.Infra.Assignments(r.Context(), a)
	if err != nil {
		return err
	}
	return ok(w, as)
}

func (s *Server) agentProbeResults(w http.ResponseWriter, r *http.Request, a *infra.AgentIdentity) error {
	var body agentproto.ProbeResults
	if err := agentDecode(w, r, agentproto.MaxProbeResultsBytes, &body); err != nil {
		return err
	}
	resp, err := s.Infra.IngestResults(r.Context(), a, body.Results, s.clientIP(r))
	if err != nil {
		return infraErr(err)
	}
	return ok(w, resp)
}
