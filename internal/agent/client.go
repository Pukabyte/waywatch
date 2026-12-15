package agent

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
)

// ErrRevoked means the server rejected the credential: the agent was
// revoked or deleted and must be enrolled again.
var ErrRevoked = errors.New("the server rejected this agent's credential (revoked or deleted); enroll it again with a new token")

// RetryError asks the caller to wait before retrying.
type RetryError struct {
	After time.Duration
	Msg   string
}

func (e *RetryError) Error() string { return e.Msg }

// Client talks to the central server. TLS certificate verification is
// always on; CAFile adds trusted roots for internal certificate authorities.
type Client struct {
	base       *url.URL
	http       *http.Client
	credential string
	version    string
}

// NewClient builds a client for cfg's server.
func NewClient(cfg *Config, version string) (*Client, error) {
	base, err := cfg.ValidateServer()
	if err != nil {
		return nil, err
	}
	tlsConf := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.CAFile != "" {
		pem, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, fmt.Errorf("CA file: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("CA file contains no PEM certificates")
		}
		tlsConf.RootCAs = pool
	}
	tr := &http.Transport{
		// Agents often sit behind an outbound proxy; honour HTTPS_PROXY.
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:       tlsConf,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          4,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	return &Client{base: base, http: &http.Client{Transport: tr, Timeout: 60 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		credential: cfg.Credential, version: version}, nil
}

func (c *Client) do(ctx context.Context, method, path string, body, out any, limit int64) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		if limit > 0 && int64(len(b)) > limit {
			return fmt.Errorf("request body is %d bytes, over the %d byte limit", len(b), limit)
		}
		r = bytes.NewReader(b)
	}
	u := c.base.JoinPath(path)
	req, err := http.NewRequestWithContext(ctx, method, u.String(), r)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "waywatch-agent/"+c.version+" ("+runtime.GOOS+"/"+runtime.GOARCH+")")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.credential != "" {
		req.Header.Set("Authorization", "Bearer "+c.credential)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		msg := e.Error.Message
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		switch {
		case resp.StatusCode == http.StatusUnauthorized && e.Error.Code == "agent_unauthorized":
			return ErrRevoked
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable:
			after := 30 * time.Second
			if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
				after = time.Duration(min(s, 600)) * time.Second
			}
			return &RetryError{After: after, Msg: fmt.Sprintf("server busy (HTTP %d): %s", resp.StatusCode, msg)}
		}
		return fmt.Errorf("HTTP %d from %s: %s", resp.StatusCode, path, msg)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("decode response from %s: %w", path, err)
		}
	}
	return nil
}

// Enroll exchanges an enrollment token for a credential.
func (c *Client) Enroll(ctx context.Context, req agentproto.EnrollRequest) (agentproto.EnrollResponse, error) {
	var out agentproto.EnrollResponse
	err := c.do(ctx, http.MethodPost, "/api/v1/agent/enroll", req, &out, agentproto.MaxEnrollBytes)
	if err == nil && (out.Credential == "" || out.AgentID == 0) {
		err = errors.New("server returned no credential")
	}
	return out, err
}

// Report sends a heartbeat with capabilities and samples.
func (c *Client) Report(ctx context.Context, r agentproto.Report) (agentproto.ReportResponse, error) {
	var out agentproto.ReportResponse
	err := c.do(ctx, http.MethodPost, "/api/v1/agent/report", r, &out, agentproto.MaxReportBytes)
	return out, err
}

// Probes fetches this agent's probe assignments.
func (c *Client) Probes(ctx context.Context) (agentproto.ProbeAssignments, error) {
	var out agentproto.ProbeAssignments
	err := c.do(ctx, http.MethodGet, "/api/v1/agent/probes", nil, &out, 0)
	return out, err
}

// Results uploads probe results.
func (c *Client) Results(ctx context.Context, rs []agentproto.ProbeResult) (agentproto.ProbeResultsResponse, error) {
	var out agentproto.ProbeResultsResponse
	err := c.do(ctx, http.MethodPost, "/api/v1/agent/probe-results", agentproto.ProbeResults{Results: rs}, &out, agentproto.MaxProbeResultsBytes)
	return out, err
}
