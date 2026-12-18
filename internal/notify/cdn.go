package notify

import (
	"context"
	"fmt"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/diagnostics"
)

// CDN degradation triggers. They are fed by endpoint group comparisons
// (internal/diagnostics/compare.go), published on events.TopicCDNComparison
// after every stored comparison, manual or scheduled. Each event carries the
// group's recent runs, so the streak of degraded runs survives a restart;
// whether a rule already notified is kept in memory.
//
// Every comparison is measured from the Waywatch host. Messages say so, and
// never claim more than the measurements show: the confidence is "likely"
// only when the origin, measured in the same runs, did better.
const (
	TrigCDNDegraded  Trigger = "cdn_degraded"
	TrigCDNRecovered Trigger = "cdn_recovered"
)

func isCDNTrigger(t Trigger) bool { return t == TrigCDNDegraded || t == TrigCDNRecovered }

var cdnFields = []Field{
	{"Group", "string", "Endpoint group name"},
	{"GroupID", "int", "Waywatch endpoint group id"},
	{"Endpoint", "string", "Label of the CDN endpoint"},
	{"EndpointID", "int", "Waywatch endpoint id"},
	{"Origin", "string", "Label of the group's origin endpoint; empty when the group has none"},
	{"Metric", "string", "throughput or ttfb"},
	{"MetricName", "string", "Single-connection throughput or Time to first byte"},
	{"Value", "string", "The CDN endpoint's newest value, for example 12.4 Mbit/s; empty when not measured"},
	{"OriginValue", "string", "The origin's value in the same comparison; empty when not measured"},
	{"ObservedFrom", "string", "Where the numbers were measured: Waywatch host"},
}

func init() {
	triggerInfos = append(triggerInfos,
		TriggerInfo{
			ID: TrigCDNDegraded, Name: "CDN slower than expected", Severity: SevWarning, Available: true,
			Description: "An endpoint of kind CDN in an endpoint group measured beyond cdn_limit (throughput below, or time to first byte above), or worse than the group's origin endpoint in the same comparison by more than cdn_slower_percent, in consecutive_runs comparisons in a row (default 3), spanning at least hold_minutes. Comparisons run from the Waywatch host, manually or on the group's schedule; this is not what viewers experience. Fires once per episode.",
			Fields: with(cdnFields,
				Field{"Limit", "float", "The rule's cdn_limit (0 when not set)"},
				Field{"SlowerPercent", "float", "The rule's cdn_slower_percent (0 when not set)"},
				Field{"Runs", "int", "Consecutive degraded comparisons"},
				Field{"Reason", "string", "What the newest comparison showed"},
				Field{"Confidence", "string", "likely (the origin did better in the same runs, at least 3 runs) or suspected"},
				Field{"DegradedFor", "string", "Time from the first to the newest degraded comparison, for example 2h 00m"}),
			Conditions: []string{"cdn_metric", "cdn_limit", "cdn_slower_percent", "consecutive_runs", "hold_minutes"}, DefaultCooldownSeconds: 3600,
			DedupKey: "endpoint group + endpoint",
		},
		TriggerInfo{
			ID: TrigCDNRecovered, Name: "CDN back to expected", Severity: SevSuccess, Available: true,
			Description: "A CDN endpoint that this rule saw degraded (by its own cdn_* conditions) measured within them again in the newest comparison. Use the same conditions as the cdn_degraded rule it pairs with.",
			Fields: with(cdnFields,
				Field{"DegradedFor", "string", "How long it was degraded, from the first degraded comparison; empty if unknown"}),
			Conditions: []string{"cdn_metric", "cdn_limit", "cdn_slower_percent", "consecutive_runs", "hold_minutes"}, DefaultCooldownSeconds: 300,
			DedupKey: "endpoint group + endpoint",
		},
	)
	defaults[TrigCDNDegraded] = defaultTemplate{
		"CDN slower than expected: {{.Endpoint}} ({{.Group}})",
		"Measured from the {{.ObservedFrom}}, not from viewers: {{.MetricName}} of {{.Endpoint}} was worse than expected in {{.Runs}} comparisons in a row" +
			"{{if .DegradedFor}} over {{.DegradedFor}}{{end}}. Newest: {{.Reason}}. Confidence: {{.Confidence}}." +
			"{{if .ServerName}} Server: {{.ServerName}}.{{end}}",
	}
	defaults[TrigCDNRecovered] = defaultTemplate{
		"CDN back to expected: {{.Endpoint}} ({{.Group}})",
		"Measured from the {{.ObservedFrom}}: {{.MetricName}} of {{.Endpoint}} is within the rule's limits again" +
			"{{if .Value}} ({{.Value}}{{if .OriginValue}}, origin {{.OriginValue}}{{end}}){{end}}{{if .DegradedFor}} after {{.DegradedFor}}{{end}}." +
			"{{if .ServerName}} Server: {{.ServerName}}.{{end}}",
	}
}

func cdnSample(t Trigger) (map[string]any, bool) {
	base := map[string]any{"Group": "Sample group", "GroupID": int64(0), "Endpoint": "Sample CDN", "EndpointID": int64(0), "Origin": "Sample origin",
		"Metric": diagnostics.MetricThroughput, "MetricName": diagnostics.MetricName(diagnostics.MetricThroughput),
		"Value": "12.4 Mbit/s", "OriginValue": "85.0 Mbit/s", "ObservedFrom": diagnostics.ObservedFrom}
	switch t {
	case TrigCDNDegraded:
		return merge(base, map[string]any{"Limit": 0.0, "SlowerPercent": 25.0, "Runs": int64(3), "Confidence": diagnostics.Likely, "DegradedFor": "2h 00m",
			"Reason": "12.4 Mbit/s against 85.0 Mbit/s from the origin in the same run"}), true
	case TrigCDNRecovered:
		return merge(base, map[string]any{"Value": "80.2 Mbit/s", "DegradedFor": "3h 00m"}), true
	}
	return nil, false
}

// normalizeCDN validates the CDN keys for t.
func (c *Conditions) normalizeCDN(t Trigger) error {
	if !isCDNTrigger(t) {
		return nil
	}
	cr := c.criteria(0)
	if err := cr.Validate(); err != nil {
		return err
	}
	c.CDNMetric, c.ConsecutiveRuns = cr.Metric, cr.Runs
	return nil
}

func (c *Conditions) criteria(hold time.Duration) diagnostics.Criteria {
	return diagnostics.Criteria{Metric: c.CDNMetric, Limit: c.CDNLimit, SlowerPercent: c.CDNSlowerPercent, Runs: c.ConsecutiveRuns, Hold: hold}
}

func fmtCDN(metric string, v *float64) string {
	if v == nil {
		return ""
	}
	if metric == diagnostics.MetricTTFB {
		return fmt.Sprintf("%.0f ms", *v)
	}
	return fmt.Sprintf("%.1f Mbit/s", *v)
}

// cdnState remembers, per rule version, group and endpoint, when a
// degradation was first seen and whether the rule notified.
type cdnState struct {
	since time.Time
	fired bool
}

func (s *Service) cdnEvent(ctx context.Context, t Trigger, g diagnostics.ComparisonEvent, v diagnostics.Verdict, c diagnostics.Criteria, at time.Time, extra map[string]any) *Event {
	f := merge(map[string]any{"Group": g.GroupName, "GroupID": g.GroupID, "Endpoint": v.Label, "EndpointID": v.EndpointID, "Origin": v.OriginLabel,
		"Metric": c.Metric, "MetricName": diagnostics.MetricName(c.Metric), "Value": fmtCDN(c.Metric, v.Latest.Value),
		"OriginValue": fmtCDN(c.Metric, v.Latest.OriginValue), "ObservedFrom": diagnostics.ObservedFrom}, extra)
	ev := &Event{Trigger: t, ServerID: g.ServerID, At: at, Key: fmt.Sprintf("cdn:%d:%d", g.GroupID, v.EndpointID), Fields: f}
	return s.withInfraServer(ctx, ev)
}

// cdnComparison evaluates the CDN rules against a new comparison.
func (s *Service) cdnComparison(ctx context.Context, g diagnostics.ComparisonEvent, at time.Time) {
	cfg := s.cfg.Load()
	if len(cfg.rules[TrigCDNDegraded])+len(cfg.rules[TrigCDNRecovered]) == 0 {
		return
	}
	if s.st.cdn == nil {
		s.st.cdn = map[string]*cdnState{}
	}
	for _, t := range []Trigger{TrigCDNDegraded, TrigCDNRecovered} {
		for _, r := range cfg.rules[t] {
			if !r.Enabled || !serverAllowed(r, g.ServerID) {
				continue
			}
			c := r.Conditions.criteria(holdOf(r))
			if c.Validate() != nil {
				continue
			}
			for _, v := range diagnostics.EvaluateCDN(g.Runs, c) {
				s.stepCDN(ctx, r, g, v, c, at)
			}
		}
	}
}

func (s *Service) stepCDN(ctx context.Context, r *Rule, g diagnostics.ComparisonEvent, v diagnostics.Verdict, c diagnostics.Criteria, at time.Time) {
	k := fmt.Sprintf("%s|cdn:%d:%d", edgeKey(r, g.ServerID), g.GroupID, v.EndpointID)
	st := s.st.cdn[k]
	switch {
	case v.Degraded:
		if st == nil {
			st = &cdnState{since: time.UnixMilli(v.Since).UTC()}
			s.st.cdn[k] = st
		}
		if r.Trigger != TrigCDNDegraded || st.fired {
			return
		}
		ev := s.cdnEvent(ctx, TrigCDNDegraded, g, v, c, at, map[string]any{"Limit": c.Limit, "SlowerPercent": c.SlowerPercent,
			"Runs": int64(v.Streak), "Reason": v.Latest.Reason, "Confidence": v.Confidence,
			"DegradedFor": humanDuration(time.Duration(g.Runs[0].TS-v.Since) * time.Millisecond)})
		ev.Occurrence = fmt.Sprintf("cdn_degraded:%d:%d:%d", g.GroupID, v.EndpointID, v.Since)
		if s.inMaintenance(ev, at) {
			// Not marked fired: if it still holds after the window, the
			// next comparison notifies.
			s.logDecision(ctx, r, nil, ev, StatusSuppressed, "maintenance", false)
			return
		}
		st.fired = true
		s.fire(ctx, r, ev)
	case v.Latest.Status == diagnostics.RunHealthy && st != nil:
		delete(s.st.cdn, k)
		if r.Trigger != TrigCDNRecovered {
			return
		}
		ev := s.cdnEvent(ctx, TrigCDNRecovered, g, v, c, at, map[string]any{"DegradedFor": humanDuration(at.Sub(st.since))})
		ev.Occurrence = fmt.Sprintf("cdn_recovered:%d:%d:%d", g.GroupID, v.EndpointID, at.UnixMilli())
		s.fireInfra(ctx, r, ev)
	}
	// Unknown runs keep the state: missing data never ends an episode.
}

// sweepCDN bounds the CDN state.
func (s *Service) sweepCDN() {
	if len(s.st.cdn) > maxStateKeys {
		clear(s.st.cdn)
	}
}
