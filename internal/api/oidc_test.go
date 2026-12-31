package api

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// fakeIDP is a small OpenID Connect provider that signs in whoever sub names.
type fakeIDP struct {
	*httptest.Server
	key       *rsa.PrivateKey
	sub, name string
	// spoil changes the claims before they are signed.
	spoil func(map[string]any)

	nonce, challenge string
}

func newFakeIDP(t *testing.T) *fakeIDP {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIDP{key: key}
	mux := http.NewServeMux()
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	b64 := base64.RawURLEncoding.EncodeToString
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"issuer": f.URL, "authorization_endpoint": f.URL + "/authorize", "token_endpoint": f.URL + "/token",
			"jwks_uri": f.URL + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"keys": []any{map[string]any{"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "1",
			"n": b64(key.N.Bytes()), "e": b64(big.NewInt(int64(key.E)).Bytes())}}})
	})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		f.nonce, f.challenge = q.Get("nonce"), q.Get("code_challenge")
		http.Redirect(w, r, q.Get("redirect_uri")+"?code=c&state="+url.QueryEscape(q.Get("state")), http.StatusFound)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if b64(sum[:]) != f.challenge {
			http.Error(w, `{"error":"invalid_grant"}`, 400)
			return
		}
		claims := map[string]any{"iss": f.URL, "aud": "waywatch", "sub": f.sub, "nonce": f.nonce, "preferred_username": f.name,
			"iat": time.Now().Unix(), "exp": time.Now().Add(time.Minute).Unix()}
		if f.spoil != nil {
			f.spoil(claims)
		}
		body, _ := json.Marshal(claims)
		part := b64([]byte(`{"alg":"RS256","kid":"1"}`)) + "." + b64(body)
		digest := sha256.Sum256([]byte(part))
		sig, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		writeJSON(w, 200, map[string]any{"access_token": "a", "token_type": "Bearer", "id_token": part + "." + b64(sig)})
	})
	return f
}

// browse opens a path as a browser would and returns the page it ends on.
func (c *client) browse(address string) string {
	c.e.t.Helper()
	if strings.HasPrefix(address, "/") {
		address = c.e.srv.URL + address
	}
	resp, err := c.http.Get(address)
	if err != nil {
		c.e.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.Request.URL.RequestURI()
}

func TestSingleSignOn(t *testing.T) {
	e := newEnv(t)
	idp := newFakeIDP(t)
	a := e.admin()
	const start = "/api/v1/auth/oidc/start"
	if code := a.do("POST", "/api/v1/auth/oidc/link", nil, nil); code != 404 {
		t.Fatalf("link while single sign-on is off: %d", code)
	}
	c := &e.api.Config.OIDC
	c.Issuer, c.ClientID, c.Name = idp.URL, "waywatch", "Test IdP"
	e.api.Config.BaseURL = e.srv.URL
	e.api.oidc = newOIDC(e.api.Deps)
	e.api.loginLimiter = newRateLimiter(1000, time.Minute)
	whoami := func(c *client) string {
		var me struct {
			Account struct {
				Username, Role string
			}
		}
		c.do("GET", "/api/v1/auth/me", nil, &me)
		return me.Account.Username + "/" + me.Account.Role
	}
	expect := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}

	// An identity called like an account is not that account.
	idp.sub, idp.name = "s-admin", "admin"
	expect("unknown identity", e.client().browse(start), "/login?sso=unknown")

	// The administrator connects it, then signs in with it.
	var link struct{ URL string }
	if code := a.do("POST", "/api/v1/auth/oidc/link", nil, &link); code != 200 {
		t.Fatalf("link: %d", code)
	}
	expect("somebody else opens the link", e.client().browse(link.URL), "/login?sso=expired")
	expect("link", a.browse(link.URL), "/settings?tab=account&sso=linked")
	b := e.client()
	expect("sign in", b.browse(start+"?next=%2Fhistory%3Fq%3Da"), "/history?q=a")
	expect("account", whoami(b), "admin/admin")
	expect("next on another site", e.client().browse(start+"?next=%2F%2Fevil.example"), "/")

	// Nobody else can connect the same identity.
	m := e.accountWithPerms(a, "mia", []string{"stats.view"})
	if code := m.do("POST", "/api/v1/auth/oidc/link", nil, &link); code != 200 {
		t.Fatal(code)
	}
	expect("taken", m.browse(link.URL), "/settings?tab=account&sso=taken")

	// Tokens that must not count.
	for what, spoil := range map[string]func(map[string]any){
		"other audience": func(c map[string]any) { c["aud"] = "another-app" },
		"other issuer":   func(c map[string]any) { c["iss"] = "https://evil.example" },
		"expired":        func(c map[string]any) { c["exp"] = time.Now().Add(-time.Hour).Unix() },
		"replayed":       func(c map[string]any) { c["nonce"] = "old" },
		"no subject":     func(c map[string]any) { c["sub"] = "" },
	} {
		idp.spoil = spoil
		expect(what, e.client().browse(start), "/login?sso=failed")
	}
	idp.spoil = nil
	expect("answer nobody asked for", e.client().browse("/api/v1/auth/oidc/callback?code=c&state=x"), "/login?sso=expired")

	// New accounts, only with a role for them, and never a powerful one.
	idp.sub, idp.name = "s-new", "admin"
	c.CreateRole = "admin"
	expect("administrator by itself", e.client().browse(start), "/login?sso=failed")
	c.CreateRole = "viewer"
	n := e.client()
	expect("new account", n.browse(start), "/")
	expect("its name and role", whoami(n), "admin-2/viewer")
	n = e.client()
	n.browse(start)
	expect("the same account again", whoami(n), "admin-2/viewer")

	// The second factor and a disabled account still count.
	if _, err := e.db.W.Exec(`UPDATE accounts SET totp_enabled=1 WHERE username='admin-2'`); err != nil {
		t.Fatal(err)
	}
	n = e.client()
	expect("second factor", n.browse(start+"?next=%2Fusers"), "/login?step=mfa&next=%2Fusers")
	if code := n.do("GET", "/api/v1/servers", nil, nil); code != 401 {
		t.Errorf("before the second factor: %d, want 401", code)
	}
	var pending struct {
		CSRF string `json:"csrf_token"`
	}
	if n.do("GET", "/api/v1/auth/totp/pending", nil, &pending); pending.CSRF == "" {
		t.Error("no CSRF token for the pending sign-in")
	}
	if b.do("GET", "/api/v1/auth/totp/pending", nil, &pending); pending.CSRF != "" {
		t.Error("a complete sign-in must not get its CSRF token here")
	}
	if _, err := e.db.W.Exec(`UPDATE accounts SET disabled=1 WHERE username='admin-2'`); err != nil {
		t.Fatal(err)
	}
	expect("disabled", e.client().browse(start), "/login?sso=disabled")

	idp.Close()
	e.api.oidc = newOIDC(e.api.Deps)
	expect("provider down", e.client().browse(start), "/login?sso=unreachable")
}
