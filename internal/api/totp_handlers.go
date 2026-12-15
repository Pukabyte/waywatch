package api

import (
	"errors"
	"net/http"

	"github.com/TaakoOfficial/waywatch/internal/auth"
)

func (s *Server) totpBegin(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if p.ViaToken {
		return forbidden("Two-factor settings cannot be changed with an API token.")
	}
	secret, url, err := s.Auth.BeginTOTP(r.Context(), p)
	if err != nil {
		return badRequest(err.Error())
	}
	return ok(w, map[string]string{"secret": secret, "otpauth_url": url})
}

func (s *Server) totpConfirm(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if p.ViaToken {
		return forbidden("Two-factor settings cannot be changed with an API token.")
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	codes, err := s.Auth.ConfirmTOTP(r.Context(), p, body.Code)
	if errors.Is(err, auth.ErrInvalidCode) {
		return badRequest("That code is not valid. Check the time on your device and try the next code.")
	}
	if err != nil {
		return badRequest(err.Error())
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "auth.totp_enabled", p.Username, nil)
	return ok(w, map[string]any{"recovery_codes": codes, "note": "Store these recovery codes safely. Each works once. They will not be shown again."})
}

func (s *Server) totpDisable(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if p.ViaToken {
		return forbidden("Two-factor settings cannot be changed with an API token.")
	}
	var body struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if err := s.Auth.DisableTOTP(r.Context(), p, body.Password, body.Code); err != nil {
		if errors.Is(err, auth.ErrInvalidCredentials) || errors.Is(err, auth.ErrInvalidCode) {
			return badRequest("The password or code is incorrect.")
		}
		return err
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "auth.totp_disabled", p.Username, nil)
	return ok(w, map[string]bool{"ok": true})
}

// totpVerify completes sign-in for a session waiting for its second factor.
// It is a public route because MFA-pending sessions hold no permissions.
func (s *Server) totpVerify(w http.ResponseWriter, r *http.Request) error {
	if allowed, retry := s.loginLimiter.allow(s.clientIP(r)); !allowed {
		tooMany(w, retry)
		return nil
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return &apiError{Status: 401, Code: "unauthenticated", Message: "Sign in first."}
	}
	pending, err := s.Auth.SessionPrincipal(r.Context(), c.Value)
	if err != nil {
		return &apiError{Status: 401, Code: "unauthenticated", Message: "Sign in first."}
	}
	if !constantEq(r.Header.Get("X-CSRF-Token"), pending.CSRFToken) {
		return forbidden("Missing or invalid CSRF token.")
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	p, err := s.Auth.CompleteMFA(r.Context(), c.Value, body.Code)
	switch {
	case errors.Is(err, auth.ErrInvalidCode):
		auth.Audit(r.Context(), s.DB, nil, s.clientIP(r), "auth.mfa_failed", pending.Username, nil)
		return &apiError{Status: 401, Code: "invalid_code", Message: "Invalid code."}
	case errors.Is(err, auth.ErrLocked):
		return &apiError{Status: 423, Code: "locked", Message: "Too many failed attempts. The account is locked for a few minutes."}
	case err != nil:
		return &apiError{Status: 401, Code: "unauthenticated", Message: "Sign in first."}
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "auth.mfa_passed", p.Username, nil)
	return ok(w, meResponse(p))
}
