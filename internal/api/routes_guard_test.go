package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/config"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/infra"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

// These tests walk the route table, so every route added later is covered
// without writing a new test: a route must either be listed below as public
// or as open to any signed-in account, or it must declare permissions, and
// the middleware must enforce them before the handler runs.

// publicRoutes need no Waywatch account. Each one was reviewed: setup and
// sign-in, the public status document and the agent protocol (which uses its
// own credential, see TestAgentAndUserCredentialsAreSeparate).
var publicRoutes = map[string]bool{
	"GET /api/v1/health":               true,
	"GET /api/v1/setup/status":         true,
	"POST /api/v1/setup/admin":         true, // refuses once any account exists
	"POST /api/v1/auth/login":          true,
	"POST /api/v1/auth/logout":         true, // checks the CSRF token itself
	"POST /api/v1/auth/totp/verify":    true, // needs the MFA-pending session and its CSRF token
	"GET /api/v1/auth/totp/pending":    true, // only the CSRF token of the caller's own pending sign-in
	"GET /api/v1/auth/oidc/start":      true, // only redirects to the configured provider
	"GET /api/v1/auth/oidc/callback":   true, // checks the attempt cookie, state, nonce and ID token
	"GET /api/v1/public/status":        true, // 404 unless an administrator enabled the status page
	"POST /api/v1/agent/enroll":        true, // single-use enrollment token
	"POST /api/v1/agent/report":        true, // agent credential
	"GET /api/v1/agent/probes":         true, // agent credential
	"POST /api/v1/agent/probe-results": true, // agent credential
}

// anyAccountRoutes are open to every signed-in account without a permission
// in the route table: the caller's own account, catalogs without server
// data, and handlers that check permissions themselves.
var anyAccountRoutes = map[string]string{
	"GET /api/v1/auth/me":                 "own account",
	"POST /api/v1/auth/password":          "own account",
	"GET /api/v1/auth/tokens":             "own tokens",
	"POST /api/v1/auth/tokens":            "own tokens, limited to permissions the account holds",
	"DELETE /api/v1/auth/tokens/{id}":     "own tokens",
	"POST /api/v1/auth/totp/setup":        "own account",
	"POST /api/v1/auth/totp/confirm":      "own account",
	"POST /api/v1/auth/totp/disable":      "own account",
	"GET /api/v1/auth/oidc":               "own account",
	"POST /api/v1/auth/oidc/link":         "own account",
	"GET /api/v1/auth/permissions":        "static catalog",
	"GET /api/v1/providers":               "static catalog",
	"GET /api/v1/openapi.json":            "API description",
	"GET /api/v1/stream":                  "activity.view or notifications.view, checked in the handler (TestStreamTopicPermissions)",
	"GET /api/v1/rules/settings":          "rules.view or settings.manage, checked in the handler (TestRuleEnforcementSettings)",
	"GET /api/v1/badges":                  "matches the caller's own words against the badge pack; no server data",
	"GET /api/v1/badges/images/{rev}/{n}": "images of the badge pack; no server data",
	"GET /api/v1/dashboard":               "own Overview layout; widgets load their data from the permissioned endpoints",
	"PUT /api/v1/dashboard":               "own Overview layout",
	"DELETE /api/v1/dashboard":            "own Overview layout",
	"GET /api/v1/dashboard/catalog":       "static catalog",
}

type guardEnv struct {
	s     *Server
	db    *database.DB
	auth  *auth.Service
	infra *infra.Service
	admin *auth.Principal
}

func newGuardEnv(t *testing.T) *guardEnv {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "g.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	box, _ := security.NewSecretBox(make([]byte, 32))
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	as := auth.NewService(db, box)
	inf := infra.New(db, nil, log)
	s := New(Deps{Config: &config.Config{}, DB: db, Auth: as, Hub: events.NewHub(), Infra: inf, Log: log, Version: "test"})
	id, err := as.CreateFirstAdmin(ctx, "admin", "admin-password-1")
	if err != nil {
		t.Fatal(err)
	}
	p, err := as.AccountPrincipal(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return &guardEnv{s: s, db: db, auth: as, infra: inf, admin: p}
}

var guardPathParam = regexp.MustCompile(`\{[a-z_]+\}`)

// concrete fills path parameters with a plausible id.
func concrete(path string) string { return guardPathParam.ReplaceAllString(path, "1") }

func routeKey(rt route) string { return rt.method + " " + rt.path }

type reqOpt func(*http.Request)

func bearer(tok string) reqOpt {
	return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+tok) }
}

func cookie(tok string) reqOpt {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: sessionCookie, Value: tok}) }
}

func header(k, v string) reqOpt { return func(r *http.Request) { r.Header.Set(k, v) } }

// call sends a request straight to the handler (no network) and returns the
// status and the error code of a JSON error body, if any.
func (g *guardEnv) call(rt route, opts ...reqOpt) (int, string, string) {
	var body io.Reader
	if !safeMethod(rt.method) {
		body = strings.NewReader("{}")
	}
	req := httptest.NewRequest(rt.method, concrete(rt.path), body)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, o := range opts {
		o(req)
	}
	rec := httptest.NewRecorder()
	g.s.ServeHTTP(rec, req)
	var eb errorBody
	_ = json.Unmarshal(rec.Body.Bytes(), &eb)
	return rec.Code, eb.Error.Code, eb.Error.Hint
}

// token issues an API token for the admin holding exactly scopes.
func (g *guardEnv) token(t *testing.T, scopes []auth.Permission) string {
	t.Helper()
	tok, err := g.auth.CreateToken(context.Background(), g.admin, "t", scopes, 0)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// session inserts a browser session for accountID and returns its cookie
// value and CSRF token.
func (g *guardEnv) session(t *testing.T, accountID int64, mfaPassed bool) (string, string) {
	t.Helper()
	raw, csrf := security.RandomToken(32), security.RandomToken(24)
	now := database.NowMS()
	if _, err := g.db.W.Exec(`INSERT INTO auth_sessions(id,account_id,csrf_token,created_at,expires_at,last_seen_at,ip,user_agent,mfa_passed)
		VALUES(?,?,?,?,?,?,?,?,?)`, security.HashToken(raw), accountID, csrf, now, now+3_600_000, now, "192.0.2.1", "test", mfaPassed); err != nil {
		t.Fatal(err)
	}
	return raw, csrf
}

func allPermsExcept(p auth.Permission) []auth.Permission {
	var out []auth.Permission
	for _, x := range auth.AllPermissions {
		if x.Perm != p {
			out = append(out, x.Perm)
		}
	}
	return out
}

func TestRouteTableIsClassified(t *testing.T) {
	g := newGuardEnv(t)
	seen := map[string]bool{}
	for _, rt := range g.s.table() {
		k := routeKey(rt)
		if seen[k] {
			t.Errorf("%s is registered twice", k)
		}
		seen[k] = true
		switch {
		case rt.public:
			if !publicRoutes[k] {
				t.Errorf("%s is public but not listed in publicRoutes; review it and add it there", k)
			}
		case len(rt.perms) == 0:
			if _, ok := anyAccountRoutes[k]; !ok {
				t.Errorf("%s declares no permission; give it one or list it in anyAccountRoutes with the reason", k)
			}
		default:
			for _, p := range rt.perms {
				if !auth.ValidPermission(p) || p == auth.PermAll {
					t.Errorf("%s requires unknown permission %q", k, p)
				}
			}
		}
	}
	for k := range publicRoutes {
		if !seen[k] {
			t.Errorf("publicRoutes lists %s, which is not registered", k)
		}
	}
	for k := range anyAccountRoutes {
		if !seen[k] {
			t.Errorf("anyAccountRoutes lists %s, which is not registered", k)
		}
	}
}

func TestEveryPrivateRouteRejectsAnonymousAndForeignCredentials(t *testing.T) {
	g := newGuardEnv(t)
	enr, _, err := g.infra.CreateEnrollment(context.Background(), g.admin.AccountID, infra.EnrollmentInput{Roles: []string{agentproto.RoleMetrics}})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := g.infra.Enroll(context.Background(), agentproto.EnrollRequest{Token: enr, Hostname: "h"}, "192.0.2.9")
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string][]reqOpt{
		"anonymous":         nil,
		"agent credential":  {bearer(agent.Credential)},
		"enrollment token":  {bearer(enr)},
		"malformed bearer":  {header("Authorization", "Token wwt_x")},
		"unknown api token": {bearer(auth.TokenPrefix + "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")},
		"unknown cookie":    {cookie("not-a-session")},
	}
	for _, rt := range g.s.table() {
		if rt.public {
			continue
		}
		for name, opts := range cases {
			if code, ecode, _ := g.call(rt, opts...); code != http.StatusUnauthorized || ecode != "unauthenticated" {
				t.Errorf("%s with %s: %d %q, want 401 unauthenticated", routeKey(rt), name, code, ecode)
			}
		}
	}
}

func TestEveryRouteEnforcesEachOfItsPermissions(t *testing.T) {
	g := newGuardEnv(t)
	tokens := map[auth.Permission]string{}
	for _, rt := range g.s.table() {
		for _, p := range rt.perms {
			tok, ok := tokens[p]
			if !ok {
				tok = g.token(t, allPermsExcept(p))
				tokens[p] = tok
			}
			code, ecode, hint := g.call(rt, bearer(tok))
			if code != http.StatusForbidden || ecode != "forbidden" || hint != string(p) {
				t.Errorf("%s without %s: %d %q %q, want 403 forbidden naming the permission", routeKey(rt), p, code, ecode, hint)
			}
		}
	}
	// The stream checks in the handler: neither activity.view nor
	// notifications.view means no stream.
	tok := g.token(t, []auth.Permission{auth.PermStatsView})
	for _, rt := range g.s.table() {
		if routeKey(rt) == "GET /api/v1/stream" {
			if code, _, _ := g.call(rt, bearer(tok)); code != http.StatusForbidden {
				t.Errorf("stream without activity.view or notifications.view: %d, want 403", code)
			}
		}
	}
}

func TestEveryUnsafeRouteNeedsTheCSRFToken(t *testing.T) {
	g := newGuardEnv(t)
	raw, csrf := g.session(t, g.admin.AccountID, true)
	for _, rt := range g.s.table() {
		if safeMethod(rt.method) || rt.public {
			continue
		}
		for name, opts := range map[string][]reqOpt{
			"no token":    {cookie(raw)},
			"wrong token": {cookie(raw), header("X-CSRF-Token", csrf+"x")},
		} {
			if code, ecode, _ := g.call(rt, opts...); code != http.StatusForbidden || ecode != "csrf" {
				t.Errorf("%s with a session cookie and %s: %d %q, want 403 csrf", routeKey(rt), name, code, ecode)
			}
		}
	}
	for _, k := range []string{"POST /api/v1/auth/logout", "POST /api/v1/auth/totp/verify"} {
		rt := route{method: "POST", path: strings.TrimPrefix(k, "POST ")}
		if code, _, _ := g.call(rt, cookie(raw)); code != http.StatusForbidden {
			t.Errorf("%s with a session cookie and no CSRF token: %d, want 403", k, code)
		}
	}
	// The session must survive: logout without the token did nothing.
	if _, err := g.auth.SessionPrincipal(context.Background(), raw); err != nil {
		t.Fatalf("session was ended by a request without the CSRF token: %v", err)
	}
}

func TestCrossOriginUnsafeRequestsAreRefused(t *testing.T) {
	g := newGuardEnv(t)
	raw, csrf := g.session(t, g.admin.AccountID, true)
	for _, rt := range g.s.table() {
		if safeMethod(rt.method) {
			continue
		}
		code, _, _ := g.call(rt, cookie(raw), header("X-CSRF-Token", csrf),
			header("Origin", "https://evil.example"), header("Sec-Fetch-Site", "cross-site"))
		if code != http.StatusForbidden {
			t.Errorf("cross-site %s: %d, want 403", routeKey(rt), code)
		}
	}
}

func TestMFAPendingSessionReachesNothing(t *testing.T) {
	g := newGuardEnv(t)
	raw, csrf := g.session(t, g.admin.AccountID, false)
	for _, rt := range g.s.table() {
		if rt.public {
			continue
		}
		if code, ecode, _ := g.call(rt, cookie(raw), header("X-CSRF-Token", csrf)); code != http.StatusUnauthorized || ecode != "mfa_required" {
			t.Errorf("%s with an MFA-pending session: %d %q, want 401 mfa_required", routeKey(rt), code, ecode)
		}
	}
}

// Accounts restricted to specific servers cannot use routes that act on
// every server at once, even with the admin role: a scoped administrator
// could otherwise create an unscoped account, download the whole database
// or change retention for every server.
func TestScopedAccountsCannotUseGlobalRoutes(t *testing.T) {
	g := newGuardEnv(t)
	ctx := context.Background()
	var adminRole int64
	if err := g.db.R.QueryRow(`SELECT id FROM roles WHERE name='admin'`).Scan(&adminRole); err != nil {
		t.Fatal(err)
	}
	id, err := g.auth.CreateAccount(ctx, "scoped", "scoped-password-1", adminRole, []int64{42})
	if err != nil {
		t.Fatal(err)
	}
	p, err := g.auth.AccountPrincipal(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var scopes []auth.Permission
	for _, x := range auth.AllPermissions {
		scopes = append(scopes, x.Perm)
	}
	tok, err := g.auth.CreateToken(ctx, p, "scoped", scopes, 0)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, rt := range g.s.table() {
		if !slices.ContainsFunc(rt.perms, globalOnly) {
			continue
		}
		checked++
		if code, ecode, _ := g.call(rt, bearer(tok)); code != http.StatusForbidden || ecode != "forbidden" {
			t.Errorf("%s by a scoped administrator: %d %q, want 403", routeKey(rt), code, ecode)
		}
	}
	if checked == 0 {
		t.Fatal("no global routes found")
	}
	// The same token still reaches ordinary routes.
	for _, rt := range g.s.table() {
		if routeKey(rt) == "GET /api/v1/auth/me" {
			if code, _, _ := g.call(rt, bearer(tok)); code != http.StatusOK {
				t.Fatalf("me with a scoped token: %d", code)
			}
		}
	}
}

// Agent credentials only work on the agent protocol, and user sessions and
// API tokens never authenticate as an agent.
func TestAgentAndUserCredentialsAreSeparate(t *testing.T) {
	g := newGuardEnv(t)
	tok := g.token(t, []auth.Permission{auth.PermInfraManage})
	raw, csrf := g.session(t, g.admin.AccountID, true)
	for _, rt := range g.s.table() {
		if !strings.HasPrefix(rt.path, "/api/v1/agent/") || rt.path == "/api/v1/agent/enroll" {
			continue
		}
		for name, opts := range map[string][]reqOpt{
			"user api token": {bearer(tok)},
			"user session":   {cookie(raw), header("X-CSRF-Token", csrf)},
		} {
			if code, ecode, _ := g.call(rt, opts...); code != http.StatusUnauthorized || ecode != "agent_unauthorized" {
				t.Errorf("%s with a %s: %d %q, want 401 agent_unauthorized", routeKey(rt), name, code, ecode)
			}
		}
	}
	enroll := route{method: "POST", path: "/api/v1/agent/enroll"}
	req := httptest.NewRequest("POST", enroll.path, strings.NewReader(`{"token":"`+tok+`"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	g.s.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("enroll with a user API token: %d, want 401", rec.Code)
	}
}

func TestLimiterKeyGroupsIPv6Networks(t *testing.T) {
	for in, want := range map[string]string{
		"2001:db8:1:2:aaaa::1": "2001:db8:1:2::/64",
		"2001:db8:1:2:bbbb::9": "2001:db8:1:2::/64",
		"fe80::1%eth0":         "fe80::/64",
		"192.0.2.7":            "192.0.2.7",
		"::ffff:192.0.2.7":     "::ffff:192.0.2.7",
		"17":                   "17",
		"not an address":       "not an address",
	} {
		if got := limiterKey(in); got != want {
			t.Errorf("limiterKey(%q) = %q, want %q", in, got, want)
		}
	}
	l := newRateLimiter(2, 60_000_000_000)
	l.allow("2001:db8::1")
	l.allow("2001:db8::2")
	if ok, _ := l.allow("2001:db8::3"); ok {
		t.Fatal("rotating addresses inside one /64 escaped the limit")
	}
}
