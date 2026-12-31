// Package auth implements local accounts, browser sessions, API tokens,
// roles and permission checks. Authorization is always enforced here on the
// backend; the frontend only hides what the user cannot do.
package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

// Permission is a single grant. "*" grants everything.
type Permission string

const (
	PermAll                 Permission = "*"
	PermActivityView        Permission = "activity.view"
	PermHistoryView         Permission = "history.view"
	PermHistoryDelete       Permission = "history.delete"
	PermHistoryImport       Permission = "history.import"
	PermUsersView           Permission = "users.view"
	PermUsersViewIP         Permission = "users.view_ip"
	PermUsersManage         Permission = "users.manage" // link people, labels, enable/disable on server
	PermLibrariesView       Permission = "libraries.view"
	PermStatsView           Permission = "stats.view"
	PermServersView         Permission = "servers.view"
	PermServersManage       Permission = "servers.manage"
	PermDiagnosticsRun      Permission = "diagnostics.run"
	PermIncidentsView       Permission = "incidents.view"
	PermIncidentsManage     Permission = "incidents.manage"
	PermStreamsTerminate    Permission = "streams.terminate"
	PermStreamsMessage      Permission = "streams.message"
	PermNotificationsView   Permission = "notifications.view"
	PermNotificationsManage Permission = "notifications.manage"
	PermReportsView         Permission = "reports.view"
	PermReportsManage       Permission = "reports.manage"
	PermInfraManage         Permission = "infrastructure.manage"
	PermSettingsManage      Permission = "settings.manage"
	PermAccountsManage      Permission = "accounts.manage"
	PermAuditView           Permission = "audit.view"
	PermMetricsView         Permission = "metrics.view"
	PermIntegrationsView    Permission = "integrations.view"
	PermIntegrationsManage  Permission = "integrations.manage"
	PermRulesView           Permission = "rules.view"
	PermRulesManage         Permission = "rules.manage" // enforcing rules also need streams.message / streams.terminate
)

// AllPermissions lists every grantable permission with a description.
var AllPermissions = []struct {
	Perm        Permission `json:"permission"`
	Description string     `json:"description"`
}{
	{PermActivityView, "View live activity"},
	{PermHistoryView, "View playback history"},
	{PermHistoryDelete, "Delete playback history"},
	{PermHistoryImport, "Import and roll back historical plays"},
	{PermUsersView, "View media server users"},
	{PermUsersViewIP, "View IP addresses and locations"},
	{PermUsersManage, "Link users, manage labels and server accounts"},
	{PermLibrariesView, "View libraries"},
	{PermStatsView, "View statistics"},
	{PermServersView, "View servers and their status"},
	{PermServersManage, "Add, edit and remove media servers"},
	{PermDiagnosticsRun, "Run diagnostics"},
	{PermIncidentsView, "View incidents, uptime and maintenance windows"},
	{PermIncidentsManage, "Create and update incidents and maintenance windows"},
	{PermStreamsTerminate, "Stop streams"},
	{PermStreamsMessage, "Send messages to viewers"},
	{PermNotificationsView, "View notification settings"},
	{PermNotificationsManage, "Manage notifications"},
	{PermReportsView, "View scheduled reports, previews, run history and downloads"},
	{PermReportsManage, "Create, change, delete and send scheduled reports"},
	{PermInfraManage, "Manage infrastructure agents and probes"},
	{PermSettingsManage, "Manage application settings and backups"},
	{PermAccountsManage, "Manage Waywatch accounts and roles"},
	{PermAuditView, "View the audit log"},
	{PermMetricsView, "Scrape the Prometheus metrics endpoint"},
	{PermIntegrationsView, "View external integrations and their status"},
	{PermIntegrationsManage, "Add, edit and remove external integrations"},
	{PermRulesView, "View automated rules and their activity log"},
	{PermRulesManage, "Create, change and test automated rules"},
}

// ValidPermission reports whether p is a known permission.
func ValidPermission(p Permission) bool {
	if p == PermAll {
		return true
	}
	for _, x := range AllPermissions {
		if x.Perm == p {
			return true
		}
	}
	return false
}

// Principal is the authenticated caller of a request.
type Principal struct {
	AccountID   int64        `json:"id"`
	Username    string       `json:"username"`
	Role        string       `json:"role"`
	Permissions []Permission `json:"permissions"`
	// ServerScope restricts access to these server ids; nil means all.
	ServerScope []int64 `json:"server_scope"`
	ViaToken    bool    `json:"via_token"`
	SessionID   string  `json:"-"`
	CSRFToken   string  `json:"-"`
	MFAPending  bool    `json:"mfa_pending"`
	TOTPEnabled bool    `json:"totp_enabled"`
}

// Can reports whether the principal holds p.
func (p *Principal) Can(perm Permission) bool {
	if p == nil || p.MFAPending {
		return false
	}
	return slices.Contains(p.Permissions, PermAll) || slices.Contains(p.Permissions, perm)
}

// CanServer reports whether the principal may see data from serverID.
func (p *Principal) CanServer(serverID int64) bool {
	if p == nil {
		return false
	}
	return p.ServerScope == nil || slices.Contains(p.ServerScope, serverID)
}

// Errors returned by the service.
var (
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrLocked             = errors.New("account temporarily locked after repeated failed logins")
	ErrDisabled           = errors.New("account disabled")
	ErrNoSession          = errors.New("not authenticated")
	ErrSetupDone          = errors.New("setup has already been completed")
)

// Service is the auth service.
type Service struct {
	db  *database.DB
	box *security.SecretBox
	// SessionTTL is the absolute session lifetime; IdleTTL the idle timeout.
	SessionTTL time.Duration
	IdleTTL    time.Duration
	// LockAfter failed logins lock the account for LockFor.
	LockAfter int
	LockFor   time.Duration
}

// NewService creates the service.
func NewService(db *database.DB, box *security.SecretBox) *Service {
	return &Service{db: db, box: box, SessionTTL: 30 * 24 * time.Hour, IdleTTL: 7 * 24 * time.Hour,
		LockAfter: 8, LockFor: 15 * time.Minute}
}

// SetupRequired reports whether no account exists yet.
func (s *Service) SetupRequired(ctx context.Context) (bool, error) {
	var n int
	err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM accounts`).Scan(&n)
	return n == 0, err
}

// Account is an account row without secrets.
type Account struct {
	ID          int64   `json:"id"`
	Username    string  `json:"username"`
	Role        string  `json:"role"`
	RoleID      int64   `json:"role_id"`
	ServerScope []int64 `json:"server_scope"`
	TOTPEnabled bool    `json:"totp_enabled"`
	Disabled    bool    `json:"disabled"`
	CreatedAt   int64   `json:"created_at"`
	LastLoginAt *int64  `json:"last_login_at"`
}

// ValidateUsername checks username syntax.
func ValidateUsername(u string) error {
	if len(u) < 2 || len(u) > 64 {
		return errors.New("username must be 2 to 64 characters")
	}
	for _, r := range u {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-@", r)) {
			return errors.New("username may contain letters, digits and . _ - @")
		}
	}
	return nil
}

// CreateFirstAdmin creates the initial administrator. It fails once any
// account exists, inside the same transaction, so two concurrent setup
// requests cannot both succeed.
func (s *Service) CreateFirstAdmin(ctx context.Context, username, password string) (int64, error) {
	if err := ValidateUsername(username); err != nil {
		return 0, err
	}
	if err := security.CheckPasswordPolicy(password); err != nil {
		return 0, err
	}
	hash, err := security.HashPassword(ctx, password)
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM accounts`).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrSetupDone
		}
		now := database.NowMS()
		res, err := tx.ExecContext(ctx, `INSERT INTO accounts(username,password_hash,role_id,created_at,updated_at)
			VALUES(?,?,(SELECT id FROM roles WHERE name='admin'),?,?)`, username, hash, now, now)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

// CreateAccount creates an account with the given role.
func (s *Service) CreateAccount(ctx context.Context, username, password string, roleID int64, scope []int64) (int64, error) {
	if err := ValidateUsername(username); err != nil {
		return 0, err
	}
	if err := security.CheckPasswordPolicy(password); err != nil {
		return 0, err
	}
	hash, err := security.HashPassword(ctx, password)
	if err != nil {
		return 0, err
	}
	var scopeJSON any
	if scope != nil {
		b, _ := json.Marshal(scope)
		scopeJSON = string(b)
	}
	now := database.NowMS()
	res, err := s.db.W.ExecContext(ctx, `INSERT INTO accounts(username,password_hash,role_id,server_scope,created_at,updated_at)
		VALUES(?,?,?,?,?,?)`, username, hash, roleID, scopeJSON, now, now)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return 0, errors.New("username already exists")
		}
		return 0, err
	}
	return res.LastInsertId()
}

// ListAccounts returns all accounts.
func (s *Service) ListAccounts(ctx context.Context) ([]Account, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT a.id,a.username,r.name,a.role_id,a.server_scope,a.totp_enabled,a.disabled,a.created_at,a.last_login_at
		FROM accounts a JOIN roles r ON r.id=a.role_id ORDER BY a.username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		var a Account
		var scope sql.NullString
		var last sql.NullInt64
		if err := rows.Scan(&a.ID, &a.Username, &a.Role, &a.RoleID, &scope, &a.TOTPEnabled, &a.Disabled, &a.CreatedAt, &last); err != nil {
			return nil, err
		}
		if scope.Valid {
			_ = json.Unmarshal([]byte(scope.String), &a.ServerScope)
		}
		if last.Valid {
			a.LastLoginAt = &last.Int64
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Login verifies credentials and creates a session. It returns the raw
// session token (for the cookie) and the principal.
func (s *Service) Login(ctx context.Context, username, password, ip, userAgent string) (string, *Principal, error) {
	var (
		id             int64
		hash           string
		disabled, totp bool
		lockedUntil    sql.NullInt64
	)
	err := s.db.R.QueryRowContext(ctx, `SELECT id,password_hash,disabled,totp_enabled,locked_until
		FROM accounts WHERE username=?`, username).Scan(&id, &hash, &disabled, &totp, &lockedUntil)
	if errors.Is(err, sql.ErrNoRows) {
		security.BurnPasswordCheck(ctx, password)
		return "", nil, ErrInvalidCredentials
	}
	if err != nil {
		return "", nil, err
	}
	now := database.NowMS()
	if lockedUntil.Valid && lockedUntil.Int64 > now {
		security.BurnPasswordCheck(ctx, password)
		return "", nil, ErrLocked
	}
	ok, err := security.VerifyPassword(ctx, password, hash)
	if err != nil {
		return "", nil, err
	}
	if !ok {
		s.recordFailure(ctx, id)
		return "", nil, ErrInvalidCredentials
	}
	if disabled {
		return "", nil, ErrDisabled
	}
	return s.newSession(ctx, id, totp, ip, userAgent)
}

// newSession signs an account in. With totp the session only counts after
// the second factor.
func (s *Service) newSession(ctx context.Context, id int64, totp bool, ip, userAgent string) (string, *Principal, error) {
	now := database.NowMS()
	_, _ = s.db.W.ExecContext(ctx, `UPDATE accounts SET failed_logins=0, locked_until=NULL, last_login_at=? WHERE id=?`, now, id)

	token := security.RandomToken(32)
	csrf := security.RandomToken(24)
	mfaPassed := 1
	if totp {
		mfaPassed = 0
	}
	if len(userAgent) > 300 {
		userAgent = userAgent[:300]
	}
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO auth_sessions(id,account_id,csrf_token,created_at,expires_at,last_seen_at,ip,user_agent,mfa_passed)
		VALUES(?,?,?,?,?,?,?,?,?)`, security.HashToken(token), id, csrf, now, now+s.SessionTTL.Milliseconds(), now, ip, userAgent, mfaPassed)
	if err != nil {
		return "", nil, err
	}
	p, err := s.principalForAccount(ctx, id)
	if err != nil {
		return "", nil, err
	}
	p.SessionID = security.HashToken(token)
	p.CSRFToken = csrf
	p.MFAPending = totp
	return token, p, nil
}

// SessionPrincipal resolves a session cookie token.
func (s *Service) SessionPrincipal(ctx context.Context, token string) (*Principal, error) {
	if token == "" {
		return nil, ErrNoSession
	}
	id := security.HashToken(token)
	var (
		accountID           int64
		csrf                string
		expires, lastSeen   int64
		mfaPassed, disabled bool
	)
	err := s.db.R.QueryRowContext(ctx, `SELECT s.account_id,s.csrf_token,s.expires_at,s.last_seen_at,s.mfa_passed,a.disabled
		FROM auth_sessions s JOIN accounts a ON a.id=s.account_id WHERE s.id=?`, id).
		Scan(&accountID, &csrf, &expires, &lastSeen, &mfaPassed, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoSession
	}
	if err != nil {
		return nil, err
	}
	now := database.NowMS()
	if disabled || now > expires || now-lastSeen > s.IdleTTL.Milliseconds() {
		_, _ = s.db.W.ExecContext(ctx, `DELETE FROM auth_sessions WHERE id=?`, id)
		return nil, ErrNoSession
	}
	// Touch at most once a minute to avoid a write per request.
	if now-lastSeen > 60_000 {
		_, _ = s.db.W.ExecContext(ctx, `UPDATE auth_sessions SET last_seen_at=? WHERE id=?`, now, id)
	}
	p, err := s.principalForAccount(ctx, accountID)
	if err != nil {
		return nil, err
	}
	p.SessionID = id
	p.CSRFToken = csrf
	p.MFAPending = !mfaPassed
	return p, nil
}

// Logout deletes a session.
func (s *Service) Logout(ctx context.Context, sessionID string) error {
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM auth_sessions WHERE id=?`, sessionID)
	return err
}

// TokenPrincipal resolves an API bearer token. Token permissions are the
// intersection of the token scopes and the account's current role.
func (s *Service) TokenPrincipal(ctx context.Context, token string) (*Principal, error) {
	if !strings.HasPrefix(token, TokenPrefix) {
		return nil, ErrNoSession
	}
	var (
		tid, accountID int64
		scopesJSON     string
		expires        sql.NullInt64
		lastUsed       sql.NullInt64
	)
	err := s.db.R.QueryRowContext(ctx, `SELECT id,account_id,scopes,expires_at,last_used_at FROM api_tokens WHERE token_hash=?`,
		security.HashToken(token)).Scan(&tid, &accountID, &scopesJSON, &expires, &lastUsed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoSession
	}
	if err != nil {
		return nil, err
	}
	now := database.NowMS()
	if expires.Valid && now > expires.Int64 {
		return nil, ErrNoSession
	}
	p, err := s.principalForAccount(ctx, accountID)
	if err != nil {
		return nil, err
	}
	var disabled bool
	_ = s.db.R.QueryRowContext(ctx, `SELECT disabled FROM accounts WHERE id=?`, accountID).Scan(&disabled)
	if disabled {
		return nil, ErrNoSession
	}
	var scopes []Permission
	_ = json.Unmarshal([]byte(scopesJSON), &scopes)
	var effective []Permission
	for _, sc := range scopes {
		if p.Can(sc) && sc != PermAll {
			effective = append(effective, sc)
		}
	}
	p.Permissions = effective
	p.ViaToken = true
	if !lastUsed.Valid || now-lastUsed.Int64 > 60_000 {
		_, _ = s.db.W.ExecContext(ctx, `UPDATE api_tokens SET last_used_at=? WHERE id=?`, now, tid)
	}
	return p, nil
}

// TokenPrefix marks Waywatch API tokens so secret scanners can find them.
const TokenPrefix = "wwt_"

// APIToken describes a token without its secret.
type APIToken struct {
	ID         int64        `json:"id"`
	Name       string       `json:"name"`
	Prefix     string       `json:"prefix"`
	Scopes     []Permission `json:"scopes"`
	CreatedAt  int64        `json:"created_at"`
	ExpiresAt  *int64       `json:"expires_at"`
	LastUsedAt *int64       `json:"last_used_at"`
}

// CreateToken issues a token for the account. The raw token is returned once.
func (s *Service) CreateToken(ctx context.Context, p *Principal, name string, scopes []Permission, ttl time.Duration) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return "", errors.New("token name must be 1 to 100 characters")
	}
	if len(scopes) == 0 {
		return "", errors.New("choose at least one permission")
	}
	for _, sc := range scopes {
		if !ValidPermission(sc) || sc == PermAll {
			return "", fmt.Errorf("invalid scope %q", sc)
		}
		if !p.Can(sc) {
			return "", fmt.Errorf("you do not hold the %q permission", sc)
		}
	}
	raw := TokenPrefix + security.RandomToken(32)
	b, _ := json.Marshal(scopes)
	now := database.NowMS()
	var exp any
	if ttl > 0 {
		exp = now + ttl.Milliseconds()
	}
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO api_tokens(account_id,name,prefix,token_hash,scopes,created_at,expires_at) VALUES(?,?,?,?,?,?,?)`,
		p.AccountID, name, raw[:len(TokenPrefix)+6], security.HashToken(raw), string(b), now, exp)
	return raw, err
}

// ListTokens lists the account's tokens.
func (s *Service) ListTokens(ctx context.Context, accountID int64) ([]APIToken, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT id,name,prefix,scopes,created_at,expires_at,last_used_at FROM api_tokens WHERE account_id=? ORDER BY created_at DESC`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIToken{}
	for rows.Next() {
		var t APIToken
		var scopes string
		var exp, used sql.NullInt64
		if err := rows.Scan(&t.ID, &t.Name, &t.Prefix, &scopes, &t.CreatedAt, &exp, &used); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(scopes), &t.Scopes)
		if exp.Valid {
			t.ExpiresAt = &exp.Int64
		}
		if used.Valid {
			t.LastUsedAt = &used.Int64
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RevokeToken deletes one of the account's tokens.
func (s *Service) RevokeToken(ctx context.Context, accountID, tokenID int64) error {
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM api_tokens WHERE id=? AND account_id=?`, tokenID, accountID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// ChangePassword verifies the current password and sets a new one, revoking
// the account's other sessions.
func (s *Service) ChangePassword(ctx context.Context, p *Principal, current, next string) error {
	var hash string
	if err := s.db.R.QueryRowContext(ctx, `SELECT password_hash FROM accounts WHERE id=?`, p.AccountID).Scan(&hash); err != nil {
		return err
	}
	ok, err := security.VerifyPassword(ctx, current, hash)
	if err != nil {
		return err
	}
	if !ok {
		return ErrInvalidCredentials
	}
	if err := security.CheckPasswordPolicy(next); err != nil {
		return err
	}
	nh, err := security.HashPassword(ctx, next)
	if err != nil {
		return err
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE accounts SET password_hash=?, updated_at=? WHERE id=?`, nh, database.NowMS(), p.AccountID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM auth_sessions WHERE account_id=? AND id<>?`, p.AccountID, p.SessionID)
		return err
	})
}

func (s *Service) principalForAccount(ctx context.Context, id int64) (*Principal, error) {
	var (
		p     Principal
		perms string
		scope sql.NullString
	)
	err := s.db.R.QueryRowContext(ctx, `SELECT a.id,a.username,r.name,r.permissions,a.server_scope,a.totp_enabled
		FROM accounts a JOIN roles r ON r.id=a.role_id WHERE a.id=?`, id).Scan(&p.AccountID, &p.Username, &p.Role, &perms, &scope, &p.TOTPEnabled)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(perms), &p.Permissions); err != nil {
		return nil, fmt.Errorf("role permissions corrupt: %w", err)
	}
	if scope.Valid {
		p.ServerScope = []int64{}
		if err := json.Unmarshal([]byte(scope.String), &p.ServerScope); err != nil {
			return nil, fmt.Errorf("server scope corrupt: %w", err)
		}
	}
	return &p, nil
}

// AccountPrincipal returns the current permissions and server scope of an
// account, for checks made outside a request (for example before an
// automated rule acts on the authority of the account that enabled it).
// Disabled accounts return ErrDisabled.
func (s *Service) AccountPrincipal(ctx context.Context, id int64) (*Principal, error) {
	var disabled bool
	if err := s.db.R.QueryRowContext(ctx, `SELECT disabled FROM accounts WHERE id=?`, id).Scan(&disabled); err != nil {
		return nil, err
	}
	if disabled {
		return nil, ErrDisabled
	}
	return s.principalForAccount(ctx, id)
}

// PurgeExpiredSessions removes expired sessions.
func (s *Service) PurgeExpiredSessions(ctx context.Context) error {
	now := database.NowMS()
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM auth_sessions WHERE expires_at<? OR last_seen_at<?`, now, now-s.IdleTTL.Milliseconds())
	return err
}

// Audit records an administrative action. details must not contain secrets.
func Audit(ctx context.Context, db *database.DB, p *Principal, ip, action, target string, details map[string]any) {
	actor := "system"
	var accountID any
	if p != nil {
		actor = p.Username
		accountID = p.AccountID
	}
	if details == nil {
		details = map[string]any{}
	}
	b, _ := json.Marshal(details)
	_, _ = db.W.ExecContext(ctx, `INSERT INTO audit_log(ts,account_id,actor,action,target,details,ip) VALUES(?,?,?,?,?,?,?)`,
		database.NowMS(), accountID, actor, action, target, string(b), ip)
}
