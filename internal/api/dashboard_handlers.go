package api

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/dashboard"
)

// dashboardRoutes are the Overview dashboard layout endpoints. A layout is a
// display preference: any signed-in account may read and change its own.
// Widgets still load their data from the regular endpoints, which enforce
// permissions and server scope as usual.
func (s *Server) dashboardRoutes() []route {
	admin := P(auth.PermSettingsManage)
	return []route{
		{"GET", "/api/v1/dashboard", "Dashboard", "The caller's Overview layout: its own, else the administrator's default, else layout null (the built-in layout)", false, nil, s.getDashboard},
		{"PUT", "/api/v1/dashboard", "Dashboard", "Save the caller's Overview layout (validated against the widget catalog)", false, nil, s.putDashboard},
		{"DELETE", "/api/v1/dashboard", "Dashboard", "Reset the caller's Overview layout to the default", false, nil, s.deleteDashboard},
		{"GET", "/api/v1/dashboard/catalog", "Dashboard", "Widget types with their sizes and settings, and the layout limits", false, nil, s.dashboardCatalog},
		{"PUT", "/api/v1/dashboard/default", "Dashboard", "Set the default Overview layout for accounts without their own", false, admin, s.putDashboardDefault},
		{"DELETE", "/api/v1/dashboard/default", "Dashboard", "Remove the default Overview layout (accounts fall back to the built-in one)", false, admin, s.deleteDashboardDefault},
	}
}

func (s *Server) dashboards() *dashboard.Store { return dashboard.NewStore(s.DB, s.Log) }

func (s *Server) getDashboard(w http.ResponseWriter, r *http.Request) error {
	res, err := s.dashboards().Resolve(r.Context(), principal(r).AccountID)
	if err != nil {
		return err
	}
	return ok(w, res)
}

func (s *Server) putDashboard(w http.ResponseWriter, r *http.Request) error {
	l, err := readLayout(r)
	if err != nil {
		return err
	}
	p := principal(r)
	st := s.dashboards()
	if err := st.Save(r.Context(), p.AccountID, l); err != nil {
		return layoutErr(err)
	}
	res, err := st.Resolve(r.Context(), p.AccountID)
	if err != nil {
		return err
	}
	return ok(w, res)
}

func (s *Server) deleteDashboard(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	st := s.dashboards()
	if _, err := st.Delete(r.Context(), p.AccountID); err != nil {
		return err
	}
	res, err := st.Resolve(r.Context(), p.AccountID)
	if err != nil {
		return err
	}
	return ok(w, res)
}

func (s *Server) dashboardCatalog(w http.ResponseWriter, r *http.Request) error {
	return ok(w, dashboard.Catalog)
}

func (s *Server) putDashboardDefault(w http.ResponseWriter, r *http.Request) error {
	l, err := readLayout(r)
	if err != nil {
		return err
	}
	if err := s.dashboards().SaveDefault(r.Context(), l); err != nil {
		return layoutErr(err)
	}
	p := principal(r)
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "dashboard.default_set", "", map[string]any{"widgets": len(l.Widgets)})
	return ok(w, map[string]any{"ok": true, "layout": l})
}

func (s *Server) deleteDashboardDefault(w http.ResponseWriter, r *http.Request) error {
	removed, err := s.dashboards().DeleteDefault(r.Context())
	if err != nil {
		return err
	}
	if removed {
		auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "dashboard.default_removed", "", nil)
	}
	return ok(w, map[string]any{"ok": true, "removed": removed})
}

// readLayout reads and validates a layout body of at most
// dashboard.MaxBytes.
func readLayout(r *http.Request) (dashboard.Layout, error) {
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "application/json") {
		return dashboard.Layout{}, &apiError{Status: 415, Code: "unsupported_media_type", Message: "Content-Type must be application/json."}
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, dashboard.MaxBytes+1))
	if err != nil {
		return dashboard.Layout{}, badRequest("Could not read the request body.")
	}
	if len(raw) > dashboard.MaxBytes {
		return dashboard.Layout{}, &apiError{Status: http.StatusRequestEntityTooLarge, Code: "too_large",
			Message: "The layout is too large.", Hint: "A layout may be at most 16 KiB of JSON."}
	}
	l, err := dashboard.Parse(raw)
	if err != nil {
		return dashboard.Layout{}, layoutErr(err)
	}
	return l, nil
}

func layoutErr(err error) error {
	var ve *dashboard.ValidationError
	if errors.As(err, &ve) {
		return &apiError{Status: http.StatusBadRequest, Code: "invalid_layout", Message: ve.Msg}
	}
	return err
}
