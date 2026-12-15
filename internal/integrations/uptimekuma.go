package integrations

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"

	"github.com/TaakoOfficial/waywatch/internal/promtext"
)

// Uptime Kuma has two read paths (sources: server/prometheus.js,
// server/auth.js and server/routers/status-page-router.js at tags 1.23.16,
// 2.0.2 and 2.5.13; wiki pages Prometheus-Integration and
// Prometheus-API-Keys):
//
//   - GET /metrics with HTTP Basic auth, an API key as the password and any
//     username. monitor_status is 1 = up, 0 = down, 2 = pending,
//     3 = maintenance. Covers every active monitor. Paused monitors have no
//     series. In 3.x the endpoint must first be enabled in Settings.
//   - GET /api/status-page/heartbeat/{slug}: no credentials, but only
//     monitors shown on that status page. Not documented as a public API.

var kumaSlug = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)

func init() {
	Register(&Definition{
		Kind:           "uptimekuma",
		Name:           "Uptime Kuma",
		Category:       CatMonitoring,
		Description:    "Uptime monitor: how many monitors are up, down, pending or in maintenance.",
		URLPlaceholder: "http://192.168.1.10:3001",
		Docs: "Either create an API key (Settings > API Keys) to read every monitor from /metrics, " +
			"or give the slug of a status page to read the monitors shown on it without credentials.",
		Fields: []Field{
			{Key: "api_key", Label: "API key", Type: "string", Secret: true, Description: "Uptime Kuma API key for /metrics. Leave empty to use a status page instead."},
			{Key: "status_page", Label: "Status page slug", Type: "string", Placeholder: "home", Description: "Used only when no API key is set: the part after /status/ in the status page URL"},
		},
		Stats:        []StatKey{StatMonitorsUp, StatMonitorsDown, StatMonitorsPending, StatMonitorsMaint},
		APIReference: "https://github.com/louislam/uptime-kuma/wiki/Prometheus-Integration",
		Validate: func(settings map[string]any, secrets map[string]string) error {
			slug, _ := settings["status_page"].(string)
			if secrets["api_key"] == "" && slug == "" {
				return errors.New("enter an API key or a status page slug")
			}
			if slug != "" && !kumaSlug.MatchString(slug) {
				return errors.New("the status page slug may only contain letters, digits, - and _")
			}
			return nil
		},
		New: func(c Config) (Checker, error) {
			key := c.Secret("api_key")
			var auth func(*http.Request)
			if key != "" {
				auth = func(r *http.Request) { r.SetBasicAuth("", key) }
			}
			return &uptimeKuma{c: newClient(c, auth), metrics: key != "", slug: c.Setting("status_page")}, nil
		},
	})
}

type uptimeKuma struct {
	c       *client
	metrics bool
	slug    string
}

// Uptime Kuma heartbeat status values (src/util.ts).
const (
	kumaDown        = 0
	kumaUp          = 1
	kumaPending     = 2
	kumaMaintenance = 3
)

func (k *uptimeKuma) Check(ctx context.Context) (*Result, error) {
	counts := map[int]int{}
	r := newResult()
	r.Product = "Uptime Kuma"
	if k.metrics {
		resp, err := k.c.send(ctx, http.MethodGet, "/metrics", nil, nil, http.Header{"Accept": {"text/plain"}})
		if err != nil {
			return nil, err
		}
		if err := checkStatus("GET /metrics", resp); err != nil {
			var e *Error
			if errors.As(err, &e) && e.Kind == ErrNoEndpoint {
				e.Hint = "Uptime Kuma returned 404 for /metrics. In Uptime Kuma 3, enable the Prometheus API under Settings > General."
			}
			return nil, err
		}
		samples, _, err := promtext.Parse(bytes.NewReader(resp.body), false, 200_000)
		if err != nil {
			return nil, protocolErr("GET /metrics", errors.New("not in the Prometheus text format"), "Check that the URL points at Uptime Kuma.")
		}
		found := false
		for _, s := range samples {
			if s.Name != "monitor_status" {
				continue
			}
			found = true
			if s.Label("monitor_type") == "group" {
				continue // groups summarise other monitors
			}
			counts[int(s.Value)]++
		}
		if !found {
			r.Message = "No monitor has reported a heartbeat yet."
		}
		r.Extra = map[string]string{"source": "metrics"}
	} else {
		var hb struct {
			HeartbeatList map[string][]struct {
				Status int `json:"status"`
			} `json:"heartbeatList"`
		}
		path := "/api/status-page/heartbeat/" + url.PathEscape(k.slug)
		if err := k.c.getJSON(ctx, path, nil, &hb); err != nil {
			var e *Error
			if errors.As(err, &e) && e.Kind == ErrNoEndpoint {
				e.Hint = fmt.Sprintf("Uptime Kuma has no status page %q.", k.slug)
			}
			return nil, err
		}
		if hb.HeartbeatList == nil {
			return nil, protocolErr("GET "+path, errors.New("no heartbeatList in response"), "Check that the URL points at Uptime Kuma.")
		}
		for _, beats := range hb.HeartbeatList {
			if len(beats) == 0 {
				continue // no heartbeat yet
			}
			counts[beats[len(beats)-1].Status]++ // oldest first
		}
		r.Extra = map[string]string{"source": "status page " + k.slug}
	}
	r.set(StatMonitorsUp, float64(counts[kumaUp]))
	r.set(StatMonitorsDown, float64(counts[kumaDown]))
	r.set(StatMonitorsPending, float64(counts[kumaPending]))
	r.set(StatMonitorsMaint, float64(counts[kumaMaintenance]))
	if n := counts[kumaDown]; n > 0 {
		r.Health = HealthWarning
		r.Message = strconv.Itoa(n) + " " + plural(n, "monitor", "monitors") + " down"
	}
	return r, nil
}
