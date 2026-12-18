package main

// A minimal client for the Emby/Jellyfin REST API family, used by setup and
// scenario to act as an ordinary client application. Every endpoint called
// here is in the server's own OpenAPI document (Jellyfin:
// /api-docs/openapi.json, Emby: /emby/openapi.json), except Emby's startup
// wizard endpoints, which Emby's own web client calls
// (dashboard-ui/wizard/*.js) but its OpenAPI document does not list.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// mbClient talks to one server as one device.
type mbClient struct {
	kind     string // jellyfin or emby
	base     string // includes /emby for Emby
	root     string // server root without /emby
	http     *http.Client
	client   string // Client= in the authorization header
	device   string
	deviceID string
	token    string // user access token or API key; empty before sign-in
	userID   string
}

func newMBClient(kind, baseURL, client, device, deviceID string) (*mbClient, error) {
	if kind != "jellyfin" && kind != "emby" {
		return nil, fmt.Errorf("the scripted client supports jellyfin and emby, not %q", kind)
	}
	root := strings.TrimRight(baseURL, "/")
	root = strings.TrimSuffix(root, "/emby")
	base := root
	if kind == "emby" {
		base += "/emby"
	}
	return &mbClient{kind: kind, base: base, root: root, http: &http.Client{Timeout: 60 * time.Second},
		client: client, device: device, deviceID: deviceID}, nil
}

// authValue is the MediaBrowser authorization value both servers accept.
//
// Jellyfin URL-decodes each value; Emby 4.10 does not (a "+" stays a "+"),
// so values are escaped for Jellyfin only. The values used here contain no
// quotes or commas.
func (c *mbClient) authValue() string {
	esc := url.QueryEscape
	if c.kind == "emby" {
		esc = func(s string) string { return s }
	}
	parts := []string{
		`Client="` + esc(c.client) + `"`,
		`Device="` + esc(c.device) + `"`,
		`DeviceId="` + esc(c.deviceID) + `"`,
		`Version="1.0.0"`,
	}
	if c.token != "" {
		parts = append(parts, `Token="`+c.token+`"`)
	}
	return "MediaBrowser " + strings.Join(parts, ", ")
}

func (c *mbClient) decorate(r *http.Request) {
	if c.kind == "emby" {
		r.Header.Set("X-Emby-Authorization", c.authValue())
		if c.token != "" {
			r.Header.Set("X-Emby-Token", c.token)
		}
	} else {
		r.Header.Set("Authorization", c.authValue())
	}
}

// apiError keeps the status of a failed call.
type apiError struct {
	Op     string
	Status int
	Body   string
}

func (e *apiError) Error() string { return fmt.Sprintf("%s: HTTP %d %s", e.Op, e.Status, e.Body) }

// do sends a JSON request (or a form when body is url.Values) and decodes a
// JSON response into out when out is non-nil.
func (c *mbClient) do(ctx context.Context, method, path string, q url.Values, body, out any) error {
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var rdr io.Reader
	ct := ""
	switch b := body.(type) {
	case nil:
	case url.Values:
		rdr, ct = strings.NewReader(b.Encode()), "application/x-www-form-urlencoded"
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			return err
		}
		rdr, ct = bytes.NewReader(raw), "application/json"
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rdr)
	if err != nil {
		return err
	}
	if ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	req.Header.Set("Accept", "application/json")
	c.decorate(req)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		snippet := string(data)
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return &apiError{Op: method + " " + path, Status: resp.StatusCode, Body: strings.TrimSpace(snippet)}
	}
	if out != nil && len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("%s %s: decode: %w", method, path, err)
		}
	}
	return nil
}

// fetch GETs a media URL (relative to the server root or base) and reads up
// to limit bytes, returning the status and the bytes read.
func (c *mbClient) fetch(ctx context.Context, rel string, limit int64) (int, []byte, error) {
	u := rel
	if !strings.HasPrefix(rel, "http") {
		if strings.HasPrefix(rel, "/emby/") || c.kind == "jellyfin" {
			u = c.root + rel
		} else {
			u = c.base + rel
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, nil, err
	}
	c.decorate(req)
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	return resp.StatusCode, b, err
}

type authResult struct {
	AccessToken string `json:"AccessToken"`
	User        struct {
		ID string `json:"Id"`
	} `json:"User"`
	SessionInfo struct {
		ID string `json:"Id"`
	} `json:"SessionInfo"`
}

// signIn authenticates with a user name and password (POST
// /Users/AuthenticateByName) and keeps the access token.
func (c *mbClient) signIn(ctx context.Context, user, password string) error {
	var res authResult
	if err := c.do(ctx, http.MethodPost, "/Users/AuthenticateByName", nil,
		map[string]string{"Username": user, "Pw": password}, &res); err != nil {
		return err
	}
	if res.AccessToken == "" || res.User.ID == "" {
		return errors.New("sign-in returned no access token")
	}
	c.token, c.userID = res.AccessToken, res.User.ID
	return nil
}

// socket opens the client's own WebSocket with its access token, as client
// apps do, so the server can deliver remote-control commands to it.
// Jellyfin: /socket (token in the Authorization header). Emby:
// /embywebsocket?api_key=&deviceId= (the path Emby's own clients use).
func (c *mbClient) socket(ctx context.Context) (*websocket.Conn, error) {
	var u string
	hdr := http.Header{}
	ws := strings.Replace(strings.Replace(c.root, "https://", "wss://", 1), "http://", "ws://", 1)
	if c.kind == "emby" {
		u = ws + "/embywebsocket?" + url.Values{"api_key": {c.token}, "deviceId": {c.deviceID}}.Encode()
	} else {
		u = ws + "/socket"
		hdr.Set("Authorization", c.authValue())
	}
	conn, _, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPHeader: hdr})
	if err != nil {
		return nil, errors.New("client websocket: " + strings.ReplaceAll(err.Error(), c.token, "[redacted]"))
	}
	conn.SetReadLimit(16 << 20)
	return conn, nil
}
