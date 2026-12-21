package notify

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestPushoverSend(t *testing.T) {
	rec := newRecorder(t, 200, `{"status":1,"request":"647d2300-702c-4b38-8b2f-d56326ae460b"}`, nil)
	d := mustDriver(t, KindPushover, `{"api_base_url":"`+rec.srv.URL+`","priority":2,"sound":"siren","device":"phone"}`,
		map[string]string{"api_token": "APPTOKEN", "user_key": "USERKEY"})
	if err := d.validate(); err != nil {
		t.Fatal(err)
	}
	if err := d.send(context.Background(), rec.srv.Client(), sampleRendered(d, TrigNewUser)); err != nil {
		t.Fatal(err)
	}
	c := rec.last(t)
	if c.method != http.MethodPost || c.path != "/1/messages.json" {
		t.Fatalf("request %s %s", c.method, c.path)
	}
	m := decodeBody(t, c.body)
	if m["token"] != "APPTOKEN" || m["user"] != "USERKEY" || m["priority"] != float64(2) || m["retry"] != float64(60) ||
		m["expire"] != float64(3600) || m["sound"] != "siren" || m["device"] != "phone" || m["message"] == "" || m["title"] == "" {
		t.Fatalf("payload %v", m)
	}
	// The preview payload never carries the secrets.
	pv := d.payload(sampleRendered(d, TrigNewUser)).(map[string]any)
	if pv["token"] == "APPTOKEN" || pv["user"] == "USERKEY" {
		t.Fatal("preview leaks secrets")
	}
}

func TestPushoverErrors(t *testing.T) {
	sec := map[string]string{"api_token": "APPTOKEN", "user_key": "USERKEY"}
	bad := newRecorder(t, 400, `{"user":"invalid","errors":["user identifier is not a valid user, group, or subscribed user key"],"status":0}`, nil)
	d := mustDriver(t, KindPushover, `{"api_base_url":"`+bad.srv.URL+`"}`, sec)
	err := d.send(context.Background(), bad.srv.Client(), sampleRendered(d, TrigNewUser))
	if err == nil || !strings.Contains(err.Error(), "not a valid user") || isRetryable(err) {
		t.Fatalf("400: %v", err)
	}
	lim := newRecorder(t, 429, `{"status":0,"errors":["rate limited"]}`, map[string]string{"Retry-After": "7"})
	d = mustDriver(t, KindPushover, `{"api_base_url":"`+lim.srv.URL+`"}`, sec)
	err = d.send(context.Background(), lim.srv.Client(), sampleRendered(d, TrigNewUser))
	if !isRetryable(err) || retryDelay(err) != 7*time.Second {
		t.Fatalf("429: %v", err)
	}
	// A 200 without status 1 is not a success.
	odd := newRecorder(t, 200, `{"status":0}`, nil)
	d = mustDriver(t, KindPushover, `{"api_base_url":"`+odd.srv.URL+`"}`, sec)
	if err := d.send(context.Background(), odd.srv.Client(), sampleRendered(d, TrigNewUser)); err == nil {
		t.Fatal("status 0 accepted")
	}
}

func TestMatrixSend(t *testing.T) {
	rec := newRecorder(t, 200, `{"event_id":"$abc"}`, nil)
	d := mustDriver(t, KindMatrix, `{"homeserver_url":"`+rec.srv.URL+`","room_id":"!abc123:example.org","notice":true}`,
		map[string]string{"access_token": "SECRETTOKEN"})
	if err := d.validate(); err != nil {
		t.Fatal(err)
	}
	if err := d.send(context.Background(), rec.srv.Client(), sampleRendered(d, TrigNewUser)); err != nil {
		t.Fatal(err)
	}
	c := rec.last(t)
	if c.method != http.MethodPut || !strings.HasPrefix(c.path, "/_matrix/client/v3/rooms/!abc123:example.org/send/m.room.message/ww") {
		t.Fatalf("request %s %s", c.method, c.path)
	}
	if c.header.Get("Authorization") != "Bearer SECRETTOKEN" {
		t.Fatalf("auth %q", c.header.Get("Authorization"))
	}
	m := decodeBody(t, c.body)
	if m["msgtype"] != "m.notice" || !strings.Contains(m["body"].(string), "\n\n") {
		t.Fatalf("payload %v", m)
	}
	// Every send uses a new transaction id.
	_ = d.send(context.Background(), rec.srv.Client(), sampleRendered(d, TrigNewUser))
	rec.mu.Lock()
	same := rec.reqs[0].path == rec.reqs[1].path
	rec.mu.Unlock()
	if same {
		t.Fatal("transaction id reused")
	}
}

func TestMatrixErrors(t *testing.T) {
	sec := map[string]string{"access_token": "SECRETTOKEN"}
	cfg := func(u string) string { return `{"homeserver_url":"` + u + `","room_id":"!r:example.org"}` }
	bad := newRecorder(t, 401, `{"errcode":"M_UNKNOWN_TOKEN","error":"Unrecognised access token."}`, nil)
	d := mustDriver(t, KindMatrix, cfg(bad.srv.URL), sec)
	err := d.send(context.Background(), bad.srv.Client(), sampleRendered(d, TrigNewUser))
	if err == nil || !strings.Contains(err.Error(), "M_UNKNOWN_TOKEN") || isRetryable(err) {
		t.Fatalf("401: %v", err)
	}
	lim := newRecorder(t, 429, `{"errcode":"M_LIMIT_EXCEEDED","error":"Too many requests","retry_after_ms":2000}`, nil)
	d = mustDriver(t, KindMatrix, cfg(lim.srv.URL), sec)
	err = d.send(context.Background(), lim.srv.Client(), sampleRendered(d, TrigNewUser))
	if !isRetryable(err) || retryDelay(err) != 2*time.Second {
		t.Fatalf("429: %v", err)
	}
}

func TestPushoverMatrixValidation(t *testing.T) {
	cases := []struct {
		kind Kind
		cfg  string
		sec  map[string]string
		ok   bool
	}{
		{KindPushover, `{}`, map[string]string{"api_token": "a", "user_key": "u"}, true},
		{KindPushover, `{}`, map[string]string{"api_token": "a"}, false},
		{KindPushover, `{"priority":3}`, map[string]string{"api_token": "a", "user_key": "u"}, false},
		{KindPushover, `{"priority":2,"retry_seconds":10}`, map[string]string{"api_token": "a", "user_key": "u"}, false},
		{KindPushover, `{"priority":2,"retry_seconds":60,"expire_seconds":20000}`, map[string]string{"api_token": "a", "user_key": "u"}, false},
		{KindPushover, `{"retry_seconds":60}`, map[string]string{"api_token": "a", "user_key": "u"}, false},
		{KindMatrix, `{"homeserver_url":"https://m.example.org","room_id":"!a:example.org"}`, map[string]string{"access_token": "t"}, true},
		{KindMatrix, `{"homeserver_url":"https://m.example.org","room_id":"#alias:example.org"}`, map[string]string{"access_token": "t"}, false},
		{KindMatrix, `{"homeserver_url":"ftp://m.example.org","room_id":"!a:example.org"}`, map[string]string{"access_token": "t"}, false},
		{KindMatrix, `{"homeserver_url":"https://m.example.org","room_id":"!a:example.org"}`, map[string]string{}, false},
	}
	for i, tc := range cases {
		d, err := newDriver(tc.kind, []byte(tc.cfg), tc.sec)
		if err == nil {
			err = d.validate()
		}
		if (err == nil) != tc.ok {
			t.Errorf("case %d (%s): err=%v want ok=%v", i, tc.kind, err, tc.ok)
		}
	}
}

func isRetryable(err error) bool {
	var de *deliveryError
	return errors.As(err, &de) && de.retryable
}

func retryDelay(err error) time.Duration {
	var de *deliveryError
	if errors.As(err, &de) {
		return de.retryAfter
	}
	return 0
}

func TestPushoverMatrixErrorsNeverContainSecrets(t *testing.T) {
	echo := newRecorder(t, 400, `{"errors":["bad"],"errcode":"M_BAD_JSON","error":"bad"}`, nil)
	cases := []struct {
		kind Kind
		cfg  string
		sec  map[string]string
	}{
		{KindPushover, `{"api_base_url":"` + echo.srv.URL + `"}`, map[string]string{"api_token": "SECRETAPP", "user_key": "SECRETUSER"}},
		{KindMatrix, `{"homeserver_url":"` + echo.srv.URL + `","room_id":"!r:example.org"}`, map[string]string{"access_token": "SECRETTOKEN"}},
	}
	for _, tc := range cases {
		d := mustDriver(t, tc.kind, tc.cfg, tc.sec)
		err := d.send(context.Background(), echo.srv.Client(), sampleRendered(d, TrigNewUser))
		if err == nil || strings.Contains(redact(err.Error(), tc.sec), "SECRET") {
			t.Fatalf("%s: %v", tc.kind, err)
		}
	}
}
