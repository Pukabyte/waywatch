package api

import (
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/auth"
)

func TestCustomRoles(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	one, two := e.addServer(a, "One"), e.addServer(a, "Two")
	role := func(name string, perms ...string) map[string]any {
		return map[string]any{"name": name, "permissions": perms}
	}
	var made struct{ ID int64 }

	for name, body := range map[string]map[string]any{
		"everything":      role("Boss", "*"),
		"unknown":         role("Boss", "nope"),
		"no permissions":  role("Boss"),
		"name too short":  role("B", "stats.view"),
		"spaces are name": role("   ", "stats.view"),
	} {
		if code := a.do("POST", "/api/v1/roles", body, nil); code != 400 {
			t.Errorf("%s: %d, want 400", name, code)
		}
	}
	if code := a.do("POST", "/api/v1/roles", role("ADMIN", "stats.view"), nil); code != 409 {
		t.Errorf("name of a built-in role: %d, want 409", code)
	}
	if code := a.do("POST", "/api/v1/roles", role("Support", "stats.view", "servers.view", "stats.view"), &made); code != 201 {
		t.Fatalf("create: %d", code)
	}
	support := "/api/v1/roles/" + itoa(made.ID)

	if code := a.do("POST", "/api/v1/accounts", map[string]any{"username": "sue", "password": "a-long-password-9", "role_id": made.ID}, &made); code != 201 {
		t.Fatalf("account: %d", code)
	}
	sue := "/api/v1/accounts/" + itoa(made.ID)
	c := e.client()
	c.login("sue", "a-long-password-9")
	see := func(want int, path string) {
		t.Helper()
		if code := c.do("GET", path, nil, nil); code != want {
			t.Errorf("GET %s as sue: %d, want %d", path, code, want)
		}
	}
	see(200, "/api/v1/servers/"+itoa(two))
	see(403, "/api/v1/users")

	// A changed role and server list apply to a signed-in account at once.
	if code := a.do("PUT", support, role("Support", "servers.view", "users.view"), nil); code != 200 {
		t.Fatalf("update: %d", code)
	}
	see(200, "/api/v1/users")
	if code := a.do("PATCH", sue, map[string]any{"server_scope": []int64{one}}, nil); code != 200 {
		t.Fatalf("scope: %d", code)
	}
	see(404, "/api/v1/servers/"+itoa(two))
	if code := a.do("PATCH", sue, map[string]any{"disabled": false}, nil); code != 200 {
		t.Fatal(code)
	}
	see(404, "/api/v1/servers/"+itoa(two)) // the servers were left out, so they stay
	if code := a.do("PATCH", sue, map[string]any{"server_scope": nil}, nil); code != 200 {
		t.Fatal(code)
	}
	see(200, "/api/v1/servers/"+itoa(two))

	if code := a.do("DELETE", support, nil, nil); code != 409 {
		t.Errorf("delete a used role: %d, want 409", code)
	}
	for _, m := range []string{"PUT", "DELETE"} {
		if code := a.do(m, "/api/v1/roles/1", role("Fake", "stats.view"), nil); code != 409 {
			t.Errorf("%s a built-in role: %d, want 409", m, code)
		}
	}

	// Disabling signs the account out for good.
	for _, off := range []bool{true, false} {
		if code := a.do("PATCH", sue, map[string]any{"disabled": off}, nil); code != 200 {
			t.Fatal(code)
		}
		see(401, "/api/v1/servers")
	}

	var viewer int64
	if err := e.db.R.QueryRow(`SELECT id FROM roles WHERE name='viewer'`).Scan(&viewer); err != nil {
		t.Fatal(err)
	}
	if code := a.do("PATCH", sue, map[string]any{"role_id": viewer}, nil); code != 200 {
		t.Fatal(code)
	}
	if code := a.do("DELETE", support, nil, nil); code != 200 {
		t.Errorf("delete: %d", code)
	}
	if code := a.do("DELETE", support, nil, nil); code != 404 {
		t.Errorf("delete again: %d, want 404", code)
	}
}

// Somebody who may manage accounts must not get, give or take away more than
// their own permissions.
func TestAccountManagerCannotEscalate(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	m := e.accountWithPerms(a, "manager", []string{"accounts.manage", "stats.view"})
	e.accountWithPerms(a, "helper", []string{"stats.view"})
	e.accountWithPerms(a, "stopper", []string{"stats.view", "streams.terminate"})
	ids := map[string]int64{}
	accounts, err := auth.NewService(e.db, nil).ListAccounts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	roles := map[string]int64{}
	for _, x := range accounts {
		ids[x.Username], roles[x.Username] = x.ID, x.RoleID
	}
	admin := accounts[0]
	for _, x := range accounts {
		if x.Role == "admin" {
			admin = x
		}
	}
	acc := func(id int64) string { return "/api/v1/accounts/" + itoa(id) }
	perms := func(p ...auth.Permission) map[string]any { return map[string]any{"name": "Changed", "permissions": p} }
	for _, x := range []struct {
		what, method, path string
		body               map[string]any
		want               int
	}{
		{"new administrator", "POST", "/api/v1/accounts", map[string]any{"username": "evil", "password": "a-long-password-9", "role_id": admin.RoleID}, 403},
		{"stronger role", "POST", "/api/v1/roles", perms("streams.terminate"), 403},
		{"own role made stronger", "PUT", "/api/v1/roles/" + itoa(roles["manager"]), perms("accounts.manage", "settings.manage"), 403},
		{"role of a stronger account", "PUT", "/api/v1/roles/" + itoa(roles["stopper"]), perms("stats.view"), 403},
		{"delete a stronger role", "DELETE", "/api/v1/roles/" + itoa(roles["stopper"]), nil, 403},
		{"promote", "PATCH", acc(ids["helper"]), map[string]any{"role_id": admin.RoleID}, 403},
		{"disable the administrator", "PATCH", acc(admin.ID), map[string]any{"disabled": true}, 403},
		{"own account", "PATCH", acc(ids["manager"]), map[string]any{"server_scope": nil}, 409},
		{"unknown account", "PATCH", acc(9999), map[string]any{"disabled": true}, 404},
		{"unknown role", "PATCH", acc(ids["helper"]), map[string]any{"role_id": 9999}, 404},
		{"weaker account", "PATCH", acc(ids["helper"]), map[string]any{"disabled": true}, 200},
	} {
		if code := m.do(x.method, x.path, x.body, nil); code != x.want {
			t.Errorf("%s: %d, want %d", x.what, code, x.want)
		}
	}
	if code := a.do("PATCH", acc(admin.ID), map[string]any{"disabled": true}, nil); code != 409 {
		t.Errorf("an administrator disabling themselves: %d, want 409", code)
	}
}
