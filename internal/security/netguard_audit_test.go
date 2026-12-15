package security

import (
	"errors"
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

// IPv6 translation addresses carry an IPv4 address that a NAT64 gateway or a
// 6to4 relay turns into IPv4 traffic; the embedded address must not bypass
// the policy (security audit finding: metadata reachable through NAT64).
func TestDestPolicyEmbeddedIPv4(t *testing.T) {
	lan := DestPolicy{AllowPrivate: true, AllowLoopback: true}
	public := DestPolicy{}
	cases := []struct {
		ip           string
		lanOK, pubOK bool
	}{
		{"64:ff9b::a9fe:a9fe", false, false},     // NAT64 → 169.254.169.254
		{"64:ff9b::7f00:1", true, false},         // NAT64 → 127.0.0.1
		{"64:ff9b::c0a8:10a", true, false},       // NAT64 → 192.168.1.10
		{"64:ff9b::808:808", true, true},         // NAT64 → 8.8.8.8
		{"64:ff9b:1::c0a8:10a", true, false},     // local-use NAT64: private as a whole
		{"2002:a9fe:a9fe::1", false, false},      // 6to4 → 169.254.169.254
		{"2002:c0a8:10a::1", true, false},        // 6to4 → 192.168.1.10
		{"2002:808:808::1", true, true},          // 6to4 → 8.8.8.8
		{"::a9fe:a9fe", false, false},            // IPv4-compatible → 169.254.169.254
		{"::7f00:1", true, false},                // IPv4-compatible → 127.0.0.1
		{"::ffff:169.254.169.254", false, false}, // IPv4-mapped
		{"::ffff:10.0.0.1", true, false},
		{"0.0.0.0", false, false},
		{"0.1.2.3", false, false}, // "this network"
		{"255.255.255.255", false, false},
		{"fec0::1", true, false}, // deprecated site-local
		{"::1", true, false},
		{"::", false, false},
		{"2606:4700:4700::1111", true, true},
	}
	for _, c := range cases {
		ip := netip.MustParseAddr(c.ip)
		if err := lan.Check(ip); (err == nil) != c.lanOK {
			t.Errorf("lan %s: err=%v, want ok=%v", c.ip, err, c.lanOK)
		} else if err != nil && !errors.Is(err, ErrDestinationBlocked) {
			t.Errorf("lan %s: error %v is not ErrDestinationBlocked", c.ip, err)
		}
		if err := public.Check(ip); (err == nil) != c.pubOK {
			t.Errorf("public %s: err=%v, want ok=%v", c.ip, err, c.pubOK)
		}
	}
}

// FuzzDestPolicy checks that no address form reaches link-local, loopback
// or private IPv4 destinations through the public policy, whatever its
// IPv6 encoding.
func FuzzDestPolicy(f *testing.F) {
	for _, s := range []string{"169.254.169.254", "64:ff9b::a9fe:a9fe", "2002:a9fe:a9fe::", "::ffff:127.0.0.1", "::7f00:1", "8.8.8.8", "fe80::1%eth0"} {
		f.Add(s)
	}
	public := DestPolicy{}
	f.Fuzz(func(t *testing.T, s string) {
		ip, err := netip.ParseAddr(s)
		if err != nil {
			return
		}
		if public.Check(ip) != nil {
			return
		}
		u := ip.Unmap()
		if v4, ok := embeddedIPv4(u); ok {
			u = v4
		}
		if u.IsLoopback() || u.IsLinkLocalUnicast() || u.IsPrivate() || u.IsUnspecified() || u.IsMulticast() || cgnat.Contains(u) {
			t.Fatalf("public policy accepted %s (%s)", s, u)
		}
	})
}

// FuzzValidateServerURL checks that every accepted URL is absolute http(s)
// without credentials, query or fragment, and that validation is idempotent.
func FuzzValidateServerURL(f *testing.F) {
	for _, s := range []string{"http://192.168.1.5:8096", "https://media.example.com/jellyfin/", "javascript:alert(1)",
		"http://user:pw@host", "http://host/?a=1", "http://[::1]:8096", "file:///etc/passwd", "http://host#x", "//host"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		out, err := ValidateServerURL(raw)
		if err != nil {
			return
		}
		u, perr := url.Parse(out)
		if perr != nil {
			t.Fatalf("accepted %q but the result %q does not parse: %v", raw, out, perr)
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			t.Fatalf("accepted scheme %q from %q", u.Scheme, raw)
		}
		if u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Hostname() == "" {
			t.Fatalf("accepted %q -> %q with credentials, query, fragment or no host", raw, out)
		}
		if strings.HasSuffix(u.Path, "/") {
			t.Fatalf("trailing slash kept: %q", out)
		}
		again, err := ValidateServerURL(out)
		if err != nil || again != out {
			t.Fatalf("not idempotent: %q -> %q -> %q (%v)", raw, out, again, err)
		}
	})
}
