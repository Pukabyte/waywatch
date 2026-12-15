package agentproto

import (
	"strings"
	"testing"
)

func TestNormalizeCheckDefaultsAndLimits(t *testing.T) {
	c := ProbeCheck{Kind: ProbeThroughput, Target: "https://cdn.example.com/test.bin"}
	if err := NormalizeCheck(&c); err != nil {
		t.Fatal(err)
	}
	if c.IntervalSeconds != ProbeThroughputMinInterval || c.Config.MaxBytes != ProbeDefaultThroughputBytes ||
		c.Config.MaxBPS != ProbeDefaultBandwidthBPS || c.TimeoutMS < c.Config.MaxSeconds*1000 {
		t.Fatalf("defaults: %+v", c)
	}
	// Normalizing again (as the agent does) must not change or reject it.
	before := c
	if err := NormalizeCheck(&c); err != nil || c.TimeoutMS != before.TimeoutMS {
		t.Fatalf("not idempotent: %v %+v", err, c)
	}
	for _, bad := range []ProbeCheck{
		{Kind: ProbeThroughput, Target: "https://x.example/f", IntervalSeconds: 60},
		{Kind: ProbeThroughput, Target: "https://x.example/f", Config: ProbeConfig{MaxBytes: 1 << 40}},
		{Kind: ProbeThroughput, Target: "https://x.example/f", Config: ProbeConfig{MaxBPS: 10_000_000_000}},
		{Kind: ProbeThroughput, Target: "https://x.example/f", Config: ProbeConfig{MaxSeconds: 3600}},
		{Kind: ProbeHTTPRange, Target: "https://x.example/f", Config: ProbeConfig{RangeBytes: 1 << 30}},
		{Kind: ProbeHTTP, Target: "ftp://x.example/"},
		{Kind: ProbeHTTP, Target: "https://user:pw@x.example/"},
		{Kind: ProbeHTTP, Target: "https://x.example/", Config: ProbeConfig{Method: "POST"}},
		{Kind: ProbeHTTP, Target: "https://x.example/", IntervalSeconds: 5},
		{Kind: ProbeTCP, Target: "x.example"},
		{Kind: ProbeDNS, Target: "bad host"},
		{Kind: ProbeDNS, Target: "x.example", Config: ProbeConfig{Resolver: "dns.example:53"}},
		{Kind: ProbeLatency, Target: "x.example:80", Config: ProbeConfig{Count: 50}},
		{Kind: "route", Target: "x.example"},
	} {
		if err := NormalizeCheck(&bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestValidateTarget(t *testing.T) {
	for kind, cases := range map[string][][2]string{
		ProbeTLS:  {{"Media.Example.com", "media.example.com:443"}, {"10.0.0.5:8920", "10.0.0.5:8920"}, {"[::1]:443", "[::1]:443"}},
		ProbeTCP:  {{"media.example.com:8096", "media.example.com:8096"}},
		ProbeDNS:  {{"Media.Example.com.", "media.example.com"}},
		ProbeHTTP: {{" https://media.example.com/health ", "https://media.example.com/health"}},
	} {
		for _, c := range cases {
			got, err := ValidateTarget(kind, c[0])
			if err != nil || got != c[1] {
				t.Errorf("%s %q -> %q, %v (want %q)", kind, c[0], got, err, c[1])
			}
		}
	}
	if _, err := ValidateTarget(ProbeHTTP, "https://x.example/#frag"); err == nil || !strings.Contains(err.Error(), "fragment") {
		t.Error("fragment accepted")
	}
}

func TestMetricNames(t *testing.T) {
	for _, m := range Catalog {
		if !ValidMetricName(m.Name) || !KnownMetric(m.Name) {
			t.Errorf("bad catalog name %q", m.Name)
		}
	}
	if KnownMetric("cpu.made_up") {
		t.Error("unknown metric accepted")
	}
}
