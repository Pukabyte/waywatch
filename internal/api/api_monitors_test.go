package api

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAPIMonitorPermissionsAndUpdates(t *testing.T) {
	e := newEnv(t)
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "identity.json"), []byte(`{"username":"sample-account","server_id":7,"account_id":82,"service_id":301}`), 0644)
	e.api.Config.APIMonitorDir = d
	os.WriteFile(filepath.Join(d, "config.json"), []byte(`{"enabled":true,"thresholds":{"5m":1000,"1h":5000,"24h":5000,"preview_5m":25},"cooldown_seconds":21600,"quiet_seconds":600}`), 0600)
	admin := e.admin()
	if code := admin.do("GET", "/api/v1/api-monitors/account", nil, nil); code != 200 {
		t.Fatalf("read %d", code)
	}
	if code := admin.do("PATCH", "/api/v1/api-monitors/account", map[string]any{"service_id": 999}, nil); code != 400 {
		t.Fatalf("identity mutation %d", code)
	}

	if code := e.client().do("GET", "/api/v1/api-monitors/account", nil, nil); code != 401 {
		t.Fatalf("unauthenticated %d", code)
	}
	var roles struct {
		Roles []struct {
			ID   int64
			Name string
		}
	}
	admin.do("GET", "/api/v1/roles", nil, &roles)
	var role int64
	for _, r := range roles.Roles {
		if r.Name == "operator" {
			role = r.ID
		}
	}
	if code := admin.do("POST", "/api/v1/accounts", map[string]any{"username": "scoped", "password": "scoped-password", "role_id": role, "server_scope": []int64{99}}, nil); code != 201 {
		t.Fatalf("scoped account %d", code)
	}
	scoped := e.client()
	scoped.login("scoped", "scoped-password")
	for _, method := range []string{"GET", "PATCH"} {
		if code := scoped.do(method, "/api/v1/api-monitors/account", map[string]any{}, nil); code != 403 {
			t.Fatalf("scoped %s %d", method, code)
		}
	}
	if code := admin.do("PATCH", "/api/v1/api-monitors/account", map[string]any{"enabled": false, "thresholds": map[string]int{"5m": 1000, "1h": 5000, "24h": 5000, "preview_5m": 25}, "cooldown_seconds": 21600, "quiet_seconds": 600}, nil); code != 200 {
		t.Fatalf("save %d", code)
	}

	var custom struct{ ID int64 }
	if code := admin.do("POST", "/api/v1/roles", map[string]any{"name": "Alert reader", "permissions": []string{"rules.view"}}, &custom); code != 201 {
		t.Fatalf("role %d", code)
	}
	if code := admin.do("POST", "/api/v1/accounts", map[string]any{"username": "reader", "password": "reader-password", "role_id": custom.ID, "server_scope": []int64{7}}, nil); code != 201 {
		t.Fatalf("reader %d", code)
	}
	reader := e.client()
	reader.login("reader", "reader-password")
	if code := reader.do("GET", "/api/v1/api-monitors/account", nil, nil); code != 200 {
		t.Fatalf("reader get %d", code)
	}
	if code := reader.do("PATCH", "/api/v1/api-monitors/account", map[string]any{}, nil); code != 403 {
		t.Fatalf("reader write %d", code)
	}
	token := admin.csrf
	admin.csrf = ""
	if code := admin.do("PATCH", "/api/v1/api-monitors/account", map[string]any{}, nil); code != 403 {
		t.Fatalf("missing csrf %d", code)
	}
	admin.csrf = token

	var target string
	if err := e.db.R.QueryRow(`SELECT target FROM audit_log WHERE action='api_monitor.updated' ORDER BY id DESC LIMIT 1`).Scan(&target); err != nil {
		t.Fatal(err)
	}
	if target != "sample-account" {
		t.Fatalf("audit target %q", target)
	}
}

// A broken bridge file must show up in Waywatch instead of hiding the monitor.
func TestAPIMonitorReportsBrokenFiles(t *testing.T) {
	e := newEnv(t)
	d := t.TempDir()
	e.api.Config.APIMonitorDir = d
	admin := e.admin()
	type view struct {
		Available bool
		Username  string
		Problem   string
		Config    *struct{}
	}
	get := func() (v view) {
		t.Helper()
		if code := admin.do("GET", "/api/v1/api-monitors/account", nil, &v); code != 200 {
			t.Fatalf("read %d", code)
		}
		return v
	}
	settings := map[string]any{"enabled": true, "thresholds": map[string]int{"5m": 1, "1h": 1, "24h": 1, "preview_5m": 1}, "cooldown_seconds": 60, "quiet_seconds": 60}

	if v := get(); v.Available || v.Problem != "" {
		t.Fatalf("no identity: %+v", v)
	}
	if code := admin.do("PATCH", "/api/v1/api-monitors/account", settings, nil); code != 400 {
		t.Fatalf("save without identity %d", code)
	}

	os.WriteFile(filepath.Join(d, "identity.json"), []byte(`{"username":"sample-account","server_id":7,"account_id":82}`), 0644)
	os.WriteFile(filepath.Join(d, "config.json"), []byte(`{"enabled":`), 0600)
	if v := get(); !v.Available || v.Username != "sample-account" || v.Problem == "" || v.Config != nil {
		t.Fatalf("broken config: %+v", v)
	}
	if code := admin.do("PATCH", "/api/v1/api-monitors/account", settings, nil); code != 400 {
		t.Fatalf("save over a broken config %d", code)
	}

	os.WriteFile(filepath.Join(d, "identity.json"), []byte(`nonsense`), 0644)
	if v := get(); !v.Available || v.Problem == "" {
		t.Fatalf("broken identity: %+v", v)
	}
	var roles struct {
		Roles []struct {
			ID   int64
			Name string
		}
	}
	admin.do("GET", "/api/v1/roles", nil, &roles)
	for _, r := range roles.Roles {
		if r.Name == "operator" {
			admin.do("POST", "/api/v1/accounts", map[string]any{"username": "scoped", "password": "scoped-password", "role_id": r.ID, "server_scope": []int64{7}}, nil)
		}
	}
	scoped := e.client()
	scoped.login("scoped", "scoped-password")
	if code := scoped.do("GET", "/api/v1/api-monitors/account", nil, nil); code != 403 {
		t.Fatalf("scoped account sees a monitor of an unknown server: %d", code)
	}
}
