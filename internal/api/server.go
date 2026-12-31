// Package api serves the Waywatch REST API (/api/v1), the Server-Sent Events
// stream and the embedded web UI.
package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/analytics"
	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/backup"
	"github.com/TaakoOfficial/waywatch/internal/badges"
	"github.com/TaakoOfficial/waywatch/internal/config"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/diagnostics"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/geo"
	"github.com/TaakoOfficial/waywatch/internal/imports"
	"github.com/TaakoOfficial/waywatch/internal/incidents"
	"github.com/TaakoOfficial/waywatch/internal/infra"
	"github.com/TaakoOfficial/waywatch/internal/integrations"
	"github.com/TaakoOfficial/waywatch/internal/library"
	"github.com/TaakoOfficial/waywatch/internal/metrics"
	"github.com/TaakoOfficial/waywatch/internal/notify"
	"github.com/TaakoOfficial/waywatch/internal/privacy"
	"github.com/TaakoOfficial/waywatch/internal/reports"
	"github.com/TaakoOfficial/waywatch/internal/retention"
	"github.com/TaakoOfficial/waywatch/internal/rules"
	"github.com/TaakoOfficial/waywatch/internal/servers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
	"github.com/TaakoOfficial/waywatch/internal/shortplays"
	"github.com/TaakoOfficial/waywatch/internal/web"
)

// Deps are the services the API needs.
type Deps struct {
	Config    *config.Config
	DB        *database.DB
	Auth      *auth.Service
	Analytics *analytics.Service
	Backups   *backup.Manager
	Servers   *servers.Store
	Tracker   *sessions.Tracker
	Hub       *events.Hub
	Notify    *notify.Service
	Privacy   *privacy.Service   // created from DB when nil
	Geo       *geo.Service       // offline geolocation; created from DB when nil (off until configured)
	Retention *retention.Manager // created from DB when nil
	Reports   *reports.Service
	Rules     *rules.Engine    // automated rules; nil disables the /rules endpoints
	Imports   *imports.Service // historical data import; nil disables the endpoints
	Infra     *infra.Service   // infrastructure agents and probes
	Library   *library.Service // per-item library tracking; nil disables the /library endpoints
	Log       *slog.Logger
	Version   string
	UI        http.Handler // embedded frontend; may be nil
	StartedAt time.Time
	Badges    *badges.Service // created from DB when nil
	// ShortPlays is the minimum watch time of a play; created from DB when nil.
	ShortPlays *shortplays.Service

	// Integrations runs external integration checks; Metrics renders /metrics.
	Integrations *integrations.Manager
	Metrics      *metrics.Collector
	// Incidents and Diagnostics may be nil in tests that do not use them.
	Incidents   *incidents.Service
	Diagnostics *diagnostics.Service
}

// Server is the HTTP handler.
type Server struct {
	artwork artwork
	badges  *badges.Service
	Deps
	mux          *http.ServeMux
	loginLimiter *rateLimiter
	oidc         *auth.OIDC // nil when single sign-on is off
	// notifyTestLimiter bounds test messages per channel.
	notifyTestLimiter *rateLimiter
	cop               *http.CrossOriginProtection

	// integrationLimiter bounds integration tests and manual checks per
	// account; metricsLimiter bounds scrapes per client IP.
	integrationLimiter, metricsLimiter *rateLimiter
}

// New builds the handler with every route registered.
func New(d Deps) *Server {
	if d.Privacy == nil {
		d.Privacy = privacy.New(d.DB)
	}
	if d.Geo == nil {
		d.Geo = geo.New(d.DB, d.Privacy)
	}
	if d.Retention == nil {
		d.Retention = retention.NewManager(d.DB, d.Log)
	}
	if d.ShortPlays == nil {
		d.ShortPlays = shortplays.New(d.DB, d.Log)
	}
	if d.Badges == nil {
		d.Badges = badges.New(d.DB, nil)
	}
	s := &Server{Deps: d, badges: d.Badges, mux: http.NewServeMux(), oidc: newOIDC(d), loginLimiter: newRateLimiter(10, time.Minute),
		notifyTestLimiter: newRateLimiter(6, time.Minute), cop: http.NewCrossOriginProtection(),
		integrationLimiter: newRateLimiter(30, time.Minute), metricsLimiter: newRateLimiter(120, time.Minute)}
	if d.Config.BaseURL != "" {
		_ = s.cop.AddTrustedOrigin(strings.TrimRight(d.Config.BaseURL, "/"))
	}
	s.routes()
	return s
}

const sessionCookie = "waywatch_session"

type ctxKey int

const principalKey ctxKey = 1

// principal returns the authenticated caller, or nil.
func principal(r *http.Request) *auth.Principal {
	p, _ := r.Context().Value(principalKey).(*auth.Principal)
	return p
}

// ServeHTTP applies global middleware.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rec := &statusRecorder{ResponseWriter: w, status: 200}
	// Answers under /auth/ hold the CSRF token; compressing secrets can leak them.
	rec.gzip = !strings.HasPrefix(r.URL.Path, "/api/v1/auth/") && web.AcceptsGzip(r.Header.Get("Accept-Encoding"))
	defer func() {
		if v := recover(); v != nil {
			s.Log.Error("panic serving request", "path", r.URL.Path, "panic", v, "stack", string(debug.Stack()))
			if !rec.wrote {
				writeError(rec, http.StatusInternalServerError, "internal", "Internal server error.", "")
			}
		}
		if strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/v1/stream" {
			s.Log.Debug("request", "method", r.Method, "path", r.URL.Path, "status", rec.status, "ms", time.Since(start).Milliseconds())
		}
	}()
	securityHeaders(rec.Header())
	s.mux.ServeHTTP(rec, r)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
	gzip   bool // JSON answers may be compressed
}

func (r *statusRecorder) WriteHeader(code int) {
	if !r.wrote {
		r.status = code
		r.wrote = true
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	r.wrote = true
	return r.ResponseWriter.Write(b)
}

// Flush supports SSE through the recorder.
func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func securityHeaders(h http.Header) {
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), interest-cohort=()")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
}

// ---------------------------------------------------------------- route helpers

type handlerFunc func(w http.ResponseWriter, r *http.Request) error

// public wraps a handler that needs no authentication.
func (s *Server) public(h handlerFunc) http.Handler {
	return s.cop.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.run(w, r, h)
	}))
}

// authed wraps a handler that requires all of perms (none = any signed-in user).
func (s *Server) authed(h handlerFunc, perms ...auth.Permission) http.Handler {
	return s.cop.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := s.authenticate(r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "Sign in to continue.", "")
			return
		}
		if p.MFAPending {
			writeError(w, http.StatusUnauthorized, "mfa_required", "Two-factor verification required.", "")
			return
		}
		// Cookie-authenticated state changes must carry the CSRF token.
		if !p.ViaToken && !safeMethod(r.Method) {
			if r.Header.Get("X-CSRF-Token") == "" || !constantEq(r.Header.Get("X-CSRF-Token"), p.CSRFToken) {
				writeError(w, http.StatusForbidden, "csrf", "Missing or invalid CSRF token. Reload the page and try again.", "")
				return
			}
		}
		for _, perm := range perms {
			if !p.Can(perm) {
				writeError(w, http.StatusForbidden, "forbidden", "You do not have permission to do this.", string(perm))
				return
			}
			if globalOnly(perm) && p.ServerScope != nil {
				writeError(w, http.StatusForbidden, "forbidden", "Accounts restricted to specific servers cannot do this: it affects every server.", string(perm))
				return
			}
		}
		r = r.WithContext(context.WithValue(r.Context(), principalKey, p))
		s.run(w, r, h)
	}))
}

func (s *Server) run(w http.ResponseWriter, r *http.Request, h handlerFunc) {
	if err := h(w, r); err != nil {
		s.handleErr(w, r, err)
	}
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

func (s *Server) authenticate(r *http.Request) (*auth.Principal, error) {
	if h := r.Header.Get("Authorization"); h != "" {
		tok, ok := strings.CutPrefix(h, "Bearer ")
		if !ok {
			return nil, auth.ErrNoSession
		}
		return s.Auth.TokenPrincipal(r.Context(), strings.TrimSpace(tok))
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil, auth.ErrNoSession
	}
	return s.Auth.SessionPrincipal(r.Context(), c.Value)
}

// ---------------------------------------------------------------- errors & JSON

// apiError is an error with an HTTP status and a user-facing message.
type apiError struct {
	Status  int
	Code    string
	Message string
	Hint    string
}

func (e *apiError) Error() string { return e.Message }

func badRequest(msg string) error { return &apiError{Status: 400, Code: "bad_request", Message: msg} }
func notFound(msg string) error   { return &apiError{Status: 404, Code: "not_found", Message: msg} }
func forbidden(msg string) error  { return &apiError{Status: 403, Code: "forbidden", Message: msg} }

func (s *Server) handleErr(w http.ResponseWriter, r *http.Request, err error) {
	var ae *apiError
	switch {
	case errors.As(err, &ae):
		writeError(w, ae.Status, ae.Code, ae.Message, ae.Hint)
	case errors.Is(err, servers.ErrNotFound):
		writeError(w, 404, "not_found", "Server not found.", "")
	case errors.Is(err, context.Canceled):
		// client went away
	default:
		s.Log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		writeError(w, 500, "internal", "Internal server error.", "")
	}
}

type errorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Hint    string `json:"hint,omitempty"`
	} `json:"error"`
}

func writeError(w http.ResponseWriter, status int, code, msg, hint string) {
	var b errorBody
	b.Error.Code, b.Error.Message, b.Error.Hint = code, msg, hint
	writeJSON(w, status, b)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(v)
	w.Header().Add("Vary", "Accept-Encoding")
	// Below about one network packet compressing saves nothing.
	if rec, ok := w.(*statusRecorder); ok && rec.gzip && buf.Len() > 1400 {
		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(status)
		zw, _ := gzip.NewWriterLevel(w, gzip.BestSpeed) // the level is valid
		_, _ = zw.Write(buf.Bytes())
		_ = zw.Close()
		return
	}
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

func ok(w http.ResponseWriter, v any) error {
	writeJSON(w, http.StatusOK, v)
	return nil
}

// decode reads a JSON body of at most 1 MiB, rejecting unknown fields.
func decode(r *http.Request, v any) error {
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "application/json") {
		return &apiError{Status: 415, Code: "unsupported_media_type", Message: "Content-Type must be application/json."}
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return badRequest("Invalid JSON body: " + err.Error())
	}
	return nil
}

func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		return 0, badRequest("invalid " + name)
	}
	return id, nil
}

func constantEq(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := 0; i < len(a); i++ {
		v |= a[i] ^ b[i]
	}
	return v == 0
}

// ---------------------------------------------------------------- client IP

// clientIP returns the caller's address, honoring X-Forwarded-For only when
// the direct peer is a configured trusted proxy.
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer := net.ParseIP(host)
	if peer == nil || !s.trusted(peer) {
		return host
	}
	xff := r.Header.Get("X-Forwarded-For")
	if xff == "" {
		return host
	}
	// Walk right to left, skipping trusted proxies.
	parts := strings.Split(xff, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		ip := net.ParseIP(strings.TrimSpace(parts[i]))
		if ip == nil {
			break
		}
		if !s.trusted(ip) {
			return ip.String()
		}
	}
	return host
}

func (s *Server) trusted(ip net.IP) bool {
	for _, n := range s.Config.TrustedProxies {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// secureRequest reports whether the request reached us over HTTPS.
func (s *Server) secureRequest(r *http.Request) bool {
	if r.TLS != nil || s.Config.SecureCookies {
		return true
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(host); ip != nil && s.trusted(ip) {
		return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	}
	return false
}

// ---------------------------------------------------------------- rate limiting

// rateLimiter is a fixed-window limiter keyed by string (client IP).
type rateLimiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	hits   map[string]*window
}

type window struct {
	start time.Time
	n     int
}

func newRateLimiter(limit int, per time.Duration) *rateLimiter {
	return &rateLimiter{limit: limit, window: per, hits: map[string]*window{}}
}

// allow records a hit and reports whether it is within the limit, plus the
// time until the window resets.
func (l *rateLimiter) allow(key string) (bool, time.Duration) {
	key = limiterKey(key)
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.hits) > 10000 {
		for k, w := range l.hits {
			if now.Sub(w.start) > l.window {
				delete(l.hits, k)
			}
		}
	}
	w, ok := l.hits[key]
	if !ok || now.Sub(w.start) > l.window {
		w = &window{start: now}
		l.hits[key] = w
	}
	w.n++
	return w.n <= l.limit, l.window - now.Sub(w.start)
}

func tooMany(w http.ResponseWriter, retry time.Duration) {
	w.Header().Set("Retry-After", fmt.Sprint(int(retry.Seconds())+1))
	writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many attempts. Try again shortly.", "")
}
