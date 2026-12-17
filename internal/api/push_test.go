package api

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/notify"
)

func browserSubscription(t *testing.T, endpoint string) map[string]any {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	a := make([]byte, 16)
	_, _ = rand.Read(a)
	enc := base64.RawURLEncoding
	return map[string]any{"endpoint": endpoint, "expirationTime": nil, "label": "Chrome on Windows",
		"keys": map[string]string{"p256dh": enc.EncodeToString(k.PublicKey().Bytes()), "auth": enc.EncodeToString(a)}}
}

func TestBrowserPushSubscriptionsAPI(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	endpoint := "https://updates.push.services.mozilla.com/wpush/v2/ENDPOINTSECRET"

	// Nothing can be subscribed until an administrator creates a channel.
	var st notify.PushStatus
	if code := a.do("GET", "/api/v1/notifications/push", nil, &st); code != 200 || st.Available || st.PublicKey != "" || len(st.Devices) != 0 {
		t.Fatalf("status before setup: %d %+v", code, st)
	}
	if code := a.do("POST", "/api/v1/notifications/push/subscriptions", browserSubscription(t, endpoint), nil); code != 409 {
		t.Fatalf("subscribe before setup: %d", code)
	}
	var ch notify.Channel
	if code := a.do("POST", "/api/v1/notifications/channels", map[string]any{"name": "Browsers", "kind": "browser_push",
		"config": map[string]any{"subject": "mailto:ops@example.com"}}, &ch); code != 201 {
		t.Fatalf("create channel: %d", code)
	}
	if code := a.do("GET", "/api/v1/notifications/push", nil, &st); code != 200 || !st.Available || st.PublicKey == "" || st.EnabledChannels != 1 {
		t.Fatalf("status after setup: %d %+v", code, st)
	}

	var d notify.PushDevice
	if code := a.do("POST", "/api/v1/notifications/push/subscriptions", browserSubscription(t, endpoint), &d); code != 201 {
		t.Fatalf("subscribe: %d", code)
	}
	if d.PushService != "updates.push.services.mozilla.com" || d.Label != "Chrome on Windows" || d.EndpointHash != notify.PushEndpointHash(endpoint) {
		t.Fatalf("device = %+v", d)
	}
	if code := a.do("POST", "/api/v1/notifications/push/subscriptions", browserSubscription(t, "https://192.168.1.2/push"), nil); code != 400 {
		t.Fatalf("private endpoint: %d", code)
	}
	for _, path := range []string{"/api/v1/notifications/push", "/api/v1/audit"} {
		if body := rawGet(t, a, path); strings.Contains(body, "ENDPOINTSECRET") {
			t.Fatalf("%s leaks the push endpoint: %s", path, body)
		}
	}

	// Devices belong to their account.
	a.do("POST", "/api/v1/accounts", map[string]any{"username": "op", "password": "operator-password", "role_id": e.roleID(a, "operator")}, nil)
	op := e.client()
	op.login("op", "operator-password")
	if code := op.do("GET", "/api/v1/notifications/push", nil, &st); code != 200 || len(st.Devices) != 0 {
		t.Fatalf("operator sees %d devices (%d)", len(st.Devices), code)
	}
	if code := op.do("DELETE", "/api/v1/notifications/push/subscriptions/"+itoa(d.ID), nil, nil); code != 404 {
		t.Fatalf("operator removed the admin's device: %d", code)
	}
	if code := op.do("POST", "/api/v1/notifications/push/subscriptions/"+itoa(d.ID)+"/test", map[string]any{}, nil); code != 404 {
		t.Fatalf("operator tested the admin's device: %d", code)
	}
	// Accounts without notifications.view cannot subscribe.
	a.do("POST", "/api/v1/accounts", map[string]any{"username": "viewer", "password": "viewer-password", "role_id": e.roleID(a, "viewer")}, nil)
	v := e.client()
	v.login("viewer", "viewer-password")
	if code := v.do("POST", "/api/v1/notifications/push/subscriptions", browserSubscription(t, "https://fcm.googleapis.com/fcm/send/v"), nil); code != 403 {
		t.Fatalf("viewer subscribe: %d", code)
	}

	// Unsubscribe by endpoint (what the browser does when turning it off).
	var res struct{ Removed bool }
	if code := a.do("POST", "/api/v1/notifications/push/unsubscribe", map[string]any{"endpoint": endpoint}, &res); code != 200 || !res.Removed {
		t.Fatalf("unsubscribe: %d %+v", code, res)
	}
	if code := a.do("POST", "/api/v1/notifications/push/unsubscribe", map[string]any{"endpoint": endpoint}, &res); code != 200 || res.Removed {
		t.Fatalf("second unsubscribe: %d %+v", code, res)
	}
	a.do("POST", "/api/v1/notifications/push/subscriptions", browserSubscription(t, endpoint), &d)
	if code := a.do("DELETE", "/api/v1/notifications/push/subscriptions/"+itoa(d.ID), nil, nil); code != 200 {
		t.Fatalf("remove: %d", code)
	}
	if code := a.do("GET", "/api/v1/notifications/push", nil, &st); code != 200 || len(st.Devices) != 0 {
		t.Fatalf("devices after removal: %+v", st.Devices)
	}
	if body := rawGet(t, a, "/api/v1/audit"); !strings.Contains(body, "notification.push.subscribed") || !strings.Contains(body, "notification.push.unsubscribed") {
		t.Fatal("subscription changes are not audited")
	}
}
