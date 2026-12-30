package jellyfin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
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
		Kind:     providers.KindJellyfin,
		Name:     "Jellyfin",
		New:      New,
		Identify: Identify,
		Priority: 10,
	})
}

// productName is what every Jellyfin server reports as PublicSystemInfo.ProductName.
const productName = "Jellyfin Server"

// Compile-time interface checks.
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

// Provider talks to one Jellyfin server.
type Provider struct {
	cfg      providers.Config
	c        *httpx.Client
	auth     string // full Authorization header value; contains the secret
	deviceID string // DeviceId Waywatch identifies itself with

	// keepAliveEvery is how often the WebSocket sends KeepAlive (the server
	// drops sockets silent for 60 s). Overridable in tests.
	keepAliveEvery time.Duration

	// local reads Jellyfin's own database when Config.LocalDB is set; nil
	// otherwise (API only).
	local *localState

	mu      sync.Mutex
	version version // last version seen by Info; zero when unknown
}

// New builds a Jellyfin provider. It is the registry Factory.
func New(cfg providers.Config) (providers.Provider, error) {
	p, err := newProvider(cfg)
	if err != nil {
		return nil, err
	}
	return p, nil
}

func newProvider(cfg providers.Config) (*Provider, error) {
	if cfg.BaseURL == "" {
		return nil, errors.New("jellyfin: base URL is required")
	}
	if cfg.HTTP == nil {
		// Never fall back to http.DefaultClient: it would bypass Waywatch's
		// network policy.
		return nil, errors.New("jellyfin: HTTP client is required")
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	p := &Provider{cfg: cfg, keepAliveEvery: 30 * time.Second}
	p.local = newLocalState(cfg.LocalDB)
	p.deviceID = cfg.DeviceID
	if p.deviceID == "" {
		p.deviceID = "waywatch"
	}
	p.auth = authHeader(cfg.Credential.APIKey, cfg.ClientName, p.deviceID, cfg.Version)
	p.c = &httpx.Client{
		HTTP:      cfg.HTTP,
		BaseURL:   cfg.BaseURL,
		UserAgent: userAgent(cfg.Version),
		Observer:  cfg.Observer,
		Auth:      func(r *http.Request) { r.Header.Set("Authorization", p.auth) },
	}
	return p, nil
}

func userAgent(v string) string {
	if v == "" {
		return "Waywatch"
	}
	return "Waywatch/" + v
}

// authHeader builds the MediaBrowser Authorization header. The server
// URL-decodes every value (WebUtility.UrlDecode), so values are escaped with
// QueryEscape: that also escapes quotes and commas, which would otherwise break
// the key="value" list.
func authHeader(key, client, deviceID, ver string) string {
	if client == "" {
		client = "Waywatch"
	}
	parts := []string{
		`Token="` + url.QueryEscape(key) + `"`,
		`Client="` + url.QueryEscape(client) + `"`,
		`Device="` + url.QueryEscape(client) + `"`,
		`DeviceId="` + url.QueryEscape(deviceID) + `"`,
	}
	if ver != "" {
		parts = append(parts, `Version="`+url.QueryEscape(ver)+`"`)
	}
	return "MediaBrowser " + strings.Join(parts, ", ")
}

// Kind implements providers.Provider.
func (p *Provider) Kind() providers.Kind { return providers.KindJellyfin }

// ---------------------------------------------------------------- identity

type publicInfoDTO struct {
	LocalAddress    string `json:"LocalAddress"`
	ServerName      string `json:"ServerName"`
	Version         string `json:"Version"`
	ProductName     string `json:"ProductName"`
	OperatingSystem string `json:"OperatingSystem"`
	ID              string `json:"Id"`
}

type systemInfoDTO struct {
	publicInfoDTO
	OperatingSystemDisplayName string `json:"OperatingSystemDisplayName"`
	HasPendingRestart          bool   `json:"HasPendingRestart"`
	IsShuttingDown             bool   `json:"IsShuttingDown"`
}

func (d publicInfoDTO) isJellyfin() bool {
	return strings.EqualFold(strings.TrimSpace(d.ProductName), productName)
}

func (d publicInfoDTO) serverInfo() providers.ServerInfo {
	return providers.ServerInfo{
		ID:              d.ID,
		Name:            d.ServerName,
		Version:         d.Version,
		Product:         "Jellyfin",
		OperatingSystem: d.OperatingSystem,
	}
}

// Identify checks, without credentials, whether baseURL hosts Jellyfin. It
// matches only when /System/Info/Public reports ProductName "Jellyfin Server".
// Emby's PublicSystemInfo has no ProductName, so Emby never matches. (Silo's
// Jellyfin-compatibility port also reports itself as Jellyfin; Silo's own
// identifier runs first by priority.)
func Identify(ctx context.Context, client *http.Client, baseURL string) (providers.ServerInfo, bool, error) {
	if client == nil {
		return providers.ServerInfo{}, false, errors.New("jellyfin: HTTP client is required")
	}
	c := &httpx.Client{HTTP: client, BaseURL: strings.TrimRight(baseURL, "/"), UserAgent: "Waywatch"}
	var d publicInfoDTO
	if err := c.Do(ctx, http.MethodGet, "/System/Info/Public", nil, nil, &d); err != nil {
		return providers.ServerInfo{}, false, err
	}
	if !d.isJellyfin() {
		return providers.ServerInfo{}, false, nil
	}
	return d.serverInfo(), true, nil
}

// Info returns authenticated server identity from GET /System/Info. A 401
// here means the API key is wrong or revoked.
func (p *Provider) Info(ctx context.Context) (providers.ServerInfo, error) {
	const op = "GET /System/Info"
	var d systemInfoDTO
	if err := p.c.Do(ctx, http.MethodGet, "/System/Info", nil, nil, &d); err != nil {
		return providers.ServerInfo{}, err
	}
	if d.Version == "" || d.ID == "" {
		return providers.ServerInfo{}, &providers.Error{Kind: providers.ErrProtocol, Op: op,
			Err:  errors.New("response has no Version or Id"),
			Hint: "The URL answered, but not with Jellyfin system information."}
	}
	if d.ProductName != "" && !d.isJellyfin() {
		return providers.ServerInfo{}, &providers.Error{Kind: providers.ErrWrongServer, Op: op,
			Hint: "The server does not identify itself as Jellyfin. Check the URL or choose the platform manually."}
	}
	info := d.serverInfo()
	if d.OperatingSystemDisplayName != "" {
		info.OperatingSystem = d.OperatingSystemDisplayName
	}
	if v, ok := parseVersion(d.Version); ok {
		p.mu.Lock()
		p.version = v
		p.mu.Unlock()
	}
	return info, nil
}

func (p *Provider) knownVersion() version {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.version
}

// ---------------------------------------------------------------- versions

type version struct{ major, minor, patch int }

func (v version) known() bool { return v.major > 0 }

func (v version) atLeast(major, minor int) bool {
	if v.major != major {
		return v.major > major
	}
	return v.minor >= minor
}

func (v version) String() string {
	return strconv.Itoa(v.major) + "." + strconv.Itoa(v.minor) + "." + strconv.Itoa(v.patch)
}

// parseVersion reads "12.4.0" or "10.11.11". Jellyfin reports three
// components; extra components or suffixes are ignored.
func parseVersion(s string) (version, bool) {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "v"))
	if i := strings.IndexAny(s, "-+ "); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 {
		return version{}, false
	}
	var n [3]int
	for i := 0; i < 3 && i < len(parts); i++ {
		x, err := strconv.Atoi(parts[i])
		if err != nil || x < 0 {
			return version{}, false
		}
		n[i] = x
	}
	if n[0] == 0 {
		return version{}, false
	}
	return version{n[0], n[1], n[2]}, true
}

// ---------------------------------------------------------------- helpers

// idPattern accepts Jellyfin ids ("N" Guids, dashed Guids, session ids) and
// rejects anything that could alter the request path.
var idPattern = regexp.MustCompile(`^[0-9A-Za-z-]{1,128}$`)

func checkID(op, id string) error {
	if !idPattern.MatchString(id) {
		return &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: errors.New("invalid id")}
	}
	return nil
}

// zeroGuid is how Jellyfin writes an empty non-nullable Guid.
const zeroGuid = "00000000000000000000000000000000"

func cleanGuid(s string) string {
	if s == zeroGuid || s == "00000000-0000-0000-0000-000000000000" {
		return ""
	}
	return s
}

// jfTime decodes Jellyfin dates. Values without an offset are treated as UTC
// (the server stores UTC), and DateTime.MinValue becomes the zero time.
// Unparseable values decode as zero rather than failing the whole response.
type jfTime struct{ time.Time }

func (t *jfTime) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil || s == "" {
		t.Time = time.Time{}
		return nil
	}
	v, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		v, err = time.ParseInLocation("2006-01-02T15:04:05.9999999", s, time.UTC)
	}
	if err != nil || v.Year() <= 1 {
		t.Time = time.Time{}
		return nil
	}
	t.Time = v.UTC()
	return nil
}

// ticksToMS converts .NET ticks (100 ns; 10,000,000 per second) to milliseconds.
func ticksToMS(t int64) int64 { return t / 10_000 }

func protoErr(op string, err error) error {
	return &providers.Error{Kind: providers.ErrProtocol, Op: op, Err: err}
}
