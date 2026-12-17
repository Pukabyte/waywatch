package api

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type dashboardResp struct {
	Layout *struct {
		Version int `json:"version"`
		Widgets []struct {
			Key      string         `json:"key"`
			Type     string         `json:"type"`
			Size     string         `json:"size"`
			Settings map[string]any `json:"settings"`
		} `json:"widgets"`
	} `json:"layout"`
	Source     string `json:"source"`
	UpdatedAt  *int64 `json:"updated_at"`
	HasDefault bool   `json:"has_default"`
}

func TestDashboardLayoutPerAccount(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	var viewerRole struct {
		Roles []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"roles"`
	}
	admin.do("GET", "/api/v1/roles", nil, &viewerRole)
	var roleID int64
	for _, r := range viewerRole.Roles {
		if r.Name == "viewer" {
			roleID = r.ID
		}
	}
	if code := admin.do("POST", "/api/v1/accounts", map[string]any{"username": "val", "password": "viewer-password-1", "role_id": roleID}, nil); code != 201 && code != 200 {
		t.Fatalf("create account: %d", code)
	}
	viewer := e.client()
	viewer.login("val", "viewer-password-1")

	// Nothing saved: the built-in layout.
	var got dashboardResp
	if code := viewer.do("GET", "/api/v1/dashboard", nil, &got); code != 200 || got.Source != "builtin" || got.Layout != nil {
		t.Fatalf("initial: %d %+v", code, got)
	}

	// The viewer saves a layout, including a widget it cannot load data
	// for: the layout is only a preference.
	layout := map[string]any{"version": 1, "widgets": []map[string]any{
		{"key": "a", "type": "now-playing", "size": "l", "settings": map[string]any{"limit": 8}},
		{"key": "b", "type": "agent-hosts", "size": "s"},
	}}
	if code := viewer.do("PUT", "/api/v1/dashboard", layout, &got); code != 200 || got.Source != "account" || len(got.Layout.Widgets) != 2 {
		t.Fatalf("save: %d %+v", code, got)
	}
	got = dashboardResp{}
	viewer.do("GET", "/api/v1/dashboard", nil, &got)
	if got.Source != "account" || got.Layout.Widgets[0].Size != "l" || got.Layout.Widgets[0].Settings["limit"] != float64(8) {
		t.Fatalf("reload: %+v", got)
	}
	// The administrator still sees the built-in layout.
	var adm dashboardResp
	admin.do("GET", "/api/v1/dashboard", nil, &adm)
	if adm.Source != "builtin" {
		t.Fatalf("admin: %+v", adm)
	}

	// Invalid layouts are refused with a message.
	var apiErr errorBody
	bad := map[string]any{"version": 1, "widgets": []map[string]any{{"key": "a", "type": "now-playing", "size": "s"}}}
	if code := viewer.do("PUT", "/api/v1/dashboard", bad, &apiErr); code != 400 || apiErr.Error.Code != "invalid_layout" || !strings.Contains(apiErr.Error.Message, "size") {
		t.Fatalf("bad size: %d %+v", code, apiErr)
	}
	// Oversized bodies are refused before parsing.
	req, _ := http.NewRequest("PUT", e.srv.URL+"/api/v1/dashboard", strings.NewReader(`{"version":1,"widgets":[],"x":"`+strings.Repeat("a", 20000)+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", viewer.csrf)
	resp, err := viewer.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized: %d", resp.StatusCode)
	}

	// Writes need the CSRF token like every other cookie-authenticated write.
	noCSRF := *viewer
	noCSRF.csrf = ""
	if code := noCSRF.do("PUT", "/api/v1/dashboard", layout, nil); code != 403 {
		t.Fatalf("no csrf: %d", code)
	}

	// Only settings.manage may set the default.
	if code := viewer.do("PUT", "/api/v1/dashboard/default", layout, nil); code != 403 {
		t.Fatalf("viewer default: %d", code)
	}
	def := map[string]any{"version": 1, "widgets": []map[string]any{{"key": "x", "type": "active-streams", "size": "m"}}}
	if code := admin.do("PUT", "/api/v1/dashboard/default", def, nil); code != 200 {
		t.Fatalf("admin default: %d", code)
	}
	admin.do("GET", "/api/v1/dashboard", nil, &adm)
	if adm.Source != "default" || !adm.HasDefault || adm.Layout.Widgets[0].Type != "active-streams" {
		t.Fatalf("admin sees default: %+v", adm)
	}

	// Resetting drops the viewer's own layout: the default shows again.
	got = dashboardResp{}
	if code := viewer.do("DELETE", "/api/v1/dashboard", nil, &got); code != 200 || got.Source != "default" {
		t.Fatalf("reset: %d %+v", code, got)
	}

	// Removing the default brings back the built-in layout, and is audited.
	if code := viewer.do("DELETE", "/api/v1/dashboard/default", nil, nil); code != 403 {
		t.Fatalf("viewer delete default: %d", code)
	}
	var del struct {
		Removed bool `json:"removed"`
	}
	if code := admin.do("DELETE", "/api/v1/dashboard/default", nil, &del); code != 200 || !del.Removed {
		t.Fatalf("delete default: %d %+v", code, del)
	}
	got = dashboardResp{}
	viewer.do("GET", "/api/v1/dashboard", nil, &got)
	if got.Source != "builtin" || got.HasDefault {
		t.Fatalf("after default removed: %+v", got)
	}
	var audit struct {
		Entries []struct {
			Action string `json:"action"`
		} `json:"entries"`
	}
	admin.do("GET", "/api/v1/audit", nil, &audit)
	var actions []string
	for _, a := range audit.Entries {
		actions = append(actions, a.Action)
	}
	joined := strings.Join(actions, ",")
	if !strings.Contains(joined, "dashboard.default_set") || !strings.Contains(joined, "dashboard.default_removed") {
		t.Fatalf("audit: %v", actions)
	}

	// The catalog is public to signed-in accounts and lists every widget.
	var cat struct {
		MaxWidgets int                       `json:"max_widgets"`
		Widgets    map[string]map[string]any `json:"widgets"`
	}
	if code := viewer.do("GET", "/api/v1/dashboard/catalog", nil, &cat); code != 200 || cat.MaxWidgets != 40 || cat.Widgets["now-playing"] == nil {
		t.Fatalf("catalog: %d %+v", code, cat)
	}
	if code := e.client().do("GET", "/api/v1/dashboard", nil, nil); code != 401 {
		t.Fatalf("anonymous: %d", code)
	}
}
