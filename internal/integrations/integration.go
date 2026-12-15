// Package integrations monitors optional external services that sit next to
// a media server: library managers (Sonarr, Radarr, Lidarr, Prowlarr),
// request managers (Seerr, Jellyseerr, Overseerr), download clients
// (SABnzbd, NZBGet, qBittorrent, Transmission) and uptime monitors.
//
// The package is a registry of integration kinds, like internal/providers.
// Each kind declares its settings (secret settings are encrypted at rest and
// never returned by the API), the statistics it can report, and a Checker
// that reads status from the service's documented API. Integrations focus on
// monitoring and observability; they never change anything in the service.
//
// Disabled integrations cost nothing: the Manager runs one goroutine per
// enabled integration and none at all when every integration is disabled.
package integrations

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"sync"
)

// Kind identifies an integration type.
type Kind string

// Category groups kinds in the UI.
type Category string

// Categories.
const (
	CatLibrary    Category = "library_manager"
	CatIndexer    Category = "indexer_manager"
	CatRequests   Category = "request_manager"
	CatDownloader Category = "download_client"
	CatMonitoring Category = "monitoring"
)

// Field documents one kind-specific setting for the API and the UI.
type Field struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Type        string `json:"type"` // string, int, bool
	Required    bool   `json:"required"`
	Secret      bool   `json:"secret"`
	Default     any    `json:"default,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	Description string `json:"description"`
}

// Definition describes one integration kind.
type Definition struct {
	Kind        Kind     `json:"kind"`
	Name        string   `json:"name"`
	Category    Category `json:"category"`
	Description string   `json:"description"`
	// Docs tells the administrator where to find the credentials.
	Docs string `json:"docs"`
	// URLPlaceholder is an example base URL.
	URLPlaceholder string `json:"url_placeholder"`
	// FixedURL is set for hosted APIs; the URL setting is then ignored.
	FixedURL string  `json:"fixed_url,omitempty"`
	Fields   []Field `json:"fields"`
	// Stats lists every statistic this kind can report. A check reports a
	// subset: values the service did not provide are omitted, never invented.
	Stats []StatKey `json:"stats"`
	// APIReference is the primary documentation the implementation follows.
	APIReference string `json:"api_reference"`
	// Verified is false until the integration has been checked against a
	// live instance of the service.
	Verified bool `json:"verified"`

	// Validate checks kind-specific rules across settings (optional).
	Validate func(settings map[string]any, secrets map[string]string) error `json:"-"`
	New      func(Config) (Checker, error)                                  `json:"-"`
}

// Config is everything a Checker needs to talk to one service.
type Config struct {
	BaseURL  string            // validated, no trailing slash
	Settings map[string]string // non-secret settings (string form)
	Secrets  map[string]string // decrypted secret settings
	HTTP     *http.Client      // policy-enforcing client from the security package
	// UserAgent identifies Waywatch to the service.
	UserAgent string
}

// Setting returns a non-secret setting.
func (c Config) Setting(key string) string { return c.Settings[key] }

// Secret returns a secret setting.
func (c Config) Secret(key string) string { return c.Secrets[key] }

// Checker reads the current status of one service. Implementations must be
// read-only and must bound the size of everything they read.
type Checker interface {
	Check(ctx context.Context) (*Result, error)
}

// Health is the service's own view of its health, or Waywatch's when the
// service has no such concept.
type Health string

// Health values. The overall integration status uses the same values plus
// "unknown" (never checked).
const (
	HealthOK      Health = "ok"
	HealthWarning Health = "warning"
	HealthError   Health = "error"
	HealthUnknown Health = "unknown"
)

// rank orders health values from best to worst.
func (h Health) rank() int {
	switch h {
	case HealthOK:
		return 0
	case HealthWarning:
		return 1
	case HealthError:
		return 2
	}
	return -1
}

// worse returns the worse of two health values.
func worse(a, b Health) Health {
	if b.rank() > a.rank() {
		return b
	}
	return a
}

// Issue is one problem the service reported about itself.
type Issue struct {
	Level   Health `json:"level"` // warning or error
	Source  string `json:"source,omitempty"`
	Message string `json:"message"`
}

// maxIssues bounds the issues kept per check.
const maxIssues = 20

// Result is the outcome of one successful check (the service was reached
// and accepted the credentials).
type Result struct {
	Product string `json:"product,omitempty"` // product name as reported, e.g. "Jellyseerr"
	Version string `json:"version,omitempty"`
	Health  Health `json:"health"`
	// Message summarises the health, e.g. "2 health warnings".
	Message string              `json:"message,omitempty"`
	Stats   map[StatKey]float64 `json:"stats"`
	Issues  []Issue             `json:"issues"`
	// Extra holds a few short descriptive values, e.g. a connection status.
	Extra map[string]string `json:"extra,omitempty"`
}

func newResult() *Result {
	return &Result{Health: HealthOK, Stats: map[StatKey]float64{}, Issues: []Issue{}}
}

// set records a statistic.
func (r *Result) set(k StatKey, v float64) { r.Stats[k] = v }

// issue records a problem and degrades the health accordingly.
func (r *Result) issue(level Health, source, msg string) {
	r.Health = worse(r.Health, level)
	if len(r.Issues) < maxIssues {
		r.Issues = append(r.Issues, Issue{Level: level, Source: truncate(source, 100), Message: truncate(msg, 300)})
	}
}

// finish fills Message from the issues when the checker did not set one.
func (r *Result) finish() {
	if r.Message != "" {
		return
	}
	var warn, errs int
	for _, i := range r.Issues {
		switch i.Level {
		case HealthWarning:
			warn++
		case HealthError:
			errs++
		}
	}
	switch {
	case errs > 0 && warn > 0:
		r.Message = fmt.Sprintf("%d %s, %d %s", errs, plural(errs, "error", "errors"), warn, plural(warn, "warning", "warnings"))
	case errs > 0:
		r.Message = fmt.Sprintf("%d %s", errs, plural(errs, "error", "errors"))
	case warn > 0:
		r.Message = fmt.Sprintf("%d %s", warn, plural(warn, "warning", "warnings"))
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	// Cut on a rune boundary.
	for n > 0 && n < len(s) && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}

// ---------------------------------------------------------------- registry

var (
	regMu sync.RWMutex
	regs  = map[Kind]*Definition{}
)

// Register adds a kind. Called from init functions in this package.
func Register(d *Definition) {
	regMu.Lock()
	defer regMu.Unlock()
	if _, dup := regs[d.Kind]; dup {
		panic("integration registered twice: " + string(d.Kind))
	}
	for _, s := range d.Stats {
		if _, ok := statSpecs[s]; !ok {
			panic("integration " + string(d.Kind) + " declares unknown statistic " + string(s))
		}
	}
	regs[d.Kind] = d
}

// Lookup returns the definition of k.
func Lookup(k Kind) (*Definition, bool) {
	regMu.RLock()
	defer regMu.RUnlock()
	d, ok := regs[k]
	return d, ok
}

var categoryOrder = map[Category]int{CatLibrary: 0, CatIndexer: 1, CatRequests: 2, CatDownloader: 3, CatMonitoring: 4}

// Definitions returns every kind, grouped by category then by name.
func Definitions() []*Definition {
	regMu.RLock()
	defer regMu.RUnlock()
	out := make([]*Definition, 0, len(regs))
	for _, d := range regs {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Category != out[j].Category {
			return categoryOrder[out[i].Category] < categoryOrder[out[j].Category]
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// NotImplemented lists services from the product plan that have no
// integration, with the reason. Shown in the UI and the documentation.
type NotImplemented struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}
