package rules

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/diagnostics"
	"github.com/TaakoOfficial/waywatch/internal/events"
)

// CondCDNDegraded compares the endpoints of an endpoint group (see
// internal/diagnostics/compare.go): it fires when an endpoint of kind "cdn"
// stays worse than an absolute limit, or worse than the group's origin
// endpoint measured in the same run, for a number of consecutive
// comparisons. Comparisons run from the Waywatch host, so the condition
// describes that host's view, not what viewers experience.
const CondCDNDegraded ConditionKind = "cdn_degraded"

// CDNSource provides the latest comparisons of every endpoint group
// (implemented by diagnostics.Service).
type CDNSource interface {
	RecentComparisons(ctx context.Context) ([]diagnostics.ComparisonEvent, error)
}

// UseCDN connects the engine to endpoint comparisons. Call it before Start;
// without it cdn_degraded never matches.
func (e *Engine) UseCDN(src CDNSource) { e.cdnSrc = src }

func init() {
	Register(ConditionDef{
		Kind: CondCDNDegraded, Name: "CDN slower than expected", Category: "infrastructure", Available: true, Subject: "endpoint group and CDN endpoint",
		Description: "An endpoint of kind CDN in an endpoint group measured worse than the limit, or worse than the group's origin endpoint in the same comparison, for the chosen number of consecutive comparisons. Comparisons are run from the Waywatch host (manually or on the group's schedule).",
		Params: []ParamDef{
			{Key: "metric", Label: "Measurement", Type: ParamEnum, Default: diagnostics.MetricThroughput,
				Options:     []Option{{diagnostics.MetricThroughput, "Single-connection throughput"}, {diagnostics.MetricTTFB, "Time to first byte"}},
				Description: "Throughput needs a test file on the endpoints."},
			{Key: "limit", Label: "Absolute limit", Type: ParamFloat, Min: 0, Max: 100000, Default: 0.0,
				Description: "Throughput below this many Mbit/s, or time to first byte above this many ms. 0 turns it off."},
			{Key: "slower_percent", Label: "Worse than the origin by", Type: ParamFloat, Min: 0, Max: 1000, Default: 25.0, Unit: "%",
				Description: "Worse than the group's origin endpoint measured in the same comparison by more than this. 0 turns it off."},
			{Key: "runs", Label: "Consecutive comparisons", Type: ParamInt, Min: 1, Max: diagnostics.MaxEventRuns, Default: 3.0, Unit: "runs",
				Description: "How many comparisons in a row must show it."},
		},
		Filters: []string{FilterServers}, Actions: []ActionKind{ActNotify}, Hold: true, DefaultCooldownSeconds: 3600,
		Note:     "Measured from the Waywatch host, not from viewers. A comparison not measured (no test file, a failed origin) never counts as degraded. Groups without a comparison in the last three schedule intervals (one day without a schedule) are not evaluated.",
		Evaluate: evalCDNDegraded, Check: checkCDNParams,
	})
}

func cdnCriteria(p Params) diagnostics.Criteria {
	return diagnostics.Criteria{Metric: p.String("metric"), Limit: p.Float("limit"), SlowerPercent: p.Float("slower_percent"), Runs: p.Int("runs")}
}

func checkCDNParams(p Params) error {
	c := cdnCriteria(p)
	if err := c.Validate(); err != nil {
		return invalid("%s", err.Error())
	}
	return nil
}

func evalCDNDegraded(r *Rule, w *World) []Match {
	c := cdnCriteria(r.Params)
	if c.Validate() != nil {
		return nil
	}
	ids := make([]int64, 0, len(w.CDN))
	for id := range w.CDN {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var out []Match
	for _, id := range ids {
		g := w.CDN[id]
		if !r.serverAllowed(g.ServerID) || w.Now.UnixMilli()-g.TS > g.StaleAfterMS {
			continue
		}
		for _, v := range diagnostics.EvaluateCDN(g.Runs, c) {
			if !v.Degraded {
				continue
			}
			val := 0.0
			if v.Latest.Value != nil {
				val = round1(*v.Latest.Value)
			}
			limit := c.Limit
			if limit == 0 && v.Latest.OriginValue != nil {
				limit = round1(*v.Latest.OriginValue)
			}
			s := fmt.Sprintf("Measured from the Waywatch host, %s in %s was worse than expected in %d comparisons in a row (%s confidence): %s.",
				v.Label, g.GroupName, v.Streak, v.Confidence, v.Latest.Reason)
			out = append(out, Match{SubjectKey: fmt.Sprintf("group:%d:endpoint:%d", g.GroupID, v.EndpointID), Subject: g.GroupName + ": " + v.Label,
				ServerID: g.ServerID, Value: val, Threshold: limit, Unit: c.Unit(), Summary: s, Sessions: []Session{}, Targets: []Session{}})
		}
	}
	return out
}

// ---------------------------------------------------------------- engine cache

const cdnRefresh = 5 * time.Minute

func (e *Engine) usesCDN() bool {
	for _, r := range *e.rules.Load() {
		if r.Enabled && r.Condition == CondCDNDegraded {
			return true
		}
	}
	return false
}

// observeCDN keeps the newest comparison event per group. It runs on the
// loop goroutine and never does I/O.
func (e *Engine) observeCDN(ev events.Event) {
	d, ok := ev.Data.(diagnostics.ComparisonEvent)
	if !ok {
		return
	}
	if e.cdn == nil {
		e.cdn = map[int64]*diagnostics.ComparisonEvent{}
	}
	if prev := e.cdn[d.GroupID]; prev != nil && prev.TS > d.TS {
		return
	}
	e.cdn[d.GroupID] = &d
}

// refreshCDN reloads the stored comparisons while a cdn_degraded rule is
// enabled, at most every five minutes: hub subscribers may drop events and
// nothing is published for comparisons stored before the start.
func (e *Engine) refreshCDN(ctx context.Context, now time.Time) {
	if e.cdnSrc == nil || !e.usesCDN() || (!e.cdnAt.IsZero() && now.Sub(e.cdnAt) < cdnRefresh) {
		return
	}
	list, err := e.cdnSrc.RecentComparisons(ctx)
	if err != nil {
		if ctx.Err() == nil {
			e.log.Warn("rules: load endpoint comparisons", "err", err)
		}
		return
	}
	m := make(map[int64]*diagnostics.ComparisonEvent, len(list))
	for i := range list {
		ev := list[i]
		if c := e.cdn[ev.GroupID]; c != nil && c.TS > ev.TS {
			ev = *c
		}
		m[ev.GroupID] = &ev
	}
	e.cdn, e.cdnAt = m, now
}

// testCDNWorld loads the stored comparisons for a test and replaces the
// session-based notes.
func (e *Engine) testCDNWorld(ctx context.Context, w *World, res *TestResult) error {
	res.Scanned = 0
	if e.cdnSrc == nil {
		res.Notes = []string{"Endpoint comparisons are not available, so there is nothing to evaluate."}
		return nil
	}
	list, err := e.cdnSrc.RecentComparisons(ctx)
	if err != nil {
		return err
	}
	w.CDN = make(map[int64]*diagnostics.ComparisonEvent, len(list))
	for i := range list {
		w.CDN[list[i].GroupID] = &list[i]
	}
	res.Scanned = len(list)
	res.Notes = []string{"Evaluated against the recent comparisons of every endpoint group compared in the last two days. Hold time and cooldown are not applied in a test.",
		"Comparisons are measured from the Waywatch host, not from viewers.",
		"Nothing was sent or changed. Actions show what the rule would do with the current settings."}
	return nil
}
