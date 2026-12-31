package auth

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

// OIDC signs people in through an OpenID Connect provider (authorization code
// flow with PKCE). What belongs to one attempt travels in an encrypted cookie,
// so an answer only counts in the browser that asked.
type OIDC struct {
	issuer, clientID, clientSecret, redirectURL string

	box    *security.SecretBox
	client *http.Client

	mu       sync.Mutex
	provider *oidc.Provider // found on first use, so the provider may be down at start
}

// OIDCAttempt is one sign-in on its way through the provider.
type OIDCAttempt struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Expires  int64  `json:"e"`
	// Next is the page to open afterwards.
	Next string `json:"p,omitempty"`
	// LinkAccount connects the identity to this account instead of signing in.
	LinkAccount int64 `json:"l,omitempty"`
}

// Identity is who the provider says signed in.
type Identity struct {
	Subject string // issuer and subject; the only thing accounts are matched by
	Name    string // suggestion for the username of a new account
}

// OIDCAttemptTTL is how long somebody may take at the provider.
const OIDCAttemptTTL = 10 * time.Minute

// Errors of single sign-on.
var (
	ErrSSOExpired   = errors.New("the sign-in took too long or was started in another browser")
	ErrSSOUnknown   = errors.New("no account is connected to this identity")
	ErrSSOTaken     = errors.New("this identity is already connected to another account")
	ErrSSOForbidden = errors.New("the provider refused the sign-in")
)

// NewOIDC prepares single sign-on. redirectURL is where the provider sends the browser back to.
func NewOIDC(issuer, clientID, clientSecret, redirectURL string) (*OIDC, error) {
	key, err := base64.RawURLEncoding.DecodeString(security.RandomToken(32))
	if err != nil {
		return nil, err
	}
	box, err := security.NewSecretBox(key[:32])
	if err != nil {
		return nil, err
	}
	return &OIDC{issuer: issuer, clientID: clientID, clientSecret: clientSecret, redirectURL: redirectURL,
		box: box, client: &http.Client{Timeout: 10 * time.Second}}, nil
}

func (o *OIDC) discover() (*oidc.Provider, *oauth2.Config, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.provider == nil {
		// The provider keeps this context for fetching keys later on.
		p, err := oidc.NewProvider(oidc.ClientContext(context.Background(), o.client), o.issuer)
		if err != nil {
			return nil, nil, fmt.Errorf("read the provider's configuration: %w", err)
		}
		o.provider = p
	}
	return o.provider, &oauth2.Config{ClientID: o.clientID, ClientSecret: o.clientSecret, Endpoint: o.provider.Endpoint(),
		RedirectURL: o.redirectURL, Scopes: []string{oidc.ScopeOpenID, "profile", "email"}}, nil
}

// Start returns the provider address to open and the cookie value to keep.
func (o *OIDC) Start(next string, linkAccount int64) (address, cookie string, err error) {
	_, conf, err := o.discover()
	if err != nil {
		return "", "", err
	}
	a := OIDCAttempt{State: security.RandomToken(24), Nonce: security.RandomToken(24), Verifier: oauth2.GenerateVerifier(),
		Expires: time.Now().Add(OIDCAttemptTTL).Unix(), LinkAccount: linkAccount}
	if localPath(next) {
		a.Next = next
	}
	raw, err := json.Marshal(a)
	if err != nil {
		return "", "", err
	}
	sealed, err := o.box.Seal(raw)
	if err != nil {
		return "", "", err
	}
	return conf.AuthCodeURL(a.State, oidc.Nonce(a.Nonce), oauth2.S256ChallengeOption(a.Verifier)), base64.RawURLEncoding.EncodeToString(sealed), nil
}

// localPath accepts only a page of this site.
func localPath(p string) bool {
	u, err := url.Parse(p)
	return err == nil && strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//") && !strings.Contains(p, `\`) &&
		u.Scheme == "" && u.Host == "" && len(p) <= 1000
}

// Finish checks the provider's answer against the cookie.
func (o *OIDC) Finish(ctx context.Context, cookie string, answer url.Values) (*Identity, *OIDCAttempt, error) {
	var a OIDCAttempt
	sealed, err := base64.RawURLEncoding.DecodeString(cookie)
	if err != nil {
		return nil, nil, ErrSSOExpired
	}
	raw, err := o.box.Open(sealed)
	if err != nil || json.Unmarshal(raw, &a) != nil || time.Now().Unix() > a.Expires || !security.ConstantTimeEqual(a.State, answer.Get("state")) {
		return nil, nil, ErrSSOExpired
	}
	if answer.Get("error") != "" || answer.Get("code") == "" {
		return nil, &a, ErrSSOForbidden
	}
	p, conf, err := o.discover()
	if err != nil {
		return nil, &a, err
	}
	ctx = oidc.ClientContext(ctx, o.client)
	tok, err := conf.Exchange(ctx, answer.Get("code"), oauth2.VerifierOption(a.Verifier))
	if err != nil {
		return nil, &a, fmt.Errorf("exchange the code: %w", err)
	}
	rawID, _ := tok.Extra("id_token").(string)
	id, err := p.Verifier(&oidc.Config{ClientID: o.clientID}).Verify(ctx, rawID)
	if err != nil {
		return nil, &a, fmt.Errorf("check the ID token: %w", err)
	}
	if !security.ConstantTimeEqual(id.Nonce, a.Nonce) {
		return nil, &a, errors.New("check the ID token: wrong nonce")
	}
	if id.Subject == "" {
		return nil, &a, errors.New("check the ID token: no subject")
	}
	var claims struct {
		Username string `json:"preferred_username"`
		Email    string `json:"email"`
	}
	_ = id.Claims(&claims) // only a suggestion for the name
	name := claims.Username
	if name == "" {
		name = claims.Email
	}
	return &Identity{Subject: id.Issuer + " " + id.Subject, Name: name}, &a, nil
}

// SSOLinked reports whether the account is connected to an identity.
func (s *Service) SSOLinked(ctx context.Context, account int64) (linked bool, err error) {
	err = s.db.R.QueryRowContext(ctx, `SELECT sso_subject IS NOT NULL FROM accounts WHERE id=?`, account).Scan(&linked)
	return linked, err
}

// LinkSSO connects an identity to an account, replacing the one it had.
func (s *Service) LinkSSO(ctx context.Context, account int64, id *Identity) error {
	_, err := s.db.W.ExecContext(ctx, `UPDATE accounts SET sso_subject=?,updated_at=? WHERE id=?`, id.Subject, database.NowMS(), account)
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return ErrSSOTaken
	}
	return err
}

// LoginSSO signs in the account connected to an identity. With createRole, an
// identity without an account gets a new one with that role; created says so.
// Accounts are never matched by name or email address: whoever controls those
// at the provider could otherwise take over an account.
func (s *Service) LoginSSO(ctx context.Context, id *Identity, createRole, ip, userAgent string) (token string, p *Principal, created bool, err error) {
	account, err := s.ssoAccount(ctx, id.Subject)
	if errors.Is(err, sql.ErrNoRows) && createRole != "" {
		created = true
		account, err = s.createSSOAccount(ctx, id, createRole)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, false, ErrSSOUnknown
	}
	if err != nil {
		return "", nil, false, err
	}
	var disabled, totp bool
	if err := s.db.R.QueryRowContext(ctx, `SELECT disabled,totp_enabled FROM accounts WHERE id=?`, account).Scan(&disabled, &totp); err != nil {
		return "", nil, false, err
	}
	if disabled {
		return "", nil, false, ErrDisabled
	}
	token, p, err = s.newSession(ctx, account, totp, ip, userAgent)
	return token, p, created, err
}

func (s *Service) ssoAccount(ctx context.Context, subject string) (id int64, err error) {
	err = s.db.R.QueryRowContext(ctx, `SELECT id FROM accounts WHERE sso_subject=?`, subject).Scan(&id)
	return id, err
}

func (s *Service) createSSOAccount(ctx context.Context, id *Identity, role string) (int64, error) {
	var roleID int64
	var raw string
	err := s.db.R.QueryRowContext(ctx, `SELECT id,permissions FROM roles WHERE name=?`, role).Scan(&roleID, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("the role %q for new accounts does not exist", role)
	}
	if err != nil {
		return 0, err
	}
	var perms []Permission
	if err := json.Unmarshal([]byte(raw), &perms); err != nil {
		return 0, err
	}
	if slices.Contains(perms, PermAll) || slices.Contains(perms, PermAccountsManage) {
		return 0, fmt.Errorf("the role %q is too powerful for accounts that are created on their own", role)
	}
	// Nobody knows this password; it only keeps password sign-in closed.
	hash, err := security.HashPassword(ctx, security.RandomToken(32))
	if err != nil {
		return 0, err
	}
	base := ssoUsername(id.Name)
	now := database.NowMS()
	for n := 1; n <= 50; n++ {
		name := base
		if n > 1 {
			name += "-" + strconv.Itoa(n)
		}
		res, err := s.db.W.ExecContext(ctx, `INSERT INTO accounts(username,password_hash,role_id,sso_subject,created_at,updated_at)
			SELECT ?,?,?,?,?,? WHERE NOT EXISTS (SELECT 1 FROM accounts WHERE username=?)`, name, hash, roleID, id.Subject, now, now, name)
		if err != nil {
			if existing, e := s.ssoAccount(ctx, id.Subject); e == nil { // two tabs at once
				return existing, nil
			}
			return 0, err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			return res.LastInsertId()
		}
	}
	return 0, fmt.Errorf("no free username for %q", base)
}

// ssoUsername turns a name from the provider into one ValidateUsername accepts.
func ssoUsername(name string) string {
	name = strings.Map(func(r rune) rune {
		if ValidateUsername("aa"+string(r)) == nil {
			return r
		}
		return '-'
	}, name)
	name = name[:min(len(name), 60)]
	if len(name) < 2 {
		return "user"
	}
	return name
}
