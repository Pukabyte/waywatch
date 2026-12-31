package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/TaakoOfficial/waywatch/internal/auth"
)

// roleErr maps errors of role and account administration to API errors.
func roleErr(err error) error {
	var used *auth.RoleInUseError
	var input auth.InputError
	switch {
	case errors.Is(err, auth.ErrRoleNotFound):
		return notFound("Role not found.")
	case errors.Is(err, auth.ErrAccountNotFound):
		return notFound("Account not found.")
	case errors.Is(err, auth.ErrNotGrantable):
		return &apiError{Status: http.StatusForbidden, Code: "forbidden", Message: "This needs permissions you do not have yourself.",
			Hint: "Only somebody with at least the same permissions can give out or change them."}
	case errors.Is(err, auth.ErrBuiltinRole), errors.Is(err, auth.ErrRoleName), errors.Is(err, auth.ErrOwnAccount), errors.As(err, &used):
		return &apiError{Status: http.StatusConflict, Code: "conflict", Message: err.Error()}
	case errors.As(err, &input):
		return badRequest(err.Error())
	}
	return err
}

func (s *Server) listRoles(w http.ResponseWriter, r *http.Request) error {
	roles, err := s.Auth.Roles(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"roles": roles})
}

func (s *Server) createRole(w http.ResponseWriter, r *http.Request) error {
	var body auth.RoleInput
	if err := decode(r, &body); err != nil {
		return err
	}
	p := principal(r)
	id, err := s.Auth.CreateRole(r.Context(), p, body)
	if err != nil {
		return roleErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "role.created", body.Name, map[string]any{"role_id": id, "permissions": body.Permissions})
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
	return nil
}

func (s *Server) updateRole(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var body auth.RoleInput
	if err := decode(r, &body); err != nil {
		return err
	}
	p := principal(r)
	if err := s.Auth.UpdateRole(r.Context(), p, id, body); err != nil {
		return roleErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "role.updated", body.Name, map[string]any{"role_id": id, "permissions": body.Permissions})
	return ok(w, map[string]bool{"ok": true})
}

func (s *Server) deleteRole(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	p := principal(r)
	if err := s.Auth.DeleteRole(r.Context(), p, id); err != nil {
		return roleErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "role.deleted", strconv.FormatInt(id, 10), nil)
	return ok(w, map[string]bool{"ok": true})
}

func (s *Server) updateAccount(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var body struct {
		RoleID      *int64          `json:"role_id"`
		ServerScope json.RawMessage `json:"server_scope"` // left out: unchanged; null: all servers
		Disabled    *bool           `json:"disabled"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	c := auth.AccountChange{RoleID: body.RoleID, SetScope: body.ServerScope != nil, Disabled: body.Disabled}
	if c.SetScope {
		if err := json.Unmarshal(body.ServerScope, &c.Scope); err != nil {
			return badRequest("server_scope must be a list of server ids, or null for all servers")
		}
	}
	p := principal(r)
	if err := s.Auth.UpdateAccount(r.Context(), p, id, c); err != nil {
		return roleErr(err)
	}
	details := map[string]any{}
	if c.RoleID != nil {
		details["role_id"] = *c.RoleID
	}
	if c.SetScope {
		details["server_scope"] = c.Scope
	}
	if c.Disabled != nil {
		details["disabled"] = *c.Disabled
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "account.updated", strconv.FormatInt(id, 10), details)
	return ok(w, map[string]bool{"ok": true})
}
