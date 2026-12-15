package agentproto

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// NormalizeCheck validates a probe check, fills defaults and enforces the
// hard limits. Both the server (on create/update) and the agent (on every
// assignment it receives) call it, so a modified server cannot push an
// unbounded test to an agent.
func NormalizeCheck(c *ProbeCheck) error {
	if !slices.Contains(ProbeKinds, c.Kind) {
		return fmt.Errorf("unknown probe kind %q", c.Kind)
	}
	target, err := ValidateTarget(c.Kind, c.Target)
	if err != nil {
		return err
	}
	c.Target = target

	minInterval := ProbeMinInterval
	switch c.Kind {
	case ProbeThroughput:
		minInterval = ProbeThroughputMinInterval
	case ProbeHTTPRange:
		minInterval = ProbeRangeMinInterval
	}
	if c.IntervalSeconds == 0 {
		c.IntervalSeconds = max(60, minInterval)
	}
	if c.IntervalSeconds < minInterval || c.IntervalSeconds > ProbeMaxInterval {
		return fmt.Errorf("interval for %s checks must be between %d and %d seconds", c.Kind, minInterval, ProbeMaxInterval)
	}
	if c.TimeoutMS == 0 {
		c.TimeoutMS = 10000
	}
	maxTimeout := ProbeMaxTimeoutMS
	if c.Kind == ProbeThroughput {
		maxTimeout = ProbeMaxThroughputSeconds*1000 + 5000
	}
	if c.TimeoutMS < 500 || c.TimeoutMS > maxTimeout {
		return fmt.Errorf("timeout must be between 500 and %d ms", maxTimeout)
	}

	cfg := &c.Config
	clean := ProbeConfig{}
	switch c.Kind {
	case ProbeHTTP:
		clean.Method = strings.ToUpper(strings.TrimSpace(cfg.Method))
		if clean.Method == "" {
			clean.Method = "GET"
		}
		if clean.Method != "GET" && clean.Method != "HEAD" {
			return errors.New("HTTP method must be GET or HEAD")
		}
		if len(cfg.ExpectStatus) > 10 {
			return errors.New("at most 10 expected status codes")
		}
		for _, s := range cfg.ExpectStatus {
			if s < 100 || s > 599 {
				return fmt.Errorf("invalid expected status %d", s)
			}
		}
		clean.ExpectStatus = cfg.ExpectStatus
		if len(cfg.ExpectContains) > 200 {
			return errors.New("expected text must be at most 200 characters")
		}
		if cfg.ExpectContains != "" && clean.Method == "HEAD" {
			return errors.New("expected text needs the GET method")
		}
		clean.ExpectContains = cfg.ExpectContains
	case ProbeDNS:
		clean.RecordType = strings.ToUpper(strings.TrimSpace(cfg.RecordType))
		if clean.RecordType == "" {
			clean.RecordType = "ANY"
		}
		if clean.RecordType != "A" && clean.RecordType != "AAAA" && clean.RecordType != "ANY" {
			return errors.New("DNS record type must be A, AAAA or ANY (addresses of either family)")
		}
		if r := strings.TrimSpace(cfg.Resolver); r != "" {
			hp, err := hostPort(r, "53")
			if err != nil {
				return fmt.Errorf("resolver: %w", err)
			}
			host, _, _ := net.SplitHostPort(hp)
			if _, err := netip.ParseAddr(host); err != nil {
				return errors.New("resolver must be an IP address, optionally with :port")
			}
			clean.Resolver = hp
		}
		if e := strings.TrimSpace(cfg.Expect); e != "" {
			a, err := netip.ParseAddr(e)
			if err != nil {
				return errors.New("expected DNS answer must be an IP address")
			}
			clean.Expect = a.String()
		}
	case ProbeLatency:
		clean.Count = cfg.Count
		if clean.Count == 0 {
			clean.Count = 5
		}
		if clean.Count < 1 || clean.Count > ProbeMaxLatencyCount {
			return fmt.Errorf("latency count must be between 1 and %d", ProbeMaxLatencyCount)
		}
	case ProbeTLS:
		clean.ServerName = strings.TrimSpace(cfg.ServerName)
		if len(clean.ServerName) > 253 {
			return errors.New("server name too long")
		}
		clean.MinDays = cfg.MinDays
		if clean.MinDays == 0 {
			clean.MinDays = 14
		}
		if clean.MinDays < 0 || clean.MinDays > 365 {
			return errors.New("minimum days must be between 0 and 365")
		}
	case ProbeHTTPRange:
		clean.RangeBytes = cfg.RangeBytes
		if clean.RangeBytes == 0 {
			clean.RangeBytes = ProbeDefaultRangeBytes
		}
		if clean.RangeBytes < 1 || clean.RangeBytes > ProbeMaxRangeBytes {
			return fmt.Errorf("range size must be between 1 byte and %d bytes", ProbeMaxRangeBytes)
		}
	case ProbeThroughput:
		clean.MaxBytes, clean.MaxSeconds, clean.MaxBPS = cfg.MaxBytes, cfg.MaxSeconds, cfg.MaxBPS
		if clean.MaxBytes == 0 {
			clean.MaxBytes = ProbeDefaultThroughputBytes
		}
		if clean.MaxSeconds == 0 {
			clean.MaxSeconds = ProbeDefaultThroughputSecs
		}
		if clean.MaxBPS == 0 {
			clean.MaxBPS = ProbeDefaultBandwidthBPS
		}
		if clean.MaxBytes < 1<<20 || clean.MaxBytes > ProbeMaxThroughputBytes {
			return fmt.Errorf("throughput byte cap must be between 1 MiB and %d MiB", ProbeMaxThroughputBytes>>20)
		}
		if clean.MaxSeconds < 1 || clean.MaxSeconds > ProbeMaxThroughputSeconds {
			return fmt.Errorf("throughput time cap must be between 1 and %d seconds", ProbeMaxThroughputSeconds)
		}
		if clean.MaxBPS < 1000000 || clean.MaxBPS > ProbeMaxBandwidthBPS {
			return fmt.Errorf("bandwidth cap must be between 1 Mbit/s and %d Mbit/s", ProbeMaxBandwidthBPS/1000000)
		}
		// The whole test must fit in the request timeout.
		if c.TimeoutMS < clean.MaxSeconds*1000+5000 {
			c.TimeoutMS = clean.MaxSeconds*1000 + 5000
		}
	}
	c.Config = clean
	return nil
}

// ValidateTarget checks a target for kind and returns it normalized.
func ValidateTarget(kind, target string) (string, error) {
	t := strings.TrimSpace(target)
	if t == "" {
		return "", errors.New("target is required")
	}
	if len(t) > 2048 {
		return "", errors.New("target is too long")
	}
	switch kind {
	case ProbeHTTP, ProbeHTTPRange, ProbeThroughput:
		u, err := url.Parse(t)
		if err != nil {
			return "", fmt.Errorf("invalid URL: %w", err)
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return "", errors.New("URL must start with http:// or https://")
		}
		if u.Hostname() == "" {
			return "", errors.New("URL must include a host")
		}
		if u.User != nil {
			return "", errors.New("URL must not contain a username or password")
		}
		if u.Fragment != "" {
			return "", errors.New("URL must not contain a fragment")
		}
		if p := u.Port(); p != "" {
			if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
				return "", errors.New("invalid port")
			}
		}
		return u.String(), nil
	case ProbeDNS:
		h := strings.TrimSuffix(strings.ToLower(t), ".")
		if !validHostname(h) {
			return "", errors.New("target must be a host name such as media.example.com")
		}
		return h, nil
	case ProbeTCP, ProbeLatency, ProbeTLS:
		def := ""
		if kind == ProbeTLS {
			def = "443"
		}
		return hostPort(t, def)
	}
	return "", fmt.Errorf("unknown probe kind %q", kind)
}

// hostPort parses "host:port" (or "host" when def is set).
func hostPort(s, def string) (string, error) {
	host, port, err := net.SplitHostPort(s)
	if err != nil {
		if def == "" {
			return "", errors.New("target must be host:port, e.g. media.example.com:8096")
		}
		host, port = strings.Trim(s, "[]"), def
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", errors.New("port must be between 1 and 65535")
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return net.JoinHostPort(a.String(), port), nil
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if !validHostname(host) {
		return "", fmt.Errorf("invalid host %q", host)
	}
	return net.JoinHostPort(host, port), nil
}

func validHostname(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	for _, label := range strings.Split(h, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
				return false
			}
		}
	}
	return true
}
