package notify

import (
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/diagnostics"
	"github.com/TaakoOfficial/waywatch/internal/events"
)

func f64p(v float64) *float64 { return &v }

// cdnRun is one comparison with a CDN endpoint (id 11) at cdn Mbit/s and
// the origin (id 12) at 100 Mbit/s.
func cdnRun(at time.Time, cdn float64) diagnostics.Run {
	return diagnostics.Run{TS: at.UnixMilli(), Points: []diagnostics.RunPoint{
		{EndpointID: 11, Label: "Cloudflare", Kind: "cdn", OK: true, SingleMbps: f64p(cdn)},
		{EndpointID: 12, Label: "Origin", Kind: "origin", OK: true, SingleMbps: f64p(100)},
	}}
}

// compare publishes a comparison event; runs accumulate newest first.
func (h *harness) compare(runs *[]diagnostics.Run, cdn float64) {
	*runs = append([]diagnostics.Run{cdnRun(h.now, cdn)}, *runs...)
	h.s.handleHub(h.ctx, events.Event{Topic: events.TopicCDNComparison, ServerID: h.server, At: h.now, Data: diagnostics.ComparisonEvent{
		GroupID: 5, GroupName: "Public paths", ServerID: h.server, ComparisonID: int64(len(*runs)), TS: h.now.UnixMilli(), Source: "scheduled", Runs: *runs}})
}

func TestCDNDegradedOncePerEpisodeAndRecovered(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	cond := Conditions{CDNSlowerPercent: 25, ConsecutiveRuns: 2}
	h.rule(RuleInput{Trigger: TrigCDNDegraded, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0), Conditions: cond})
	h.rule(RuleInput{Trigger: TrigCDNRecovered, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0), Conditions: cond})
	var runs []diagnostics.Run
	step := func(cdn float64) []*job {
		h.now = h.now.Add(time.Hour)
		h.compare(&runs, cdn)
		return h.drain()
	}
	if n := len(step(40)); n != 0 {
		t.Fatal("fired after one slow run of two")
	}
	jobs := step(40)
	if len(jobs) != 1 || jobs[0].ev.Trigger != TrigCDNDegraded {
		t.Fatalf("after two slow runs: %+v", jobs)
	}
	f := jobs[0].ev.Fields
	if f["Endpoint"] != "Cloudflare" || f["Origin"] != "Origin" || f["Value"] != "40.0 Mbit/s" || f["OriginValue"] != "100.0 Mbit/s" ||
		f["Runs"] != int64(2) || f["Confidence"] != diagnostics.Suspected || f["ObservedFrom"] != diagnostics.ObservedFrom || f["DegradedFor"] != "1h 00m" {
		t.Fatalf("fields: %+v", f)
	}
	// Third slow run: same episode, no second notification, but now likely.
	if n := len(step(40)); n != 0 {
		t.Fatal("fired twice in one episode")
	}
	jobs = step(95)
	if len(jobs) != 1 || jobs[0].ev.Trigger != TrigCDNRecovered || jobs[0].ev.Fields["Value"] != "95.0 Mbit/s" {
		t.Fatalf("recovery: %+v", jobs)
	}
	if n := len(step(95)); n != 0 {
		t.Fatal("recovered twice")
	}
	// A new episode notifies again.
	step(40)
	if jobs = step(40); len(jobs) != 1 || jobs[0].ev.Trigger != TrigCDNDegraded {
		t.Fatalf("second episode: %+v", jobs)
	}
}

func TestCDNDegradedMaintenanceAndServerFilter(t *testing.T) {
	h := newHarness(t)
	start := h.now
	h.s.opts.Maintenance = fixedMaintenance{server: h.server, from: start, to: start.Add(90 * time.Minute)}
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigCDNDegraded, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0),
		Conditions: Conditions{CDNLimit: 50, ConsecutiveRuns: 1}})
	h.rule(RuleInput{Trigger: TrigCDNDegraded, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0), ServerIDs: []int64{h.other},
		Conditions: Conditions{CDNLimit: 50, ConsecutiveRuns: 1}})
	var runs []diagnostics.Run
	h.now = start.Add(time.Minute)
	h.compare(&runs, 10)
	if n := len(h.drain()); n != 0 {
		t.Fatalf("during maintenance: %d", n)
	}
	sup := 0
	for _, d := range h.deliveries("suppressed") {
		if d.Reason == "maintenance" {
			sup++
		}
	}
	if sup != 1 {
		t.Fatalf("suppressed rows: %d", sup)
	}
	// Still degraded after the window: notifies (only the rule for this server).
	h.now = start.Add(2 * time.Hour)
	h.compare(&runs, 10)
	if n := len(h.drain()); n != 1 {
		t.Fatalf("after maintenance: %d", n)
	}
}

func TestCDNConditionsAndSamples(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	for _, c := range []Conditions{
		{},                                   // neither limit nor percentage
		{CDNLimit: 10, CDNMetric: "latency"}, // unknown metric
		{CDNSlowerPercent: 10, ConsecutiveRuns: 50}, // too many runs
	} {
		if _, err := h.s.Store.CreateRule(h.ctx, RuleInput{Name: "x", Trigger: TrigCDNDegraded, ChannelIDs: []int64{ch}, Conditions: c}); err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
	// CDN keys are rejected on other triggers.
	if _, err := h.s.Store.CreateRule(h.ctx, RuleInput{Name: "x", Trigger: TrigServerOffline, ChannelIDs: []int64{ch}, Conditions: Conditions{CDNLimit: 10}}); err == nil {
		t.Error("cdn_limit accepted on server_offline")
	}
	for _, tr := range []Trigger{TrigCDNDegraded, TrigCDNRecovered} {
		p, err := h.s.Preview(h.ctx, PreviewInput{Trigger: tr})
		if err != nil || !strings.Contains(p.Body, "Sample CDN") || !strings.Contains(p.Body, "Measured from the Waywatch host") {
			t.Fatalf("%s preview: %+v %v", tr, p, err)
		}
		f, _ := cdnSample(tr)
		var ti TriggerInfo
		for _, x := range Triggers() {
			if x.ID == tr {
				ti = x
			}
		}
		common := map[string]bool{}
		for _, c := range CommonFields {
			common[c.Name] = true
		}
		documented := map[string]bool{}
		for _, fd := range ti.Fields {
			documented[fd.Name] = true
			if _, ok := f[fd.Name]; !ok && !common[fd.Name] {
				t.Fatalf("%s: documented field %s missing from the sample", tr, fd.Name)
			}
		}
		for k := range f {
			if !documented[k] {
				t.Fatalf("%s: sample field %s is not documented", tr, k)
			}
		}
	}
}
