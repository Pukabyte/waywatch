package silo

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/httpx"
)

const (
	apiPrefix = "/api/v2"
	// productName is what ServerInfo.Product reports for Silo.
	productName = "Silo"
	// pageLimit is the largest page Silo's admin collections accept.
	pageLimit = 200
	// maxPages bounds every paginated read.
	maxPages = 25
)

func init() {
	providers.Register(providers.Registration{
		Kind:               providers.KindSilo,
		Name:               "Silo",
		New:                New,
		Identify:           Identify,
		LocalDBDiagnostics: localDBDiagnostics,
		// Silo's Jellyfin-compatible listener mimics Jellyfin, so Silo is
		// probed before every other product.
		Priority: 20,
	})
}

// Provider talks to one Silo server.
type Provider struct {
	cfg     providers.Config
	c       *httpx.Client
	admin   *httpx.Client // restricted to administrator read endpoints
	pub     *httpx.Client // same server, no credentials
	now     func() time.Time
	seqM    sync.Mutex
	seq     map[string]int64 // last command sequence sent, per session
	posters posterCache
	// The profile item details are read as (see ownProfile).
	profileM     sync.Mutex
	profileID    string
	profileUntil time.Time
	live         liveSessions
	// local reads Silo's own PostgreSQL database when Config.LocalDB is a
	// postgres:// URL; nil otherwise (see local.go).
	local *localState
}

var (
	_ providers.Provider            = (*Provider)(nil)
	_ providers.SessionController   = (*Provider)(nil)
	_ providers.UserLister          = (*Provider)(nil)
	_ providers.DeviceLister        = (*Provider)(nil)
	_ providers.LibraryLister       = (*Provider)(nil)
	_ providers.RecentlyAddedLister = (*Provider)(nil)
	_ providers.LibraryItemLister   = (*Provider)(nil)
	_ providers.ScheduledTaskLister = (*Provider)(nil)
	_ providers.ActivityLogReader   = (*Provider)(nil)
	_ providers.EventStreamer       = (*Provider)(nil)
	_ providers.SessionCache        = (*Provider)(nil)
	_ providers.ImageFetcher        = (*Provider)(nil)
)

// New builds a Silo provider.
func New(cfg providers.Config) (providers.Provider, error) {
	if cfg.HTTP == nil {
		return nil, errors.New("silo: HTTP client is required")
	}
	base := strings.TrimRight(cfg.BaseURL, "/")
	if base == "" {
		return nil, errors.New("silo: base URL is required")
	}
	if strings.TrimSpace(cfg.Credential.APIKey) == "" {
		return nil, &providers.Error{Kind: providers.ErrUnauthorized, Op: "silo", Hint: "Silo needs an API key. An administrator creates one in Silo with the admin:monitor:read scope (add admin:sessions:control to allow stop and message)."}
	}
	cfg.BaseURL = base
	key := cfg.Credential.APIKey
	ua := userAgent(cfg)
	p := &Provider{
		cfg: cfg,
		c: &httpx.Client{
			HTTP:      cfg.HTTP,
			BaseURL:   base,
			UserAgent: ua,
			Observer:  cfg.Observer,
			Auth: func(r *http.Request) {
				r.Header.Set("Authorization", "Bearer "+key)
			},
		},
		pub:   &httpx.Client{HTTP: cfg.HTTP, BaseURL: base, UserAgent: ua, Observer: cfg.Observer},
		now:   time.Now,
		seq:   map[string]int64{},
		local: newLocalState(cfg.LocalDB),
	}
	p.admin = p.c
	if adminKey := strings.TrimSpace(cfg.Credential.AdminAPIKey); adminKey != "" {
		client := *p.c
		client.Auth = func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+adminKey) }
		p.admin = &client
	}
	return p, nil
}

// readClient confines the optional administrator credential to these reads.
func (p *Provider) readClient(path string) *httpx.Client {
	switch path {
	case apiPrefix + "/libraries", apiPrefix + "/admin/tasks", apiPrefix + "/admin/logs/audit",
		apiPrefix + "/profiles", apiPrefix + "/images/capabilities":
		return p.admin
	default:
		return p.c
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
func (p *Provider) Kind() providers.Kind { return providers.KindSilo }

// Info returns the server identity and verifies the API key against the
// admin session capabilities document, which admin:monitor:read admits.
func (p *Provider) Info(ctx context.Context) (providers.ServerInfo, error) {
	si, err := getSystemInfo(ctx, p.pub)
	if err != nil {
		return providers.ServerInfo{}, err
	}
	if !looksLikeSilo(si) {
		return providers.ServerInfo{}, &providers.Error{Kind: providers.ErrWrongServer, Op: "GET " + apiPrefix + "/system/info", Hint: "The URL answered, but not with Silo's native API. Use Silo's main port (8090 in the default Compose file), not the Jellyfin-compatible port."}
	}
	info := publicInfo(ctx, p.pub, si)
	var caps sessionCapabilities
	if err := p.c.Do(ctx, http.MethodGet, apiPrefix+"/admin/sessions/capabilities", nil, nil, &caps); err != nil {
		return providers.ServerInfo{}, withHint(err, providers.ErrUnauthorized, "Silo rejected the API key. Use a key owned by an administrator account with the admin:monitor:read scope (or an unscoped admin key).")
	}
	return info, nil
}

// Identify checks, without credentials, whether baseURL serves Silo's native
// API. Only the Silo-specific fields of /api/v2/system/info count: api_major
// 2, a 64-hex contract_digest and the OpenAPI link. Transport failures are
// returned as errors; any HTTP answer that is not Silo is a plain non-match.
func Identify(ctx context.Context, client *http.Client, baseURL string) (providers.ServerInfo, bool, error) {
	c := &httpx.Client{HTTP: client, BaseURL: strings.TrimRight(baseURL, "/"), UserAgent: "Waywatch"}
	si, err := getSystemInfo(ctx, c)
	if err != nil {
		switch providers.KindOf(err) {
		case providers.ErrUnreachable, providers.ErrTLS, providers.ErrBlocked:
			return providers.ServerInfo{}, false, err
		}
		return providers.ServerInfo{}, false, nil
	}
	if !looksLikeSilo(si) {
		return providers.ServerInfo{}, false, nil
	}
	return publicInfo(ctx, c, si), true, nil
}

func getSystemInfo(ctx context.Context, c *httpx.Client) (systemInfo, error) {
	var si systemInfo
	err := c.Do(ctx, http.MethodGet, apiPrefix+"/system/info", nil, nil, &si)
	return si, err
}

func looksLikeSilo(si systemInfo) bool {
	return si.APIMajor == 2 && isHex64(si.ContractDigest) &&
		strings.HasSuffix(si.Links.OpenAPI, apiPrefix+"/openapi.json")
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}

// publicInfo completes ServerInfo from the public identity and health
// endpoints. Both are best effort: their absence does not fail the caller.
func publicInfo(ctx context.Context, c *httpx.Client, si systemInfo) providers.ServerInfo {
	info := providers.ServerInfo{Name: productName, Version: si.ServerVersion, Product: productName}
	var id serverIdentity
	if err := c.Do(ctx, http.MethodGet, apiPrefix+"/system/identity", nil, nil, &id); err == nil {
		info.ID = id.ServerID
	}
	var h healthStatus
	if err := c.Do(ctx, http.MethodGet, "/api/v1/health", nil, nil, &h); err == nil && strings.TrimSpace(h.ServerName) != "" {
		info.Name = h.ServerName
	}
	return info
}

// withHint replaces the hint on err when it is a providers.Error of kind.
func withHint(err error, kind providers.ErrorKind, hint string) error {
	var pe *providers.Error
	if errors.As(err, &pe) && pe.Kind == kind {
		cp := *pe
		cp.Hint = hint
		return &cp
	}
	return err
}

// statusOf returns the HTTP status carried by a providers.Error, or 0.
func statusOf(err error) int {
	var pe *providers.Error
	if errors.As(err, &pe) {
		return pe.StatusCode
	}
	return 0
}

// forbidden builds the error returned when the key's scope does not admit op.
func forbidden(err error, need string) error {
	if statusOf(err) == http.StatusForbidden {
		return withHint(err, providers.ErrUnauthorized, "This Silo API key is not allowed to use this endpoint. "+need+".")
	}
	return err
}

// paginate calls fetch with successive cursors until the collection ends or
// maxPages is reached.
func paginate(ctx context.Context, fetch func(cursor string) (*pageInfo, error)) error {
	cursor := ""
	for range maxPages {
		if err := ctx.Err(); err != nil {
			return err
		}
		page, err := fetch(cursor)
		if err != nil {
			return err
		}
		if page == nil || !page.HasMore || page.NextCursor == "" {
			return nil
		}
		cursor = page.NextCursor
	}
	return nil
}

func pageQuery(limit int, cursor string) url.Values {
	q := url.Values{}
	q.Set("limit", strconv.Itoa(limit))
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	return q
}
