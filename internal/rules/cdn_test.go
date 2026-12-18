package rules

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/diagnostics"
)

func fptr(v float64) *float64 { return &v }

// cdnGroup is a group with a CDN endpoint (id 11) and an origin (id 12);
// cdn holds the CDN endpoint's throughput per run, newest first, against
// 100 Mbit/s from the origin.
func cdnGroup(id, server int64, newest time.Time, cdn ...float64) *diagnostics.ComparisonEvent {
	g := &diagnostics.ComparisonEvent{GroupID: id, GroupName: "Public paths", ServerID: server, TS: newest.UnixMilli(), StaleAfterMS: int64(3 * time.Hour / time.Millisecond)}
	for i, v := range cdn {
		g.Runs = append(g.Runs, diagnostics.Run{TS: newest.Add(-time.Duration(i) * time.Hour).UnixMilli(), Points: []diagnostics.RunPoint{
			{EndpointID: 11, Label: "Cloudflare", Kind: "cdn", OK: true, SingleMbps: fptr(v)},
			{EndpointID: 12, Label: "Origin", Kind: "origin", OK: true, SingleMbps: fptr(100)},
		}})
	}
	return g
}

func TestCDNDegradedCondition(t *testing.T) {
	w := world()
	w.CDN = map[int64]*diagnostics.ComparisonEvent{
		1: cdnGroup(1, 1, w.Now, 40, 40, 40),                   // degraded
		2: cdnGroup(2, 2, w.Now, 40, 95, 40),                   // streak broken
		3: cdnGroup(3, 1, w.Now.Add(-4*time.Hour), 40, 40, 40), // stale
	}
	r := mustRule(t, RuleInput{Condition: CondCDNDegraded})
	ms := evalCDNDegraded(r, w)
	if got := subjects(ms); !eq(got, []string{"group:1:endpoint:11"}) {
		t.Fatalf("matches %v", got)
	}
	m := ms[0]
	if m.Value != 40 || m.Threshold != 100 || m.Unit != "Mbit/s" || m.ServerID != 1 ||
		!strings.Contains(m.Summary, "Measured from the Waywatch host") || !strings.Contains(m.Summary, "likely confidence") {
		t.Fatalf("match %+v", m)
	}
	cabin := mustRule(t, RuleInput{Condition: CondCDNDegraded, Filters: Filters{ServerIDs: []int64{2}}})
	if got := evalCDNDegraded(cabin, w); len(got) != 0 {
		t.Fatalf("server filter %v", subjects(got))
	}
	abs := mustRule(t, RuleInput{Condition: CondCDNDegraded, Params: Params{"limit": 50.0, "slower_percent": 0.0, "runs": 1.0}})
	if got := subjects(evalCDNDegraded(abs, w)); !eq(got, []string{"group:1:endpoint:11", "group:2:endpoint:11"}) {
		t.Fatalf("absolute %v", got)
	}
	// Neither a limit nor a percentage: rejected.
	if _, err := Normalize(RuleInput{Name: "x", Condition: CondCDNDegraded, Params: Params{"limit": 0.0, "slower_percent": 0.0},
		Actions: []Action{{Kind: ActNotify, ChannelIDs: []int64{1}}}}); err == nil {
		t.Fatal("accepted a rule without a limit")
	}
	// Only notifications: no session actions.
	if _, err := Normalize(RuleInput{Name: "x", Condition: CondCDNDegraded, Actions: []Action{{Kind: ActStop}}}); err == nil {
		t.Fatal("accepted a session action")
	}
}

type fakeCDN struct{ list []diagnostics.ComparisonEvent }

func (f *fakeCDN) RecentComparisons(context.Context) ([]diagnostics.ComparisonEvent, error) {
	return f.list, nil
}

func TestEngineTestNowCDN(t *testing.T) {
	h := newHarness(t)
	r := mustRule(t, RuleInput{Condition: CondCDNDegraded})
	res, err := h.e.TestNow(h.ctx, r, h.admin)
	if err != nil || len(res.Matches) != 0 || !strings.Contains(res.Notes[0], "not available") {
		t.Fatalf("without comparisons: %+v %v", res, err)
	}
	h.e.UseCDN(&fakeCDN{list: []diagnostics.ComparisonEvent{*cdnGroup(1, 1, time.Now(), 10, 10, 10)}})
	res, err = h.e.TestNow(h.ctx, r, h.admin)
	if err != nil || len(res.Matches) != 1 || res.Scanned != 1 {
		t.Fatalf("with comparisons: %+v %v", res, err)
	}
}
