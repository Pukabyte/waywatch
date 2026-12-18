package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/notify"
	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func (e *env) roleID(c *client, name string) int64 {
	var roles struct {
		Roles []struct {
			ID   int64
			Name string
		}
	}
	c.do("GET", "/api/v1/roles", nil, &roles)
	for _, r := range roles.Roles {
		if r.Name == name {
			return r.ID
		}
	}
	e.t.Fatalf("role %s not found", name)
	return 0
}

func rawGet(t *testing.T, c *client, path string) string {
	t.Helper()
	req, _ := http.NewRequest("GET", c.e.srv.URL+path, nil)
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

// A play starts on the fake provider, rules fire, and a webhook receiver
// gets the rendered payloads.
func TestNotificationEndToEndWebhook(t *testing.T) {
	e := newEnv(t)
	a := e.admin()

	var mu sync.Mutex
	got := map[string]notify.WebhookBody{}
	recv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b notify.WebhookBody
		_ = json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		got[b.Trigger] = b
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer recv.Close()

	var ch notify.Channel
	if code := a.do("POST", "/api/v1/notifications/channels", map[string]any{"name": "hook", "kind": "webhook", "secret": map[string]string{"url": recv.URL + "/in?token=HOOKSECRET"}}, &ch); code != 201 {
		t.Fatalf("create channel: %d", code)
	}
	for _, rule := range []map[string]any{
		{"name": "starts", "trigger": "play_started", "channel_ids": []int64{ch.ID}, "template": map[string]any{"title": "{{.User}} watches {{.Title}}"}},
		{"name": "new users", "trigger": "new_user", "channel_ids": []int64{ch.ID}},
	} {
		if code := a.do("POST", "/api/v1/notifications/rules", rule, nil); code != 201 {
			t.Fatalf("create rule: %d", code)
		}
	}
	id := e.addServer(a, "Home") // first inventory sync sets the baseline
	fake.mu.Lock()
	fake.sessions = []providers.Session{liveSession(60_000, false)}
	fake.mu.Unlock()
	e.pollAndWait(id, 1)

	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n == 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	start, user := got["play_started"], got["new_user"]
	mu.Unlock()
	if start.Title != "=cmd|evil watches A Film" || start.ServerName != "Home" || start.Data["Method"] != "transcode" || start.Sample || start.Test {
		t.Fatalf("play_started payload %+v", start)
	}
	if user.Data["User"] != "=cmd|evil" || user.Data["Source"] != "playback" {
		t.Fatalf("new_user payload %+v", user)
	}
	// A delivery is marked sent after the receiver has answered, so the log
	// can trail the receiver by a moment.
	var log struct{ Deliveries []notify.Delivery }
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		a.do("GET", "/api/v1/notifications/deliveries?status=sent", nil, &log)
		if len(log.Deliveries) == 2 || time.Now().After(deadline) {
			break
		}
	}
	if len(log.Deliveries) != 2 {
		t.Fatalf("delivery log: %+v", log.Deliveries)
	}
	if body := rawGet(t, a, "/api/v1/notifications/deliveries"); strings.Contains(body, "HOOKSECRET") {
		t.Fatal("delivery log leaks the webhook URL")
	}
}

func TestNotificationChannelSecretsAndPermissions(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	const secret = "https://discord.com/api/webhooks/123/SUPERSECRETTOKEN"
	var ch notify.Channel
	if code := a.do("POST", "/api/v1/notifications/channels", map[string]any{"name": "discord", "kind": "discord",
		"config": map[string]any{"username": "Waywatch"}, "secret": map[string]string{"webhook_url": secret}}, &ch); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if !ch.HasSecret || len(ch.SecretFields) != 1 || ch.SecretFields[0] != "webhook_url" {
		t.Fatalf("channel %+v", ch)
	}
	// PATCH without a secret keeps the stored one.
	var upd notify.Channel
	if code := a.do("PATCH", "/api/v1/notifications/channels/"+itoa(ch.ID), map[string]any{"name": "renamed", "config": map[string]any{}, "secret": map[string]string{"webhook_url": ""}}, &upd); code != 200 {
		t.Fatalf("patch: %d", code)
	}
	if upd.Name != "renamed" || !upd.HasSecret {
		t.Fatalf("patched %+v", upd)
	}
	for _, path := range []string{"/api/v1/notifications/channels", "/api/v1/notifications/channels/" + itoa(ch.ID), "/api/v1/audit"} {
		if body := rawGet(t, a, path); strings.Contains(body, "SUPERSECRET") || strings.Contains(body, "webhooks/123") {
			t.Fatalf("%s leaks the secret: %s", path, body)
		}
	}
	// Validation errors.
	if code := a.do("POST", "/api/v1/notifications/channels", map[string]any{"name": "x", "kind": "discord", "secret": map[string]string{"webhook_url": "http://insecure/x"}}, nil); code != 400 {
		t.Fatalf("http discord url: %d", code)
	}
	if code := a.do("POST", "/api/v1/notifications/channels", map[string]any{"name": "x", "kind": "browser_push"}, nil); code != 400 {
		t.Fatalf("browser push without a contact subject: %d", code)
	}
	if code := a.do("POST", "/api/v1/notifications/rules", map[string]any{"name": "media", "trigger": "buffering", "channel_ids": []int64{ch.ID}}, nil); code != 400 {
		t.Fatalf("unavailable trigger: %d", code)
	}
	if code := a.do("POST", "/api/v1/notifications/rules", map[string]any{"name": "cpu", "trigger": "high_cpu", "channel_ids": []int64{ch.ID}, "conditions": map[string]any{"agents": []int64{999}}}, nil); code != 400 {
		t.Fatalf("unknown agent: %d", code)
	}
	if code := a.do("POST", "/api/v1/notifications/rules", map[string]any{"name": "cpu", "trigger": "high_cpu", "channel_ids": []int64{ch.ID}, "conditions": map[string]any{"threshold_percent": 85, "hold_minutes": 5}}, nil); code != 201 {
		t.Fatalf("host CPU rule: %d", code)
	}
	if code := a.do("POST", "/api/v1/notifications/rules", map[string]any{"name": "t", "trigger": "play_started", "channel_ids": []int64{ch.ID}, "template": map[string]any{"body": "{{.Nope}}"}}, nil); code != 400 {
		t.Fatalf("bad template: %d", code)
	}

	// Operators may view but not manage; viewers may not view.
	a.do("POST", "/api/v1/accounts", map[string]any{"username": "op", "password": "operator-password", "role_id": e.roleID(a, "operator")}, nil)
	a.do("POST", "/api/v1/accounts", map[string]any{"username": "viewer", "password": "viewer-password", "role_id": e.roleID(a, "viewer")}, nil)
	op := e.client()
	op.login("op", "operator-password")
	if code := op.do("GET", "/api/v1/notifications/channels", nil, nil); code != 200 {
		t.Fatalf("operator list: %d", code)
	}
	if code := op.do("POST", "/api/v1/notifications/channels/"+itoa(ch.ID)+"/test", map[string]any{}, nil); code != 403 {
		t.Fatalf("operator test: %d", code)
	}
	v := e.client()
	v.login("viewer", "viewer-password")
	if code := v.do("GET", "/api/v1/notifications/inbox", nil, nil); code != 403 {
		t.Fatalf("viewer inbox: %d", code)
	}
	// Server-scoped administrators cannot change global routing.
	sid := e.addServer(a, "Home")
	a.do("POST", "/api/v1/accounts", map[string]any{"username": "scoped", "password": "scoped-password", "role_id": e.roleID(a, "admin"), "server_scope": []int64{sid}}, nil)
	sc := e.client()
	sc.login("scoped", "scoped-password")
	if code := sc.do("POST", "/api/v1/notifications/channels", map[string]any{"name": "x", "kind": "inapp"}, nil); code != 403 {
		t.Fatalf("scoped create: %d", code)
	}
	if code := a.do("DELETE", "/api/v1/notifications/channels/"+itoa(ch.ID), nil, nil); code != 200 {
		t.Fatalf("delete: %d", code)
	}
}

func TestNotificationMetaPreviewAndInbox(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	var meta struct {
		Triggers []notify.TriggerInfo `json:"triggers"`
	}
	a.do("GET", "/api/v1/notifications/triggers", nil, &meta)
	avail := map[string]bool{}
	for _, tr := range meta.Triggers {
		avail[string(tr.ID)] = tr.Available
		if !tr.Available && tr.Reason == "" {
			t.Fatalf("%s unavailable without reason", tr.ID)
		}
	}
	if !avail["play_started"] || !avail["tls_certificate_expiring"] || !avail["high_cpu"] || !avail["probe_failure"] || avail["buffering"] || !avail["new_media"] {
		t.Fatalf("availability %v", avail)
	}
	var kinds struct {
		ChannelKinds []notify.KindInfo `json:"channel_kinds"`
	}
	a.do("GET", "/api/v1/notifications/channel-kinds", nil, &kinds)
	pushKind := false
	for _, k := range kinds.ChannelKinds {
		if k.Kind == "browser_push" {
			pushKind = k.Available && len(k.Fields) > 0
		}
	}
	if !pushKind {
		t.Fatal("browser push is not offered as an available channel kind")
	}

	var pv notify.Preview
	if code := a.do("POST", "/api/v1/notifications/preview", map[string]any{"trigger": "play_started", "kind": "discord",
		"template": map[string]any{"discord": map[string]any{"mode": "both", "embed": map[string]any{"title": "{{.User}} on {{.ServerName}}"}}}}, &pv); code != 200 {
		t.Fatalf("preview: %d", code)
	}
	payload, _ := json.Marshal(pv.Payload)
	if !pv.Sample || !strings.Contains(string(payload), `"title":"[Test] sample-user on Sample Server"`) || !strings.Contains(string(payload), `"content":"[Test] Playback started`) {
		t.Fatalf("preview %s", payload)
	}

	var ch notify.Channel
	a.do("POST", "/api/v1/notifications/channels", map[string]any{"name": "ui", "kind": "inapp"}, &ch)
	var res notify.TestResult
	if code := a.do("POST", "/api/v1/notifications/channels/"+itoa(ch.ID)+"/test", nil, &res); code != 200 || !res.OK {
		t.Fatalf("test: %d %+v", code, res)
	}
	var inbox struct {
		Notifications []notify.InApp
		Unread        int
	}
	a.do("GET", "/api/v1/notifications/inbox?unread=1", nil, &inbox)
	if len(inbox.Notifications) != 1 || inbox.Unread != 1 || !inbox.Notifications[0].Test || !strings.HasPrefix(inbox.Notifications[0].Title, "[Test]") {
		t.Fatalf("inbox %+v", inbox)
	}
	if code := a.do("POST", "/api/v1/notifications/inbox/read", map[string]any{"all": true}, nil); code != 200 {
		t.Fatalf("mark read: %d", code)
	}
	a.do("GET", "/api/v1/notifications/inbox", nil, &inbox)
	if inbox.Unread != 0 || !inbox.Notifications[0].Read {
		t.Fatalf("after read %+v", inbox)
	}
}
