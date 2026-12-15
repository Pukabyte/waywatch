package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/integrations"
)

// integrationRoutes are the external integration and metrics settings
// endpoints. Integrations are global (not tied to a media server), so
// accounts restricted to specific servers may view them but not change them.
func (s *Server) integrationRoutes() []route {
	view, manage := P(auth.PermIntegrationsView), P(auth.PermIntegrationsManage)
	return []route{
		{"GET", "/api/v1/integrations/kinds", "Integrations", "Integration types with their settings and statistics, plus services that are not implemented and why", false, view, s.integrationKinds},
		{"GET", "/api/v1/integrations", "Integrations", "List integrations with their latest status (secrets are never returned)", false, view, s.listIntegrations},
		{"POST", "/api/v1/integrations", "Integrations", "Add an integration; it is checked right away when enabled", false, manage, s.createIntegration},
		{"POST", "/api/v1/integrations/test", "Integrations", "Check unsaved settings once without storing them (optional id reuses stored secrets)", false, manage, s.testIntegration},
		{"GET", "/api/v1/integrations/{id}", "Integrations", "Get an integration", false, view, s.getIntegration},
		{"PATCH", "/api/v1/integrations/{id}", "Integrations", "Replace an integration's settings; empty secret fields keep the stored value", false, manage, s.updateIntegration},
		{"DELETE", "/api/v1/integrations/{id}", "Integrations", "Delete an integration", false, manage, s.deleteIntegration},
		{"POST", "/api/v1/integrations/{id}/check", "Integrations", "Check an integration now", false, manage, s.checkIntegration},

		{"GET", "/api/v1/settings/metrics", "Settings", "Prometheus endpoint settings", false, P(auth.PermSettingsManage), s.getMetricsSettings},
		{"PATCH", "/api/v1/settings/metrics", "Settings", "Enable or disable the Prometheus endpoint and unauthenticated scraping", false, P(auth.PermSettingsManage), s.updateMetricsSettings},
	}
}

// integrationErr maps integration errors to API errors.
func integrationErr(err error) error {
	var ve *integrations.ValidationError
	switch {
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, integrations.ErrNotFound):
		return notFound("Integration not found.")
	}
	return err
}

func requireGlobalIntegrations(p *auth.Principal) error {
	if p.ServerScope != nil {
		return forbidden("Accounts restricted to specific servers cannot change integrations.")
	}
	return nil
}

// notImplemented lists services from the product plan without an
// integration, with the reason (see docs/integrations.md).
var notImplemented = []integrations.NotImplemented{
	{Name: "Prometheus", Reason: "Waywatch is a Prometheus target rather than a Prometheus client: enable the /metrics endpoint under Settings > Metrics and add it to your scrape configuration."},
	{Name: "Grafana", Reason: "Grafana reads Waywatch's metrics through Prometheus. An example dashboard that uses only Waywatch's metrics ships in docs/grafana-dashboard.json."},
	{Name: "S3-compatible storage", Reason: "The S3 API offers no cheap health or usage signal: HeadBucket only answers reachable or not (with no reason), and bucket size needs a full object listing or a provider-specific service. Not worth the configuration burden for a media server monitor."},
	{Name: "Cloudflare zones and analytics", Reason: "Only Cloudflare Tunnel health is implemented. A zone's status almost never changes, and traffic analytics are outside what Waywatch monitors."},
}

func (s *Server) integrationKinds(w http.ResponseWriter, r *http.Request) error {
	return ok(w, map[string]any{
		"kinds":           integrations.Definitions(),
		"stats":           integrations.Stats(),
		"not_implemented": notImplemented,
	})
}

func (s *Server) listIntegrations(w http.ResponseWriter, r *http.Request) error {
	list, err := s.Integrations.Store().List(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"integrations": list})
}

func (s *Server) getIntegration(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	it, err := s.Integrations.Store().Get(r.Context(), id)
	if err != nil {
		return integrationErr(err)
	}
	return ok(w, it)
}

func (s *Server) createIntegration(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := requireGlobalIntegrations(p); err != nil {
		return err
	}
	var in integrations.Input
	if err := decode(r, &in); err != nil {
		return err
	}
	id, err := s.Integrations.Store().Create(r.Context(), in)
	if err != nil {
		return integrationErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "integration.created", in.Name, map[string]any{"integration_id": id, "kind": in.Kind})
	s.Integrations.Reload(r.Context(), id)
	it, err := s.Integrations.Store().Get(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, it)
	return nil
}

func (s *Server) updateIntegration(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := requireGlobalIntegrations(p); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in integrations.Input
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.Integrations.Store().Update(r.Context(), id, in); err != nil {
		return integrationErr(err)
	}
	changed := []string{}
	for k, v := range in.Secrets {
		if v != "" {
			changed = append(changed, k)
		}
	}
	slices.Sort(changed)
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "integration.updated", in.Name,
		map[string]any{"integration_id": id, "secret_fields_changed": changed, "secret_fields_cleared": in.ClearSecrets})
	s.Integrations.Reload(r.Context(), id)
	it, err := s.Integrations.Store().Get(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, it)
}

func (s *Server) deleteIntegration(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := requireGlobalIntegrations(p); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	it, err := s.Integrations.Store().Get(r.Context(), id)
	if err != nil {
		return integrationErr(err)
	}
	if err := s.Integrations.Delete(r.Context(), id); err != nil {
		return integrationErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "integration.deleted", it.Name, map[string]any{"integration_id": id, "kind": it.Kind})
	return ok(w, map[string]bool{"ok": true})
}

// integrationTestInput is a test request: integration settings plus an optional id
// whose stored secrets fill in secret fields left empty.
type integrationTestInput struct {
	ID int64 `json:"id"`
	integrations.Input
}

// integrationTestResult is the outcome of a connection test.
type integrationTestResult struct {
	OK         bool                 `json:"ok"`
	DurationMS int64                `json:"duration_ms"`
	Result     *integrations.Result `json:"result,omitempty"`
	Error      string               `json:"error,omitempty"`
}

func (s *Server) integrationLimited(w http.ResponseWriter, p *auth.Principal) bool {
	if allowed, retry := s.integrationLimiter.allow(strconv.FormatInt(p.AccountID, 10)); !allowed {
		tooMany(w, retry)
		return true
	}
	return false
}

func (s *Server) testIntegration(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := requireGlobalIntegrations(p); err != nil {
		return err
	}
	var in integrationTestInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if s.integrationLimited(w, p) {
		return nil
	}
	res, dur, err := s.Integrations.Test(r.Context(), in.ID, in.Input)
	out := integrationTestResult{DurationMS: dur.Milliseconds()}
	switch {
	case err == nil:
		out.OK, out.Result = true, res
	case integrations.IsCheckFailure(err):
		out.Error = integrations.Message(err)
	default:
		return integrationErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "integration.tested", in.Name, map[string]any{"integration_id": in.ID, "kind": in.Kind, "ok": out.OK})
	return ok(w, out)
}

func (s *Server) checkIntegration(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := requireGlobalIntegrations(p); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if s.integrationLimited(w, p) {
		return nil
	}
	it, err := s.Integrations.CheckNow(r.Context(), id)
	if err != nil {
		return integrationErr(err)
	}
	return ok(w, it)
}
