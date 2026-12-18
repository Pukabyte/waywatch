package diagnostics

import (
	"testing"
	"time"
)

// run builds a run with a CDN endpoint (id 1) and an origin (id 2); nil
// values are unmeasured, failed marks the CDN test as failed.
func run(ts int64, cdn, origin *float64, failed bool) Run {
	return Run{TS: ts, Points: []RunPoint{
		{EndpointID: 1, Label: "CDN", Kind: "cdn", OK: !failed, SingleMbps: cdn, TTFBMS: cdn},
		{EndpointID: 2, Label: "Origin", Kind: "origin", OK: origin != nil, SingleMbps: origin, TTFBMS: origin},
	}}
}

func TestCriteriaValidate(t *testing.T) {
	for _, c := range []Criteria{
		{},                                  // neither limit nor percentage
		{Metric: "latency", Limit: 10},      // unknown metric
		{Limit: -1},                         // negative
		{SlowerPercent: 2000},               // too large
		{Limit: 10, Runs: MaxEventRuns + 1}, // too many runs
	} {
		if err := c.Validate(); err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
	c := Criteria{SlowerPercent: 25}
	if err := c.Validate(); err != nil || c.Metric != MetricThroughput || c.Runs != 3 {
		t.Fatalf("defaults: %+v %v", c, err)
	}
}

func TestEvaluateCDNRelativeStreak(t *testing.T) {
	c := Criteria{Metric: MetricThroughput, SlowerPercent: 25, Runs: 3}
	// Newest first: three runs at 50 vs 100 Mbit/s, then a healthy one.
	runs := []Run{
		run(4000, fp(50), fp(100), false),
		run(3000, fp(50), fp(100), false),
		run(2000, fp(50), fp(100), false),
		run(1000, fp(95), fp(100), false),
	}
	v := EvaluateCDN(runs, c)
	if len(v) != 1 || !v[0].Degraded || v[0].Streak != 3 || v[0].Since != 2000 || v[0].Confidence != Likely || v[0].OriginID != 2 {
		t.Fatalf("verdict: %+v", v)
	}
	// Two runs are not enough for three.
	v = EvaluateCDN(runs[1:], c)
	if v[0].Degraded || v[0].Streak != 2 {
		t.Fatalf("two runs: %+v", v)
	}
	// An unmeasured origin breaks the streak: no comparison, no claim.
	gap := []Run{runs[0], run(3500, fp(50), nil, false), runs[1], runs[2]}
	v = EvaluateCDN(gap, c)
	if v[0].Degraded || v[0].Streak != 1 {
		t.Fatalf("gap: %+v", v)
	}
	// Hold: the streak must span at least this long.
	c.Hold = time.Hour
	if v = EvaluateCDN(runs, c); v[0].Degraded {
		t.Fatalf("hold ignored: %+v", v)
	}
}

func TestEvaluateCDNAbsoluteAndFailures(t *testing.T) {
	c := Criteria{Metric: MetricThroughput, Limit: 20, Runs: 2}
	// Both endpoints below the limit: degraded, but only suspected, since
	// the Waywatch host's own network may be the cause.
	v := EvaluateCDN([]Run{run(2000, fp(10), fp(10), false), run(1000, fp(10), fp(10), false)}, c)
	if !v[0].Degraded || v[0].Confidence != Suspected || !v[0].Latest.OriginAlsoBad {
		t.Fatalf("both slow: %+v", v)
	}
	// The CDN failed while the origin succeeded: degraded with origin
	// evidence; when the origin failed too nothing is attributed.
	v = EvaluateCDN([]Run{run(2000, nil, fp(100), true), run(1000, nil, fp(100), true)}, c)
	if !v[0].Degraded || !v[0].Latest.OriginEvidence {
		t.Fatalf("cdn failed: %+v", v)
	}
	v = EvaluateCDN([]Run{run(2000, nil, nil, true), run(1000, nil, nil, true)}, c)
	if v[0].Degraded || v[0].Latest.Status != RunUnknown {
		t.Fatalf("both failed: %+v", v)
	}
	// Time to first byte: higher is worse.
	c = Criteria{Metric: MetricTTFB, SlowerPercent: 50, Runs: 1}
	if v = EvaluateCDN([]Run{run(1000, fp(400), fp(100), false)}, c); !v[0].Degraded {
		t.Fatalf("ttfb: %+v", v)
	}
	if v = EvaluateCDN([]Run{run(1000, fp(120), fp(100), false)}, c); v[0].Degraded || v[0].Latest.Status != RunHealthy {
		t.Fatalf("ttfb within: %+v", v)
	}
}
