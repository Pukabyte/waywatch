package emby

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/httpx"
)

func init() {
	providers.Register(providers.Registration{
		Kind:               providers.KindEmby,
		Name:               "Emby",
		New:                New,
		Identify:           Identify,
		LocalDBDiagnostics: localDBDiagnostics,
		Priority:           5,
	})
}

// productName is reported in ServerInfo.Product. Emby's own system info has
// no product name field.
const productName = "Emby Server"

// Provider talks to one Emby server.
type Provider struct {
	cfg    providers.Config
	base   string // BaseURL without a trailing /emby
	client *httpx.Client
	// catalogClient has the library sync's 60 second request budget. It is
	// intentionally separate so interactive session and control requests keep
	// their existing, shorter policy client behavior.
	catalogClient *httpx.Client

	// now and pingInterval are overridable in tests.
	now          func() time.Time
	pingInterval time.Duration

	local localSource
	// catalog is a separate read-only handle for Emby's library.db. Playback
	// Reporting lives beside it and continues to use local.
	catalog       localSource
	catalogHealth catalogHealth

	speedMu sync.Mutex
	speed   map[string]speedSample

	outputMu sync.Mutex
	output   map[string]outputSample
}

// Compile-time checks for the optional interfaces this adapter implements.
var (
	_ providers.Provider            = (*Provider)(nil)
	_ providers.SessionController   = (*Provider)(nil)
	_ providers.UserLister          = (*Provider)(nil)
	_ providers.UserManager         = (*Provider)(nil)
	_ providers.DeviceLister        = (*Provider)(nil)
	_ providers.LibraryLister       = (*Provider)(nil)
	_ providers.RecentlyAddedLister = (*Provider)(nil)
	_ providers.LibraryItemLister   = (*Provider)(nil)
	_ providers.ImageFetcher        = (*Provider)(nil)
	_ providers.ScheduledTaskLister = (*Provider)(nil)
	_ providers.ActivityLogReader   = (*Provider)(nil)
	_ providers.EventStreamer       = (*Provider)(nil)
)

// New builds an Emby provider. cfg.HTTP must be the policy-enforcing client.
func New(cfg providers.Config) (providers.Provider, error) {
	if cfg.HTTP == nil {
		return nil, errors.New("emby: Config.HTTP is required")
	}
	if cfg.BaseURL == "" {
		return nil, errors.New("emby: Config.BaseURL is required")
	}
	base := normalizeBase(cfg.BaseURL)
	key := cfg.Credential.APIKey
	ua := "Waywatch"
	if cfg.Version != "" {
		ua += "/" + cfg.Version
	}
	client := &httpx.Client{
		HTTP:      cfg.HTTP,
		BaseURL:   base + "/emby",
		UserAgent: ua,
		Observer:  cfg.Observer,
		Auth: func(r *http.Request) {
			if key != "" {
				r.Header.Set("X-Emby-Token", key)
			}
		},
	}
	return &Provider{
		cfg:           cfg,
		base:          base,
		client:        client,
		catalogClient: &httpx.Client{HTTP: catalogHTTPClient(cfg.HTTP), BaseURL: client.BaseURL, UserAgent: client.UserAgent, Auth: client.Auth, Observer: cfg.Observer},
		now:           time.Now,
		pingInterval:  30 * time.Second,
		speed:         map[string]speedSample{},
		output:        map[string]outputSample{},
	}, nil
}

// catalogHTTPClient preserves the configured security transport (including
// its dial policy, TLS settings and redirect behavior), while allowing catalog
// pages to use the same 60 second budget as their caller context.
func catalogHTTPClient(base *http.Client) *http.Client {
	cloneValue := *base
	clone := &cloneValue
	clone.Timeout = 60 * time.Second
	transport := base.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	if transport, ok := transport.(*http.Transport); ok {
		transport = transport.Clone()
		transport.ResponseHeaderTimeout = 60 * time.Second
		clone.Transport = transport
	}
	return clone
}

// Kind implements providers.Provider.
func (p *Provider) Kind() providers.Kind { return providers.KindEmby }

// normalizeBase strips trailing slashes and a trailing "/emby" so users may
// enter either http://host:8096 or http://host:8096/emby.
func normalizeBase(u string) string {
	u = strings.TrimRight(u, "/")
	if len(u) >= 5 && strings.EqualFold(u[len(u)-5:], "/emby") {
		u = u[:len(u)-5]
	}
	return strings.TrimRight(u, "/")
}

// Info implements providers.Provider using the authenticated /System/Info.
func (p *Provider) Info(ctx context.Context) (providers.ServerInfo, error) {
	si, err := p.systemInfo(ctx)
	if err != nil {
		return providers.ServerInfo{}, err
	}
	osName := si.OperatingSystemDisplayName
	if osName == "" {
		osName = si.OperatingSystem
	}
	return providers.ServerInfo{
		ID:              si.ID,
		Name:            si.ServerName,
		Version:         si.Version,
		Product:         productName,
		OperatingSystem: osName,
	}, nil
}

func (p *Provider) systemInfo(ctx context.Context) (systemInfo, error) {
	var si systemInfo
	if err := p.client.Do(ctx, http.MethodGet, "/System/Info", nil, nil, &si); err != nil {
		return si, err
	}
	if si.ProductName != nil {
		return si, &providers.Error{Kind: providers.ErrWrongServer, Op: "GET /System/Info",
			Hint: "This server reports a product name (" + *si.ProductName + "), which Emby never does. It is probably Jellyfin; choose that platform instead."}
	}
	return si, nil
}

// Identify implements providers.Identifier. It reads the public system info
// without credentials and matches only genuine Emby: the response must lack
// ProductName and StartupWizardCompleted (Jellyfin sends both) and carry a
// four-part 4.x-or-later version.
//
// The 4.10.2.0 spec labels /System/Info/Public "Requires authentication as
// user", but Emby 4.10.3 served /emby/System/Info/Public anonymously. A
// 401/403 (possible on other versions) therefore returns (zero, false, nil) so the user can pick the
// platform manually; transport failures are returned as errors.
func Identify(ctx context.Context, client *http.Client, baseURL string) (providers.ServerInfo, bool, error) {
	base := normalizeBase(baseURL)
	var raw map[string]json.RawMessage
	var err error
	for _, prefix := range []string{"/emby", ""} {
		c := &httpx.Client{HTTP: client, BaseURL: base + prefix, UserAgent: "Waywatch"}
		raw = nil
		err = c.Do(ctx, http.MethodGet, "/System/Info/Public", nil, nil, &raw)
		if providers.KindOf(err) != providers.ErrNotFound {
			break
		}
	}
	switch providers.KindOf(err) {
	case "":
		if err != nil {
			return providers.ServerInfo{}, false, err
		}
	case providers.ErrUnauthorized, providers.ErrNotFound, providers.ErrProtocol:
		// Not identifiable anonymously, or not an Emby-shaped endpoint.
		return providers.ServerInfo{}, false, nil
	default:
		return providers.ServerInfo{}, false, err
	}
	info, ok := matchPublicInfo(raw)
	return info, ok, nil
}

var fourPartVersion = regexp.MustCompile(`^(\d+)\.\d+\.\d+\.\d+$`)

func matchPublicInfo(raw map[string]json.RawMessage) (providers.ServerInfo, bool) {
	if raw == nil {
		return providers.ServerInfo{}, false
	}
	if _, ok := raw["ProductName"]; ok {
		return providers.ServerInfo{}, false
	}
	if _, ok := raw["StartupWizardCompleted"]; ok {
		return providers.ServerInfo{}, false
	}
	var pub publicSystemInfo
	b, _ := json.Marshal(raw)
	if err := json.Unmarshal(b, &pub); err != nil || pub.ID == "" {
		return providers.ServerInfo{}, false
	}
	m := fourPartVersion.FindStringSubmatch(pub.Version)
	if m == nil {
		return providers.ServerInfo{}, false
	}
	// Research rule is "4.x". Later majors are accepted so a future Emby 5
	// is still detected; Jellyfin versions are three-part and never match.
	if major, _ := strconv.Atoi(m[1]); major < 4 {
		return providers.ServerInfo{}, false
	}
	return providers.ServerInfo{ID: pub.ID, Name: pub.ServerName, Version: pub.Version, Product: productName}, true
}

// version is a parsed four-part Emby version.
type version [4]int

func parseVersion(s string) (version, bool) {
	var v version
	parts := strings.Split(strings.TrimSpace(s), ".")
	if len(parts) < 2 || len(parts) > 4 {
		return v, false
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

func (v version) less(o version) bool {
	for i := range v {
		if v[i] != o[i] {
			return v[i] < o[i]
		}
	}
	return false
}

// minRecommended is the first 4.8 stable release; see research section 0.
var minRecommended = version{4, 8, 0, 80}
