package security

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"syscall"
	"time"
)

// DestPolicy decides which destination IP addresses an outbound client may
// connect to. The check runs on the resolved address at dial time (inside
// net.Dialer.Control), so DNS rebinding cannot bypass it.
type DestPolicy struct {
	// AllowPrivate permits RFC 1918, ULA (fc00::/7) and CGNAT (100.64/10)
	// addresses. Media servers on a LAN need this; it is only enabled for
	// destinations an administrator configured.
	AllowPrivate bool
	// AllowLoopback permits 127.0.0.0/8 and ::1.
	AllowLoopback bool
}

// ErrDestinationBlocked is returned when the policy rejects an address.
var ErrDestinationBlocked = errors.New("destination address is not allowed")

var (
	cgnat       = netip.MustParsePrefix("100.64.0.0/10")
	thisNetwork = netip.MustParsePrefix("0.0.0.0/8") // "this host"; 0.0.0.0 reaches the local machine on Linux
	broadcast   = netip.MustParseAddr("255.255.255.255")
	// IPv6 ranges that carry an IPv4 address. A gateway (NAT64) or relay
	// (6to4) turns them into IPv4 traffic, so the embedded address must pass
	// the policy too: 64:ff9b::a9fe:a9fe is 169.254.169.254 on an IPv6-only
	// network with NAT64.
	nat64      = netip.MustParsePrefix("64:ff9b::/96")   // RFC 6052 well-known prefix
	nat64Local = netip.MustParsePrefix("64:ff9b:1::/48") // RFC 8215 local-use prefix
	sixToFour  = netip.MustParsePrefix("2002::/16")      // RFC 3056
	v4Compat   = netip.MustParsePrefix("::/96")          // deprecated IPv4-compatible addresses
	siteLocal  = netip.MustParsePrefix("fec0::/10")      // deprecated site-local, treated as private
)

// embeddedIPv4 returns the IPv4 address carried by a NAT64, 6to4 or
// IPv4-compatible IPv6 address.
func embeddedIPv4(ip netip.Addr) (netip.Addr, bool) {
	if !ip.Is6() {
		return netip.Addr{}, false
	}
	b := ip.As16()
	switch {
	case nat64.Contains(ip), v4Compat.Contains(ip) && !ip.IsUnspecified() && !ip.IsLoopback():
		return netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]}), true
	case sixToFour.Contains(ip):
		return netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]}), true
	}
	return netip.Addr{}, false
}

// Check validates one IP address against the policy. Link-local (which
// includes cloud metadata services such as 169.254.169.254), multicast,
// broadcast and unspecified addresses are always refused, including when
// they are embedded in an IPv6 translation address.
func (p DestPolicy) Check(ip netip.Addr) error {
	ip = ip.Unmap()
	if v4, ok := embeddedIPv4(ip); ok {
		if err := p.Check(v4); err != nil {
			return fmt.Errorf("%w (embedded in %s)", err, ip)
		}
	}
	switch {
	case !ip.IsValid(), ip.IsUnspecified(), ip.IsMulticast(), ip.IsLinkLocalUnicast(),
		ip.IsLinkLocalMulticast(), ip.IsInterfaceLocalMulticast(), thisNetwork.Contains(ip), ip == broadcast:
		return fmt.Errorf("%w: %s", ErrDestinationBlocked, ip)
	case ip.IsLoopback():
		if !p.AllowLoopback {
			return fmt.Errorf("%w: loopback %s", ErrDestinationBlocked, ip)
		}
	case ip.IsPrivate(), cgnat.Contains(ip), siteLocal.Contains(ip), nat64Local.Contains(ip):
		// The local-use NAT64 prefix maps to addresses chosen by the
		// network operator, so it is treated as private as a whole.
		if !p.AllowPrivate {
			return fmt.Errorf("%w: private %s", ErrDestinationBlocked, ip)
		}
	}
	return nil
}

// NewDialer returns a dialer that checks every resolved destination address
// against p at connect time. Use it for non-HTTP outbound connections (SMTP,
// TLS certificate checks) so they follow the same policy as HTTP clients.
func NewDialer(p DestPolicy) *net.Dialer {
	return &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(network, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip, err := netip.ParseAddr(host)
			if err != nil {
				return fmt.Errorf("%w: unparseable address %q", ErrDestinationBlocked, host)
			}
			return p.Check(ip)
		},
	}
}

// ClientOptions configures NewHTTPClient.
type ClientOptions struct {
	Policy         DestPolicy
	Timeout        time.Duration // whole-request timeout; 0 means 30s
	SkipTLSVerify  bool          // only ever set by an explicit administrator choice
	ExtraRootCAPEM string        // additional trusted CA certificates (PEM)
	// MaxRedirects limits redirects; redirects must stay on the same host.
	MaxRedirects int
}

// NewHTTPClient returns an http.Client that enforces the destination policy on
// every connection, keeps redirects on the original host, and bounds time.
func NewHTTPClient(o ClientOptions) (*http.Client, error) {
	if o.Timeout == 0 {
		o.Timeout = 30 * time.Second
	}
	dialer := NewDialer(o.Policy)
	tlsConf := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: o.SkipTLSVerify} //nolint:gosec // opt-in per server
	if o.ExtraRootCAPEM != "" {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM([]byte(o.ExtraRootCAPEM)) {
			return nil, errors.New("no valid certificates found in the trusted CA PEM")
		}
		tlsConf.RootCAs = pool
	}
	tr := &http.Transport{
		Proxy:                 nil, // never route provider traffic through ambient proxies implicitly
		DialContext:           dialer.DialContext,
		TLSClientConfig:       tlsConf,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	maxRedirects := o.MaxRedirects
	return &http.Client{
		Transport: tr,
		Timeout:   o.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return fmt.Errorf("stopped after %d redirects", maxRedirects)
			}
			if req.URL.Hostname() != via[0].URL.Hostname() {
				return fmt.Errorf("refusing redirect to a different host (%s)", req.URL.Host)
			}
			if via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
				return errors.New("refusing redirect from https to http")
			}
			return nil
		},
	}, nil
}

// ValidateServerURL checks that a configured media server URL is an absolute
// http(s) URL without credentials, query or fragment, and normalizes it
// (no trailing slash).
func ValidateServerURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("URL must start with http:// or https://")
	}
	if u.Host == "" || u.Hostname() == "" {
		return "", errors.New("URL must include a host")
	}
	if u.User != nil {
		return "", errors.New("URL must not contain a username or password; use the API key field")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("URL must not contain a query string or fragment")
	}
	u.Path = trimRightSlash(u.Path)
	u.RawPath = ""
	return u.String(), nil
}

func trimRightSlash(s string) string {
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	return s
}

// LookupCheck resolves host and checks every address against the policy.
// Used to give early, friendly errors; the dial-time check is authoritative.
func LookupCheck(ctx context.Context, host string, p DestPolicy) error {
	if ip, err := netip.ParseAddr(host); err == nil {
		return p.Check(ip)
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return fmt.Errorf("DNS lookup for %s failed: %w", host, err)
	}
	for _, a := range addrs {
		if err := p.Check(a); err != nil {
			return err
		}
	}
	return nil
}
