package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/security"
)

// Kind is a channel type.
type Kind string

// Channel kinds.
const (
	KindDiscord  Kind = "discord"
	KindSlack    Kind = "slack"
	KindTeams    Kind = "teams"
	KindTelegram Kind = "telegram"
	KindEmail    Kind = "email"
	KindGotify   Kind = "gotify"
	KindNtfy     Kind = "ntfy"
	KindWebhook  Kind = "webhook"
	KindInApp    Kind = "inapp"
)

// FieldSpec documents one channel setting for the API and the UI.
type FieldSpec struct {
	Key         string `json:"key"`
	Type        string `json:"type"` // string, int, bool, string_list, enum
	Required    bool   `json:"required"`
	Secret      bool   `json:"secret"`
	Options     []any  `json:"options,omitempty"`
	Default     any    `json:"default,omitempty"`
	Description string `json:"description"`
}

// KindInfo describes a channel kind.
type KindInfo struct {
	Kind      Kind        `json:"kind"`
	Name      string      `json:"name"`
	Available bool        `json:"available"`
	Reason    string      `json:"reason,omitempty"`
	Fields    []FieldSpec `json:"fields"`
	Docs      string      `json:"docs,omitempty"`
}

// driver delivers rendered notifications for one configured channel.
type driver interface {
	// validate checks configuration and secrets.
	validate() error
	// escape escapes a data value for the channel's markup.
	escape(string) string
	// discord reports whether the driver needs the Discord payload.
	discord() bool
	// payload returns what would be sent (for previews). It never contains
	// secrets.
	payload(r *Rendered) any
	// send delivers r.
	send(ctx context.Context, hc *http.Client, r *Rendered) error
}

type kindSpec struct {
	info KindInfo
	// build decodes config strictly and combines it with secrets.
	build func(cfg json.RawMessage, sec map[string]string) (driver, error)
}

var kinds = map[Kind]*kindSpec{}

func register(k *kindSpec) { kinds[k.info.Kind] = k }

// Kinds lists every channel kind, including unavailable ones.
func Kinds() []KindInfo {
	order := []Kind{KindDiscord, KindSlack, KindTeams, KindTelegram, KindEmail, KindGotify, KindNtfy, KindWebhook, KindInApp}
	out := make([]KindInfo, 0, len(order)+1)
	for _, k := range order {
		out = append(out, kinds[k].info)
	}
	out = append(out, KindInfo{Kind: "browser_push", Name: "Browser push", Available: false, Fields: []FieldSpec{},
		Reason: "Not implemented. Web Push needs VAPID keys (RFC 8292), per-subscription payload encryption (RFC 8291) and a service worker in the web UI. Use in-app notifications, ntfy or Gotify for push to devices."})
	return out
}

// secretKeys returns the allowed secret keys of a kind.
func secretKeys(k Kind) []string {
	spec := kinds[k]
	if spec == nil {
		return nil
	}
	var out []string
	for _, f := range spec.info.Fields {
		if f.Secret {
			out = append(out, f.Key)
		}
	}
	return out
}

// newDriver builds a driver from stored or submitted settings.
func newDriver(k Kind, cfg json.RawMessage, sec map[string]string) (driver, error) {
	spec := kinds[k]
	if spec == nil {
		return nil, fmt.Errorf("unknown channel kind %q", k)
	}
	if len(cfg) == 0 || string(cfg) == "null" {
		cfg = json.RawMessage("{}")
	}
	if sec == nil {
		sec = map[string]string{}
	}
	for key := range sec {
		if !slices.Contains(secretKeys(k), key) {
			return nil, fmt.Errorf("unknown secret field %q for %s", key, k)
		}
	}
	return spec.build(cfg, sec)
}

func strictDecode(raw json.RawMessage, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	return nil
}

// ---------------------------------------------------------------- quiet hours

// QuietHours suppresses a channel's notifications during a daily window in
// an IANA time zone. Rules marked bypass_quiet_hours are delivered anyway.
type QuietHours struct {
	Enabled  bool   `json:"enabled"`
	Start    string `json:"start,omitempty"`    // HH:MM
	End      string `json:"end,omitempty"`      // HH:MM; earlier than start = overnight
	Timezone string `json:"timezone,omitempty"` // IANA name, default UTC
}

func parseClock(s string) (int, error) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, fmt.Errorf("%q is not a HH:MM time", s)
	}
	return t.Hour()*60 + t.Minute(), nil
}

// compiledQuiet is a validated QuietHours.
type compiledQuiet struct {
	enabled    bool
	start, end int
	loc        *time.Location
}

func (q QuietHours) compile() (compiledQuiet, error) {
	if !q.Enabled {
		return compiledQuiet{}, nil
	}
	start, err := parseClock(q.Start)
	if err != nil {
		return compiledQuiet{}, fmt.Errorf("quiet_hours.start: %w", err)
	}
	end, err := parseClock(q.End)
	if err != nil {
		return compiledQuiet{}, fmt.Errorf("quiet_hours.end: %w", err)
	}
	if start == end {
		return compiledQuiet{}, errors.New("quiet_hours: start and end must differ")
	}
	tz := q.Timezone
	if tz == "" {
		tz = "UTC"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil || tz == "Local" {
		return compiledQuiet{}, fmt.Errorf("quiet_hours.timezone: unknown IANA time zone %q", tz)
	}
	return compiledQuiet{enabled: true, start: start, end: end, loc: loc}, nil
}

// active reports whether t falls inside the window.
func (c compiledQuiet) active(t time.Time) bool {
	if !c.enabled {
		return false
	}
	lt := t.In(c.loc)
	m := lt.Hour()*60 + lt.Minute()
	if c.start < c.end {
		return m >= c.start && m < c.end
	}
	return m >= c.start || m < c.end // overnight window
}

// ---------------------------------------------------------------- errors

// deliveryError classifies a failed send.
type deliveryError struct {
	msg        string
	retryable  bool
	retryAfter time.Duration
}

func (e *deliveryError) Error() string { return e.msg }

func permanentf(format string, a ...any) error {
	return &deliveryError{msg: fmt.Sprintf(format, a...)}
}

func retryablef(after time.Duration, format string, a ...any) error {
	return &deliveryError{msg: fmt.Sprintf(format, a...), retryable: true, retryAfter: after}
}

// stripURL replaces an error chain containing a *url.Error (whose text
// includes the full request URL, which for webhooks is the secret) with the
// inner cause.
func stripURL(err error) error {
	var ue *url.Error
	for errors.As(err, &ue) {
		err = ue.Err
	}
	return err
}

// transportError classifies a network failure without leaking the URL.
func transportError(service string, err error) error {
	err = stripURL(err)
	if errors.Is(err, security.ErrDestinationBlocked) {
		return permanentf("%s: %v", service, err)
	}
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return retryablef(0, "%s: request timed out", service)
	}
	return retryablef(0, "%s: %v", service, err)
}

// redact removes every secret value (and its escaped forms) from msg. For
// URL secrets the path, query and their longer components are removed too,
// because services may echo only part of the request URL.
func redact(msg string, secrets map[string]string) string {
	var parts []string
	for _, v := range secrets {
		parts = append(parts, v, url.QueryEscape(v), url.PathEscape(v))
		u, err := url.Parse(v)
		if err != nil || u.Scheme == "" || u.Host == "" {
			continue
		}
		parts = append(parts, u.EscapedPath(), u.Path, u.RawQuery)
		for _, seg := range strings.Split(u.Path, "/") {
			if len(seg) >= 6 {
				parts = append(parts, seg, url.PathEscape(seg))
			}
		}
		for _, vals := range u.Query() {
			for _, qv := range vals {
				parts = append(parts, qv, url.QueryEscape(qv))
			}
		}
	}
	// Longest first so a whole URL is replaced before its components.
	sort.Slice(parts, func(i, j int) bool { return len(parts[i]) > len(parts[j]) })
	for _, p := range parts {
		if len(p) >= 4 && p != "/" {
			msg = strings.ReplaceAll(msg, p, "[redacted]")
		}
	}
	return msg
}

// parseRetryAfter reads a Retry-After header (seconds or HTTP date).
func parseRetryAfter(h http.Header, now time.Time) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 0 {
		return time.Duration(f * float64(time.Second))
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := t.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}

// response is a bounded HTTP response.
type response struct {
	status int
	header http.Header
	body   []byte
}

const maxResponseBody = 64 << 10

// postJSON sends body as JSON and returns the (bounded) response. Errors
// never contain the URL.
func postJSON(ctx context.Context, hc *http.Client, service, rawURL string, headers map[string]string, body any) (*response, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, permanentf("%s: encode payload: %v", service, err)
	}
	return postRaw(ctx, hc, service, rawURL, headers, "application/json", b)
}

func postRaw(ctx context.Context, hc *http.Client, service, rawURL string, headers map[string]string, contentType string, b []byte) (*response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(b))
	if err != nil {
		return nil, permanentf("%s: invalid URL", service)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("User-Agent", "Waywatch")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, transportError(service, err)
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody))
	return &response{status: resp.StatusCode, header: resp.Header, body: rb}, nil
}

// excerpt returns a short, single-line piece of a response body for error
// messages.
func excerpt(b []byte) string {
	s := strings.Join(strings.Fields(string(b)), " ")
	return truncateRunes(s, 200)
}

// httpFailure classifies a non-success status. retryAfter is a
// service-specific hint (for example from the JSON body) that wins over the
// Retry-After header.
func httpFailure(service string, r *response, detail string, retryAfter time.Duration) error {
	if retryAfter <= 0 {
		retryAfter = parseRetryAfter(r.header, time.Now())
	}
	if detail == "" {
		detail = excerpt(r.body)
	}
	msg := fmt.Sprintf("%s: HTTP %d", service, r.status)
	if detail != "" {
		msg += ": " + detail
	}
	switch {
	case r.status == http.StatusTooManyRequests:
		return &deliveryError{msg: msg + " (rate limited)", retryable: true, retryAfter: retryAfter}
	case r.status == http.StatusRequestTimeout || r.status >= 500:
		return &deliveryError{msg: msg, retryable: true, retryAfter: retryAfter}
	default:
		return &deliveryError{msg: msg}
	}
}

// ---------------------------------------------------------------- validation helpers

// validateURL checks an outbound URL. httpsOnly is used for public SaaS
// webhooks (Discord, Slack, Teams); self-hosted services may use http on a
// LAN.
func validateURL(field, raw string, httpsOnly bool) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("%s is required", field)
	}
	if len(raw) > 2048 {
		return nil, fmt.Errorf("%s is too long", field)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%s is not a valid URL", field)
	}
	if u.Scheme != "https" && (httpsOnly || u.Scheme != "http") {
		if httpsOnly {
			return nil, fmt.Errorf("%s must start with https://", field)
		}
		return nil, fmt.Errorf("%s must start with http:// or https://", field)
	}
	if u.Hostname() == "" {
		return nil, fmt.Errorf("%s must include a host", field)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%s must not contain a user name or password", field)
	}
	if u.Fragment != "" {
		return nil, fmt.Errorf("%s must not contain a fragment", field)
	}
	return u, nil
}
