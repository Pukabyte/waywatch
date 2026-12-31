package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/auth"
)

const (
	oidcCookie = "waywatch_oidc"
	oidcPath   = "/api/v1/auth/oidc"
)

// newOIDC returns nil when single sign-on is not configured.
func newOIDC(d Deps) *auth.OIDC {
	c := d.Config.OIDC
	if c.Issuer == "" {
		return nil
	}
	o, err := auth.NewOIDC(c.Issuer, c.ClientID, c.ClientSecret, strings.TrimRight(d.Config.BaseURL, "/")+oidcPath+"/callback")
	if err != nil {
		d.Log.Error("single sign-on is off", "err", err)
		return nil
	}
	return o
}

func (s *Server) ssoName() string {
	if s.oidc == nil {
		return ""
	}
	return s.Config.OIDC.Name
}

var errSSOOff = &apiError{Status: http.StatusNotFound, Code: "not_found", Message: "Single sign-on is not set up."}

// ssoStart keeps the attempt in a cookie and returns the provider's address.
func (s *Server) ssoStart(w http.ResponseWriter, r *http.Request, linkAccount int64) (string, error) {
	address, cookie, err := s.oidc.Start(r.URL.Query().Get("next"), linkAccount)
	if err != nil {
		s.Log.Error("single sign-on failed", "err", err)
		return "", err
	}
	// Lax, so that the browser sends it when the provider leads back here.
	http.SetCookie(w, &http.Cookie{Name: oidcCookie, Value: cookie, Path: oidcPath, HttpOnly: true, Secure: s.secureRequest(r),
		SameSite: http.SameSiteLaxMode, MaxAge: int(auth.OIDCAttemptTTL.Seconds())})
	return address, nil
}

func (s *Server) oidcStart(w http.ResponseWriter, r *http.Request) error {
	if s.oidc == nil {
		return errSSOOff
	}
	address, err := s.ssoStart(w, r, 0)
	if err != nil {
		address = "/login?sso=unreachable"
	}
	http.Redirect(w, r, address, http.StatusSeeOther)
	return nil
}

func (s *Server) oidcLink(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if s.oidc == nil {
		return errSSOOff
	}
	if p.ViaToken {
		return forbidden("Single sign-on cannot be connected with an API token.")
	}
	address, err := s.ssoStart(w, r, p.AccountID)
	if err != nil {
		return &apiError{Status: http.StatusBadGateway, Code: "sso_unreachable", Message: "The single sign-on provider did not answer.", Hint: "The log of Waywatch says why."}
	}
	return ok(w, map[string]string{"url": address})
}

func (s *Server) oidcStatus(w http.ResponseWriter, r *http.Request) error {
	linked, err := s.Auth.SSOLinked(r.Context(), principal(r).AccountID)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"name": s.ssoName(), "linked": linked})
}

// oidcCallback always answers with a redirect: a person is looking at it. The
// page that opens explains the code in ?sso=; details only go to the log.
func (s *Server) oidcCallback(w http.ResponseWriter, r *http.Request) error {
	if s.oidc == nil {
		return errSSOOff
	}
	if allowed, retry := s.loginLimiter.allow(s.clientIP(r)); !allowed {
		tooMany(w, retry)
		return nil
	}
	var cookie string
	if c, err := r.Cookie(oidcCookie); err == nil {
		cookie = c.Value
	}
	http.SetCookie(w, &http.Cookie{Name: oidcCookie, Path: oidcPath, MaxAge: -1, HttpOnly: true, Secure: s.secureRequest(r), SameSite: http.SameSiteLaxMode})
	id, a, err := s.oidc.Finish(r.Context(), cookie, r.URL.Query())
	linking := a != nil && a.LinkAccount != 0
	target := "/"
	if err == nil && linking {
		target, err = "/settings?tab=account&sso=linked", s.ssoLink(r, a.LinkAccount, id)
	} else if err == nil {
		var token string
		var p *auth.Principal
		var created bool
		token, p, created, err = s.Auth.LoginSSO(r.Context(), id, s.Config.OIDC.CreateRole, s.clientIP(r), r.UserAgent())
		if err == nil {
			s.setSessionCookie(w, r, token)
			if created {
				auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "account.created", p.Username, map[string]any{"by": "single sign-on", "role": p.Role})
			}
			auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "auth.login", p.Username, map[string]any{"by": "single sign-on"})
			if a.Next != "" {
				target = a.Next
			}
			if p.MFAPending {
				target = "/login?step=mfa&next=" + url.QueryEscape(target)
			}
		}
	}
	if err != nil {
		code := "failed"
		for known, c := range map[error]string{auth.ErrSSOExpired: "expired", auth.ErrSSOUnknown: "unknown", auth.ErrSSOTaken: "taken",
			auth.ErrSSOForbidden: "refused", auth.ErrDisabled: "disabled"} {
			if errors.Is(err, known) {
				code = c
			}
		}
		s.Log.Warn("single sign-on failed", "err", err)
		auth.Audit(r.Context(), s.DB, nil, s.clientIP(r), "auth.login_failed", "single sign-on", map[string]any{"reason": code})
		target = "/login?sso=" + code
		if linking {
			target = "/settings?tab=account&sso=" + code
		}
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
	return nil
}

// ssoLink connects the identity, but only for the person who asked for it and
// is still signed in.
func (s *Server) ssoLink(r *http.Request, account int64, id *auth.Identity) error {
	p, err := s.authenticate(r)
	if err != nil || p.MFAPending || p.ViaToken || p.AccountID != account {
		return auth.ErrSSOExpired
	}
	if err := s.Auth.LinkSSO(r.Context(), account, id); err != nil {
		return err
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "auth.sso_linked", p.Username, nil)
	return nil
}

// totpPending gives a page that was opened again, or that single sign-on led
// to, what it needs to send the code.
func (s *Server) totpPending(w http.ResponseWriter, r *http.Request) error {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if p, err := s.Auth.SessionPrincipal(r.Context(), c.Value); err == nil && p.MFAPending {
			return ok(w, map[string]string{"csrf_token": p.CSRFToken})
		}
	}
	return ok(w, map[string]string{"csrf_token": ""})
}
