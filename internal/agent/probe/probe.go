// Package probe runs the remote checks a central Waywatch assigns to a probe
// agent. Every check is bounded: connection and request timeouts, response
// size caps, a bandwidth limiter for throughput tests, and concurrency
// limits (one heavy transfer at a time). Destinations go through the same
// dial-time address policy as the server's outbound requests: link-local
// (cloud metadata), multicast and unspecified addresses are always refused.
package probe

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

// Limits are the agent's own caps. They apply on top of whatever the
// server assigns, so the agent host owner keeps control.
type Limits struct {
	MaxConcurrent        int   // checks running at once
	MaxThroughputBytes   int64 // per throughput test
	MaxThroughputSeconds int
	MaxBPS               int64 // bandwidth cap, bits per second
	AllowLoopback        bool  // allow 127.0.0.0/8 and ::1 targets
	DenyPrivate          bool  // refuse RFC 1918 / ULA / CGNAT targets
	ExtraCAPEM           string
}

// DefaultLimits are used when the agent is not configured otherwise.
func DefaultLimits() Limits {
	return Limits{MaxConcurrent: 4, MaxThroughputBytes: agentproto.ProbeMaxThroughputBytes,
		MaxThroughputSeconds: agentproto.ProbeMaxThroughputSeconds, MaxBPS: agentproto.ProbeDefaultBandwidthBPS}
}

// Runner executes checks.
type Runner struct {
	lim    Limits
	policy security.DestPolicy
	dialer *net.Dialer
	client *http.Client
	roots  *x509.CertPool
	sem    chan struct{}
	heavy  chan struct{}
}

// NewRunner builds a runner with the given limits.
func NewRunner(lim Limits) (*Runner, error) {
	d := DefaultLimits()
	if lim.MaxConcurrent <= 0 {
		lim.MaxConcurrent = d.MaxConcurrent
	}
	if lim.MaxThroughputBytes <= 0 || lim.MaxThroughputBytes > d.MaxThroughputBytes {
		lim.MaxThroughputBytes = d.MaxThroughputBytes
	}
	if lim.MaxThroughputSeconds <= 0 || lim.MaxThroughputSeconds > d.MaxThroughputSeconds {
		lim.MaxThroughputSeconds = d.MaxThroughputSeconds
	}
	if lim.MaxBPS <= 0 || lim.MaxBPS > agentproto.ProbeMaxBandwidthBPS {
		lim.MaxBPS = d.MaxBPS
	}
	policy := security.DestPolicy{AllowPrivate: !lim.DenyPrivate, AllowLoopback: lim.AllowLoopback}
	client, err := security.NewHTTPClient(security.ClientOptions{Policy: policy, Timeout: 45 * time.Second,
		ExtraRootCAPEM: lim.ExtraCAPEM, MaxRedirects: 3})
	if err != nil {
		return nil, err
	}
	if tr, ok := client.Transport.(*http.Transport); ok {
		// Every check measures a fresh connection.
		tr.DisableKeepAlives = true
		tr.DisableCompression = true
	}
	roots, err := x509.SystemCertPool()
	if err != nil || roots == nil {
		roots = x509.NewCertPool()
	}
	if lim.ExtraCAPEM != "" && !roots.AppendCertsFromPEM([]byte(lim.ExtraCAPEM)) {
		return nil, errors.New("no valid certificates in the probe CA file")
	}
	return &Runner{lim: lim, policy: policy, dialer: security.NewDialer(policy), client: client, roots: roots,
		sem: make(chan struct{}, lim.MaxConcurrent), heavy: make(chan struct{}, 1)}, nil
}

func ms(d time.Duration) *float64 {
	v := float64(d.Microseconds()) / 1000
	return &v
}

func ptr[T any](v T) *T { return &v }

// Run executes one check and always returns a result.
func (r *Runner) Run(ctx context.Context, c agentproto.ProbeCheck) agentproto.ProbeResult {
	res := agentproto.ProbeResult{CheckID: c.ID}
	if err := agentproto.NormalizeCheck(&c); err != nil {
		res.TS = time.Now().UnixMilli()
		res.Error = "check rejected by agent: " + err.Error()
		return res
	}
	select {
	case r.sem <- struct{}{}:
		defer func() { <-r.sem }()
	case <-ctx.Done():
		res.TS = time.Now().UnixMilli()
		res.Error = "agent shutting down"
		return res
	}
	if c.Kind == agentproto.ProbeThroughput || c.Kind == agentproto.ProbeHTTPRange {
		select {
		case r.heavy <- struct{}{}:
			defer func() { <-r.heavy }()
		case <-ctx.Done():
			res.TS = time.Now().UnixMilli()
			res.Error = "agent shutting down"
			return res
		}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(c.TimeoutMS)*time.Millisecond)
	defer cancel()
	res.TS = time.Now().UnixMilli()
	var err error
	switch c.Kind {
	case agentproto.ProbeHTTP:
		err = r.http(ctx, c, &res)
	case agentproto.ProbeDNS:
		err = r.dns(ctx, c, &res)
	case agentproto.ProbeTCP:
		err = r.tcp(ctx, c, &res)
	case agentproto.ProbeLatency:
		err = r.latency(ctx, c, &res)
	case agentproto.ProbeTLS:
		err = r.tls(ctx, c, &res)
	case agentproto.ProbeHTTPRange:
		err = r.httpRange(ctx, c, &res)
	case agentproto.ProbeThroughput:
		err = r.throughput(ctx, c, &res)
	}
	if err != nil {
		res.OK = false
		res.Error = cleanErr(err)
	}
	return res
}

func cleanErr(err error) string {
	s := err.Error()
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(s, "context deadline exceeded") || strings.Contains(s, "Client.Timeout") {
		s = "timed out"
	}
	if len(s) > agentproto.MaxErrorLen {
		s = s[:agentproto.MaxErrorLen]
	}
	return s
}

type traced struct {
	start, firstByte time.Time
	remote           string
}

func (t *traced) attach(req *http.Request) *http.Request {
	tr := &httptrace.ClientTrace{
		GotConn:              func(i httptrace.GotConnInfo) { t.remote = i.Conn.RemoteAddr().String() },
		GotFirstResponseByte: func() { t.firstByte = time.Now() },
	}
	t.start = time.Now()
	return req.WithContext(httptrace.WithClientTrace(req.Context(), tr))
}

func (t *traced) ttfb() *float64 {
	if t.firstByte.IsZero() {
		return nil
	}
	return ms(t.firstByte.Sub(t.start))
}

func (r *Runner) http(ctx context.Context, c agentproto.ProbeCheck, res *agentproto.ProbeResult) error {
	req, err := http.NewRequestWithContext(ctx, c.Config.Method, c.Target, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Waywatch-Probe")
	var t traced
	resp, err := r.client.Do(t.attach(req))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	res.LatencyMS = t.ttfb()
	res.Detail.TTFBMS = res.LatencyMS
	res.Detail.StatusCode = resp.StatusCode
	res.Detail.RemoteAddr = t.remote
	body, _ := io.ReadAll(io.LimitReader(resp.Body, agentproto.ProbeMaxBodyBytes))
	okStatus := resp.StatusCode >= 200 && resp.StatusCode < 400
	if len(c.Config.ExpectStatus) > 0 {
		okStatus = slices.Contains(c.Config.ExpectStatus, resp.StatusCode)
	}
	if !okStatus {
		return fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	if c.Config.ExpectContains != "" && !bytes.Contains(body, []byte(c.Config.ExpectContains)) {
		return errors.New("expected text not found in the first 64 KiB of the response")
	}
	res.OK = true
	return nil
}

func (r *Runner) dns(ctx context.Context, c agentproto.ProbeCheck, res *agentproto.ProbeResult) error {
	resolver := net.DefaultResolver
	if c.Config.Resolver != "" {
		server := c.Config.Resolver
		resolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return r.dialer.DialContext(ctx, network, server)
		}}
	}
	network := map[string]string{"A": "ip4", "AAAA": "ip6", "ANY": "ip"}[c.Config.RecordType]
	start := time.Now()
	addrs, err := resolver.LookupNetIP(ctx, network, c.Target)
	res.LatencyMS = ms(time.Since(start))
	if err != nil {
		return err
	}
	res.Detail.Addresses = make([]string, 0, len(addrs))
	for _, a := range addrs {
		res.Detail.Addresses = append(res.Detail.Addresses, a.Unmap().String())
	}
	if len(addrs) == 0 {
		return errors.New("no addresses in the answer")
	}
	if c.Config.Expect != "" && !slices.Contains(res.Detail.Addresses, c.Config.Expect) {
		return fmt.Errorf("answer does not contain %s", c.Config.Expect)
	}
	res.OK = true
	return nil
}

func (r *Runner) connect(ctx context.Context, target string) (time.Duration, string, error) {
	start := time.Now()
	conn, err := r.dialer.DialContext(ctx, "tcp", target)
	d := time.Since(start)
	if err != nil {
		return d, "", err
	}
	remote := conn.RemoteAddr().String()
	conn.Close()
	return d, remote, nil
}

func (r *Runner) tcp(ctx context.Context, c agentproto.ProbeCheck, res *agentproto.ProbeResult) error {
	d, remote, err := r.connect(ctx, c.Target)
	if err != nil {
		return err
	}
	res.LatencyMS = ms(d)
	res.Detail.RemoteAddr = remote
	res.OK = true
	return nil
}

func (r *Runner) latency(ctx context.Context, c agentproto.ProbeCheck, res *agentproto.ProbeResult) error {
	var samples []float64
	var lastErr error
	for i := range c.Config.Count {
		if i > 0 {
			select {
			case <-time.After(200 * time.Millisecond):
			case <-ctx.Done():
				lastErr = ctx.Err()
			}
		}
		if ctx.Err() != nil {
			res.Detail.Lost += c.Config.Count - i
			break
		}
		d, remote, err := r.connect(ctx, c.Target)
		res.Detail.Sent++
		if err != nil {
			res.Detail.Lost++
			lastErr = err
			continue
		}
		res.Detail.RemoteAddr = remote
		samples = append(samples, *ms(d))
	}
	if len(samples) > 0 {
		minV, maxV, sum := math.Inf(1), math.Inf(-1), 0.0
		for _, s := range samples {
			minV, maxV, sum = math.Min(minV, s), math.Max(maxV, s), sum+s
		}
		res.LatencyMS = ptr(sum / float64(len(samples)))
		res.Detail.MinMS, res.Detail.MaxMS = ptr(minV), ptr(maxV)
		if len(samples) > 1 {
			var j float64
			for i := 1; i < len(samples); i++ {
				j += math.Abs(samples[i] - samples[i-1])
			}
			res.Detail.JitterMS = ptr(j / float64(len(samples)-1))
		}
	}
	if res.Detail.Lost > 0 {
		if lastErr == nil {
			lastErr = errors.New("connection failed")
		}
		return fmt.Errorf("%d of %d connections failed: %w", res.Detail.Lost, c.Config.Count, lastErr)
	}
	res.OK = true
	return nil
}

func (r *Runner) tls(ctx context.Context, c agentproto.ProbeCheck, res *agentproto.ProbeResult) error {
	host, _, _ := net.SplitHostPort(c.Target)
	serverName := c.Config.ServerName
	if serverName == "" {
		serverName = host
	}
	start := time.Now()
	raw, err := r.dialer.DialContext(ctx, "tcp", c.Target)
	if err != nil {
		return err
	}
	defer raw.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = raw.SetDeadline(dl)
	}
	var verifyErr error
	conf := &tls.Config{
		ServerName: serverName,
		// The chain is verified below so the certificate can be reported even
		// when verification fails; a failed verification fails the check.
		InsecureSkipVerify: true, //nolint:gosec // verified in VerifyConnection
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				verifyErr = errors.New("server sent no certificate")
				return nil
			}
			inter := x509.NewCertPool()
			for _, ic := range cs.PeerCertificates[1:] {
				inter.AddCert(ic)
			}
			_, verifyErr = cs.PeerCertificates[0].Verify(x509.VerifyOptions{DNSName: serverName, Roots: r.roots, Intermediates: inter})
			return nil
		},
	}
	tc := tls.Client(raw, conf)
	if err := tc.HandshakeContext(ctx); err != nil {
		return err
	}
	res.LatencyMS = ms(time.Since(start))
	st := tc.ConnectionState()
	res.Detail.TLSVersion = tls.VersionName(st.Version)
	res.Detail.RemoteAddr = raw.RemoteAddr().String()
	if len(st.PeerCertificates) == 0 {
		return errors.New("server sent no certificate")
	}
	leaf := st.PeerCertificates[0]
	res.Detail.CertSubject = leaf.Subject.String()
	res.Detail.CertIssuer = leaf.Issuer.String()
	res.Detail.CertNotAfter = leaf.NotAfter.UnixMilli()
	res.Detail.CertDaysLeft = ptr(math.Floor(time.Until(leaf.NotAfter).Hours()/24*10) / 10)
	if len(leaf.DNSNames) > 10 {
		res.Detail.CertDNSNames = leaf.DNSNames[:10]
	} else {
		res.Detail.CertDNSNames = leaf.DNSNames
	}
	res.Detail.CertVerified = ptr(verifyErr == nil)
	if verifyErr != nil {
		return fmt.Errorf("certificate not trusted: %w", verifyErr)
	}
	if days := *res.Detail.CertDaysLeft; days < float64(c.Config.MinDays) {
		return fmt.Errorf("certificate expires in %.1f days (minimum %d)", days, c.Config.MinDays)
	}
	res.OK = true
	return nil
}

var contentRange = regexp.MustCompile(`^bytes (\d+)-(\d+)/(\d+|\*)$`)

func (r *Runner) httpRange(ctx context.Context, c agentproto.ProbeCheck, res *agentproto.ProbeResult) error {
	n := c.Config.RangeBytes
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Target, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Waywatch-Probe")
	req.Header.Set("Range", "bytes=0-"+strconv.FormatInt(n-1, 10))
	var t traced
	resp, err := r.client.Do(t.attach(req))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	res.LatencyMS = t.ttfb()
	res.Detail.TTFBMS = res.LatencyMS
	res.Detail.StatusCode = resp.StatusCode
	res.Detail.RemoteAddr = t.remote
	res.Detail.ContentRange = resp.Header.Get("Content-Range")
	if resp.StatusCode != http.StatusPartialContent {
		return fmt.Errorf("expected 206 Partial Content, got %d (range requests not honoured)", resp.StatusCode)
	}
	bodyStart := time.Now()
	got, err := io.Copy(io.Discard, io.LimitReader(resp.Body, n+1))
	secs := time.Since(bodyStart).Seconds()
	res.Detail.Bytes = ptr(got)
	if secs > 0 {
		res.Detail.Seconds = ptr(secs)
		res.Detail.ThroughputBPS = ptr(float64(got) * 8 / secs)
	}
	if err != nil {
		return err
	}
	m := contentRange.FindStringSubmatch(res.Detail.ContentRange)
	if m == nil {
		return errors.New("missing or malformed Content-Range header")
	}
	first, _ := strconv.ParseInt(m[1], 10, 64)
	last, _ := strconv.ParseInt(m[2], 10, 64)
	if first != 0 || last < first || last >= n {
		return fmt.Errorf("server returned a different range: %s", res.Detail.ContentRange)
	}
	if want := last - first + 1; got != want {
		return fmt.Errorf("received %d bytes, Content-Range announced %d", got, want)
	}
	res.OK = true
	return nil
}

func (r *Runner) throughput(ctx context.Context, c agentproto.ProbeCheck, res *agentproto.ProbeResult) error {
	maxBytes := min(c.Config.MaxBytes, r.lim.MaxThroughputBytes)
	maxDur := time.Duration(min(c.Config.MaxSeconds, r.lim.MaxThroughputSeconds)) * time.Second
	bps := min(c.Config.MaxBPS, r.lim.MaxBPS)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Target, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Waywatch-Probe")
	var t traced
	resp, err := r.client.Do(t.attach(req))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	res.Detail.TTFBMS = t.ttfb()
	res.LatencyMS = res.Detail.TTFBMS
	res.Detail.StatusCode = resp.StatusCode
	res.Detail.RemoteAddr = t.remote
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	got, secs, stopped, err := limitedRead(ctx, resp.Body, maxBytes, maxDur, bps)
	res.Detail.Bytes = ptr(got)
	res.Detail.StoppedBy = stopped
	if secs > 0 {
		res.Detail.Seconds = ptr(secs)
		res.Detail.ThroughputBPS = ptr(float64(got) * 8 / secs)
	}
	if err != nil {
		return err
	}
	if got == 0 {
		return errors.New("no data received")
	}
	res.OK = true
	return nil
}

// limitedRead reads at most maxBytes for at most maxDur, never faster than
// bps bits per second. stoppedBy is "bytes", "time" or "eof".
func limitedRead(ctx context.Context, body io.Reader, maxBytes int64, maxDur time.Duration, bps int64) (int64, float64, string, error) {
	buf := make([]byte, 32<<10)
	start := time.Now()
	deadline := start.Add(maxDur)
	bytesPerSec := float64(bps) / 8
	var got int64
	for {
		if got >= maxBytes {
			return got, time.Since(start).Seconds(), "bytes", nil
		}
		if !time.Now().Before(deadline) {
			return got, time.Since(start).Seconds(), "time", nil
		}
		want := min(int64(len(buf)), maxBytes-got)
		n, err := body.Read(buf[:want])
		got += int64(n)
		if err == io.EOF {
			return got, time.Since(start).Seconds(), "eof", nil
		}
		if err != nil {
			if ctx.Err() != nil && got > 0 {
				return got, time.Since(start).Seconds(), "time", nil
			}
			return got, time.Since(start).Seconds(), "", err
		}
		// Pace to the bandwidth cap.
		if bytesPerSec > 0 {
			ahead := time.Duration(float64(got)/bytesPerSec*float64(time.Second)) - time.Since(start)
			if ahead > 0 {
				ahead = min(ahead, time.Until(deadline))
				select {
				case <-time.After(ahead):
				case <-ctx.Done():
					return got, time.Since(start).Seconds(), "time", nil
				}
			}
		}
	}
}

// CheckAddress reports whether the runner's policy allows ip (used by tests
// and diagnostics).
func (r *Runner) CheckAddress(ip netip.Addr) error { return r.policy.Check(ip) }
