package rules

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/infra"
)

func host(id, server int64, at time.Time, vals ...infra.LatestValue) *HostState {
	var sp *int64
	if server > 0 {
		sp = &server
	}
	return hostFromEvent(infra.AgentMetricsEvent{AgentID: id, Name: "host" + string(rune('0'+id)), Location: "Home", ServerID: sp,
		IntervalSeconds: 30, TS: at.UnixMilli(), Values: vals})
}

func lv(metric, label string, v float64) infra.LatestValue {
	return infra.LatestValue{Metric: metric, Label: label, Value: v}
}

func infraWorld(hosts ...*HostState) *World {
	w := world()
	w.Hosts = map[int64]*HostState{}
	w.Probes = map[int64]*ProbeState{}
	for _, h := range hosts {
		w.Hosts[h.AgentID] = h
	}
	return w
}

func TestHostCPUAndMemoryNeverTreatMissingAsZero(t *testing.T) {
	now := t0.Add(time.Hour)
	w := infraWorld(
		host(1, 1, now, lv(agentproto.CPUPercent, "", 95), lv(agentproto.MemPercent, "", 50)),
		host(2, 0, now, lv(agentproto.CPUPercent, "", 97)),
		host(3, 2, now, lv(agentproto.MemPercent, "", 99)),                      // no CPU value
		host(4, 1, now.Add(-10*time.Minute), lv(agentproto.CPUPercent, "", 99)), // stale
	)
	cpu := mustRule(t, RuleInput{Condition: CondHostCPU})
	if got := subjects(evalHostCPU(cpu, w)); !eq(got, []string{"agent:1", "agent:2"}) {
		t.Fatalf("cpu matches %v", got)
	}
	if ms := evalHostCPU(cpu, w); ms[0].Value != 95 || ms[0].Threshold != 90 || ms[0].ServerID != 1 || ms[1].ServerID != 0 ||
		!strings.Contains(ms[0].Summary, "CPU utilization is at 95% (limit 90%)") {
		t.Fatalf("cpu match %+v", ms[0])
	}
	// A rule limited to a server never matches agents that are not linked.
	home := mustRule(t, RuleInput{Condition: CondHostCPU, Filters: Filters{ServerIDs: []int64{1}}})
	if got := subjects(evalHostCPU(home, w)); !eq(got, []string{"agent:1"}) {
		t.Fatalf("server filter %v", got)
	}
	only := mustRule(t, RuleInput{Condition: CondHostCPU, Filters: Filters{AgentIDs: []int64{2}}})
	if got := subjects(evalHostCPU(only, w)); !eq(got, []string{"agent:2"}) {
		t.Fatalf("agent filter %v", got)
	}
	mem := mustRule(t, RuleInput{Condition: CondHostMemory, Params: Params{"max_percent": 60.0}})
	if got := subjects(evalHostMemory(mem, w)); !eq(got, []string{"agent:3"}) {
		t.Fatalf("memory matches %v", got)
	}
}

func TestHostGPUAndDiskSpace(t *testing.T) {
	now := t0.Add(time.Hour)
	w := infraWorld(
		host(1, 0, now, lv(agentproto.GPUUtilPercent, "GPU 0", 20), lv(agentproto.GPUEncPercent, "GPU 0", 92),
			lv(agentproto.DiskPercent, "/", 95), lv(agentproto.DiskUsedBytes, "/", 95*gib), lv(agentproto.DiskTotalBytes, "/", 100*gib),
			lv(agentproto.DiskPercent, "/srv", 50), lv(agentproto.DiskUsedBytes, "/srv", 1995*gib), lv(agentproto.DiskTotalBytes, "/srv", 2000*gib)),
		host(2, 0, now, lv(agentproto.CPUPercent, "", 10), lv(agentproto.DiskPercent, "C:", 40)), // no GPU, no byte counts
	)
	gpu := mustRule(t, RuleInput{Condition: CondHostGPU, Params: Params{"max_percent": 80.0}})
	if got := subjects(evalHostGPU(gpu, w)); !eq(got, []string{"agent:1:gpu:encoder:GPU 0"}) {
		t.Fatalf("gpu any %v", got)
	}
	util := mustRule(t, RuleInput{Condition: CondHostGPU, Params: Params{"max_percent": 80.0, "metric": "utilization"}})
	if got := evalHostGPU(util, w); len(got) != 0 {
		t.Fatalf("gpu utilization %v", subjects(got))
	}

	pct := mustRule(t, RuleInput{Condition: CondDiskSpace})
	if got := subjects(evalDiskSpace(pct, w)); !eq(got, []string{"agent:1:disk:/"}) {
		t.Fatalf("disk percent %v", got)
	}
	free := mustRule(t, RuleInput{Condition: CondDiskSpace, Params: Params{"max_used_percent": 0.0, "min_free_gib": 10.0}})
	ms := evalDiskSpace(free, w)
	if got := subjects(ms); !eq(got, []string{"agent:1:disk:/", "agent:1:disk:/srv"}) {
		t.Fatalf("disk free %v", got)
	}
	if ms[1].Value != 5 || ms[1].Unit != "GiB free" || !strings.Contains(ms[1].Summary, "/srv on host1 (Home): 5 GiB free (limit 10 GiB)") {
		t.Fatalf("disk free match %+v", ms[1])
	}
	only := mustRule(t, RuleInput{Condition: CondDiskSpace, Params: Params{"min_free_gib": 10.0, "mounts": []any{"/SRV"}}})
	if got := subjects(evalDiskSpace(only, w)); !eq(got, []string{"agent:1:disk:/srv"}) {
		t.Fatalf("disk mounts %v", got)
	}
	if _, err := Normalize(RuleInput{Name: "x", Condition: CondDiskSpace, Params: Params{"max_used_percent": 0.0},
		Actions: []Action{{Kind: ActNotify, ChannelIDs: []int64{1}}}}); err == nil || !strings.Contains(err.Error(), "percentage limit") {
		t.Fatalf("disk without limits: %v", err)
	}
}

func TestProbeFailuresScope(t *testing.T) {
	w := infraWorld()
	srv := int64(1)
	for _, p := range []infra.ProbeStatusEvent{
		{CheckID: 1, CheckName: "Public URL", Status: infra.CheckPartial, FailingLocations: []string{"Singapore"}, OKLocations: []string{"Home", "Europe"}},
		{CheckID: 2, CheckName: "TLS", Status: infra.CheckDown, ServerID: &srv, FailingLocations: []string{"Home", "Europe"}},
		{CheckID: 3, CheckName: "Stale", Status: infra.CheckUnknown},
		{CheckID: 4, CheckName: "Off", Status: infra.CheckDisabled},
	} {
		w.Probes[p.CheckID] = probeFromEvent(p)
	}
	anyRule := mustRule(t, RuleInput{Condition: CondProbeFailures})
	ms := evalProbeFailures(anyRule, w)
	if got := subjects(ms); !eq(got, []string{"check:1", "check:2"}) {
		t.Fatalf("any %v", got)
	}
	if !strings.Contains(ms[0].Summary, "fails from 1 of 3 locations (Singapore)") || !strings.Contains(ms[1].Summary, "every reporting location") {
		t.Fatalf("summaries %q / %q", ms[0].Summary, ms[1].Summary)
	}
	all := mustRule(t, RuleInput{Condition: CondProbeFailures, Params: Params{"scope": "all"}})
	if got := subjects(evalProbeFailures(all, w)); !eq(got, []string{"check:2"}) {
		t.Fatalf("all %v", got)
	}
	two := mustRule(t, RuleInput{Condition: CondProbeFailures, Params: Params{"min_failing_locations": 2.0}})
	if got := subjects(evalProbeFailures(two, w)); !eq(got, []string{"check:2"}) {
		t.Fatalf("two locations %v", got)
	}
	checks := mustRule(t, RuleInput{Condition: CondProbeFailures, Filters: Filters{CheckIDs: []int64{1}}})
	if got := subjects(evalProbeFailures(checks, w)); !eq(got, []string{"check:1"}) {
		t.Fatalf("check filter %v", got)
	}
	cabin := mustRule(t, RuleInput{Condition: CondProbeFailures, Filters: Filters{ServerIDs: []int64{2}}})
	if got := evalProbeFailures(cabin, w); len(got) != 0 {
		t.Fatalf("server filter %v", subjects(got))
	}
}

func TestInfraConditionsOnlyNotify(t *testing.T) {
	for _, k := range []ConditionKind{CondHostCPU, CondHostMemory, CondHostGPU, CondDiskSpace, CondProbeFailures} {
		d, ok := Lookup(k)
		if !ok || !d.Available || d.Category != "infrastructure" || len(d.Actions) != 1 || d.Actions[0] != ActNotify {
			t.Fatalf("%s: %+v", k, d)
		}
		if _, err := Normalize(RuleInput{Name: "x", Condition: k, Actions: []Action{{Kind: ActStop}}}); err == nil {
			t.Fatalf("%s accepted a stop action", k)
		}
	}
	if _, err := Normalize(RuleInput{Name: "x", Condition: CondConcurrentStreams, Filters: Filters{AgentIDs: []int64{1}},
		Actions: []Action{{Kind: ActNotify, ChannelIDs: []int64{1}}}}); err == nil {
		t.Fatal("agent filter accepted for a playback condition")
	}
	if _, err := Normalize(RuleInput{Name: "x", Condition: CondHostCPU, Filters: Filters{CheckIDs: []int64{1}},
		Actions: []Action{{Kind: ActNotify, ChannelIDs: []int64{1}}}}); err == nil {
		t.Fatal("check filter accepted for host CPU")
	}
}

type fakeInfra struct {
	mu     sync.Mutex
	hosts  []infra.AgentMetricsEvent
	probes []infra.ProbeStatusEvent
	calls  int
}

func (f *fakeInfra) CurrentHostMetrics(context.Context) ([]infra.AgentMetricsEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.hosts, nil
}

func (f *fakeInfra) CurrentProbeStatuses(context.Context) ([]infra.ProbeStatusEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.probes, nil
}

func TestEngineInfraCacheAndHold(t *testing.T) {
	h := newHarness(t)
	src := &fakeInfra{hosts: []infra.AgentMetricsEvent{{AgentID: 5, Name: "nas", IntervalSeconds: 30, TS: h.now.UnixMilli(),
		Values: []infra.LatestValue{lv(agentproto.CPUPercent, "", 50)}}}}
	h.e.UseInfra(src)
	h.rule(RuleInput{Condition: CondHostCPU, HoldSeconds: 60, DryRun: ptr(false), Actions: notifyAction}, nil)

	// The stored state is loaded on the first evaluation.
	h.e.evaluate(h.ctx, h.now)
	if src.calls != 1 || h.e.hosts[5] == nil {
		t.Fatalf("not loaded: calls %d", src.calls)
	}
	// Hub events update the cache without touching the source.
	metrics := func(v float64) {
		h.e.handle(h.ctx, events.Event{Topic: events.TopicAgentMetrics, At: h.now, Data: infra.AgentMetricsEvent{AgentID: 5, Name: "nas",
			IntervalSeconds: 30, TS: h.now.UnixMilli(), Values: []infra.LatestValue{lv(agentproto.CPUPercent, "", v)}}})
	}
	metrics(96)
	h.e.evaluate(h.ctx, h.now)
	h.now = h.now.Add(30 * time.Second)
	metrics(97)
	h.e.evaluate(h.ctx, h.now)
	if len(h.notifier.notices) != 0 {
		t.Fatal("fired before the hold time")
	}
	h.now = h.now.Add(31 * time.Second)
	metrics(98)
	h.e.evaluate(h.ctx, h.now)
	if len(h.notifier.notices) != 1 {
		t.Fatalf("notices %d", len(h.notifier.notices))
	}
	n := h.notifier.notices[0]
	if n.ServerID != 0 || n.Subject != "nas" || n.Value != 98 || n.Unit != "%" {
		t.Fatalf("notice %+v", n)
	}
	if src.calls != 2 {
		t.Fatalf("source calls %d (refresh once a minute)", src.calls)
	}
	// The agent stops reporting: its last sample goes stale and the
	// episode ends instead of being read as 0 %.
	h.now = h.now.Add(10 * time.Minute)
	src.mu.Lock()
	src.hosts = nil
	src.mu.Unlock()
	h.e.evaluate(h.ctx, h.now)
	if len(h.e.hosts) != 0 {
		t.Fatal("refresh kept a host the source no longer lists")
	}
	// Revoking an agent drops it from the cache.
	metrics(99)
	h.e.handle(h.ctx, events.Event{Topic: events.TopicAgentStatus, Data: infra.AgentStatusEvent{AgentID: 5, Status: infra.StatusRevoked}})
	if h.e.hosts[5] != nil {
		t.Fatal("revoked agent kept")
	}
}

func TestEngineTestNowInfra(t *testing.T) {
	h := newHarness(t)
	r := mustRule(t, RuleInput{Condition: CondProbeFailures})
	res, err := h.e.TestNow(h.ctx, r, h.admin)
	if err != nil || len(res.Matches) != 0 || !strings.Contains(res.Notes[0], "not running") {
		t.Fatalf("without infra: %+v %v", res, err)
	}
	h.e.UseInfra(&fakeInfra{probes: []infra.ProbeStatusEvent{{CheckID: 1, CheckName: "Public URL", Status: infra.CheckDown,
		FailingLocations: []string{"Home"}}}})
	res, err = h.e.TestNow(h.ctx, r, h.admin)
	if err != nil || len(res.Matches) != 1 || res.Scanned != 1 || res.Matches[0].Actions[0].Status != ResWould {
		t.Fatalf("with infra: %+v %v", res, err)
	}
}
