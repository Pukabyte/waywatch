package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Channel kinds added after the first set. Both are tested against fixtures
// built from the services' published documentation only; neither has been
// tested against the live service.
const (
	KindPushover Kind = "pushover"
	KindMatrix   Kind = "matrix"
)

func init() {
	register(pushoverSpec)
	register(matrixSpec)
}

// ---------------------------------------------------------------- Pushover

// Pushover Message API: POST https://api.pushover.net/1/messages.json
// (JSON bodies are accepted). https://pushover.net/api
var pushoverSpec = &kindSpec{
	info: KindInfo{Kind: KindPushover, Name: "Pushover", Available: true,
		Docs: "Register an application at pushover.net/apps/build to get an API token, and copy your user (or group) key from the Pushover dashboard.",
		Fields: []FieldSpec{
			{Key: "api_token", Type: "string", Required: true, Secret: true, Description: "Application API token"},
			{Key: "user_key", Type: "string", Required: true, Secret: true, Description: "User or group key"},
			{Key: "device", Type: "string", Description: "Send to one device name only (optional; default all devices)"},
			{Key: "priority", Type: "int", Default: 0, Description: "-2 (silent) to 2 (emergency); emergency messages repeat until acknowledged"},
			{Key: "sound", Type: "string", Description: "Notification sound name (optional, for example pushover or siren)"},
			{Key: "retry_seconds", Type: "int", Default: 60, Description: "Emergency priority only: seconds between repeats (at least 30)"},
			{Key: "expire_seconds", Type: "int", Default: 3600, Description: "Emergency priority only: stop repeating after this many seconds (at most 10800)"},
			{Key: "api_base_url", Type: "string", Default: "https://api.pushover.net", Description: "API server (leave empty unless you proxy Pushover)"},
		}},
	build: func(cfg json.RawMessage, sec map[string]string) (driver, error) {
		d := &pushoverDriver{sec: sec}
		return d, strictDecode(cfg, &d.cfg)
	},
}

type pushoverDriver struct {
	noEscape
	cfg struct {
		Device        string `json:"device,omitempty"`
		Priority      int    `json:"priority,omitempty"`
		Sound         string `json:"sound,omitempty"`
		RetrySeconds  int    `json:"retry_seconds,omitempty"`
		ExpireSeconds int    `json:"expire_seconds,omitempty"`
		APIBaseURL    string `json:"api_base_url,omitempty"`
	}
	sec map[string]string
}

func (d *pushoverDriver) validate() error {
	c := &d.cfg
	if strings.TrimSpace(d.sec["api_token"]) == "" {
		return errors.New("api_token is required")
	}
	if strings.TrimSpace(d.sec["user_key"]) == "" {
		return errors.New("user_key is required")
	}
	for _, k := range []string{"api_token", "user_key"} {
		if strings.ContainsAny(d.sec[k], " \t\r\n") || len(d.sec[k]) > 128 {
			return errors.New(k + " contains invalid characters")
		}
	}
	if c.Priority < -2 || c.Priority > 2 {
		return errors.New("priority must be between -2 and 2")
	}
	if len(c.Device) > 100 || strings.ContainsAny(c.Device, " \t\r\n") {
		return errors.New("device must be a single device name (at most 100 characters)")
	}
	if len(c.Sound) > 50 || strings.ContainsAny(c.Sound, " \t\r\n") {
		return errors.New("sound must be a single sound name")
	}
	if c.Priority == 2 {
		if c.RetrySeconds == 0 {
			c.RetrySeconds = 60
		}
		if c.ExpireSeconds == 0 {
			c.ExpireSeconds = 3600
		}
		if c.RetrySeconds < 30 {
			return errors.New("retry_seconds must be at least 30")
		}
		if c.ExpireSeconds < c.RetrySeconds || c.ExpireSeconds > 10800 {
			return errors.New("expire_seconds must be at least retry_seconds and at most 10800")
		}
	} else if c.RetrySeconds != 0 || c.ExpireSeconds != 0 {
		return errors.New("retry_seconds and expire_seconds apply to priority 2 (emergency) only")
	}
	if c.APIBaseURL != "" {
		if _, err := validateURL("api_base_url", c.APIBaseURL, false); err != nil {
			return err
		}
	}
	return nil
}

func (d *pushoverDriver) payload(r *Rendered) any {
	// Limits: message 1024 characters, title 250.
	p := map[string]any{"token": "[secret]", "user": "[secret]",
		"title": truncateRunes(r.Title, 250), "message": truncateRunes(r.Body, 1024)}
	if d.cfg.Device != "" {
		p["device"] = d.cfg.Device
	}
	if d.cfg.Priority != 0 {
		p["priority"] = d.cfg.Priority
	}
	if d.cfg.Sound != "" {
		p["sound"] = d.cfg.Sound
	}
	if d.cfg.Priority == 2 {
		p["retry"], p["expire"] = d.cfg.RetrySeconds, d.cfg.ExpireSeconds
	}
	return p
}

func (d *pushoverDriver) send(ctx context.Context, hc *http.Client, r *Rendered) error {
	p := d.payload(r).(map[string]any)
	p["token"], p["user"] = strings.TrimSpace(d.sec["api_token"]), strings.TrimSpace(d.sec["user_key"])
	base := strings.TrimRight(d.cfg.APIBaseURL, "/")
	if base == "" {
		base = "https://api.pushover.net"
	}
	resp, err := postJSON(ctx, hc, "pushover", base+"/1/messages.json", nil, p)
	if err != nil {
		return err
	}
	var body struct {
		Status int      `json:"status"`
		Errors []string `json:"errors"`
	}
	_ = json.Unmarshal(resp.body, &body)
	if resp.status/100 == 2 && body.Status == 1 {
		return nil
	}
	// Pushover answers 4xx for invalid input with status 0 and a list of
	// errors; those never succeed on retry, except 429 (monthly or burst limit).
	return httpFailure("pushover", resp, strings.Join(body.Errors, "; "), 0)
}

// ---------------------------------------------------------------- Matrix

// Matrix Client-Server API: PUT /_matrix/client/v3/rooms/{roomId}/send/m.room.message/{txnId}
// with a Bearer access token and an m.text event.
// https://spec.matrix.org/v1.11/client-server-api/#put_matrixclientv3roomsroomidsendeventtypetxnid
var matrixSpec = &kindSpec{
	info: KindInfo{Kind: KindMatrix, Name: "Matrix", Available: true,
		Docs: "Create a bot account on your homeserver, invite it to the room, and use its access token. The room id looks like !abc123:example.org (Element: Room settings > Advanced). Room aliases (#room:example.org) are not accepted. End-to-end encrypted rooms are not supported: the message is sent unencrypted, so use an unencrypted room.",
		Fields: []FieldSpec{
			{Key: "homeserver_url", Type: "string", Required: true, Description: "Homeserver base URL, for example https://matrix.example.org"},
			{Key: "room_id", Type: "string", Required: true, Description: "Internal room id (!abc123:example.org)"},
			{Key: "access_token", Type: "string", Required: true, Secret: true, Description: "The bot account's access token"},
			{Key: "notice", Type: "bool", Description: "Send as m.notice (bots' conventional message type, which most clients show without alerting other bots)"},
		}},
	build: func(cfg json.RawMessage, sec map[string]string) (driver, error) {
		d := &matrixDriver{token: sec["access_token"]}
		return d, strictDecode(cfg, &d.cfg)
	},
}

type matrixDriver struct {
	noEscape
	cfg struct {
		HomeserverURL string `json:"homeserver_url"`
		RoomID        string `json:"room_id"`
		Notice        bool   `json:"notice,omitempty"`
	}
	token string
}

func (d *matrixDriver) validate() error {
	if _, err := validateURL("homeserver_url", d.cfg.HomeserverURL, false); err != nil {
		return err
	}
	d.cfg.RoomID = strings.TrimSpace(d.cfg.RoomID)
	id := d.cfg.RoomID
	if !strings.HasPrefix(id, "!") || !strings.Contains(id, ":") || len(id) > 255 || strings.ContainsAny(id, " \t\r\n/?#%") {
		return errors.New("room_id must be an internal room id such as !abc123:example.org (not a #alias)")
	}
	tok := strings.TrimSpace(d.token)
	if tok == "" {
		return errors.New("access_token is required")
	}
	if strings.ContainsAny(tok, " \t\r\n") || len(tok) > 1024 {
		return errors.New("access_token contains invalid characters")
	}
	return nil
}

func (d *matrixDriver) payload(r *Rendered) any {
	t := "m.text"
	if d.cfg.Notice {
		t = "m.notice"
	}
	// The title is bold in clients that render formatted_body.
	return map[string]any{"msgtype": t, "body": truncateBytes(r.Title+"\n\n"+r.Body, 30000)}
}

func (d *matrixDriver) send(ctx context.Context, hc *http.Client, r *Rendered) error {
	txn := make([]byte, 12)
	_, _ = rand.Read(txn)
	u := strings.TrimRight(d.cfg.HomeserverURL, "/") + "/_matrix/client/v3/rooms/" + url.PathEscape(d.cfg.RoomID) +
		"/send/m.room.message/ww" + hex.EncodeToString(txn)
	b, err := json.Marshal(d.payload(r))
	if err != nil {
		return permanentf("matrix: encode payload: %v", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, bytes.NewReader(b))
	if err != nil {
		return permanentf("matrix: invalid URL")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Waywatch")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(d.token))
	hr, err := hc.Do(req)
	if err != nil {
		return transportError("matrix", err)
	}
	defer hr.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(hr.Body, maxResponseBody))
	resp := &response{status: hr.StatusCode, header: hr.Header, body: rb}
	if resp.status/100 == 2 {
		return nil
	}
	var body struct {
		ErrCode      string `json:"errcode"`
		Error        string `json:"error"`
		RetryAfterMS int64  `json:"retry_after_ms"`
	}
	_ = json.Unmarshal(resp.body, &body)
	detail := strings.TrimSpace(body.ErrCode + " " + body.Error)
	if body.ErrCode == "M_LIMIT_EXCEEDED" {
		return retryablef(time.Duration(body.RetryAfterMS)*time.Millisecond, "matrix: HTTP %d: %s (rate limited)", resp.status, detail)
	}
	return httpFailure("matrix", resp, detail, 0)
}
