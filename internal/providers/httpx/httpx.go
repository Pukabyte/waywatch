// Package httpx holds the HTTP plumbing shared by provider adapters: request
// construction, bounded JSON decoding and classification of failures into
// providers.Error values with actionable hints.
package httpx

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	pathpattern "path"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

// MaxBody bounds every response body read by adapters (8 MiB).
const MaxBody = 8 << 20

// Client performs requests against one server.
type Client struct {
	HTTP    *http.Client
	BaseURL string // no trailing slash
	// Auth decorates each request with credentials and identification headers.
	Auth func(*http.Request)
	// UserAgent sent on every request.
	UserAgent string
	// Observer records one result for every attempted HTTP.Do call. It is not a
	// transport wrapper, so security policy and caller-specific transports stay
	// unchanged.
	Observer providers.Observer
}

// Do sends method path?query with an optional JSON body and decodes a JSON
// response into out (when non-nil). path must start with "/".
func (c *Client) Do(ctx context.Context, method, path string, query url.Values, body, out any) (err error) {
	op := method + " " + path
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: err}
		}
		rdr = strings.NewReader(string(b))
	}
	u := c.BaseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rdr)
	if err != nil {
		return &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: err}
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if c.Auth != nil {
		c.Auth(req)
	}
	started := time.Now()
	attempted := false
	defer func() {
		if attempted {
			providers.ObserveResult(c.Observer, logicalOperation(path), providers.OperationSourceAPI, started, err)
		}
	}()
	attempted = true
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Classify(op, err)
	}
	defer resp.Body.Close()
	if err := CheckStatus(op, resp); err != nil {
		return err
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, MaxBody))
		return nil
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, MaxBody))
	if err := dec.Decode(out); err != nil {
		if errors.Is(err, io.EOF) {
			return &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: errors.New("empty response body")}
		}
		ct := resp.Header.Get("Content-Type")
		hint := ""
		if strings.Contains(ct, "html") {
			hint = "The server returned a web page instead of API data. The URL may point at a reverse proxy login page or the wrong path."
		}
		return &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: fmt.Errorf("decode response (%s): %w", ct, err), Hint: hint}
	}
	return nil
}

// Raw sends a GET and returns the open response for streaming (images).
// The caller must close the body.
func (c *Client) Raw(ctx context.Context, path string, query url.Values) (resp *http.Response, err error) {
	op := "GET " + path
	u := c.BaseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: err}
	}
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if c.Auth != nil {
		c.Auth(req)
	}
	started := time.Now()
	attempted := false
	defer func() {
		if attempted {
			providers.ObserveResult(c.Observer, logicalOperation(path), providers.OperationSourceAPI, started, err)
		}
	}()
	attempted = true
	resp, err = c.HTTP.Do(req)
	if err != nil {
		return nil, Classify(op, err)
	}
	if err := CheckStatus(op, resp); err != nil {
		resp.Body.Close()
		return nil, err
	}
	return resp, nil
}

// logicalOperation maps only known path shapes to a small fixed vocabulary.
// It deliberately never returns a path segment, query or URL. This covers
// calls through Client only; direct HTTP and websocket traffic are excluded.
// Static path shapes prevent both unbounded labels and classification by words
// embedded in opaque user/item/session IDs. Query values are never inspected.
var operationPaths = []struct {
	operation string
	patterns  []string
}{
	{"playback_control", []string{"/sessions/*/message", "/sessions/*/playing/*", "/status/sessions/terminate", "/api/v2/admin/sessions/*/stop", "/api/v2/admin/sessions/*/message"}},
	{"history", []string{"/status/sessions/history/*", "/user_usage_stats/*", "/api/v2/admin/playback-history"}},
	{"images", []string{"/items/*/images/*", "/items/*/images/*/*", "/library/metadata/*/thumb", "/library/metadata/*/thumb/*", "/library/metadata/*/art", "/library/metadata/*/art/*"}},
	{"recently_added", []string{"/items/latest", "/users/*/items/latest"}},
	{"library_items", []string{"/library/sections/*/all", "/library/all", "/items", "/users/*/items", "/api/v2/admin/catalog/items"}},
	{"libraries", []string{"/library/sections/all", "/library/virtualfolders", "/library/virtualfolders/query", "/api/v2/libraries"}},
	{"item_detail", []string{"/items/*", "/library/metadata/*", "/api/v2/admin/catalog/items/*", "/api/v2/catalog/items/*"}},
	{"users", []string{"/users", "/users/query", "/users/*", "/users/*/policy", "/api/v2/admin/users", "/api/v2/admin/users/*"}},
	{"devices", []string{"/devices", "/devices/*", "/api/v2/admin/devices", "/api/v2/admin/devices/*"}},
	{"tasks", []string{"/scheduledtasks", "/scheduledtasks/*", "/api/v2/admin/tasks", "/api/v2/admin/tasks/*"}},
	{"system", []string{"/", "/identity", "/system/*", "/system/info/public", "/api/v1/health", "/api/v2/system/*", "/api/v2/admin/sessions/capabilities", "/api/v2/admin/sessions/command-capabilities", "/api/v2/admin/catalog/capabilities", "/api/v2/events/capabilities"}},
	{"sessions", []string{"/sessions", "/status/sessions", "/api/v2/admin/sessions"}},
}

func logicalOperation(rawPath string) string {
	p := strings.ToLower(rawPath)
	for _, group := range operationPaths {
		for _, pattern := range group.patterns {
			if ok, _ := pathpattern.Match(pattern, p); ok {
				return group.operation
			}
		}
	}
	return "other"
}

// CheckStatus converts non-2xx responses to classified errors. The body is
// drained (bounded) but never included in the error, since it may echo
// request details.
func CheckStatus(op string, resp *http.Response) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	e := &providers.Error{Op: op, StatusCode: resp.StatusCode}
	switch {
	case resp.StatusCode == 401 || resp.StatusCode == 403:
		e.Kind = providers.ErrUnauthorized
		e.Hint = "The server rejected the credentials. Check that the API key is correct, not revoked, and has administrator access."
	case resp.StatusCode == 404:
		e.Kind = providers.ErrNotFound
		e.Hint = "The endpoint was not found. Check the URL, including any base path set on the server or reverse proxy."
	case resp.StatusCode == 429:
		e.Kind = providers.ErrRateLimited
		e.Hint = "The server is rate limiting requests."
		e.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
	case resp.StatusCode >= 500:
		e.Kind = providers.ErrServer
		e.Hint = "The server reported an internal error."
		if resp.StatusCode == 502 || resp.StatusCode == 503 || resp.StatusCode == 504 {
			e.Hint = "A reverse proxy or CDN could not reach the media server, or the server is starting up."
		}
	default:
		e.Kind = providers.ErrProtocol
	}
	return e
}

func parseRetryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	if n, err := strconv.Atoi(v); err == nil && n >= 0 {
		d := time.Duration(n) * time.Second
		if d > 10*time.Minute {
			d = 10 * time.Minute
		}
		return d
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 && d < 10*time.Minute {
			return d
		}
	}
	return 0
}

// Classify converts a transport error into a providers.Error.
func Classify(op string, err error) error {
	var pe *providers.Error
	if errors.As(err, &pe) {
		return err
	}
	e := &providers.Error{Kind: providers.ErrUnreachable, Op: op, Err: err}
	var unk x509.UnknownAuthorityError
	var host x509.HostnameError
	var inv x509.CertificateInvalidError
	var dns *net.DNSError
	switch {
	case errors.Is(err, security.ErrDestinationBlocked):
		e.Kind = providers.ErrBlocked
		e.Hint = "Waywatch's network policy does not allow this destination (link-local and metadata addresses are always refused)."
	case errors.As(err, &unk):
		e.Kind = providers.ErrTLS
		e.Hint = "The certificate is signed by an unknown authority. Add your CA certificate to this server's settings."
	case errors.As(err, &host):
		e.Kind = providers.ErrTLS
		e.Hint = "The certificate does not match the host name in the URL."
	case errors.As(err, &inv):
		e.Kind = providers.ErrTLS
		e.Hint = "The server's certificate is invalid or expired."
	case errors.As(err, &dns):
		e.Hint = "The host name could not be resolved."
	case errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "Client.Timeout"):
		e.Hint = "The request timed out. The server may be overloaded, or a firewall may be dropping traffic."
	case strings.Contains(err.Error(), "connection refused") || strings.Contains(err.Error(), "actively refused"):
		e.Hint = "Connection refused. Check the port and that the server is running."
	case strings.Contains(err.Error(), "server gave HTTP response to HTTPS client"):
		e.Kind = providers.ErrTLS
		e.Hint = "This port serves plain HTTP. Use http:// in the URL."
	case strings.Contains(err.Error(), "redirect"):
		e.Kind = providers.ErrProtocol
		e.Hint = "The server redirected to another host or from HTTPS to HTTP. Use the final URL directly."
	}
	return e
}
