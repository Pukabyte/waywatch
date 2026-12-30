package plex

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/httpx"
)

const (
	// productName is what ServerInfo.Product reports.
	productName = "Plex Media Server"
	// pageSize bounds every paginated read (X-Plex-Container-Size).
	pageSize = 500
	// maxPages bounds every paginated read.
	maxPages = 400
)

func init() {
	providers.Register(providers.Registration{
		Kind:               providers.KindPlex,
		Name:               "Plex",
		New:                New,
		Identify:           Identify,
		LocalDBDiagnostics: localDBDiagnostics,
		// /identity is Plex-specific; no other product answers it with a
		// machineIdentifier, so the order relative to the others is free.
		Priority: 5,
	})
}

// Provider talks to one Plex Media Server.
type Provider struct {
	cfg providers.Config
	c   *httpx.Client
	pub *httpx.Client // same server, identification headers only
	tv  *httpx.Client // plex.tv, for email addresses only (emails.go)
	now func() time.Time

	local localState // optional read-only Plex database, see local.go

	srcMu    sync.Mutex
	srcCache map[string]sourceEntry // ratingKey -> source media, for transcodes

	live       liveSessions
	flushEvery time.Duration // how often position reports are passed on
}

var (
	_ providers.Provider            = (*Provider)(nil)
	_ providers.SessionController   = (*Provider)(nil)
	_ providers.LibraryLister       = (*Provider)(nil)
	_ providers.RecentlyAddedLister = (*Provider)(nil)
	_ providers.ImageFetcher        = (*Provider)(nil)
	_ providers.ScheduledTaskLister = (*Provider)(nil)
	_ providers.EventStreamer       = (*Provider)(nil)
	_ providers.SessionCache        = (*Provider)(nil)
	_ providers.HistoryImporter     = (*Provider)(nil)
	_ providers.LibraryItemLister   = (*Provider)(nil)
	_ providers.UserLister          = (*Provider)(nil)
	_ providers.UserEmailer         = (*Provider)(nil)
	_ providers.DeviceLister        = (*Provider)(nil)
)

// New builds a Plex provider.
func New(cfg providers.Config) (providers.Provider, error) {
	if cfg.HTTP == nil {
		return nil, errors.New("plex: HTTP client is required")
	}
	base := strings.TrimRight(cfg.BaseURL, "/")
	if base == "" {
		return nil, errors.New("plex: base URL is required")
	}
	if strings.TrimSpace(cfg.Credential.APIKey) == "" {
		return nil, &providers.Error{Kind: providers.ErrUnauthorized, Op: "plex", Hint: tokenHint}
	}
	cfg.BaseURL = base
	token := strings.TrimSpace(cfg.Credential.APIKey)
	ua := userAgent(cfg)
	ident := identify(cfg)
	auth := func(r *http.Request) {
		ident(r)
		r.Header.Set("X-Plex-Token", token)
	}
	tv, err := newPlexTV(auth, ua)
	if err != nil {
		return nil, err
	}
	p := &Provider{
		cfg: cfg,
		tv:  tv,
		c: &httpx.Client{
			HTTP:      cfg.HTTP,
			BaseURL:   base,
			UserAgent: ua,
			Observer:  cfg.Observer,
			Auth:      auth,
		},
		pub:      &httpx.Client{HTTP: cfg.HTTP, BaseURL: base, UserAgent: ua, Auth: ident, Observer: cfg.Observer},
		now:      time.Now,
		srcCache: map[string]sourceEntry{},

		flushEvery: 10 * time.Second,
	}
	return p, nil
}

const tokenHint = "Plex needs the server owner's X-Plex-Token. See docs/installation.md (Adding a Plex server) for how to find it."

// identify sets the documented client identification headers.
func identify(cfg providers.Config) func(*http.Request) {
	id := cfg.DeviceID
	if id == "" {
		id = "waywatch"
	}
	product := cfg.ClientName
	if product == "" {
		product = "Waywatch"
	}
	return func(r *http.Request) {
		r.Header.Set("X-Plex-Client-Identifier", id)
		r.Header.Set("X-Plex-Product", product)
		if cfg.Version != "" {
			r.Header.Set("X-Plex-Version", cfg.Version)
		}
	}
}

func userAgent(cfg providers.Config) string {
	name := cfg.ClientName
	if name == "" {
		name = "Waywatch"
	}
	if cfg.Version != "" {
		return name + "/" + cfg.Version
	}
	return name
}

// Kind implements providers.Provider.
func (p *Provider) Kind() providers.Kind { return providers.KindPlex }

// get performs an authenticated GET and maps Plex-specific statuses.
func (p *Provider) get(ctx context.Context, path string, q url.Values, out any) error {
	return plexErr(p.c.Do(ctx, http.MethodGet, path, q, nil, out))
}

// plexErr adds Plex-specific hints to classified errors.
func plexErr(err error) error {
	var pe *providers.Error
	if !errors.As(err, &pe) {
		return err
	}
	cp := *pe
	switch {
	case pe.StatusCode == http.StatusUnauthorized:
		cp.Hint = "Plex rejected the token. Tokens copied from Plex Web can be temporary, and signing out connected devices revokes them; paste a current token of the server owner."
	case pe.StatusCode == http.StatusForbidden:
		cp.Hint = "Plex refused this token for the endpoint. Monitoring needs the server owner's (admin) token, not a shared user's."
	case pe.StatusCode == http.StatusServiceUnavailable:
		cp.Hint = "Plex Media Server is starting up or migrating its database (maintenance mode); retrying."
		if cp.RetryAfter == 0 {
			cp.RetryAfter = 30 * time.Second
		}
	default:
		return err
	}
	return &cp
}

// Info returns the server identity from GET / (authenticated), which doubles
// as the token check.
func (p *Provider) Info(ctx context.Context) (providers.ServerInfo, error) {
	var root rootDTO
	if err := p.get(ctx, "/", nil, &root); err != nil {
		return providers.ServerInfo{}, err
	}
	mc := root.MediaContainer
	if mc.MachineIdentifier == "" || mc.Version == "" {
		return providers.ServerInfo{}, &providers.Error{Kind: providers.ErrWrongServer, Op: "GET /", Hint: "The URL answered, but not like Plex Media Server. Use the server's address and port (32400 by default)."}
	}
	name := mc.FriendlyName
	if name == "" {
		name = productName
	}
	return providers.ServerInfo{ID: mc.MachineIdentifier, Name: name, Version: mc.Version, Product: productName, OperatingSystem: strings.TrimSpace(mc.Platform + " " + mc.PlatformVersion)}, nil
}

// Identify checks, without a token, whether baseURL serves Plex Media
// Server: GET /identity is documented as unauthenticated and returns the
// machineIdentifier and version. Transport failures are returned as errors;
// any other answer is a plain non-match.
func Identify(ctx context.Context, client *http.Client, baseURL string) (providers.ServerInfo, bool, error) {
	c := &httpx.Client{HTTP: client, BaseURL: strings.TrimRight(baseURL, "/"), UserAgent: "Waywatch",
		Auth: identify(providers.Config{})}
	var id identityDTO
	if err := c.Do(ctx, http.MethodGet, "/identity", nil, nil, &id); err != nil {
		switch providers.KindOf(err) {
		case providers.ErrUnreachable, providers.ErrTLS, providers.ErrBlocked:
			return providers.ServerInfo{}, false, err
		}
		return providers.ServerInfo{}, false, nil
	}
	mc := id.MediaContainer
	if mc.MachineIdentifier == "" || mc.Version == "" {
		return providers.ServerInfo{}, false, nil
	}
	return providers.ServerInfo{ID: mc.MachineIdentifier, Name: productName, Version: mc.Version, Product: productName}, true, nil
}

// statusOf returns the HTTP status carried by a providers.Error, or 0.
func statusOf(err error) int {
	var pe *providers.Error
	if errors.As(err, &pe) {
		return pe.StatusCode
	}
	return 0
}

// pageQuery returns the documented pagination arguments. All X-Plex-
// headers may also be sent as query arguments (API Info, Headers).
func pageQuery(start, size int) url.Values {
	q := url.Values{}
	q.Set("X-Plex-Container-Start", itoa(start))
	q.Set("X-Plex-Container-Size", itoa(size))
	return q
}
