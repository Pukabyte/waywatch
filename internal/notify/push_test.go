package notify

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/infra"
)

// fakeBrowser is a push subscription as a browser would create it: a P-256
// key pair and a 16-octet auth secret.
type fakeBrowser struct {
	key  *ecdh.PrivateKey
	auth []byte
}

func newFakeBrowser(t *testing.T) *fakeBrowser {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	a := make([]byte, 16)
	_, _ = rand.Read(a)
	return &fakeBrowser{key: k, auth: a}
}

type pushedMessage struct {
	path    string
	header  http.Header
	claims  map[string]any
	payload pushMessage
	raw     []byte
}

// fakePushService is an RFC 8030 push service on a TLS test server. It
// checks the VAPID header (RFC 8292) and decrypts every message with the
// browser's private key (RFC 8291), as the user agent would.
type fakePushService struct {
	t        *testing.T
	srv      *httptest.Server
	vapidPub []byte
	mu       sync.Mutex
	browsers map[string]*fakeBrowser
	status   map[string]int
	got      []pushedMessage
}

func newFakePushService(t *testing.T, vapidPub []byte) *fakePushService {
	f := &fakePushService{t: t, vapidPub: vapidPub, browsers: map[string]*fakeBrowser{}, status: map[string]int{}}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakePushService) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if st := f.status[r.URL.Path]; st != 0 {
		w.WriteHeader(st)
		_, _ = io.WriteString(w, "status for "+r.URL.Path)
		return
	}
	b := f.browsers[r.URL.Path]
	if b == nil || r.Method != http.MethodPost {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	fail := func(msg string) {
		f.t.Errorf("push service: %s", msg)
		w.WriteHeader(http.StatusBadRequest)
	}
	if r.Header.Get("Content-Encoding") != "aes128gcm" || r.Header.Get("TTL") == "" || r.Header.Get("Content-Type") != "application/octet-stream" {
		fail("missing Content-Encoding, TTL or Content-Type: " + strings.Join([]string{r.Header.Get("Content-Encoding"), r.Header.Get("TTL"), r.Header.Get("Content-Type")}, ","))
		return
	}
	authz := r.Header.Get("Authorization")
	tok, k, ok := strings.Cut(strings.TrimPrefix(authz, "vapid t="), ", k=")
	if !strings.HasPrefix(authz, "vapid t=") || !ok {
		fail("Authorization is not the vapid scheme: " + authz)
		return
	}
	if !bytes.Equal(mustB64(f.t, k), f.vapidPub) {
		fail("k is not the VAPID public key")
		return
	}
	claims := verifyES256(f.t, tok, f.vapidPub)
	if claims["aud"] != f.srv.URL {
		fail("aud " + claims["aud"].(string) + " is not the push service origin " + f.srv.URL)
		return
	}
	body, _ := io.ReadAll(r.Body)
	if len(body) > 4096 {
		fail("body larger than 4096 octets")
		return
	}
	pt, err := decryptPush(body, b.key, b.auth)
	if err != nil {
		fail("decrypt: " + err.Error())
		return
	}
	var m pushMessage
	dec := json.NewDecoder(bytes.NewReader(pt))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		fail("payload: " + err.Error())
		return
	}
	f.got = append(f.got, pushedMessage{path: r.URL.Path, header: r.Header.Clone(), claims: claims, payload: m, raw: pt})
	w.Header().Set("Location", f.srv.URL+"/message/1")
	w.WriteHeader(http.StatusCreated)
}

func (f *fakePushService) messages() []pushedMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]pushedMessage(nil), f.got...)
}

func (f *fakePushService) setStatus(path string, st int) {
	f.mu.Lock()
	f.status[path] = st
	f.mu.Unlock()
}

// account creates a Waywatch account directly in the database.
func (h *harness) account(name, role string, scope string, disabled bool) int64 {
	h.t.Helper()
	var sc any
	if scope != "" {
		sc = scope
	}
	res, err := h.s.Store.db.W.ExecContext(h.ctx, `INSERT INTO accounts(username,password_hash,role_id,server_scope,disabled,created_at,updated_at)
		VALUES(?,?,(SELECT id FROM roles WHERE name=?),?,?,0,0)`, name, "x", role, sc, disabled)
	if err != nil {
		h.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

// pushSetup creates a browser push channel and a fake push service the
// engine is allowed to reach (the production client refuses loopback).
func (h *harness) pushSetup(cfg string) (int64, *fakePushService) {
	h.t.Helper()
	ch := h.channel("browsers", KindBrowserPush, cfg, nil, nil)
	keys, err := h.s.pushKeys(h.ctx, true)
	if err != nil {
		h.t.Fatal(err)
	}
	f := newFakePushService(h.t, keys.pub)
	h.s.push.hc = f.srv.Client()
	return ch, f
}

// subscribe stores a subscription for a fake browser on the fake service.
// It bypasses endpoint validation, which refuses loopback endpoints.
func (h *harness) subscribe(f *fakePushService, account int64, path string) *fakeBrowser {
	h.t.Helper()
	b := newFakeBrowser(h.t)
	f.mu.Lock()
	f.browsers[path] = b
	f.mu.Unlock()
	sec := pushSecret{Endpoint: f.srv.URL + path, P256dh: b64.EncodeToString(b.key.PublicKey().Bytes()), Auth: b64.EncodeToString(b.auth)}
	if _, err := h.s.Store.savePushSubscription(h.ctx, account, sec, "127.0.0.1", "Test browser", h.now.UnixMilli()); err != nil {
		h.t.Fatal(err)
	}
	return b
}

// runQueued runs every queued delivery once.
func (h *harness) runQueued() {
	for {
		select {
		case j := <-h.s.queue:
			h.s.run(h.ctx, j)
		default:
			return
		}
	}
}

func paths(ms []pushedMessage) map[string]pushedMessage {
	out := map[string]pushedMessage{}
	for _, m := range ms {
		out[m.path] = m
	}
	return out
}

func TestBrowserPushFollowsInboxVisibility(t *testing.T) {
	h := newHarness(t)
	ch, f := h.pushSetup(`{"subject":"mailto:ops@example.com"}`)
	admin := h.account("admin1", "admin", "", false)
	scoped := h.account("op-home", "operator", "["+itoa64(h.server)+"]", false)
	otherScoped := h.account("op-other", "operator", "["+itoa64(h.other)+"]", false)
	noScope := h.account("op-none", "operator", "[]", false)
	viewer := h.account("viewer1", "viewer", "", false) // no notifications.view
	disabled := h.account("gone", "admin", "", true)
	h.subscribe(f, admin, "/p/admin")
	h.subscribe(f, admin, "/p/admin-phone")
	h.subscribe(f, scoped, "/p/scoped")
	h.subscribe(f, otherScoped, "/p/other")
	h.subscribe(f, noScope, "/p/none")
	h.subscribe(f, viewer, "/p/viewer")
	h.subscribe(f, disabled, "/p/disabled")

	h.rule(RuleInput{Trigger: TrigServerOffline, ChannelIDs: []int64{ch}})
	h.status(h.server, "online")
	h.status(h.server, "offline")
	h.runQueued()

	got := paths(f.messages())
	if len(got) != 3 || got["/p/admin"].path == "" || got["/p/admin-phone"].path == "" || got["/p/scoped"].path == "" {
		t.Fatalf("server notification reached %v; want both admin browsers and the account scoped to that server", keys(got))
	}
	m := got["/p/scoped"]
	if !strings.Contains(m.payload.Title, "Home") || m.payload.URL != PushInboxLink || m.payload.Severity != SevCritical ||
		m.payload.Trigger != string(TrigServerOffline) || m.payload.Test {
		t.Errorf("payload = %+v", m.payload)
	}
	if m.header.Get("Urgency") != "high" || m.header.Get("TTL") != "86400" {
		t.Errorf("Urgency %q TTL %q", m.header.Get("Urgency"), m.header.Get("TTL"))
	}
	if m.claims["sub"] != "mailto:ops@example.com" {
		t.Errorf("sub = %v", m.claims["sub"])
	}
	sent := h.deliveries(StatusSent)
	if len(sent) != 1 || !strings.Contains(sent[0].LastError, "Delivered to 3 of 3 browsers") {
		t.Fatalf("delivery log = %+v", sent)
	}

	// A real notification not tied to a server (a probe linked to no server)
	// reaches only accounts that are not limited to servers, as in the inbox.
	before := len(f.messages())
	h.rule(RuleInput{Trigger: TrigProbeFailure, ChannelIDs: []int64{ch}})
	h.probe(4, nil, infra.CheckDown, infra.CheckOK, []string{"Home"}, nil)
	h.runQueued()
	got = paths(f.messages()[before:])
	if len(got) != 2 || got["/p/admin"].path == "" || got["/p/admin-phone"].path == "" {
		t.Fatalf("server-less notification reached %v; want only the unscoped admin's browsers", keys(got))
	}

	// A test message is not tied to a server either, and reaches every
	// account with notifications.view, including server-scoped ones.
	before = len(f.messages())
	res, err := h.s.SendTest(h.ctx, ch, TestInput{})
	if err != nil || !res.OK {
		t.Fatalf("test send: %+v %v", res, err)
	}
	got = paths(f.messages()[before:])
	for _, p := range []string{"/p/admin", "/p/admin-phone", "/p/scoped", "/p/other", "/p/none"} {
		if got[p].path == "" {
			t.Errorf("test message did not reach %s", p)
		}
	}
	if got["/p/viewer"].path != "" || got["/p/disabled"].path != "" || len(got) != 5 {
		t.Errorf("test message reached %v", keys(got))
	}
	if !got["/p/none"].payload.Test || got["/p/none"].header.Get("Urgency") != "normal" {
		t.Errorf("test payload %+v urgency %q", got["/p/none"].payload, got["/p/none"].header.Get("Urgency"))
	}
}

func TestBrowserPushExpiryAndFailureClassification(t *testing.T) {
	h := newHarness(t)
	ch, f := h.pushSetup(`{"subject":"https://example.com/contact","ttl_seconds":60,"urgency":"low"}`)
	admin := h.account("admin1", "admin", "", false)
	h.subscribe(f, admin, "/p/ok")
	h.subscribe(f, admin, "/p/expired-SECRETTOKEN")
	h.subscribe(f, admin, "/p/broken")
	f.setStatus("/p/expired-SECRETTOKEN", http.StatusGone)
	f.setStatus("/p/broken", http.StatusInternalServerError)

	res, err := h.s.SendTest(h.ctx, ch, TestInput{})
	if err != nil || !res.OK {
		t.Fatalf("one browser received it, so the delivery succeeds: %+v %v", res, err)
	}
	note := strings.Join(res.Notes, " ")
	if !strings.Contains(note, "Removed 1 expired") || !strings.Contains(note, "Delivered to 1 of 3") || !strings.Contains(note, "1 failed") {
		t.Errorf("notes = %q", note)
	}
	if strings.Contains(note, "SECRETTOKEN") {
		t.Error("notes contain the push endpoint")
	}
	m := f.messages()[0]
	if m.header.Get("TTL") != "60" || m.header.Get("Urgency") != "low" || m.claims["sub"] != "https://example.com/contact" {
		t.Errorf("headers %v claims %v", m.header, m.claims)
	}
	devices, _ := h.s.Store.ListPushDevices(h.ctx, admin)
	if len(devices) != 2 {
		t.Fatalf("expired subscription was not removed: %d devices", len(devices))
	}
	for _, d := range devices {
		if d.LastSuccessAt == nil && (d.LastErrorAt == nil || !strings.Contains(d.LastError, "HTTP 500")) {
			t.Errorf("device %+v has no recorded outcome", d)
		}
	}

	// Nothing delivered and a temporary failure: the delivery is retried.
	f.setStatus("/p/ok", http.StatusServiceUnavailable)
	_, err = h.s.deliver(h.ctx, ch, 0, sampleEvent(trigTest, h.now), Template{})
	var de *deliveryError
	if !errors.As(err, &de) || !de.retryable || strings.Contains(err.Error(), "/p/") {
		t.Fatalf("all temporary failures: %v", err)
	}
	// A rejected signature is permanent and explains what to do.
	f.setStatus("/p/ok", http.StatusForbidden)
	f.setStatus("/p/broken", http.StatusForbidden)
	_, err = h.s.deliver(h.ctx, ch, 0, sampleEvent(trigTest, h.now), Template{})
	if !errors.As(err, &de) || de.retryable || !strings.Contains(err.Error(), "VAPID") {
		t.Fatalf("403: %v", err)
	}
	// Every subscription expired: nothing left to deliver to.
	f.setStatus("/p/ok", http.StatusNotFound)
	f.setStatus("/p/broken", http.StatusGone)
	r, err := h.s.deliver(h.ctx, ch, 0, sampleEvent(trigTest, h.now), Template{})
	if err != nil || !strings.Contains(strings.Join(r.Notes, " "), "Removed 2 expired") {
		t.Fatalf("all expired: %v %v", r.Notes, err)
	}
	if devices, _ := h.s.Store.ListPushDevices(h.ctx, admin); len(devices) != 0 {
		t.Fatalf("%d devices left", len(devices))
	}
	r, err = h.s.deliver(h.ctx, ch, 0, sampleEvent(trigTest, h.now), Template{})
	if err != nil || !strings.Contains(strings.Join(r.Notes, " "), "No browser is subscribed") {
		t.Fatalf("no subscribers: %v %v", r, err)
	}
}

// The production client only reaches public addresses over verified TLS.
func TestBrowserPushClientRefusesPrivateDestinations(t *testing.T) {
	h := newHarness(t)
	ch, f := h.pushSetup(`{"subject":"mailto:ops@example.com"}`)
	admin := h.account("admin1", "admin", "", false)
	h.subscribe(f, admin, "/p/local")
	h.s.push = newPushSender(5 * time.Second) // the real client
	_, err := h.s.deliver(h.ctx, ch, 0, sampleEvent(trigTest, h.now), Template{})
	var de *deliveryError
	if !errors.As(err, &de) || de.retryable || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("loopback push endpoint: %v", err)
	}
	if len(f.messages()) != 0 {
		t.Fatal("the push reached a loopback address")
	}
}

func TestSubscribePushValidationLimitsAndOwnership(t *testing.T) {
	h := newHarness(t)
	alice := h.account("alice", "admin", "", false)
	bob := h.account("bob", "operator", "", false)
	b := newFakeBrowser(t)
	in := PushSubscriptionInput{Endpoint: "https://fcm.googleapis.com/fcm/send/abc:DEF123", Label: "Firefox\x00 on\nLinux"}
	in.Keys.P256dh = b64.EncodeToString(b.key.PublicKey().Bytes())
	in.Keys.Auth = b64.EncodeToString(b.auth) + "==" // padded base64url is accepted too

	if _, err := h.s.SubscribePush(h.ctx, alice, in); !errors.Is(err, ErrPushUnavailable) {
		t.Fatalf("subscribe without a channel: %v", err)
	}
	if st, err := h.s.PushStatus(h.ctx, alice); err != nil || st.Available || st.PublicKey != "" || st.Reason == "" {
		t.Fatalf("status without a channel: %+v %v", st, err)
	}
	if k, _ := h.s.pushKeys(h.ctx, false); k != nil {
		t.Fatal("a VAPID key was generated before any channel existed")
	}
	h.channel("browsers", KindBrowserPush, `{"subject":"mailto:ops@example.com"}`, nil, nil)

	var ve *ValidationError
	for _, bad := range []string{"http://push.example.com/x", "https://localhost/x", "https://a.localhost/x", "https://10.0.0.1/x",
		"https://127.0.0.1/x", "https://[::1]/x", "https://169.254.169.254/x", "https://u:p@push.example.com/x", "https://push.example.com/x#f", "not a url",
		"https://push.example.com/" + strings.Repeat("a", 2100)} {
		bi := in
		bi.Endpoint = bad
		if _, err := h.s.SubscribePush(h.ctx, alice, bi); !errors.As(err, &ve) {
			t.Errorf("endpoint %q: %v", bad, err)
		}
	}
	badKey := in
	badKey.Keys.P256dh = b64.EncodeToString(append([]byte{4}, make([]byte, 64)...))
	if _, err := h.s.SubscribePush(h.ctx, alice, badKey); !errors.As(err, &ve) {
		t.Errorf("off-curve key: %v", err)
	}
	badAuth := in
	badAuth.Keys.Auth = b64.EncodeToString(make([]byte, 8))
	if _, err := h.s.SubscribePush(h.ctx, alice, badAuth); !errors.As(err, &ve) {
		t.Errorf("short auth: %v", err)
	}

	d, err := h.s.SubscribePush(h.ctx, alice, in)
	if err != nil {
		t.Fatal(err)
	}
	if d.Label != "Firefox on Linux" || d.PushService != "fcm.googleapis.com" || d.EndpointHash != PushEndpointHash(in.Endpoint) {
		t.Errorf("device = %+v", d)
	}
	var enc []byte
	_ = h.s.Store.db.R.QueryRow(`SELECT secret_enc FROM push_subscriptions WHERE id=?`, d.ID).Scan(&enc)
	if bytes.Contains(enc, []byte("DEF123")) || bytes.Contains(enc, []byte(in.Keys.P256dh)) {
		t.Error("the endpoint or keys are stored in the clear")
	}
	// Subscribing the same browser again refreshes it.
	again := in
	again.Label = "Renamed"
	if d2, err := h.s.SubscribePush(h.ctx, alice, again); err != nil || d2.ID != d.ID || d2.Label != "Renamed" {
		t.Fatalf("resubscribe: %+v %v", d2, err)
	}
	// The per-account limit.
	for i := 1; i < MaxPushDevices; i++ {
		more := in
		more.Endpoint = "https://fcm.googleapis.com/fcm/send/" + itoa64(int64(i))
		if _, err := h.s.SubscribePush(h.ctx, alice, more); err != nil {
			t.Fatal(err)
		}
	}
	extra := in
	extra.Endpoint = "https://fcm.googleapis.com/fcm/send/one-too-many"
	if _, err := h.s.SubscribePush(h.ctx, alice, extra); !errors.Is(err, ErrPushDeviceLimit) {
		t.Fatalf("over the limit: %v", err)
	}
	// The same browser signing in as another account moves to that account.
	if _, err := h.s.SubscribePush(h.ctx, bob, in); err != nil {
		t.Fatal(err)
	}
	if list, _ := h.s.Store.ListPushDevices(h.ctx, alice); len(list) != MaxPushDevices-1 {
		t.Errorf("alice has %d devices after bob took one", len(list))
	}
	// Accounts can only remove their own devices.
	bobs, _ := h.s.Store.ListPushDevices(h.ctx, bob)
	if _, err := h.s.Store.DeletePushDevice(h.ctx, alice, bobs[0].ID); !errors.Is(err, ErrPushDeviceNotFound) {
		t.Errorf("alice removed bob's device: %v", err)
	}
	if gone, err := h.s.Store.DeletePushEndpoint(h.ctx, bob, in.Endpoint); err != nil || gone == nil {
		t.Errorf("unsubscribe by endpoint: %v %v", gone, err)
	}
}

func TestVAPIDKeyIsGeneratedOnceAndEncrypted(t *testing.T) {
	h := newHarness(t)
	h.channel("browsers", KindBrowserPush, `{"subject":"mailto:ops@example.com"}`, nil, nil)
	acct := h.account("a", "admin", "", false)
	st, err := h.s.PushStatus(h.ctx, acct)
	if err != nil || !st.Available || len(mustB64(t, st.PublicKey)) != 65 || st.EnabledChannels != 1 || st.MaxDevices != MaxPushDevices {
		t.Fatalf("status = %+v %v", st, err)
	}
	var raw string
	_ = h.s.Store.db.R.QueryRow(`SELECT value FROM settings WHERE key=?`, vapidSettingsKey).Scan(&raw)
	d, _ := h.s.push.keys.priv.Bytes()
	if strings.Contains(raw, b64.EncodeToString(d)) || strings.Contains(raw, string(d)) {
		t.Fatal("the VAPID private key is stored in the clear")
	}
	// A fresh engine on the same database loads the same key.
	other := NewService(h.s.Store.db, h.s.Store.box, h.hub, h.s.servers, h.s.log, Options{TLSCheckDelay: -1})
	st2, err := other.PushStatus(h.ctx, acct)
	if err != nil || st2.PublicKey != st.PublicKey {
		t.Fatalf("key changed: %v", err)
	}
}

func TestTestPushDeviceSendsToThatBrowserOnly(t *testing.T) {
	h := newHarness(t)
	_, f := h.pushSetup(`{"subject":"mailto:ops@example.com"}`)
	acct := h.account("a", "operator", "", false)
	h.subscribe(f, acct, "/p/one")
	h.subscribe(f, acct, "/p/two")
	list, _ := h.s.Store.ListPushDevices(h.ctx, acct)
	res, err := h.s.TestPushDevice(h.ctx, acct, list[0].ID) // newest first: /p/two
	if err != nil || !res.OK {
		t.Fatalf("%+v %v", res, err)
	}
	ms := f.messages()
	if len(ms) != 1 || ms[0].path != "/p/two" || !ms[0].payload.Test {
		t.Fatalf("messages = %+v", ms)
	}
	other := h.account("b", "admin", "", false)
	if _, err := h.s.TestPushDevice(h.ctx, other, list[0].ID); !errors.Is(err, ErrPushDeviceNotFound) {
		t.Fatalf("another account's device: %v", err)
	}
	// No test pushes while an administrator has paused every push channel.
	chans, _ := h.s.pushChannels(h.ctx)
	off := false
	if err := h.s.Store.UpdateChannel(h.ctx, chans[0].ID, ChannelInput{Name: chans[0].Name, Enabled: &off, Config: chans[0].Config}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.TestPushDevice(h.ctx, acct, list[0].ID); !errors.Is(err, ErrPushPaused) {
		t.Fatalf("paused channel: %v", err)
	}
	on := true
	_ = h.s.Store.UpdateChannel(h.ctx, chans[0].ID, ChannelInput{Name: chans[0].Name, Enabled: &on, Config: chans[0].Config})
	f.setStatus("/p/two", http.StatusGone)
	res, _ = h.s.TestPushDevice(h.ctx, acct, list[0].ID)
	if res.OK || !res.Removed {
		t.Fatalf("expired: %+v", res)
	}
}

func TestPushPayloadFitsAndCarriesOnlyInboxFields(t *testing.T) {
	ev := sampleEvent(TrigPlayStarted, time.Now())
	r := render(Template{Body: strings.Repeat("<ü>", 3000)}, ev, nil, false)
	b, err := newPushMessage(r).encode()
	if err != nil || len(b) > pushMaxPayload {
		t.Fatalf("payload is %d octets: %v", len(b), err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for k := range m {
		switch k {
		case "title", "body", "url", "severity", "trigger", "ts", "test":
		default:
			t.Errorf("unexpected payload field %q", k)
		}
	}
	if u, _ := url.Parse(m["url"].(string)); u.IsAbs() {
		t.Errorf("link %v is not a same-origin path", u)
	}
	// Channel settings are validated.
	for _, bad := range []string{`{}`, `{"subject":"ops@example.com"}`, `{"subject":"mailto:a@b.c","ttl_seconds":-1}`,
		`{"subject":"mailto:a@b.c","ttl_seconds":9999999}`, `{"subject":"mailto:a@b.c","urgency":"urgent"}`, `{"subject":"mailto:a@b.c","x":1}`} {
		d, err := newDriver(KindBrowserPush, json.RawMessage(bad), nil)
		if err == nil {
			err = d.validate()
		}
		if err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
}

func keys[V any](m map[string]V) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func itoa64(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
