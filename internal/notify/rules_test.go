package notify

import (
	"strings"
	"testing"
)

func TestRuleNoticeDeliversToChosenChannelsAndRules(t *testing.T) {
	h := newHarness(t)
	direct := h.webhook("direct")
	routed := h.webhook("routed")
	h.rule(RuleInput{Trigger: TrigRuleMatched, ChannelIDs: []int64{routed}})

	n := RuleNotice{RuleID: 4, RuleName: "Stream limit", Condition: "concurrent_streams", ConditionName: "Too many concurrent streams",
		ServerID: h.server, Subject: "alice on Home", SubjectKey: "server:1:user:a", Summary: "alice on Home has 3 concurrent streams (limit 2).",
		Value: 3, Threshold: 2, Unit: "streams", Sessions: []RuleNoticeSession{{User: "alice", Title: "Film", Client: "Web", Method: "transcode"}},
		Actions: []string{"Stop stream (alice: Film (Web) on Home): queued"}, ChannelIDs: []int64{direct}, At: h.now, EventID: 11}
	if !h.s.NotifyRule(n) {
		t.Fatal("intake refused")
	}
	h.s.ruleNotice(h.ctx, <-h.s.ruleIn)
	jobs := h.drain()
	if len(jobs) != 2 {
		t.Fatalf("jobs = %d, want direct + routed", len(jobs))
	}
	got := map[int64]*job{}
	for _, j := range jobs {
		got[j.channelID] = j
	}
	if got[direct] == nil || got[direct].ruleID != 0 || got[routed] == nil || got[routed].ruleID == 0 {
		t.Fatalf("jobs = %+v", got)
	}
	r := render(Template{}, got[direct].ev, nil, false)
	if !strings.Contains(r.Title, "Stream limit") || !strings.Contains(r.Body, "3 concurrent streams") ||
		!strings.Contains(r.Body, "- alice: Film (Web, transcode)") || !strings.Contains(r.Body, "Stop stream") {
		t.Fatalf("rendered = %q / %q", r.Title, r.Body)
	}
	if r.Severity != SevWarning {
		t.Fatalf("severity = %s", r.Severity)
	}
	// The direct delivery is logged without a notification-rule reference.
	for _, d := range h.deliveries(StatusQueued) {
		if d.ChannelID != nil && *d.ChannelID == direct && d.RuleID != nil {
			t.Fatalf("direct delivery references rule %d", *d.RuleID)
		}
	}
}

func TestRuleNoticeIntakeIsBounded(t *testing.T) {
	h := newHarness(t)
	accepted := 0
	for i := 0; i < cap(h.s.ruleIn)+5; i++ {
		if h.s.NotifyRule(RuleNotice{RuleID: 1}) {
			accepted++
		}
	}
	if accepted != cap(h.s.ruleIn) {
		t.Fatalf("accepted %d, want %d (never blocks)", accepted, cap(h.s.ruleIn))
	}
}

func TestRuleMatchedTriggerPreview(t *testing.T) {
	h := newHarness(t)
	p, err := h.s.Preview(h.ctx, PreviewInput{Trigger: TrigRuleMatched, Template: Template{Title: "{{.RuleName}}: {{.Value}} {{.Unit}}"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(p.Title, "Sample rule: 3 streams") {
		t.Fatalf("title = %q", p.Title)
	}
	found := false
	for _, ti := range Triggers() {
		if ti.ID == TrigRuleMatched && ti.Available {
			found = true
		}
	}
	if !found {
		t.Fatal("rule_matched missing from the trigger list")
	}
}
