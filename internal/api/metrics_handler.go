package api

import (
	"bytes"
	"net/http"
	"strconv"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/metrics"
	"github.com/TaakoOfficial/waywatch/internal/promtext"
)

// metricsEndpoint serves GET /metrics in the Prometheus text format.
//
//   - Disabled (the default): 404, as if the endpoint did not exist.
//   - Enabled: a bearer API token (or a signed-in session) holding
//     metrics.view is required, unless the administrator explicitly allowed
//     unauthenticated scraping.
func (s *Server) metricsEndpoint(w http.ResponseWriter, r *http.Request) {
	if s.Metrics == nil {
		http.NotFound(w, r)
		return
	}
	st, err := s.Metrics.Settings(r.Context())
	if err != nil {
		s.Log.Error("metrics settings", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !st.Enabled {
		http.NotFound(w, r)
		return
	}
	if allowed, retry := s.metricsLimiter.allow(s.clientIP(r)); !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(int(retry.Seconds())+1))
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	if !st.AllowUnauthenticated {
		p, err := s.authenticate(r)
		if err != nil || p.MFAPending {
			w.Header().Set("WWW-Authenticate", `Bearer realm="waywatch"`)
			http.Error(w, "unauthorized: send an API token with the metrics.view permission as a bearer token", http.StatusUnauthorized)
			return
		}
		if !p.Can(auth.PermMetricsView) {
			http.Error(w, "forbidden: the token lacks the metrics.view permission", http.StatusForbidden)
			return
		}
		// The exposition covers every server; it cannot be narrowed to a scope.
		if p.ServerScope != nil {
			http.Error(w, "forbidden: accounts restricted to specific servers cannot scrape metrics for every server", http.StatusForbidden)
			return
		}
	}
	var buf bytes.Buffer
	if err := s.Metrics.Write(r.Context(), &buf); err != nil {
		s.Log.Error("metrics", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", promtext.ContentType)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(buf.Bytes())
}

// metricsSettingsBody is the settings resource.
type metricsSettingsBody struct {
	Enabled              bool   `json:"enabled"`
	AllowUnauthenticated bool   `json:"allow_unauthenticated"`
	Path                 string `json:"path"`
}

func (s *Server) getMetricsSettings(w http.ResponseWriter, r *http.Request) error {
	st, err := s.Metrics.Settings(r.Context())
	if err != nil {
		return err
	}
	return ok(w, metricsSettingsBody{Enabled: st.Enabled, AllowUnauthenticated: st.AllowUnauthenticated, Path: "/metrics"})
}

func (s *Server) updateMetricsSettings(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if p.ServerScope != nil {
		return forbidden("Accounts restricted to specific servers cannot change the metrics endpoint: it exposes every server.")
	}
	var in struct {
		Enabled              bool `json:"enabled"`
		AllowUnauthenticated bool `json:"allow_unauthenticated"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	st := metrics.Settings{Enabled: in.Enabled, AllowUnauthenticated: in.Enabled && in.AllowUnauthenticated}
	if err := s.Metrics.SaveSettings(r.Context(), st); err != nil {
		return err
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "settings.metrics.updated", "metrics",
		map[string]any{"enabled": st.Enabled, "allow_unauthenticated": st.AllowUnauthenticated})
	return ok(w, metricsSettingsBody{Enabled: st.Enabled, AllowUnauthenticated: st.AllowUnauthenticated, Path: "/metrics"})
}
