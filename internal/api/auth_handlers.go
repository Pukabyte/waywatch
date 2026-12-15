package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	if err := s.DB.R.PingContext(r.Context()); err != nil {
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write([]byte("ok\n"))
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) error {
	dbOK := s.DB.R.PingContext(r.Context()) == nil
	status := http.StatusOK
	if !dbOK {
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, map[string]any{"status": map[bool]string{true: "ok", false: "degraded"}[dbOK], "version": s.Version})
	return nil
}

func (s *Server) setupStatus(w http.ResponseWriter, r *http.Request) error {
	req, err := s.Auth.SetupRequired(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"setup_required": req, "version": s.Version})
}

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) setupAdmin(w http.ResponseWriter, r *http.Request) error {
	if allowed, retry := s.loginLimiter.allow(s.clientIP(r)); !allowed {
		tooMany(w, retry)
		return nil
	}
	var c credentials
	if err := decode(r, &c); err != nil {
		return err
	}
	id, err := s.Auth.CreateFirstAdmin(r.Context(), c.Username, c.Password)
	if errors.Is(err, auth.ErrSetupDone) {
		return &apiError{Status: 409, Code: "setup_done", Message: "Setup has already been completed. Sign in instead."}
	}
	if err != nil {
		return badRequest(err.Error())
	}
	auth.Audit(r.Context(), s.DB, nil, s.clientIP(r), "setup.admin_created", c.Username, map[string]any{"account_id": id})
	return s.startSession(w, r, c)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) error {
	if allowed, retry := s.loginLimiter.allow(s.clientIP(r)); !allowed {
		tooMany(w, retry)
		return nil
	}
	var c credentials
	if err := decode(r, &c); err != nil {
		return err
	}
	return s.startSession(w, r, c)
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, c credentials) error {
	tok, p, err := s.Auth.Login(r.Context(), c.Username, c.Password, s.clientIP(r), r.UserAgent())
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials), errors.Is(err, auth.ErrDisabled):
		auth.Audit(r.Context(), s.DB, nil, s.clientIP(r), "auth.login_failed", c.Username, nil)
		return &apiError{Status: 401, Code: "invalid_credentials", Message: "Invalid username or password."}
	case errors.Is(err, auth.ErrLocked):
		return &apiError{Status: 423, Code: "locked", Message: "Too many failed attempts. The account is locked for a few minutes."}
	case err != nil:
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: tok, Path: "/", HttpOnly: true, Secure: s.secureRequest(r),
		SameSite: http.SameSiteLaxMode, Expires: time.Now().Add(s.Auth.SessionTTL),
	})
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "auth.login", p.Username, nil)
	return ok(w, meResponse(p))
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) error {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if p, err := s.Auth.SessionPrincipal(r.Context(), c.Value); err == nil {
			// Logging out is state-changing; require the CSRF token.
			if !constantEq(r.Header.Get("X-CSRF-Token"), p.CSRFToken) {
				return forbidden("Missing or invalid CSRF token.")
			}
			_ = s.Auth.Logout(r.Context(), p.SessionID)
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.secureRequest(r), SameSite: http.SameSiteLaxMode})
	return ok(w, map[string]bool{"ok": true})
}

func meResponse(p *auth.Principal) map[string]any {
	return map[string]any{"account": p, "csrf_token": p.CSRFToken}
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) error {
	return ok(w, meResponse(principal(r)))
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if p.ViaToken {
		return forbidden("Passwords cannot be changed with an API token.")
	}
	var body struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	err := s.Auth.ChangePassword(r.Context(), p, body.Current, body.New)
	if errors.Is(err, auth.ErrInvalidCredentials) {
		return badRequest("The current password is incorrect.")
	}
	if errors.Is(err, security.ErrPasswordPolicy) {
		return badRequest(err.Error())
	}
	if err != nil {
		return err
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "auth.password_changed", p.Username, nil)
	return ok(w, map[string]bool{"ok": true})
}

func (s *Server) listTokens(w http.ResponseWriter, r *http.Request) error {
	ts, err := s.Auth.ListTokens(r.Context(), principal(r).AccountID)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"tokens": ts})
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if p.ViaToken {
		return forbidden("API tokens cannot create other tokens.")
	}
	var body struct {
		Name    string            `json:"name"`
		Scopes  []auth.Permission `json:"scopes"`
		TTLDays int               `json:"ttl_days"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.TTLDays < 0 || body.TTLDays > 3650 {
		return badRequest("ttl_days must be between 0 (no expiry) and 3650")
	}
	raw, err := s.Auth.CreateToken(r.Context(), p, body.Name, body.Scopes, time.Duration(body.TTLDays)*24*time.Hour)
	if err != nil {
		return badRequest(err.Error())
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "auth.token_created", body.Name, map[string]any{"scopes": body.Scopes})
	writeJSON(w, http.StatusCreated, map[string]string{"token": raw, "note": "Copy this token now. It will not be shown again."})
	return nil
}

func (s *Server) revokeToken(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	p := principal(r)
	if err := s.Auth.RevokeToken(r.Context(), p.AccountID, id); errors.Is(err, sql.ErrNoRows) {
		return notFound("Token not found.")
	} else if err != nil {
		return err
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "auth.token_revoked", strconv.FormatInt(id, 10), nil)
	return ok(w, map[string]bool{"ok": true})
}

func (s *Server) listPermissions(w http.ResponseWriter, r *http.Request) error {
	return ok(w, map[string]any{"permissions": auth.AllPermissions})
}

func (s *Server) listAccounts(w http.ResponseWriter, r *http.Request) error {
	as, err := s.Auth.ListAccounts(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"accounts": as})
}

func (s *Server) createAccount(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Username    string  `json:"username"`
		Password    string  `json:"password"`
		RoleID      int64   `json:"role_id"`
		ServerScope []int64 `json:"server_scope"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	id, err := s.Auth.CreateAccount(r.Context(), body.Username, body.Password, body.RoleID, body.ServerScope)
	if err != nil {
		return badRequest(err.Error())
	}
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "account.created", body.Username, map[string]any{"role_id": body.RoleID})
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
	return nil
}

func (s *Server) listRoles(w http.ResponseWriter, r *http.Request) error {
	rows, err := s.DB.R.QueryContext(r.Context(), `SELECT id,name,description,builtin,permissions FROM roles ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type role struct {
		ID          int64             `json:"id"`
		Name        string            `json:"name"`
		Description string            `json:"description"`
		Builtin     bool              `json:"builtin"`
		Permissions []auth.Permission `json:"permissions"`
	}
	out := []role{}
	for rows.Next() {
		var x role
		var perms string
		if err := rows.Scan(&x.ID, &x.Name, &x.Description, &x.Builtin, &perms); err != nil {
			return err
		}
		_ = json.Unmarshal([]byte(perms), &x.Permissions)
		out = append(out, x)
	}
	return ok(w, map[string]any{"roles": out})
}

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) error {
	limit := clampInt(r.URL.Query().Get("limit"), 100, 1, 500)
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	q := `SELECT id,ts,actor,action,target,details,ip FROM audit_log`
	args := []any{}
	if before > 0 {
		q += ` WHERE id<?`
		args = append(args, before)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.R.QueryContext(r.Context(), q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	type entry struct {
		ID      int64           `json:"id"`
		TS      int64           `json:"ts"`
		Actor   string          `json:"actor"`
		Action  string          `json:"action"`
		Target  string          `json:"target"`
		Details json.RawMessage `json:"details"`
		IP      string          `json:"ip"`
	}
	out := []entry{}
	ip := s.ipView(r)
	for rows.Next() {
		var e entry
		var d string
		if err := rows.Scan(&e.ID, &e.TS, &e.Actor, &e.Action, &e.Target, &d, &e.IP); err != nil {
			return err
		}
		e.Details = json.RawMessage(d)
		e.IP = ip(e.IP)
		out = append(out, e)
	}
	return ok(w, map[string]any{"entries": out})
}

func clampInt(raw string, def, lo, hi int) int {
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}
