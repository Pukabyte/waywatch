package providers

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"sort"
	"sync"
)

// Factory builds a provider for one configured server.
type Factory func(Config) (Provider, error)

// Identifier checks, without credentials where possible, whether baseURL
// hosts this provider's product. It returns public identity on a match.
type Identifier func(ctx context.Context, client *http.Client, baseURL string) (ServerInfo, bool, error)

// Registration describes one adapter.
type Registration struct {
	Kind     Kind
	Name     string // display name, e.g. "Jellyfin"
	New      Factory
	Identify Identifier
	// Priority orders detection: products that mimic another product's API
	// (compatibility layers) must be identified first.
	Priority int
	// LocalDBDiagnostics checks the schema required by each local database
	// feature. It is optional because not every provider has local reads.
	// It must never return a configured connection string or database content.
	LocalDBDiagnostics func(context.Context, string, *sql.DB) []LocalDBFeature
}

// LocalDBFeature describes whether one adapter feature can use the configured
// local database. State is "local" when its schema is ready, "api" when that
// feature is intentionally API-only, and "fallback" when local reads would
// fall back to the API.
type LocalDBFeature struct {
	Name    string `json:"name"`
	State   string `json:"state"`
	Message string `json:"message"`
}

var (
	regMu sync.RWMutex
	regs  = map[Kind]Registration{}
)

// Register adds an adapter. Called from adapter package init functions.
func Register(r Registration) {
	regMu.Lock()
	defer regMu.Unlock()
	if _, dup := regs[r.Kind]; dup {
		panic("provider registered twice: " + string(r.Kind))
	}
	regs[r.Kind] = r
}

// New builds a provider of the given kind.
func New(k Kind, cfg Config) (Provider, error) {
	regMu.RLock()
	r, ok := regs[k]
	regMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("no adapter for provider %q", k)
	}
	return r.New(cfg)
}

// Registered returns all registrations in detection order.
func Registered() []Registration {
	regMu.RLock()
	defer regMu.RUnlock()
	out := make([]Registration, 0, len(regs))
	for _, r := range regs {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority > out[j].Priority
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}

// Detection is the result of probing a URL.
type Detection struct {
	Kind Kind       `json:"kind"`
	Info ServerInfo `json:"info"`
}

// Detect probes baseURL with each adapter's Identifier in priority order and
// returns the first match. Errors from individual identifiers are collected
// and returned only when nothing matched.
func Detect(ctx context.Context, client *http.Client, baseURL string) (*Detection, error) {
	var firstErr error
	for _, r := range Registered() {
		if r.Identify == nil {
			continue
		}
		info, ok, err := r.Identify(ctx, client, baseURL)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		if ok {
			return &Detection{Kind: r.Kind, Info: info}, nil
		}
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return nil, &Error{Kind: ErrWrongServer, Op: "detect", Hint: "The URL answered, but did not look like Emby, Jellyfin, Plex or Silo. Check the URL and base path, or choose the platform manually."}
}
