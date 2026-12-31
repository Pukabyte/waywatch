package diagnostics

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/security"
)

// Endpoint tests are active network tests run from the Waywatch host
// against administrator-configured URLs. They are always bounded:
//
//   - the controlled throughput test only runs against an explicitly
//     configured test file path on the endpoint's own host (Waywatch never
//     picks production media to download);
//   - every run has a byte budget, a time limit, a parallelism limit and a
//     bandwidth limit, each capped by HardLimits;
//   - all connections go through the SSRF-safe dialer: LAN and loopback
//     destinations are only allowed when the endpoint was saved by an
//     account that may add media servers, link-local and metadata addresses
//     never are;
//   - TLS certificates are always verified. When verification fails, the
//     test stops; the certificate is then read once more without
//     verification, sending no request, only to report what was presented.
//
// Results describe what the Waywatch host observed, not what viewers
// experience.

// Limits bound one endpoint test run.
type Limits struct {
	MaxBytes   int64 `json:"max_bytes"`   // total bytes downloaded by the throughput test
	MaxSeconds int   `json:"max_seconds"` // time limit of the throughput test
	Parallel   int   `json:"parallel"`    // connections in the parallel test
	MaxMbps    int   `json:"max_mbps"`    // bandwidth limit across all connections
}

// DefaultLimits apply when an endpoint does not set its own.
var DefaultLimits = Limits{MaxBytes: 16 << 20, MaxSeconds: 15, Parallel: 4, MaxMbps: 100}

// HardLimits can never be exceeded.
var HardLimits = Limits{MaxBytes: 128 << 20, MaxSeconds: 60, Parallel: 8, MaxMbps: 1000}

// Normalize fills defaults and rejects values above the hard limits.
func (l *Limits) Normalize() error {
	if l.MaxBytes == 0 {
		l.MaxBytes = DefaultLimits.MaxBytes
	}
	if l.MaxSeconds == 0 {
		l.MaxSeconds = DefaultLimits.MaxSeconds
	}
	if l.Parallel == 0 {
		l.Parallel = DefaultLimits.Parallel
	}
	if l.MaxMbps == 0 {
		l.MaxMbps = DefaultLimits.MaxMbps
	}
	switch {
	case l.MaxBytes < 256<<10 || l.MaxBytes > HardLimits.MaxBytes:
		return fmt.Errorf("max_bytes must be between 256 KiB and %d MiB", HardLimits.MaxBytes>>20)
	case l.MaxSeconds < 2 || l.MaxSeconds > HardLimits.MaxSeconds:
		return fmt.Errorf("max_seconds must be between 2 and %d", HardLimits.MaxSeconds)
	case l.Parallel < 2 || l.Parallel > HardLimits.Parallel:
		return fmt.Errorf("parallel must be between 2 and %d", HardLimits.Parallel)
	case l.MaxMbps < 1 || l.MaxMbps > HardLimits.MaxMbps:
		return fmt.Errorf("max_mbps must be between 1 and %d", HardLimits.MaxMbps)
	}
	return nil
}

// Target is what an endpoint test connects to.
type Target struct {
	URL          string
	TestPath     string // "" = no throughput test
	AllowPrivate bool
	ExtraCAPEM   string
	Limits       Limits
}

// Result is the outcome of one run.
type Result struct {
	StartedAt    int64             `json:"started_at"`
	DurationMS   int64             `json:"duration_ms"`
	OK           bool              `json:"ok"`
	ObservedFrom string            `json:"observed_from"`
	Note         string            `json:"note"`
	DNS          *DNSResult        `json:"dns,omitempty"`
	Connect      *ConnectResult    `json:"connect,omitempty"`
	TLS          *TLSResult        `json:"tls,omitempty"`
	HTTP         *HTTPResult       `json:"http,omitempty"`
	Range        *RangeResult      `json:"range,omitempty"`
	Cache        *CacheResult      `json:"cache,omitempty"`
	Throughput   *ThroughputResult `json:"throughput,omitempty"`
	Limits       Limits            `json:"limits"`
	BytesTotal   int64             `json:"bytes_total"`
	// Requests counts the HTTP requests the run sent; FailedRequests those
	// that failed (transport error or HTTP 4xx/5xx). A transfer stopped by
	// its own time limit is not a failure.
	Requests       int      `json:"requests"`
	FailedRequests int      `json:"failed_requests"`
	Errors         []string `json:"errors"`
}

// count records the outcome of one HTTP request.
func (r *Result) count(failed bool) {
	r.Requests++
	if failed {
		r.FailedRequests++
	}
}

// DNSResult is the name resolution step.
type DNSResult struct {
	MS        *float64 `json:"ms"` // nil when the host is an IP address
	Addresses []string `json:"addresses"`
	Error     string   `json:"error,omitempty"`
}

// ConnectResult is the TCP connection step.
type ConnectResult struct {
	MS      float64 `json:"ms"`
	Address string  `json:"address"`
	Error   string  `json:"error,omitempty"`
	Blocked bool    `json:"blocked"`
}

// TLSResult is the TLS handshake step.
type TLSResult struct {
	MS          float64   `json:"ms"`
	Version     string    `json:"version,omitempty"`
	Cipher      string    `json:"cipher,omitempty"`
	ALPN        string    `json:"alpn,omitempty"`
	Verified    bool      `json:"verified"`
	VerifyError string    `json:"verify_error,omitempty"`
	Cert        *CertInfo `json:"certificate,omitempty"`
}

// CertInfo describes the leaf certificate.
type CertInfo struct {
	Subject  string   `json:"subject"`
	Issuer   string   `json:"issuer"`
	NotAfter int64    `json:"not_after"`
	DaysLeft int      `json:"days_left"`
	DNSNames []string `json:"dns_names"`
	// ReadWithoutVerification is true when the certificate was read by a
	// second handshake after verification failed.
	ReadWithoutVerification bool `json:"read_without_verification"`
}

// HTTPResult is the first request to the endpoint URL.
type HTTPResult struct {
	Status   int               `json:"status"`
	Proto    string            `json:"proto"`
	TTFBMS   float64           `json:"ttfb_ms"`   // request start to first response byte, including connection setup
	ServerMS float64           `json:"server_ms"` // request written to first response byte
	Headers  map[string]string `json:"headers"`
	CDN      *CDNInfo          `json:"cdn,omitempty"`
	Redirect string            `json:"redirect,omitempty"`
	Error    string            `json:"error,omitempty"`
}

// CDNInfo is derived only from response headers that name a CDN or cache.
type CDNInfo struct {
	Provider    string   `json:"provider,omitempty"`
	POP         string   `json:"pop,omitempty"`
	CacheStatus string   `json:"cache_status,omitempty"`
	Evidence    []string `json:"evidence"`
}

// RangeResult reports byte-range support of the test file.
type RangeResult struct {
	Supported    bool    `json:"supported"`
	Status       int     `json:"status"`
	TTFBMS       float64 `json:"ttfb_ms"` // the range request's time to first byte (reused connection when possible)
	AcceptRanges string  `json:"accept_ranges,omitempty"`
	ContentRange string  `json:"content_range,omitempty"`
	TotalBytes   *int64  `json:"total_bytes,omitempty"`
	Error        string  `json:"error,omitempty"`
}

// CacheResult compares two identical small requests.
type CacheResult struct {
	First  *Probe `json:"first"`
	Second *Probe `json:"second"`
	// Verdict summarizes what the cache headers say about the repeat; see
	// CacheVerdict. It never claims caching without a header saying so.
	Verdict string `json:"verdict"`
	Note    string `json:"note"`
}

// Probe is one small request.
type Probe struct {
	Status      int     `json:"status"`
	TTFBMS      float64 `json:"ttfb_ms"`
	CacheStatus string  `json:"cache_status,omitempty"`
	// CacheHeader names the header CacheStatus was read from.
	CacheHeader string `json:"cache_header,omitempty"`
	// CacheClass is CacheStatus classified (hit, revalidated, miss,
	// uncacheable, other), or "hit" from a positive Age header; empty
	// when no documented header said anything.
	CacheClass string `json:"cache_class,omitempty"`
	Age        string `json:"age,omitempty"`
	Error      string `json:"error,omitempty"`
}

// ThroughputResult compares one connection with several.
type ThroughputResult struct {
	Single   *Transfer `json:"single,omitempty"`
	Parallel *Transfer `json:"parallel,omitempty"`
	Note     string    `json:"note"`
}

// Transfer is one bounded download.
type Transfer struct {
	Streams        int     `json:"streams"`
	Bytes          int64   `json:"bytes"`
	MS             float64 `json:"ms"`
	Mbps           float64 `json:"mbps"`
	StoppedBy      string  `json:"stopped_by"` // complete, byte_limit, time_limit, error
	CappedByLimit  bool    `json:"capped_by_bandwidth_limit"`
	OverlapsSingle bool    `json:"overlaps_single"`
	Error          string  `json:"error,omitempty"`
}

// ObservedFrom labels every result.
const ObservedFrom = "Waywatch host"

const resultNote = "Measured from the Waywatch host. This is not what viewers experience: their network, location and the path to the server differ."

// headerAllowlist are response headers worth reporting. Values are
// truncated; cookies and authentication headers are never included.
var headerAllowlist = []string{"server", "via", "x-cache", "x-cache-status", "x-cache-hits", "cf-ray", "cf-cache-status",
	"x-served-by", "x-amz-cf-pop", "x-amz-cf-id", "x-azure-ref", "x-fastly-request-id", "age", "cache-control",
	"accept-ranges", "content-type", "content-length", "content-range", "alt-svc", "x-proxy-cache", "x-varnish", "akamai-cache-status",
	"cdn-cache", "cdn-pullzone", "cdn-requestcountrycode", "x-bunny-cache"}

func pickHeaders(h http.Header) map[string]string {
	out := map[string]string{}
	for _, k := range headerAllowlist {
		if v := h.Get(k); v != "" {
			if len(v) > 200 {
				v = v[:200]
			}
			out[k] = v
		}
	}
	return out
}

var (
	cfPOP = regexp.MustCompile(`-([A-Z]{3})$`)
	// Fastly node names come as cache-iah1720089-IAH and, on newer nodes,
	// cache-dfw-kdfw8210023-DFW (both seen live in 2026-12).
	fastlyPOP = regexp.MustCompile(`^cache-[a-z0-9-]+-([A-Z]{3,4})$`)
)

// DetectCDN names a CDN only when a response header identifies one.
func DetectCDN(h map[string]string) *CDNInfo {
	c := &CDNInfo{Evidence: []string{}}
	note := func(k string) { c.Evidence = append(c.Evidence, k+": "+h[k]) }
	switch {
	case h["cf-ray"] != "":
		c.Provider = "Cloudflare"
		note("cf-ray")
		if m := cfPOP.FindStringSubmatch(h["cf-ray"]); m != nil {
			c.POP = m[1]
		}
		if h["cf-cache-status"] != "" {
			c.CacheStatus = h["cf-cache-status"]
			note("cf-cache-status")
		}
	case h["x-amz-cf-pop"] != "" || h["x-amz-cf-id"] != "":
		c.Provider = "Amazon CloudFront"
		if h["x-amz-cf-pop"] != "" {
			c.POP = h["x-amz-cf-pop"]
			note("x-amz-cf-pop")
		} else {
			note("x-amz-cf-id")
		}
	case h["x-fastly-request-id"] != "" || strings.HasPrefix(h["x-served-by"], "cache-"):
		c.Provider = "Fastly"
		if h["x-served-by"] != "" {
			note("x-served-by")
			// cache-{datacenter}{nodeid}-{DATACENTER}; with shielding the
			// shield comes first and the edge POP last.
			parts := strings.Split(h["x-served-by"], ",")
			if m := fastlyPOP.FindStringSubmatch(strings.TrimSpace(parts[len(parts)-1])); m != nil {
				c.POP = m[1]
			}
		} else {
			note("x-fastly-request-id")
		}
	case h["akamai-cache-status"] != "":
		c.Provider = "Akamai"
		note("akamai-cache-status")
	case h["x-azure-ref"] != "":
		c.Provider = "Azure Front Door"
		note("x-azure-ref")
	case h["cdn-pullzone"] != "" || h["x-bunny-cache"] != "":
		c.Provider = "Bunny CDN"
		if h["cdn-pullzone"] != "" {
			note("cdn-pullzone")
		} else {
			note("x-bunny-cache")
		}
	}
	if c.CacheStatus == "" {
		for _, k := range []string{"x-cache", "x-cache-status", "x-proxy-cache", "cdn-cache", "akamai-cache-status", "x-bunny-cache"} {
			if h[k] != "" {
				c.CacheStatus = h[k]
				note(k)
				break
			}
		}
	}
	if h["via"] != "" {
		note("via")
	}
	if c.Provider == "" && c.CacheStatus == "" && h["via"] == "" {
		return nil
	}
	return c
}

// cacheHeaders are read, in this order, for a response's cache status.
var cacheHeaders = []string{"cf-cache-status", "x-cache", "x-cache-status", "x-proxy-cache", "cdn-cache", "akamai-cache-status", "x-bunny-cache"}

func cacheStatus(h http.Header) (value, header string) {
	for _, k := range cacheHeaders {
		if v := h.Get(k); v != "" {
			return truncateStr(v, 100), k
		}
	}
	return "", ""
}

// Cache classes.
const (
	CacheHit         = "hit"         // served from a cache
	CacheRevalidated = "revalidated" // served from a cache after the origin confirmed it
	CacheMiss        = "miss"        // the cache fetched it from the origin
	CacheUncacheable = "uncacheable" // the cache passed it through without caching
	CacheOther       = "other"       // a value Waywatch does not classify
)

// cacheTokens maps documented cache status values to classes:
//
//   - Cloudflare CF-Cache-Status: HIT, MISS, EXPIRED, STALE, BYPASS,
//     REVALIDATED, UPDATING, DYNAMIC, NONE/UNKNOWN;
//   - Azure Front Door X-Cache: TCP_HIT, TCP_REMOTE_HIT, TCP_MISS,
//     PRIVATE_NOSTORE, CONFIG_NOCACHE;
//   - Akamai X-Cache (debug pragma): TCP_HIT, TCP_MEM_HIT, TCP_IMS_HIT,
//     TCP_MISS, TCP_REFRESH_HIT, TCP_REFRESH_MISS; Akamai "Return Cache
//     Status": Hit, Miss, RefreshHit, HitStale, NotCacheable;
//   - Fastly X-Cache: HIT, MISS; Bunny CDN-Cache: HIT, MISS, BYPASS;
//   - nginx $upstream_cache_status (often exposed as X-Cache-Status): HIT,
//     MISS, BYPASS, EXPIRED, STALE, UPDATING, REVALIDATED;
//   - CloudFront X-Cache "Hit from cloudfront" style values.
//
// Sources are listed in docs/research/cdn-headers.md.
var cacheTokens = map[string]string{
	"HIT": CacheHit, "STALE": CacheHit, "UPDATING": CacheHit, "HITSTALE": CacheHit,
	"TCP_HIT": CacheHit, "TCP_REMOTE_HIT": CacheHit, "TCP_MEM_HIT": CacheHit, "TCP_IMS_HIT": CacheHit,
	"REVALIDATED": CacheRevalidated, "REFRESHHIT": CacheRevalidated, "TCP_REFRESH_HIT": CacheRevalidated,
	"MISS": CacheMiss, "EXPIRED": CacheMiss, "TCP_MISS": CacheMiss, "TCP_REFRESH_MISS": CacheMiss,
	"BYPASS": CacheUncacheable, "DYNAMIC": CacheUncacheable, "NONE": CacheUncacheable, "UNKNOWN": CacheUncacheable,
	"NOTCACHEABLE": CacheUncacheable, "PRIVATE_NOSTORE": CacheUncacheable, "CONFIG_NOCACHE": CacheUncacheable,
}

// ClassifyCache classifies a cache status header value. A comma-separated
// list (several caches, for example with shielding) only gets a class when
// every entry has the same one, because the order of entries is not
// documented for every CDN. Empty input returns "".
func ClassifyCache(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	class := ""
	for _, part := range strings.Split(v, ",") {
		word := strings.ToUpper(strings.TrimSpace(part))
		if i := strings.IndexByte(word, ' '); i > 0 { // "Hit from cloudfront", "Miss from child"
			word = word[:i]
		}
		c, ok := cacheTokens[word]
		if !ok {
			return CacheOther
		}
		if class != "" && class != c {
			return CacheOther
		}
		class = c
	}
	return class
}

// probeCache fills a probe's cache fields from the response headers. Age
// is only used when no status header is present: RFC 9111 §5.1 says its
// presence implies the response was not generated or validated by the
// origin for this request. An Age of 0 is not taken as evidence.
func probeCache(p *Probe, h http.Header) {
	p.CacheStatus, p.CacheHeader = cacheStatus(h)
	p.Age = truncateStr(h.Get("Age"), 20)
	p.CacheClass = ClassifyCache(p.CacheStatus)
	if p.CacheClass == CacheOther && p.CacheHeader == "x-cache" && fastlyResponse(h) {
		p.CacheClass = classifyFastlyList(p.CacheStatus)
	}
	if p.CacheStatus == "" {
		if n, err := strconv.ParseInt(strings.TrimSpace(p.Age), 10, 64); err == nil && n > 0 {
			p.CacheClass, p.CacheHeader = CacheHit, "age"
		}
	}
}

// fastlyResponse reports whether a response came through Fastly, by the
// headers Fastly documents (X-Served-By node names, X-Fastly-Request-ID).
func fastlyResponse(h http.Header) bool {
	return strings.HasPrefix(strings.TrimSpace(h.Get("X-Served-By")), "cache-") || h.Get("X-Fastly-Request-ID") != ""
}

// classifyFastlyList classifies a Fastly X-Cache list with several entries
// (shielding, or a site's own Varnish tiers in front of Fastly). Fastly
// documents that "any entries in this header except MISS indicate that the
// request was satisfied from cache" (except after a VCL restart) and lists
// "HIT, MISS" and "MISS, HIT" as properly cached objects. So a list of only
// HIT and MISS entries is a hit when any entry is HIT; anything else stays
// unclassified.
func classifyFastlyList(v string) string {
	hit := false
	for _, part := range strings.Split(v, ",") {
		switch strings.ToUpper(strings.TrimSpace(part)) {
		case "HIT":
			hit = true
		case "MISS":
		default:
			return CacheOther
		}
	}
	if hit {
		return CacheHit
	}
	return CacheMiss
}

// Cache verdicts for two identical requests.
const (
	VerdictCachedOnRepeat = "cached_on_repeat" // the first was not served from cache, the repeat was
	VerdictCached         = "cached"           // both were served from cache
	VerdictNotCached      = "not_cached"       // both were reported as a miss or as not cacheable
	VerdictNoHeaders      = "no_cache_headers" // no documented header said anything
	VerdictInconclusive   = "inconclusive"     // headers disagree, an error, or values Waywatch does not classify
)

// CacheVerdict compares the cache classes of a request and its repeat.
func CacheVerdict(first, second *Probe) string {
	if first == nil || second == nil || first.Error != "" || second.Error != "" {
		return VerdictInconclusive
	}
	a, b := first.CacheClass, second.CacheClass
	served := func(c string) bool { return c == CacheHit || c == CacheRevalidated }
	notServed := func(c string) bool { return c == CacheMiss || c == CacheUncacheable }
	switch {
	case a == "" && b == "":
		return VerdictNoHeaders
	case served(a) && served(b):
		return VerdictCached
	case notServed(a) && served(b):
		return VerdictCachedOnRepeat
	case notServed(a) && notServed(b):
		return VerdictNotCached
	}
	return VerdictInconclusive
}

// ---------------------------------------------------------------- runner

// Runner executes endpoint tests.
type Runner struct {
	// RootCAs, when set, replaces the system roots (tests).
	RootCAs   *x509.CertPool
	UserAgent string
	now       func() time.Time
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func (r *Runner) tlsConfig(host, extraPEM string) (*tls.Config, error) {
	pool := r.RootCAs
	if pool == nil {
		p, err := x509.SystemCertPool()
		if err != nil || p == nil {
			p = x509.NewCertPool()
		}
		pool = p
	} else {
		pool = pool.Clone()
	}
	if extraPEM != "" && !pool.AppendCertsFromPEM([]byte(extraPEM)) {
		return nil, errors.New("the server's trusted CA certificate could not be parsed")
	}
	return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, RootCAs: pool}, nil
}

func (r *Runner) transport(policy security.DestPolicy, tlsConf *tls.Config, keepAlive bool) *http.Transport {
	d := security.NewDialer(policy)
	d.Timeout = 10 * time.Second
	return &http.Transport{
		Proxy:                 nil,
		DialContext:           d.DialContext,
		TLSClientConfig:       tlsConf.Clone(),
		ForceAttemptHTTP2:     true,
		DisableKeepAlives:     !keepAlive,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		DisableCompression:    true, // measure bytes on the wire
		MaxIdleConnsPerHost:   1,
		IdleConnTimeout:       5 * time.Second,
	}
}

func client(tr *http.Transport) *http.Client {
	return &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (r *Runner) request(ctx context.Context, method, u string, rangeHeader string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, nil)
	if err != nil {
		return nil, err
	}
	ua := r.UserAgent
	if ua == "" {
		ua = "Waywatch-diagnostics"
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "*/*")
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	return req, nil
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, security.ErrDestinationBlocked) {
		return "blocked by Waywatch's network policy: " + err.Error()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timed out"
	}
	s := err.Error()
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// Run executes one bounded test. It never returns an error: failures are
// recorded in the result.
func (r *Runner) Run(ctx context.Context, t Target) *Result {
	now := time.Now
	if r.now != nil {
		now = r.now
	}
	start := now()
	res := &Result{StartedAt: start.UnixMilli(), ObservedFrom: ObservedFrom, Note: resultNote, Limits: t.Limits, Errors: []string{}}
	defer func() { res.DurationMS = time.Since(start).Milliseconds() }()
	if err := t.Limits.Normalize(); err != nil {
		res.Errors = append(res.Errors, err.Error())
		return res
	}
	res.Limits = t.Limits
	// Probe (15 s) + cache check (10 s) + throughput, plus slack.
	ctx, cancel := context.WithTimeout(ctx, time.Duration(t.Limits.MaxSeconds)*time.Second+40*time.Second)
	defer cancel()

	u, err := url.Parse(t.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		res.Errors = append(res.Errors, "invalid endpoint URL")
		return res
	}
	host := u.Hostname()
	policy := security.DestPolicy{AllowPrivate: t.AllowPrivate, AllowLoopback: t.AllowPrivate}
	tlsConf, err := r.tlsConfig(host, t.ExtraCAPEM)
	if err != nil {
		res.Errors = append(res.Errors, err.Error())
		return res
	}

	// DNS, separately so the addresses can be checked and reported even
	// when the connection is refused by policy.
	res.DNS = &DNSResult{Addresses: []string{}}
	if ip := net.ParseIP(host); ip == nil {
		dctx, dcancel := context.WithTimeout(ctx, 10*time.Second)
		t0 := time.Now()
		addrs, err := net.DefaultResolver.LookupNetIP(dctx, "ip", host)
		dcancel()
		d := ms(time.Since(t0))
		res.DNS.MS = &d
		if err != nil {
			res.DNS.Error = errText(err)
			res.Errors = append(res.Errors, "DNS resolution failed")
			return res
		}
		for _, a := range addrs {
			res.DNS.Addresses = append(res.DNS.Addresses, a.Unmap().String())
		}
	} else {
		res.DNS.Addresses = append(res.DNS.Addresses, ip.String())
	}

	// First request: fresh connection, timed with httptrace.
	if !r.probe(ctx, res, t, policy, tlsConf) {
		return res
	}
	res.OK = true
	if t.TestPath == "" {
		return res
	}
	testURL, err := u.Parse(t.TestPath)
	if err != nil || testURL.Host != u.Host {
		res.Errors = append(res.Errors, "the test file path must stay on the endpoint's host")
		res.OK = false
		return res
	}
	r.rangeAndCache(ctx, res, testURL.String(), policy, tlsConf)
	r.throughput(ctx, res, testURL.String(), t, policy, tlsConf)
	if res.Throughput != nil && res.Throughput.Single != nil && res.Throughput.Single.StoppedBy == "error" {
		res.OK = false
	}
	return res
}

func (r *Runner) probe(ctx context.Context, res *Result, t Target, policy security.DestPolicy, tlsConf *tls.Config) bool {
	var connStart, tlsStart, wrote, first time.Time
	res.Connect = &ConnectResult{}
	var tlsState *tls.ConnectionState
	var tlsErr error
	var tlsMS float64
	trace := &httptrace.ClientTrace{
		ConnectStart: func(_, _ string) {
			if connStart.IsZero() {
				connStart = time.Now()
			}
		},
		ConnectDone: func(_, addr string, err error) {
			if err == nil && res.Connect.Address == "" {
				res.Connect.MS = ms(time.Since(connStart))
				res.Connect.Address = addr
			} else if err != nil && res.Connect.Error == "" {
				res.Connect.Error = errText(err)
				res.Connect.Blocked = errors.Is(err, security.ErrDestinationBlocked)
			}
		},
		TLSHandshakeStart: func() { tlsStart = time.Now() },
		TLSHandshakeDone: func(st tls.ConnectionState, err error) {
			tlsMS = ms(time.Since(tlsStart))
			if err != nil {
				tlsErr = err
				return
			}
			tlsState = &st
		},
		WroteRequest:         func(httptrace.WroteRequestInfo) { wrote = time.Now() },
		GotFirstResponseByte: func() { first = time.Now() },
	}
	pctx, pcancel := context.WithTimeout(httptrace.WithClientTrace(ctx, trace), 20*time.Second)
	defer pcancel()
	tr := r.transport(policy, tlsConf, false)
	defer tr.CloseIdleConnections()
	req, err := r.request(pctx, http.MethodGet, t.URL, "bytes=0-0")
	if err != nil {
		res.Errors = append(res.Errors, errText(err))
		return false
	}
	begin := time.Now()
	resp, err := client(tr).Do(req)
	res.count(err != nil || resp.StatusCode >= 400)
	if res.Connect.Address != "" {
		res.Connect.Error, res.Connect.Blocked = "", false
	}
	if strings.EqualFold(req.URL.Scheme, "https") && (tlsState != nil || tlsErr != nil) {
		res.TLS = &TLSResult{MS: tlsMS}
		if tlsState != nil {
			res.TLS.Verified = true
			res.TLS.Version = tls.VersionName(tlsState.Version)
			res.TLS.Cipher = tls.CipherSuiteName(tlsState.CipherSuite)
			res.TLS.ALPN = tlsState.NegotiatedProtocol
			if len(tlsState.PeerCertificates) > 0 {
				res.TLS.Cert = certInfo(tlsState.PeerCertificates[0], false)
			}
		} else {
			res.TLS.VerifyError = errText(tlsErr)
			res.TLS.Cert = r.readCertificate(ctx, policy, res.Connect.Address, req.URL.Hostname())
		}
	}
	if err != nil {
		if res.Connect.Address == "" && res.Connect.Error == "" {
			res.Connect.Error = errText(err)
			res.Connect.Blocked = errors.Is(err, security.ErrDestinationBlocked)
		}
		switch {
		case res.Connect.Blocked:
			res.Errors = append(res.Errors, "connection blocked by Waywatch's network policy (private or loopback address; an account that may add media servers must save the endpoint to allow it)")
		case res.TLS != nil && !res.TLS.Verified:
			res.Errors = append(res.Errors, "TLS certificate verification failed; no request was sent")
		default:
			res.HTTP = &HTTPResult{Error: errText(err), Headers: map[string]string{}}
			res.Errors = append(res.Errors, "request failed: "+errText(err))
		}
		return false
	}
	n, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	res.BytesTotal += n
	h := pickHeaders(resp.Header)
	res.HTTP = &HTTPResult{Status: resp.StatusCode, Proto: resp.Proto, Headers: h, CDN: DetectCDN(h)}
	if !first.IsZero() {
		res.HTTP.TTFBMS = ms(first.Sub(begin))
		if !wrote.IsZero() {
			res.HTTP.ServerMS = ms(first.Sub(wrote))
		}
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		res.HTTP.Redirect = truncateStr(resp.Header.Get("Location"), 300)
	}
	return true
}

func truncateStr(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func certInfo(c *x509.Certificate, unverified bool) *CertInfo {
	names := c.DNSNames
	if len(names) > 20 {
		names = names[:20]
	}
	return &CertInfo{Subject: c.Subject.CommonName, Issuer: c.Issuer.CommonName, NotAfter: c.NotAfter.UnixMilli(),
		DaysLeft: int(time.Until(c.NotAfter).Hours() / 24), DNSNames: append([]string{}, names...), ReadWithoutVerification: unverified}
}

// readCertificate reads the presented certificate after verification
// failed, so the report can say what was wrong with it. No request is sent
// over this connection.
func (r *Runner) readCertificate(ctx context.Context, policy security.DestPolicy, addr, serverName string) *CertInfo {
	if addr == "" {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	d := &tls.Dialer{NetDialer: security.NewDialer(policy),
		Config: &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12, InsecureSkipVerify: true}} //nolint:gosec // read-only certificate inspection after a verified handshake failed; no data is sent
	conn, err := d.DialContext(cctx, "tcp", addr)
	if err != nil {
		return nil
	}
	defer conn.Close()
	tc, ok := conn.(*tls.Conn)
	if !ok || len(tc.ConnectionState().PeerCertificates) == 0 {
		return nil
	}
	return certInfo(tc.ConnectionState().PeerCertificates[0], true)
}

var contentRangeTotal = regexp.MustCompile(`/(\d+)$`)

// smallGet performs a GET with a Range header, reading at most limit bytes.
func (r *Runner) smallGet(ctx context.Context, c *http.Client, u, rng string, limit int64) (*http.Response, float64, int64, error) {
	var first time.Time
	trace := &httptrace.ClientTrace{GotFirstResponseByte: func() { first = time.Now() }}
	cctx, cancel := context.WithTimeout(httptrace.WithClientTrace(ctx, trace), 10*time.Second)
	defer cancel()
	req, err := r.request(cctx, http.MethodGet, u, rng)
	if err != nil {
		return nil, 0, 0, err
	}
	begin := time.Now()
	resp, err := c.Do(req)
	if err != nil {
		return nil, 0, 0, err
	}
	n, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, limit))
	resp.Body.Close()
	ttfb := 0.0
	if !first.IsZero() {
		ttfb = ms(first.Sub(begin))
	}
	return resp, ttfb, n, nil
}

func (r *Runner) rangeAndCache(ctx context.Context, res *Result, u string, policy security.DestPolicy, tlsConf *tls.Config) {
	tr := r.transport(policy, tlsConf, true)
	defer tr.CloseIdleConnections()
	c := client(tr)
	res.Range = &RangeResult{}
	resp, ttfb, n, err := r.smallGet(ctx, c, u, "bytes=0-0", 64<<10)
	res.BytesTotal += n
	res.count(err != nil || resp.StatusCode >= 400)
	if err != nil {
		res.Range.Error = errText(err)
		res.Errors = append(res.Errors, "test file request failed")
		return
	}
	res.Range.Status, res.Range.TTFBMS = resp.StatusCode, ttfb
	res.Range.AcceptRanges = resp.Header.Get("Accept-Ranges")
	res.Range.ContentRange = resp.Header.Get("Content-Range")
	res.Range.Supported = resp.StatusCode == http.StatusPartialContent && res.Range.ContentRange != ""
	if m := contentRangeTotal.FindStringSubmatch(res.Range.ContentRange); m != nil {
		if v, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			res.Range.TotalBytes = &v
		}
	} else if resp.StatusCode == http.StatusOK && resp.ContentLength > 0 {
		v := resp.ContentLength
		res.Range.TotalBytes = &v
	}
	if resp.StatusCode >= 400 {
		res.Errors = append(res.Errors, fmt.Sprintf("test file returned HTTP %d", resp.StatusCode))
		return
	}

	// Two identical small requests: a cache in front of the origin usually
	// reports a miss, then a hit.
	res.Cache = &CacheResult{Note: "Two identical 64 KiB requests. A CDN or proxy cache usually reports a miss and then a hit; without cache headers nothing can be said."}
	for i := 0; i < 2; i++ {
		p := &Probe{}
		resp, ttfb, n, err := r.smallGet(ctx, c, u, "bytes=0-65535", 64<<10)
		res.BytesTotal += n
		res.count(err != nil || resp.StatusCode >= 400)
		if err != nil {
			p.Error = errText(err)
		} else {
			p.Status, p.TTFBMS = resp.StatusCode, ttfb
			probeCache(p, resp.Header)
		}
		if i == 0 {
			res.Cache.First = p
		} else {
			res.Cache.Second = p
		}
	}
	res.Cache.Verdict = CacheVerdict(res.Cache.First, res.Cache.Second)
}

// ---------------------------------------------------------------- throughput

// bucket is a token-bucket rate limiter shared by all streams of a test.
type bucket struct {
	mu     sync.Mutex
	rate   float64 // bytes per second
	tokens float64
	burst  float64 // at most 20 ms worth of data (or two chunks)
	last   time.Time
}

func newBucket(mbps int) *bucket {
	rate := float64(mbps) * 1e6 / 8
	return &bucket{rate: rate, tokens: chunk, burst: max(2*chunk, rate/50), last: time.Now()}
}

// take blocks until n bytes may be read.
func (b *bucket) take(ctx context.Context, n int) error {
	for {
		b.mu.Lock()
		now := time.Now()
		b.tokens = min(b.tokens+now.Sub(b.last).Seconds()*b.rate, b.burst)
		b.last = now
		if b.tokens >= float64(n) {
			b.tokens -= float64(n)
			b.mu.Unlock()
			return nil
		}
		wait := time.Duration((float64(n) - b.tokens) / b.rate * float64(time.Second))
		b.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// refund returns the unused part of a read reservation. HTTP bodies can
// return fewer bytes than requested, including data alongside EOF or an error.
func (b *bucket) refund(n int) {
	if n <= 0 {
		return
	}
	b.mu.Lock()
	b.tokens = min(b.tokens+float64(n), b.burst)
	b.mu.Unlock()
}

const chunk = 32 << 10

// download reads up to limit bytes from one ranged request.
func (r *Runner) download(ctx context.Context, c *http.Client, u string, from, limit int64, ranged bool, b *bucket) (int64, string, error) {
	rng := ""
	if ranged {
		rng = fmt.Sprintf("bytes=%d-%d", from, from+limit-1)
	}
	req, err := r.request(ctx, http.MethodGet, u, rng)
	if err != nil {
		return 0, "error", err
	}
	resp, err := c.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, "time_limit", nil
		}
		return 0, "error", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return 0, "error", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if ranged && resp.StatusCode != http.StatusPartialContent {
		return 0, "error", fmt.Errorf("expected HTTP 206 for a range request, got %d", resp.StatusCode)
	}
	buf := make([]byte, chunk)
	var n int64
	for n < limit {
		want := int(min(int64(chunk), limit-n))
		if err := b.take(ctx, want); err != nil {
			return n, "time_limit", nil
		}
		k, err := resp.Body.Read(buf[:want])
		b.refund(want - k)
		n += int64(k)
		if err == io.EOF {
			if n >= limit {
				break
			}
			return n, "complete", nil
		}
		if err != nil {
			if ctx.Err() != nil {
				return n, "time_limit", nil
			}
			return n, "error", err
		}
	}
	return n, "byte_limit", nil
}

func (r *Runner) throughput(ctx context.Context, res *Result, u string, t Target, policy security.DestPolicy, tlsConf *tls.Config) {
	if res.Range == nil || res.Range.Error != "" || res.Range.Status >= 400 {
		return
	}
	tp := &ThroughputResult{Note: fmt.Sprintf("Bounded to %d MiB in total, %d s per test and %d Mbit/s across all connections. "+
		"Only the configured test file is downloaded.", t.Limits.MaxBytes>>20, t.Limits.MaxSeconds/2, t.Limits.MaxMbps)}
	res.Throughput = tp
	budget := t.Limits.MaxBytes / 2
	wholeFile := false
	if res.Range.TotalBytes != nil && *res.Range.TotalBytes <= budget {
		budget, wholeFile = *res.Range.TotalBytes, true
	}
	phase := time.Duration(t.Limits.MaxSeconds) * time.Second / 2
	limitBps := float64(t.Limits.MaxMbps) * 1e6 / 8
	finish := func(tr *Transfer, start time.Time) {
		d := time.Since(start)
		tr.MS = ms(d)
		if d > 0 {
			tr.Mbps = float64(tr.Bytes) * 8 / d.Seconds() / 1e6
			tr.CappedByLimit = float64(tr.Bytes)/d.Seconds() >= 0.85*limitBps
		}
		res.BytesTotal += tr.Bytes
	}

	// Single connection.
	single := &Transfer{Streams: 1}
	{
		tr := r.transport(policy, tlsConf, false)
		cctx, cancel := context.WithTimeout(ctx, phase)
		start := time.Now()
		n, stop, err := r.download(cctx, client(tr), u, 0, budget, res.Range.Supported, newBucket(t.Limits.MaxMbps))
		cancel()
		tr.CloseIdleConnections()
		single.Bytes, single.StoppedBy, single.Error = n, stop, errText(err)
		res.count(stop == "error")
		if wholeFile && n == budget {
			single.StoppedBy = "complete"
		}
		finish(single, start)
	}
	tp.Single = single
	if !res.Range.Supported {
		tp.Note += " The server does not support range requests for this file, so the parallel test was skipped."
		return
	}

	// Parallel connections, preferably on bytes the single test did not
	// fetch, so caches do not favour it.
	streams := t.Limits.Parallel
	per := budget / int64(streams)
	if per < 64<<10 {
		tp.Note += " The test file is too small for a parallel test."
		return
	}
	offset := single.Bytes
	par := &Transfer{Streams: streams}
	if res.Range.TotalBytes == nil || offset+per*int64(streams) > *res.Range.TotalBytes {
		offset = 0
		par.OverlapsSingle = true
	}
	b := newBucket(t.Limits.MaxMbps)
	cctx, cancel := context.WithTimeout(ctx, phase)
	defer cancel()
	var wg sync.WaitGroup
	var mu sync.Mutex
	stops := map[string]int{}
	start := time.Now()
	for i := 0; i < streams; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			tr := r.transport(policy, tlsConf, false)
			defer tr.CloseIdleConnections()
			n, stop, err := r.download(cctx, client(tr), u, offset+int64(i)*per, per, true, b)
			mu.Lock()
			defer mu.Unlock()
			par.Bytes += n
			stops[stop]++
			res.count(stop == "error")
			if err != nil && par.Error == "" {
				par.Error = errText(err)
			}
		}(i)
	}
	wg.Wait()
	for _, s := range []string{"error", "time_limit", "byte_limit", "complete"} {
		if stops[s] > 0 {
			par.StoppedBy = s
			break
		}
	}
	finish(par, start)
	tp.Parallel = par
}
