package integrations

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/security"
)

// maxBody bounds every response body read from a service (4 MiB).
const maxBody = 4 << 20

// ErrKind classifies a failed check.
type ErrKind string

// Error kinds.
const (
	ErrUnreachable  ErrKind = "unreachable"
	ErrTLS          ErrKind = "tls"
	ErrUnauthorized ErrKind = "unauthorized"
	ErrNoEndpoint   ErrKind = "not_found"
	ErrRateLimited  ErrKind = "rate_limited"
	ErrServer       ErrKind = "server_error"
	ErrProtocol     ErrKind = "protocol"
	ErrBlocked      ErrKind = "blocked"
)

// Error is a classified failure with an actionable hint. Its text never
// contains request URLs (some services take the API key as a query
// parameter), credentials or response bodies.
type Error struct {
	Kind   ErrKind
	Op     string // method and path, without the query string
	Status int
	Hint   string
	Err    error
}

func (e *Error) Error() string {
	s := string(e.Kind)
	if e.Op != "" {
		s = e.Op + ": " + s
	}
	if e.Status != 0 {
		s += fmt.Sprintf(" (HTTP %d)", e.Status)
	}
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

func (e *Error) Unwrap() error { return e.Err }

// Message returns the text shown to administrators for a failed check.
func Message(err error) string {
	var e *Error
	if errors.As(err, &e) {
		if e.Hint != "" {
			return e.Hint + " (" + e.Error() + ")"
		}
		return e.Error()
	}
	return err.Error()
}

func protocolErr(op string, err error, hint string) error {
	return &Error{Kind: ErrProtocol, Op: op, Err: err, Hint: hint}
}

// client performs requests against one service.
type client struct {
	hc   *http.Client
	base string // no trailing slash
	ua   string
	// auth decorates each request with credentials.
	auth func(*http.Request)
}

func newClient(c Config, auth func(*http.Request)) *client {
	return &client{hc: c.HTTP, base: c.BaseURL, ua: c.UserAgent, auth: auth}
}

// response is a fully read (bounded) HTTP response.
type response struct {
	status int
	header http.Header
	body   []byte
}

// send performs one request and reads the bounded body. It does not check
// the status code. path must start with "/"; query values are never
// included in errors.
func (c *client) send(ctx context.Context, method, path string, q url.Values, body []byte, hdr http.Header) (*response, error) {
	op := method + " " + path
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rdr)
	if err != nil {
		return nil, protocolErr(op, errors.New("invalid request"), "")
	}
	for k, vs := range hdr {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "application/json")
	}
	if c.ua != "" {
		req.Header.Set("User-Agent", c.ua)
	}
	if c.auth != nil {
		c.auth(req)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, classify(op, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, classify(op, err)
	}
	if len(b) > maxBody {
		return nil, protocolErr(op, errors.New("response too large"), "")
	}
	return &response{status: resp.StatusCode, header: resp.Header, body: b}, nil
}

// checkStatus converts a non-2xx status into a classified error.
func checkStatus(op string, r *response) error {
	if r.status >= 200 && r.status < 300 {
		return nil
	}
	e := &Error{Op: op, Status: r.status}
	switch {
	case r.status == 401 || r.status == 403:
		e.Kind = ErrUnauthorized
		e.Hint = "The service rejected the credentials. Check the API key, username or password."
	case r.status == 404:
		e.Kind = ErrNoEndpoint
		e.Hint = "The API endpoint was not found. Check the URL, including any URL base set in the service or a reverse proxy, and that the service version is supported."
	case r.status == 429:
		e.Kind = ErrRateLimited
		e.Hint = "The service is rate limiting requests. Increase the check interval."
	case r.status >= 500:
		e.Kind = ErrServer
		e.Hint = "The service reported an internal error."
		if r.status == 502 || r.status == 503 || r.status == 504 {
			e.Hint = "A reverse proxy could not reach the service, or the service is starting up."
		}
	default:
		e.Kind = ErrProtocol
	}
	return e
}

// decodeJSON decodes a successful response body into out.
func decodeJSON(op string, r *response, out any) error {
	if len(bytes.TrimSpace(r.body)) == 0 {
		return protocolErr(op, errors.New("empty response body"), "")
	}
	if err := json.Unmarshal(r.body, out); err != nil {
		hint := ""
		if strings.Contains(r.header.Get("Content-Type"), "html") {
			hint = "The service returned a web page instead of API data. The URL may point at a login page, a reverse proxy or the wrong path."
		}
		var se *json.SyntaxError
		var te *json.UnmarshalTypeError
		switch {
		case errors.As(err, &se):
			err = fmt.Errorf("invalid JSON at offset %d", se.Offset)
		case errors.As(err, &te):
			err = fmt.Errorf("unexpected type for field %q", te.Field)
		}
		return protocolErr(op, err, hint)
	}
	return nil
}

// getJSON sends a GET and decodes a JSON response.
func (c *client) getJSON(ctx context.Context, path string, q url.Values, out any) error {
	r, err := c.send(ctx, http.MethodGet, path, q, nil, nil)
	if err != nil {
		return err
	}
	op := "GET " + path
	if err := checkStatus(op, r); err != nil {
		return err
	}
	return decodeJSON(op, r, out)
}

// classify converts a transport error into an *Error without the request URL.
func classify(op string, err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err // drop the URL, which may carry a query-string API key
	}
	e := &Error{Kind: ErrUnreachable, Op: op, Err: err}
	var unk x509.UnknownAuthorityError
	var host x509.HostnameError
	var inv x509.CertificateInvalidError
	var dns *net.DNSError
	msg := err.Error()
	switch {
	case errors.Is(err, security.ErrDestinationBlocked):
		e.Kind = ErrBlocked
		e.Hint = "Waywatch's network policy does not allow this destination (link-local and cloud metadata addresses are always refused)."
	case errors.As(err, &unk):
		e.Kind = ErrTLS
		e.Hint = "The certificate is signed by an unknown authority. Add your CA certificate to this integration."
	case errors.As(err, &host):
		e.Kind = ErrTLS
		e.Hint = "The certificate does not match the host name in the URL."
	case errors.As(err, &inv):
		e.Kind = ErrTLS
		e.Hint = "The service's certificate is invalid or expired."
	case errors.As(err, &dns):
		e.Hint = "The host name could not be resolved."
	case errors.Is(err, context.DeadlineExceeded) || strings.Contains(msg, "Client.Timeout"):
		e.Hint = "The request timed out."
	case strings.Contains(msg, "connection refused") || strings.Contains(msg, "actively refused"):
		e.Hint = "Connection refused. Check the host, the port and that the service is running."
	case strings.Contains(msg, "server gave HTTP response to HTTPS client"):
		e.Kind = ErrTLS
		e.Hint = "This port serves plain HTTP. Use http:// in the URL."
	case strings.Contains(msg, "redirect"):
		e.Kind = ErrProtocol
		e.Hint = "The service redirected to another host or from HTTPS to HTTP. Use the final URL directly."
	}
	return e
}
