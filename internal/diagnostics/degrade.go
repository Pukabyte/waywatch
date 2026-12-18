package diagnostics

import (
	"errors"
	"fmt"
	"math"
	"time"
)

// CDN degradation is evaluated from the recent comparisons of an endpoint
// group, by the notification engine (cdn_degraded / cdn_recovered) and by
// the automated rules condition cdn_degraded. The evaluation is pure: both
// engines pass the runs they received and their own criteria.
//
// Wording and evidence rules:
//
//   - Every number was measured from the Waywatch host. It says nothing
//     about what a viewer elsewhere experiences.
//   - An endpoint of kind "cdn" is compared with the group's first endpoint
//     of kind "origin", measured in the same run, minutes apart.
//   - A run where a value was not measured is "unknown", never zero or bad.
//     Unknown runs end a streak but do not end an episode.
//   - Confidence is "likely" only when at least three consecutive runs show
//     the CDN endpoint worse than the origin measured in the same run (or
//     failing while the origin succeeded). Everything else is "suspected":
//     an absolute threshold alone cannot tell the CDN apart from the
//     Waywatch host's own network.

// CDN metrics.
const (
	MetricThroughput = "throughput" // single-connection throughput, Mbit/s; lower is worse
	MetricTTFB       = "ttfb"       // time to first byte of the endpoint URL, ms; higher is worse
)

// CDNMetrics lists the metrics in display order.
var CDNMetrics = []string{MetricThroughput, MetricTTFB}

// Run statuses for one CDN endpoint in one comparison.
const (
	RunDegraded = "degraded"
	RunHealthy  = "healthy"
	RunUnknown  = "unknown"
)

// RunPoint is one endpoint's numbers in one run.
type RunPoint struct {
	EndpointID int64    `json:"endpoint_id"`
	Label      string   `json:"label"`
	Kind       string   `json:"kind"`
	OK         bool     `json:"ok"`
	TTFBMS     *float64 `json:"ttfb_ms"`
	SingleMbps *float64 `json:"single_mbps"`
	Capped     bool     `json:"capped"`
	Error      string   `json:"error,omitempty"`
}

// Run is one stored comparison, reduced to what degradation needs.
type Run struct {
	ComparisonID int64      `json:"comparison_id"`
	TS           int64      `json:"ts"`
	Points       []RunPoint `json:"points"` // in the group's member order
}

// ComparisonEvent is the payload of events.TopicCDNComparison.
type ComparisonEvent struct {
	GroupID      int64  `json:"group_id"`
	GroupName    string `json:"group_name"`
	ServerID     int64  `json:"server_id"`
	ComparisonID int64  `json:"comparison_id"`
	TS           int64  `json:"ts"`
	Source       string `json:"source"` // manual, scheduled
	// StaleAfterMS is how long the newest run counts as current for
	// conditions evaluated continuously (three schedule intervals, or one
	// day for groups without a schedule).
	StaleAfterMS int64 `json:"stale_after_ms"`
	// Runs are the group's most recent comparisons, newest first (at most
	// MaxEventRuns), including this one.
	Runs []Run `json:"runs"`
}

// MaxEventRuns bounds the history carried by a comparison event, and so the
// longest streak a criterion can ask for.
const MaxEventRuns = 20

// Criteria decide when a CDN endpoint counts as degraded.
type Criteria struct {
	Metric string
	// Limit is an absolute threshold: Mbit/s below which throughput is bad,
	// or ms above which time to first byte is bad. 0 = not used.
	Limit float64
	// SlowerPercent: worse than the origin of the same run by more than
	// this. 0 = not used.
	SlowerPercent float64
	// Runs is how many consecutive degraded runs are needed (1-20).
	Runs int
	// Hold is how long the streak must span, from its oldest to its newest
	// run. 0 = no minimum.
	Hold time.Duration
}

// Validate checks the criteria.
func (c *Criteria) Validate() error {
	if c.Metric == "" {
		c.Metric = MetricThroughput
	}
	if c.Metric != MetricThroughput && c.Metric != MetricTTFB {
		return errors.New("metric must be throughput or ttfb")
	}
	if math.IsNaN(c.Limit) || math.IsNaN(c.SlowerPercent) || c.Limit < 0 || c.Limit > 100000 || c.SlowerPercent < 0 || c.SlowerPercent > 1000 {
		return errors.New("the limit must be between 0 and 100000 and the percentage between 0 and 1000")
	}
	if c.Limit == 0 && c.SlowerPercent == 0 {
		return errors.New("set an absolute limit, a percentage slower than the origin, or both")
	}
	if c.Runs == 0 {
		c.Runs = 3
	}
	if c.Runs < 1 || c.Runs > MaxEventRuns {
		return fmt.Errorf("consecutive runs must be between 1 and %d", MaxEventRuns)
	}
	return nil
}

// Unit is the metric's unit.
func (c *Criteria) Unit() string {
	if c.Metric == MetricTTFB {
		return "ms"
	}
	return "Mbit/s"
}

// MetricName is the metric's display name.
func MetricName(metric string) string {
	if metric == MetricTTFB {
		return "Time to first byte"
	}
	return "Single-connection throughput"
}

// RunCheck is one CDN endpoint's status in one run.
type RunCheck struct {
	TS          int64    `json:"ts"`
	Status      string   `json:"status"`
	Value       *float64 `json:"value"`
	OriginValue *float64 `json:"origin_value"`
	Reason      string   `json:"reason"`
	// OriginEvidence: the origin was measured in the same run and did
	// better (or succeeded while the CDN endpoint failed).
	OriginEvidence bool `json:"origin_evidence"`
	// OriginAlsoBad: the origin crossed the absolute limit too, so the
	// cause may be the Waywatch host's network or the origin, not the CDN.
	OriginAlsoBad bool `json:"origin_also_bad"`
}

// Verdict is the evaluation of one CDN endpoint over the recent runs.
type Verdict struct {
	EndpointID  int64      `json:"endpoint_id"`
	Label       string     `json:"label"`
	OriginID    int64      `json:"origin_id"`
	OriginLabel string     `json:"origin_label"`
	Latest      RunCheck   `json:"latest"`
	Streak      int        `json:"streak"` // consecutive degraded runs, newest first
	Since       int64      `json:"since"`  // oldest run of the streak (0 when no streak)
	Degraded    bool       `json:"degraded"`
	Confidence  string     `json:"confidence"`
	Evidence    []Evidence `json:"evidence"`
}

func originOf(run Run) *RunPoint {
	for i := range run.Points {
		if run.Points[i].Kind == "origin" {
			return &run.Points[i]
		}
	}
	return nil
}

func pointOf(run Run, id int64) *RunPoint {
	for i := range run.Points {
		if run.Points[i].EndpointID == id {
			return &run.Points[i]
		}
	}
	return nil
}

func (c *Criteria) value(p *RunPoint) *float64 {
	if p == nil || !p.OK {
		return nil
	}
	if c.Metric == MetricTTFB {
		return p.TTFBMS
	}
	return p.SingleMbps
}

// worse reports whether a is worse than b by more than pct percent.
func (c *Criteria) worse(a, b, pct float64) bool {
	if c.Metric == MetricTTFB {
		return a > b*(1+pct/100)
	}
	return a < b*(1-pct/100)
}

func (c *Criteria) beyond(v float64) bool {
	if c.Metric == MetricTTFB {
		return v > c.Limit
	}
	return v < c.Limit
}

func fmtMetric(metric string, v float64) string {
	if metric == MetricTTFB {
		return fmt.Sprintf("%.0f ms", v)
	}
	return fmt.Sprintf("%.1f Mbit/s", v)
}

// Check evaluates one CDN endpoint in one run.
func (c *Criteria) Check(run Run, endpointID int64) RunCheck {
	rc := RunCheck{TS: run.TS, Status: RunUnknown}
	cdn := pointOf(run, endpointID)
	origin := originOf(run)
	if cdn == nil {
		rc.Reason = "not tested in this run"
		return rc
	}
	val, oval := c.value(cdn), c.value(origin)
	rc.Value, rc.OriginValue = val, oval
	if val == nil {
		if !cdn.OK && origin != nil && origin.OK {
			rc.Status, rc.OriginEvidence = RunDegraded, true
			rc.Reason = "the test of this endpoint failed while the origin's test succeeded"
			if cdn.Error != "" {
				rc.Reason += ": " + cdn.Error
			}
			return rc
		}
		rc.Reason = "not measured in this run"
		if !cdn.OK {
			rc.Reason = "the test failed, and the origin did not succeed either, so the failure cannot be attributed"
		}
		return rc
	}
	bad, known := false, true
	var why []string
	if c.Limit > 0 && c.beyond(*val) {
		bad = true
		why = append(why, fmt.Sprintf("%s is beyond the limit of %s", fmtMetric(c.Metric, *val), fmtMetric(c.Metric, c.Limit)))
		rc.OriginAlsoBad = oval != nil && c.beyond(*oval)
	}
	if c.SlowerPercent > 0 {
		switch {
		case oval == nil:
			known = false
		case c.worse(*val, *oval, c.SlowerPercent):
			bad, rc.OriginEvidence = true, true
			why = append(why, fmt.Sprintf("%s against %s from the origin in the same run", fmtMetric(c.Metric, *val), fmtMetric(c.Metric, *oval)))
		}
	}
	switch {
	case bad:
		rc.Status = RunDegraded
		rc.Reason = joinWhy(why)
		if rc.OriginAlsoBad {
			rc.Reason += "; the origin was beyond the limit too, so the cause may be the Waywatch host's network or the origin rather than the CDN"
		}
	case known:
		rc.Status = RunHealthy
	default:
		rc.Reason = "the origin was not measured in this run, so the comparison could not be made"
	}
	return rc
}

func joinWhy(list []string) string {
	out := ""
	for i, s := range list {
		if i > 0 {
			out += "; "
		}
		out += s
	}
	return out
}

// EvaluateCDN evaluates every endpoint of kind "cdn" in the newest run.
// runs must be newest first.
func EvaluateCDN(runs []Run, c Criteria) []Verdict {
	if len(runs) == 0 {
		return nil
	}
	if len(runs) > MaxEventRuns {
		runs = runs[:MaxEventRuns]
	}
	newest := runs[0]
	origin := originOf(newest)
	var out []Verdict
	for _, p := range newest.Points {
		if p.Kind != "cdn" {
			continue
		}
		v := Verdict{EndpointID: p.EndpointID, Label: p.Label, Evidence: []Evidence{}}
		if origin != nil {
			v.OriginID, v.OriginLabel = origin.EndpointID, origin.Label
		}
		allOrigin, anyAlsoBad := true, false
		for i, run := range runs {
			rc := c.Check(run, p.EndpointID)
			if i == 0 {
				v.Latest = rc
			}
			if rc.Status != RunDegraded {
				break
			}
			v.Streak++
			v.Since = run.TS
			allOrigin = allOrigin && rc.OriginEvidence
			anyAlsoBad = anyAlsoBad || rc.OriginAlsoBad
			if len(v.Evidence) < 5 {
				ts := run.TS
				v.Evidence = append(v.Evidence, Evidence{Label: "Run", Value: rc.Reason, Source: "endpoint_comparison", TS: &ts})
			}
		}
		v.Degraded = v.Streak >= c.Runs && time.Duration(newest.TS-v.Since)*time.Millisecond >= c.Hold
		v.Confidence = Suspected
		if v.Streak >= 3 && allOrigin && !anyAlsoBad {
			v.Confidence = Likely
		}
		out = append(out, v)
	}
	return out
}
