package api

import (
	"net/http"

	"github.com/TaakoOfficial/waywatch/internal/auth"
)

// Links from accounts to clients in WHMCS (docs/users.md). Waywatch stores
// the admin address and client IDs and never contacts WHMCS.
func (s *Server) whmcsRoutes() []route {
	manage := P(auth.PermUsersManage)
	return []route{
		{"GET", "/api/v1/whmcs/settings", "Users", "Address of the WHMCS admin area used for client links; empty when WHMCS is not used", false, manage, s.getWHMCSSettings},
		{"PUT", "/api/v1/whmcs/settings", "Users", "Set the address of the WHMCS admin area, or a client link containing {id} (body: admin_url; empty turns links off; unscoped accounts only)", false, manage, s.updateWHMCSSettings},
		{"PUT", "/api/v1/users/{id}/whmcs", "Users", "Set an account's WHMCS client ID (body: client_id, null to clear; all_linked=true also sets every account of the same person, unscoped accounts only)", false, manage, s.setUserWHMCS},
	}
}

func (s *Server) getWHMCSSettings(w http.ResponseWriter, r *http.Request) error {
	addr, err := s.peopleStore().WHMCSAdminURL(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"admin_url": addr})
}

func (s *Server) updateWHMCSSettings(w http.ResponseWriter, r *http.Request) error {
	if err := requireUnscoped(principal(r)); err != nil {
		return err
	}
	var body struct {
		AdminURL *string `json:"admin_url"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.AdminURL == nil {
		return badRequest("admin_url is required.")
	}
	st := s.peopleStore()
	was, err := st.WHMCSAdminURL(r.Context())
	if err != nil {
		return err
	}
	addr, err := st.SetWHMCSAdminURL(r.Context(), *body.AdminURL)
	if err != nil {
		return peopleErr(err, "Setting")
	}
	s.audit(r, "whmcs.settings_updated", "", map[string]any{"admin_url_from": was, "admin_url_to": addr})
	return ok(w, map[string]any{"admin_url": addr})
}

func (s *Server) setUserWHMCS(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	p := principal(r)
	_, serverID, err := s.mediaUserName(r.Context(), id)
	if err != nil {
		return err
	}
	if !p.CanServer(serverID) {
		return notFound("User not found.")
	}
	var body struct {
		ClientID  *int64 `json:"client_id"`
		AllLinked bool   `json:"all_linked"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.AllLinked {
		if err := requireUnscoped(p); err != nil {
			return err
		}
	}
	accounts, err := s.peopleStore().SetWHMCSClient(r.Context(), id, body.ClientID, body.AllLinked)
	if err != nil {
		return peopleErr(err, "User")
	}
	for _, a := range accounts {
		s.audit(r, "media_user.whmcs_set", a.Name, map[string]any{"user_id": a.ID, "server_id": a.ServerID, "client_id": body.ClientID})
	}
	return ok(w, map[string]any{"client_id": body.ClientID, "accounts": len(accounts)})
}
