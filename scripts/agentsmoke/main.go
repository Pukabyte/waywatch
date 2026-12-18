// Command agentsmoke drives an end-to-end check of the monitoring agent
// against a running Waywatch, through the public API only. CI uses it with
// the server and agent containers (see the agent-smoke job in
// .github/workflows/ci.yml); it works the same against local binaries.
//
//	agentsmoke prepare -server URL -state FILE -token-env FILE -probe-target HOST:PORT
//	    completes first-run setup, creates an enrollment token (written to
//	    -token-env as WAYWATCH_AGENT_TOKEN=..., mode 0600) and a TCP probe check.
//	agentsmoke verify -server URL -state FILE [-timeout 3m] [-require ...]
//	    waits until exactly one agent is online, has reported since verify
//	    started, its latest sample holds the required metrics, its
//	    capabilities include the required ones, and the probe check has a
//	    successful result from it.
//
// The state file holds the generated administrator password of a throwaway
// instance; it is written with mode 0600.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"slices"
	"strings"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: agentsmoke prepare|verify [flags]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "prepare":
		err = prepare(os.Args[2:])
	case "verify":
		err = verify(os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "agentsmoke:", err)
		os.Exit(1)
	}
}

type state struct {
	Username string `json:"username"`
	Password string `json:"password"`
	ProbeID  int64  `json:"probe_id"`
}

// client is a minimal API client holding the session cookie and CSRF token.
type client struct {
	base string
	http *http.Client
	csrf string
}

func newClient(base string) *client {
	jar, _ := cookiejar.New(nil)
	return &client{base: strings.TrimRight(base, "/"), http: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
}

// do sends a JSON request and decodes a JSON response into out (if not nil).
func (c *client) do(method, path string, body, out any) (int, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, rd)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet && c.csrf != "" {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("%s %s: HTTP %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			return resp.StatusCode, fmt.Errorf("%s %s: %w", method, path, err)
		}
	}
	return resp.StatusCode, nil
}

// signIn posts credentials to path (setup or login) and keeps the CSRF token.
func (c *client) signIn(path string, st *state) error {
	var me struct {
		CSRF string `json:"csrf_token"`
	}
	if _, err := c.do(http.MethodPost, path, map[string]string{"username": st.Username, "password": st.Password}, &me); err != nil {
		return err
	}
	if me.CSRF == "" {
		return errors.New("sign-in returned no CSRF token")
	}
	c.csrf = me.CSRF
	return nil
}

// waitHealthy polls /api/v1/health until it answers 200.
func (c *client) waitHealthy(ctx context.Context) error {
	for {
		var h struct {
			Status, Version string
		}
		code, err := c.do(http.MethodGet, "/api/v1/health", nil, &h)
		if err == nil && code == http.StatusOK {
			fmt.Printf("server healthy: status %s, version %s\n", h.Status, h.Version)
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("server not healthy: %v", err)
		case <-time.After(time.Second):
		}
	}
}

func randomPassword() string {
	b := make([]byte, 18)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func writePrivate(path string, b []byte) error {
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600) // also when the file already existed
}

func prepare(args []string) error {
	fs := flag.NewFlagSet("prepare", flag.ContinueOnError)
	server := fs.String("server", "http://127.0.0.1:8181", "Waywatch base URL")
	statePath := fs.String("state", "agentsmoke-state.json", "state file to write (mode 0600)")
	tokenEnv := fs.String("token-env", "agentsmoke-token.env", "file to write WAYWATCH_AGENT_TOKEN=... into (mode 0600), usable with docker run --env-file")
	target := fs.String("probe-target", "", "host:port the TCP probe check connects to (required)")
	wait := fs.Duration("wait", 2*time.Minute, "how long to wait for the server to become healthy")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *target == "" {
		return errors.New("-probe-target is required")
	}
	c := newClient(*server)
	ctx, cancel := context.WithTimeout(context.Background(), *wait)
	defer cancel()
	if err := c.waitHealthy(ctx); err != nil {
		return err
	}
	st := &state{Username: "smoke-admin", Password: randomPassword()}
	if err := c.signIn("/api/v1/setup/admin", st); err != nil {
		return fmt.Errorf("first-run setup: %w", err)
	}
	fmt.Println("setup complete; signed in as", st.Username)

	var enr struct {
		Token string `json:"token"`
	}
	if _, err := c.do(http.MethodPost, "/api/v1/agents/enrollments", map[string]any{
		"name": "smoke", "location": "CI", "roles": []string{"metrics", "probe"}, "ttl_minutes": 30,
	}, &enr); err != nil {
		return err
	}
	if !strings.HasPrefix(enr.Token, "wwe_") {
		return errors.New("enrollment response has no wwe_ token")
	}
	fmt.Println("enrollment token created")

	var check struct {
		ID     int64  `json:"id"`
		Target string `json:"target"`
	}
	if _, err := c.do(http.MethodPost, "/api/v1/probes", map[string]any{
		"name": "smoke tcp", "kind": "tcp", "target": *target, "interval_seconds": 30, "timeout_ms": 5000,
	}, &check); err != nil {
		return err
	}
	fmt.Printf("probe check %d created: tcp %s\n", check.ID, check.Target)
	st.ProbeID = check.ID

	b, _ := json.MarshalIndent(st, "", "  ")
	if err := writePrivate(*statePath, b); err != nil {
		return err
	}
	return writePrivate(*tokenEnv, []byte("WAYWATCH_AGENT_TOKEN="+enr.Token+"\n"))
}

// agentView is the part of GET /api/v1/agents the checks use.
type agentView struct {
	ID           int64        `json:"id"`
	Name         string       `json:"name"`
	Status       string       `json:"status"`
	Hostname     string       `json:"hostname"`
	OS           string       `json:"os"`
	Version      string       `json:"version"`
	LastSeenAt   *int64       `json:"last_seen_at"`
	Capabilities []capability `json:"capabilities"`
	Latest       []value      `json:"latest"`
}

type capability struct {
	ID        string `json:"id"`
	Supported bool   `json:"supported"`
	Reason    string `json:"reason"`
}

type value struct {
	Metric string  `json:"metric"`
	Label  string  `json:"label"`
	Value  float64 `json:"value"`
}

type want struct {
	since    int64 // Unix ms; the agent must have reported at or after this
	os       string
	hostname string
	metrics  []string // metric or metric{label}
	caps     []string
}

// agentProblems lists what keeps a reported agent from passing; empty means
// it passes.
func agentProblems(a agentView, w want) []string {
	var p []string
	if a.Status != "online" {
		p = append(p, fmt.Sprintf("status is %q, want online", a.Status))
	}
	if a.LastSeenAt == nil || *a.LastSeenAt < w.since {
		p = append(p, "no report since verification started")
	}
	if w.os != "" && a.OS != w.os {
		p = append(p, fmt.Sprintf("os is %q, want %q", a.OS, w.os))
	}
	if w.hostname != "" && a.Hostname != w.hostname {
		p = append(p, fmt.Sprintf("hostname is %q, want %q (the host's, not the container's)", a.Hostname, w.hostname))
	}
	have := map[string]bool{}
	for _, v := range a.Latest {
		have[v.Metric] = true
		have[v.Metric+"{"+v.Label+"}"] = true
	}
	for _, m := range w.metrics {
		if !have[m] {
			p = append(p, "latest sample lacks "+m)
		}
	}
	for _, id := range w.caps {
		i := slices.IndexFunc(a.Capabilities, func(c capability) bool { return c.ID == id })
		switch {
		case i < 0:
			p = append(p, "capability "+id+" not reported")
		case !a.Capabilities[i].Supported:
			p = append(p, fmt.Sprintf("capability %s unsupported: %s", id, a.Capabilities[i].Reason))
		}
	}
	return p
}

type probeResult struct {
	AgentID   int64    `json:"agent_id"`
	TS        int64    `json:"ts"`
	OK        bool     `json:"ok"`
	LatencyMS *float64 `json:"latency_ms"`
	Error     string   `json:"error"`
}

func splitList(s string) []string {
	var out []string
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func verify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	server := fs.String("server", "http://127.0.0.1:8181", "Waywatch base URL")
	statePath := fs.String("state", "agentsmoke-state.json", "state file written by prepare")
	timeout := fs.Duration("timeout", 3*time.Minute, "how long to wait for metrics and a probe result")
	wantOS := fs.String("os", "", "operating system the agent must report (e.g. linux)")
	hostname := fs.String("hostname", "", "host name the agent must report")
	metrics := fs.String("require", "mem.total_bytes,host.uptime_seconds,cpu.percent", "comma-separated metrics (metric or metric{label}) the latest sample must hold")
	caps := fs.String("require-caps", "", "comma-separated capabilities that must be supported")
	if err := fs.Parse(args); err != nil {
		return err
	}
	b, err := os.ReadFile(*statePath)
	if err != nil {
		return err
	}
	var st state
	if err := json.Unmarshal(b, &st); err != nil {
		return err
	}
	w := want{since: time.Now().UnixMilli(), os: *wantOS, hostname: *hostname, metrics: splitList(*metrics), caps: splitList(*caps)}
	c := newClient(*server)
	if err := c.signIn("/api/v1/auth/login", &st); err != nil {
		return err
	}
	deadline := time.Now().Add(*timeout)
	var last []string
	for {
		last = nil
		var agents struct {
			Agents []agentView `json:"agents"`
		}
		var results struct {
			Results []probeResult `json:"results"`
		}
		var agent *agentView
		if _, err := c.do(http.MethodGet, "/api/v1/agents", nil, &agents); err != nil {
			last = append(last, err.Error())
		} else if len(agents.Agents) != 1 {
			last = append(last, fmt.Sprintf("%d agents enrolled, want 1", len(agents.Agents)))
		} else {
			agent = &agents.Agents[0]
			last = append(last, agentProblems(*agent, w)...)
		}
		if _, err := c.do(http.MethodGet, fmt.Sprintf("/api/v1/probes/%d/results?limit=20", st.ProbeID), nil, &results); err != nil {
			last = append(last, err.Error())
		} else {
			okSeen := false
			for _, r := range results.Results {
				if r.OK && r.TS >= w.since-120_000 && (agent == nil || r.AgentID == agent.ID) {
					okSeen = true
				}
			}
			if !okSeen {
				msg := "no successful probe result yet"
				if len(results.Results) > 0 && !results.Results[0].OK {
					msg += " (latest failed: " + results.Results[0].Error + ")"
				}
				last = append(last, msg)
			}
		}
		if len(last) == 0 {
			fmt.Printf("agent %q (%s, %s, version %s) is online with %d metric values; probe check %d succeeded\n",
				agent.Name, agent.Hostname, agent.OS, agent.Version, len(agent.Latest), st.ProbeID)
			for _, v := range agent.Latest {
				if slices.Contains(w.metrics, v.Metric) || slices.Contains(w.metrics, v.Metric+"{"+v.Label+"}") {
					fmt.Printf("  %s{%s} = %g\n", v.Metric, v.Label, v.Value)
				}
			}
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("timed out:\n  " + strings.Join(last, "\n  "))
		}
		time.Sleep(5 * time.Second)
	}
}
