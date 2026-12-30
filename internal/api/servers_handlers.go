package api

import (
	"context"
	"crypto/x509"
	"database/sql"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/localdb"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

func (s *Server) listProviders(w http.ResponseWriter, r *http.Request) error {
	type prov struct {
		Kind providers.Kind `json:"kind"`
		Name string         `json:"name"`
	}
	out := []prov{}
	for _, reg := range providers.Registered() {
		out = append(out, prov{reg.Kind, reg.Name})
	}
	return ok(w, map[string]any{"providers": out})
}

// filterServers removes servers outside the caller's scope.
func filterServers(p *auth.Principal, list []*servers.Server) []*servers.Server {
	out := list[:0:0]
	for _, sv := range list {
		if p.CanServer(sv.ID) {
			out = append(out, sv)
		}
	}
	return out
}

func (s *Server) listServers(w http.ResponseWriter, r *http.Request) error {
	list, err := s.Servers.List(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"servers": filterServers(principal(r), list)})
}

func (s *Server) scopedServer(r *http.Request) (*servers.Server, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	if !principal(r).CanServer(id) {
		return nil, servers.ErrNotFound
	}
	return s.Servers.Get(r.Context(), id)
}

func (s *Server) getServer(w http.ResponseWriter, r *http.Request) error {
	sv, err := s.scopedServer(r)
	if err != nil {
		return err
	}
	return ok(w, sv)
}

// ---------------------------------------------------------------- connection test

// TestStep is one stage of a connection test.
type TestStep struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
}

// TestResult is the outcome of a connection test.
type TestResult struct {
	OK           bool                   `json:"ok"`
	Provider     providers.Kind         `json:"provider,omitempty"`
	Detected     bool                   `json:"detected"` // provider was auto-detected
	Info         *providers.ServerInfo  `json:"info,omitempty"`
	Capabilities providers.Capabilities `json:"capabilities,omitempty"`
	Steps        []TestStep             `json:"steps"`
}

type testInput struct {
	Provider      providers.Kind `json:"provider"`
	URL           string         `json:"url"`
	APIKey        string         `json:"api_key"`
	AdminAPIKey   *string        `json:"admin_api_key"`
	TLSSkipVerify bool           `json:"tls_skip_verify"`
	CACertPEM     string         `json:"ca_cert_pem"`
	ServerID      int64          `json:"server_id"` // reuse the stored key of an existing server
}

func (s *Server) testServer(w http.ResponseWriter, r *http.Request) error {
	var in testInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.ServerID > 0 && (in.APIKey == "" || in.AdminAPIKey == nil) {
		// The stored key is sent to the URL in the request, so only a
		// caller who may manage that server can borrow it.
		if !principal(r).CanServer(in.ServerID) {
			return servers.ErrNotFound
		}
		stored, cfg, err := s.Servers.ProviderConfig(r.Context(), in.ServerID)
		if err != nil && in.APIKey == "" {
			return err
		}
		if in.APIKey == "" {
			in.APIKey = cfg.Credential.APIKey
		}
		// With a new API key, a stored credential that cannot be read (the
		// secret key was lost) is left out; saving replaces it.
		if err == nil && in.AdminAPIKey == nil && stored.Provider == providers.KindSilo && (in.Provider == "" || in.Provider == providers.KindSilo) {
			in.AdminAPIKey = &cfg.Credential.AdminAPIKey
		}
	}
	return ok(w, s.runTest(r.Context(), in))
}

func (s *Server) runTest(ctx context.Context, in testInput) TestResult {
	res := TestResult{Steps: []TestStep{}}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	u, err := security.ValidateServerURL(strings.TrimSpace(in.URL))
	if err != nil {
		res.Steps = append(res.Steps, TestStep{Name: "url", Message: err.Error(), Hint: "Use the address you open the server's web interface with, for example http://192.168.1.20:8096."})
		return res
	}
	res.Steps = append(res.Steps, TestStep{Name: "url", OK: true, Message: u})

	parsed, _ := url.Parse(u)
	if err := security.LookupCheck(ctx, parsed.Hostname(), security.DestPolicy{AllowPrivate: true, AllowLoopback: true}); err != nil {
		step := TestStep{Name: "dns", Message: err.Error()}
		if errors.Is(err, security.ErrDestinationBlocked) {
			step.Hint = "Waywatch does not connect to link-local or metadata addresses."
		} else {
			step.Hint = "Check the host name. Inside Docker, 'localhost' means the Waywatch container itself; use the host's LAN address or the media server's container name instead."
		}
		res.Steps = append(res.Steps, step)
		return res
	}
	res.Steps = append(res.Steps, TestStep{Name: "dns", OK: true, Message: "Host resolved to an allowed address."})

	client, err := servers.HTTPClient(in.TLSSkipVerify, in.CACertPEM)
	if err != nil {
		res.Steps = append(res.Steps, TestStep{Name: "tls_config", Message: err.Error(), Hint: "Paste the PEM-encoded certificate of the certificate authority that signed the server's certificate."})
		return res
	}

	kind := in.Provider
	if kind == "" {
		det, err := providers.Detect(ctx, client, u)
		if err != nil {
			res.Steps = append(res.Steps, failStep("detect", err))
			return res
		}
		kind = det.Kind
		res.Detected = true
		res.Steps = append(res.Steps, TestStep{Name: "detect", OK: true, Message: "Detected " + det.Info.Product + " " + det.Info.Version})
	} else if !kind.Valid() {
		res.Steps = append(res.Steps, TestStep{Name: "detect", Message: "Unknown platform " + string(kind)})
		return res
	}
	res.Provider = kind

	if strings.TrimSpace(in.APIKey) == "" {
		res.Steps = append(res.Steps, TestStep{Name: "auth", Message: "No API key given.", Hint: apiKeyHint(kind)})
		return res
	}
	adminKey := ""
	if in.AdminAPIKey != nil {
		adminKey = strings.TrimSpace(*in.AdminAPIKey)
	}
	prov, err := providers.New(kind, providers.Config{BaseURL: u, Credential: providers.Credential{APIKey: strings.TrimSpace(in.APIKey), AdminAPIKey: adminKey},
		HTTP: client, ClientName: s.Servers.ClientName, DeviceID: s.Servers.DeviceID + "-test", Version: s.Version})
	if err != nil {
		res.Steps = append(res.Steps, TestStep{Name: "auth", Message: err.Error()})
		return res
	}
	info, err := prov.Info(ctx)
	if err != nil {
		st := failStep("auth", err)
		if providers.KindOf(err) == providers.ErrUnauthorized {
			st.Hint = apiKeyHint(kind)
		}
		res.Steps = append(res.Steps, st)
		return res
	}
	res.Info = &info
	res.Steps = append(res.Steps, TestStep{Name: "auth", OK: true, Message: "Connected to " + info.Name + " (" + info.Product + " " + info.Version + ")"})

	caps, err := prov.DetectCapabilities(ctx)
	if err != nil {
		res.Steps = append(res.Steps, failStep("capabilities", err))
		return res
	}
	res.Capabilities = providers.Effective(prov, caps).Normalize()
	res.Steps = append(res.Steps, TestStep{Name: "capabilities", OK: true, Message: "Capabilities detected."})
	res.OK = true
	return res
}

func apiKeyHint(k providers.Kind) string {
	switch k {
	case providers.KindJellyfin:
		return "Create a key in Jellyfin: Dashboard > API Keys > +."
	case providers.KindEmby:
		return "Create a key in Emby: Settings > Advanced > API Keys > New API Key."
	case providers.KindSilo:
		return "Create a key in Silo's admin settings with the admin:monitor:read scope (add admin:sessions:control to stop streams and send messages)."
	case providers.KindPlex:
		return "Paste the server owner's X-Plex-Token (see Adding a Plex server in the installation guide)."
	}
	return "Check the API key."
}

// failStep turns an error into a step with an actionable hint.
func failStep(name string, err error) TestStep {
	st := TestStep{Name: name, Message: err.Error()}
	var pe *providers.Error
	if errors.As(err, &pe) && pe.Hint != "" {
		st.Hint = pe.Hint
		return st
	}
	var unk x509.UnknownAuthorityError
	var host x509.HostnameError
	var inv x509.CertificateInvalidError
	var dns *net.DNSError
	var op *net.OpError
	switch {
	case errors.As(err, &unk):
		st.Hint = "The server's certificate is signed by an unknown authority. Add your CA certificate, or (not recommended) disable certificate verification for this server."
	case errors.As(err, &host):
		st.Hint = "The certificate does not match this host name. Use the name the certificate was issued for."
	case errors.As(err, &inv):
		st.Hint = "The certificate is invalid or expired."
	case errors.Is(err, security.ErrDestinationBlocked):
		st.Hint = "Waywatch's network policy refused this address."
	case errors.As(err, &dns):
		st.Hint = "The host name could not be resolved."
	case errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "timeout"):
		st.Hint = "The connection timed out. Check the port, firewall rules and that the server is running."
	case errors.As(err, &op) && strings.Contains(err.Error(), "refused"): // "connection refused" (Unix), "actively refused" (Windows)
		st.Hint = "Connection refused: nothing is listening on that port. Check the port number."
	case strings.Contains(err.Error(), "server gave HTTP response to HTTPS client"):
		st.Hint = "The server speaks plain HTTP on this port. Use http:// instead of https://."
	}
	return st
}

// ---------------------------------------------------------------- CRUD

func (s *Server) createServer(w http.ResponseWriter, r *http.Request) error {
	var in servers.Input
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := in.Validate(true); err != nil {
		return badRequest(err.Error())
	}
	ca := ""
	if in.CACertPEM != nil {
		ca = *in.CACertPEM
	}
	test := s.runTest(r.Context(), testInput{AdminAPIKey: in.AdminAPIKey, Provider: in.Provider, URL: in.URL, APIKey: in.APIKey, TLSSkipVerify: in.TLSSkipVerify, CACertPEM: ca})
	if !test.OK {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": map[string]string{"code": "connection_failed", "message": "The connection test failed."}, "test": test})
		return nil
	}
	id, err := s.Servers.Create(r.Context(), in, test.Info, test.Capabilities)
	if err != nil {
		return err
	}
	p := principal(r)
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "server.created", in.Name, map[string]any{"server_id": id, "provider": in.Provider, "url": in.URL})
	s.Tracker.Reload(id)
	s.Hub.Publish(events.Event{Topic: events.TopicServerChange, ServerID: id})
	sv, err := s.Servers.Get(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, sv)
	return nil
}

func (s *Server) updateServer(w http.ResponseWriter, r *http.Request) error {
	sv, err := s.scopedServer(r)
	if err != nil {
		return err
	}
	var in servers.Input
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Provider == "" {
		in.Provider = sv.Provider
	}
	if err := s.Servers.Update(r.Context(), sv.ID, in); err != nil {
		if errors.Is(err, servers.ErrNotFound) {
			return err
		}
		return badRequest(err.Error())
	}
	details := map[string]any{"server_id": sv.ID, "url": in.URL, "key_changed": in.APIKey != "", "admin_key_changed": in.AdminAPIKey != nil}
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "server.updated", in.Name, details)
	s.Tracker.Reload(sv.ID)
	s.Hub.Publish(events.Event{Topic: events.TopicServerChange, ServerID: sv.ID})
	updated, err := s.Servers.Get(r.Context(), sv.ID)
	if err != nil {
		return err
	}
	return ok(w, updated)
}

func (s *Server) deleteServer(w http.ResponseWriter, r *http.Request) error {
	sv, err := s.scopedServer(r)
	if err != nil {
		return err
	}
	if r.URL.Query().Get("confirm") != sv.Name {
		return badRequest("Deleting a server also deletes its entire playback history. Repeat the server name in ?confirm= to proceed.")
	}
	if err := s.Servers.Delete(r.Context(), sv.ID); err != nil {
		return err
	}
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "server.deleted", sv.Name, map[string]any{"server_id": sv.ID})
	s.Tracker.Reload(sv.ID)
	s.Hub.Publish(events.Event{Topic: events.TopicServerChange, ServerID: sv.ID})
	return ok(w, map[string]bool{"ok": true})
}

// testLocalDB opens the server's configured local database read-only (a
// SQLite file or, for Silo, a PostgreSQL URL) and reports whether it can be
// read. A PostgreSQL URL holds a password: it is never echoed back and a
// stored one is only read through the store, never returned.
func (s *Server) testLocalDB(w http.ResponseWriter, r *http.Request) error {
	sv, err := s.scopedServer(r)
	if err != nil {
		return err
	}
	var in struct {
		Path *string `json:"path"` // optional: test an unsaved value
	}
	if r.ContentLength != 0 {
		if err := decode(r, &in); err != nil {
			return err
		}
	}
	value := ""
	if in.Path != nil {
		value = strings.TrimSpace(*in.Path)
	}
	if in.Path == nil || (value == "" && sv.LocalDBSecret) {
		// Test what is saved.
		value = sv.LocalDBPath
		if sv.LocalDBSecret {
			_, cfg, err := s.Servers.ProviderConfig(r.Context(), sv.ID)
			if err != nil {
				return ok(w, map[string]any{"ok": false, "message": "The saved connection could not be read."})
			}
			value = cfg.LocalDB
		}
	}
	if value == "" {
		return ok(w, map[string]any{"ok": false, "message": "No local database is set."})
	}
	if err := servers.ValidateLocalDBValue(value); err != nil {
		return ok(w, map[string]any{"ok": false, "message": err.Error()})
	}
	if sv.Provider == providers.KindSilo && !localdb.IsPostgres(value) {
		return ok(w, map[string]any{"ok": false, "message": "Silo local reads require a PostgreSQL connection URL."})
	}
	if sv.Provider != providers.KindSilo && localdb.IsPostgres(value) {
		return ok(w, map[string]any{"ok": false, "message": "This provider's local reads require a SQLite database file."})
	}
	db, err := localdb.OpenAny(value)
	if err != nil {
		return ok(w, map[string]any{"ok": false, "message": err.Error()})
	}
	defer db.Close()
	features := localDBFeatures(r.Context(), sv.Provider, value, db)
	if localdb.IsPostgres(value) {
		return s.testPostgres(w, r, db, features)
	}
	rows, err := db.QueryContext(r.Context(), `SELECT name FROM sqlite_master WHERE type='table' ORDER BY name LIMIT 500`)
	if err != nil {
		return ok(w, map[string]any{"ok": false, "message": "The file opened but could not be read as a SQLite database."})
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		n++
	}
	if n == 0 {
		return ok(w, map[string]any{"ok": false, "message": "The file opened but contains no tables."})
	}
	return ok(w, map[string]any{"ok": true, "message": "Opened read-only.", "tables_found": n, "features": features})
}

func localDBFeatures(ctx context.Context, kind providers.Kind, path string, db *sql.DB) []providers.LocalDBFeature {
	for _, reg := range providers.Registered() {
		if reg.Kind == kind && reg.LocalDBDiagnostics != nil {
			return reg.LocalDBDiagnostics(ctx, path, db)
		}
	}
	return nil
}

func (s *Server) testPostgres(w http.ResponseWriter, r *http.Request, db *sql.DB, features []providers.LocalDBFeature) error {
	var version, ro string
	if err := db.QueryRowContext(r.Context(), `SELECT current_setting('server_version'), current_setting('default_transaction_read_only')`).Scan(&version, &ro); err != nil {
		return ok(w, map[string]any{"ok": false, "message": "Connected, but the server could not be queried."})
	}
	var n int
	if err := db.QueryRowContext(r.Context(), `SELECT count(*) FROM information_schema.tables WHERE table_schema NOT IN ('pg_catalog','information_schema')`).Scan(&n); err != nil {
		return ok(w, map[string]any{"ok": false, "message": "Connected, but the tables could not be listed. Does the role have SELECT access?"})
	}
	if n == 0 {
		return ok(w, map[string]any{"ok": false, "message": "Connected, but no readable tables were found. Check the database name and the role's grants."})
	}
	readOnly := ro == "on"
	msg := "Connected to PostgreSQL " + version + "; session is read-only."
	if !readOnly {
		msg = "Connected to PostgreSQL " + version + ", but the session is not read-only; it will not be used."
	}
	return ok(w, map[string]any{"ok": readOnly, "message": msg, "tables_found": n, "read_only": readOnly, "server_version": version, "features": features})
}

func (s *Server) refreshServer(w http.ResponseWriter, r *http.Request) error {
	sv, err := s.scopedServer(r)
	if err != nil {
		return err
	}
	s.Tracker.Reload(sv.ID)
	return ok(w, map[string]bool{"ok": true})
}

func (s *Server) serverChecks(w http.ResponseWriter, r *http.Request) error {
	sv, err := s.scopedServer(r)
	if err != nil {
		return err
	}
	hours := clampInt(r.URL.Query().Get("hours"), 24, 1, 24*90)
	since := time.Now().Add(-time.Duration(hours) * time.Hour).UnixMilli()
	var total, okCount int
	var avgLatency *float64
	if err := s.DB.R.QueryRowContext(r.Context(), `SELECT COUNT(*), COALESCE(SUM(ok),0), AVG(latency_ms) FROM server_checks WHERE server_id=? AND ts>=?`,
		sv.ID, since).Scan(&total, &okCount, &avgLatency); err != nil {
		return err
	}
	var uptime *float64
	if total > 0 {
		v := float64(okCount) / float64(total) * 100
		uptime = &v
	}
	return ok(w, map[string]any{"server_id": sv.ID, "hours": hours, "checks": total, "successful": okCount,
		"uptime_pct": uptime, "avg_latency_ms": avgLatency,
		"definition": "Share of Waywatch's own polls that succeeded in the window. Measures reachability from Waywatch, not from viewers."})
}
