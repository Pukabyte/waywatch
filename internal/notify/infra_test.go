package notify

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/infra"
)

func i64p(v int64) *int64 { return &v }

// addAgent inserts an agent row so rules can filter on its id.
func (h *harness) addAgent(name string) int64 {
	h.t.Helper()
	res, err := h.s.Store.db.W.ExecContext(h.ctx, `INSERT INTO infra_agents(name,created_at,updated_at) VALUES(?,?,?)`, name, 1, 1)
	if err != nil {
		h.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

// metrics publishes an agent sample. Reports every two minutes: a gap of
// more than 3*120s+15s restarts an episode that has not fired yet.
func (h *harness) metrics(agent int64, server *int64, at time.Time, vals ...infra.LatestValue) {
	h.s.handleHub(h.ctx, events.Event{Topic: events.TopicAgentMetrics, ServerID: serverOf(server), At: at, Data: infra.AgentMetricsEvent{
		AgentID: agent, Name: "nas", Location: "Home", ServerID: server, IntervalSeconds: 120, TS: at.UnixMilli(), Values: vals}})
}

func val(metric, label string, v float64) infra.LatestValue {
	return infra.LatestValue{Metric: metric, Label: label, Value: v}
}

func cpu(v float64) infra.LatestValue { return val(agentproto.CPUPercent, "", v) }

func TestHostCPUHoldRearmAndMissingData(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigHostCPU, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0),
		Conditions: Conditions{ThresholdPercent: 90, HoldMinutes: 5}})
	t0 := h.now
	step := func(d time.Duration, vals ...infra.LatestValue) int {
		h.now = t0.Add(d)
		h.metrics(7, nil, h.now, vals...)
		return len(h.drain())
	}
	if n := step(0, cpu(95)); n != 0 {
		t.Fatal("fired before the hold time")
	}
	if n := step(2*time.Minute, cpu(96)); n != 0 {
		t.Fatal("fired before the hold time")
	}
	// A report without CPU utilization is "no data": it resets the hold
	// instead of counting as 0 % or as still high.
	if n := step(3*time.Minute, val(agentproto.MemPercent, "", 40)); n != 0 {
		t.Fatal("missing CPU value fired")
	}
	if n := step(6*time.Minute, cpu(95)); n != 0 {
		t.Fatal("hold was not reset by the missing value")
	}
	if n := step(10*time.Minute, cpu(97)); n != 0 {
		t.Fatal("fired before 5 minutes of continuous readings")
	}
	h.now = t0.Add(11 * time.Minute)
	h.metrics(7, nil, h.now, cpu(98))
	jobs := h.drain()
	if len(jobs) != 1 {
		t.Fatalf("after the hold: %d deliveries", len(jobs))
	}
	f := jobs[0].ev.Fields
	if f["Percent"] != 98.0 || f["ThresholdPercent"] != 90.0 || f["HeldFor"] != "5m" || f["Agent"] != "nas" || jobs[0].ev.ServerName != "" {
		t.Fatalf("fields: %+v server %q", f, jobs[0].ev.ServerName)
	}
	if n := step(12*time.Minute, cpu(99)); n != 0 {
		t.Fatal("fired twice in one episode")
	}
	// No data while fired keeps the episode: no new notification after.
	if n := step(13 * time.Minute); n != 0 {
		t.Fatal("empty report fired")
	}
	if n := step(14*time.Minute, cpu(99)); n != 0 {
		t.Fatal("missing data ended the episode")
	}
	// A reading below the threshold re-arms.
	step(15*time.Minute, cpu(20))
	step(16*time.Minute, cpu(95))
	if n := step(21*time.Minute, cpu(95)); n != 1 {
		t.Fatalf("after re-arming: %d deliveries", n)
	}
}

func TestGPUAndDiskOnlyMatchReportedMetrics(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigGPU, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0), Conditions: Conditions{ThresholdPercent: 80}})
	h.rule(RuleInput{Trigger: TrigDiskLow, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0), Conditions: Conditions{MinFreeGiB: 10}})

	// A host without a GPU and with only disk percentages: nothing can match.
	h.metrics(1, nil, h.now, cpu(99), val(agentproto.DiskPercent, "/", 99))
	if n := len(h.drain()); n != 0 {
		t.Fatalf("no GPU / no free bytes: %d deliveries", n)
	}

	// Encoder busy on one GPU; utilization below the threshold.
	h.now = h.now.Add(time.Minute)
	h.metrics(1, nil, h.now, val(agentproto.GPUUtilPercent, "GPU 0", 30), val(agentproto.GPUEncPercent, "GPU 0", 85),
		val(agentproto.DiskUsedBytes, "/srv", 95*gib), val(agentproto.DiskTotalBytes, "/srv", 100*gib),
		val(agentproto.DiskUsedBytes, "/", 10*gib), val(agentproto.DiskTotalBytes, "/", 100*gib))
	jobs := h.drain()
	if len(jobs) != 2 {
		t.Fatalf("deliveries: %d", len(jobs))
	}
	for _, j := range jobs {
		switch j.ev.Trigger {
		case TrigGPU:
			if j.ev.Fields["Metric"] != "encoder" || j.ev.Fields["GPU"] != "GPU 0" {
				t.Fatalf("gpu fields %+v", j.ev.Fields)
			}
		case TrigDiskLow:
			if j.ev.Fields["Mount"] != "/srv" || j.ev.Fields["Free"] != "5.0 GiB" || !strings.Contains(j.ev.Fields["Reason"].(string), "free (threshold 10 GiB)") {
				t.Fatalf("disk fields %+v", j.ev.Fields)
			}
			r := render(Template{}, j.ev, nil, false)
			if !strings.Contains(r.Body, "/srv on nas (Home): 5.0 GiB free (threshold 10 GiB). 5.0 GiB free of 100.0 GiB.") {
				t.Fatalf("disk body %q", r.Body)
			}
		default:
			t.Fatalf("unexpected trigger %s", j.ev.Trigger)
		}
	}
}

func TestInfraRoutingByLinkedServerAndAgentFilter(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	a1, a2 := h.addAgent("one"), h.addAgent("two")
	all := h.rule(RuleInput{Name: "all", Trigger: TrigHostMemory, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0)})
	home := h.rule(RuleInput{Name: "home", Trigger: TrigHostMemory, ServerIDs: []int64{h.server}, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0)})
	only := h.rule(RuleInput{Name: "only a2", Trigger: TrigHostMemory, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0),
		Conditions: Conditions{Agents: []int64{a2}}})
	mem := val(agentproto.MemPercent, "", 95)

	rulesOf := func(jobs []*job) []int64 {
		var ids []int64
		for _, j := range jobs {
			ids = append(ids, j.ruleID)
		}
		slices.Sort(ids)
		return ids
	}
	// Unlinked agent: only rules covering every server.
	h.metrics(a1, nil, h.now, mem)
	if got := rulesOf(h.drain()); !slices.Equal(got, []int64{all}) {
		t.Fatalf("unlinked agent matched rules %v", got)
	}
	// Agent linked to the Home server: the Home rule matches too, and the
	// server name is filled in.
	h.metrics(a2, i64p(h.server), h.now, mem)
	jobs := h.drain()
	if got := rulesOf(jobs); !slices.Equal(got, []int64{all, home, only}) {
		t.Fatalf("linked agent matched rules %v", got)
	}
	if jobs[0].ev.ServerName != "Home" {
		t.Fatalf("server name %q", jobs[0].ev.ServerName)
	}
	// Unknown agent ids are rejected when saving.
	if _, err := h.s.Store.CreateRule(h.ctx, RuleInput{Name: "x", Trigger: TrigHostCPU, ChannelIDs: []int64{ch}, Conditions: Conditions{Agents: []int64{999}}}); err == nil {
		t.Fatal("unknown agent accepted")
	}
	// Conditions of other triggers are rejected.
	if _, err := h.s.Store.CreateRule(h.ctx, RuleInput{Name: "x", Trigger: TrigHostCPU, ChannelIDs: []int64{ch}, Conditions: Conditions{Checks: []int64{1}}}); err == nil {
		t.Fatal("checks accepted for high_cpu")
	}
	if _, err := h.s.Store.CreateRule(h.ctx, RuleInput{Name: "x", Trigger: TrigHostCPU, ChannelIDs: []int64{ch}, Conditions: Conditions{ThresholdPercent: 120}}); err == nil {
		t.Fatal("threshold above 100 accepted")
	}
}

func (h *harness) agentState(agent int64, status, prev string, lastSeen time.Time) {
	h.s.handleHub(h.ctx, events.Event{Topic: events.TopicAgentStatus, At: h.now, Data: infra.AgentStatusEvent{
		AgentID: agent, Name: "edge", Location: "Frankfurt", Status: status, Previous: prev, LastSeenAt: lastSeen.UnixMilli()}})
}

func TestAgentOfflineHoldAndBackOnline(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigAgentOffline, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0), Conditions: Conditions{HoldMinutes: 10}})
	h.rule(RuleInput{Trigger: TrigAgentOnline, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0), Conditions: Conditions{HoldMinutes: 10}})
	t0 := h.now
	lastSeen := t0.Add(-2 * time.Minute)

	// A short outage notifies neither way.
	h.agentState(3, infra.StatusOffline, infra.StatusOnline, lastSeen)
	h.now = t0.Add(3 * time.Minute)
	h.s.checkInfraHolds(h.ctx)
	h.agentState(3, infra.StatusOnline, infra.StatusOffline, time.Time{})
	h.now = t0.Add(20 * time.Minute)
	h.s.checkInfraHolds(h.ctx)
	if n := len(h.drain()); n != 0 {
		t.Fatalf("short outage: %d deliveries", n)
	}

	// A long one notifies once the hold has passed, then on return.
	t1 := h.now
	h.agentState(3, infra.StatusOffline, infra.StatusOnline, t1.Add(-time.Minute))
	h.now = t1.Add(5 * time.Minute)
	h.s.checkInfraHolds(h.ctx)
	if n := len(h.drain()); n != 0 {
		t.Fatal("offline notified before the hold time")
	}
	h.now = t1.Add(10 * time.Minute)
	h.s.checkInfraHolds(h.ctx)
	jobs := h.drain()
	if len(jobs) != 1 || jobs[0].ev.Trigger != TrigAgentOffline || jobs[0].ev.Fields["OfflineFor"] != "11m" {
		t.Fatalf("offline: %+v", jobs)
	}
	h.now = t1.Add(30 * time.Minute)
	h.agentState(3, infra.StatusOnline, infra.StatusOffline, time.Time{})
	jobs = h.drain()
	if len(jobs) != 1 || jobs[0].ev.Trigger != TrigAgentOnline || jobs[0].ev.Fields["DownFor"] != "31m" {
		t.Fatalf("online: %+v", jobs)
	}
	r := render(Template{}, jobs[0].ev, nil, false)
	if r.Title != "Monitoring agent back online: edge" || !strings.Contains(r.Body, "edge (Frankfurt) is reporting to Waywatch again after 31m offline.") {
		t.Fatalf("rendered %q / %q", r.Title, r.Body)
	}

	// Revoking an offline agent cancels its pending notification.
	h.agentState(3, infra.StatusOffline, infra.StatusOnline, h.now)
	h.agentState(3, infra.StatusRevoked, infra.StatusOffline, time.Time{})
	h.now = h.now.Add(time.Hour)
	h.s.checkInfraHolds(h.ctx)
	if n := len(h.drain()); n != 0 {
		t.Fatal("revoked agent notified")
	}
}

func (h *harness) probe(check int64, server *int64, status, prev string, failing, okLocs []string) {
	h.s.handleHub(h.ctx, events.Event{Topic: events.TopicProbeStatus, ServerID: serverOf(server), At: h.now, Data: infra.ProbeStatusEvent{
		CheckID: check, CheckName: "Public URL", Kind: agentproto.ProbeHTTP, Target: "https://media.example.test/health", ServerID: server,
		Status: status, Previous: prev, FailingLocations: failing, OKLocations: okLocs}})
}

func TestProbeFailureDistinguishesRegionalAndDown(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigProbeFailure, ChannelIDs: []int64{ch}})
	downOnly := h.rule(RuleInput{Name: "down only", Trigger: TrigProbeFailure, ChannelIDs: []int64{ch}, Conditions: Conditions{ProbeStatuses: []string{"down"}}})
	h.rule(RuleInput{Trigger: TrigProbeRecovered, ChannelIDs: []int64{ch}})
	t0 := h.now

	h.s.handleHub(h.ctx, events.Event{Topic: events.TopicProbeResult, At: h.now, Data: infra.ProbeResultEvent{CheckID: 4, Location: "Singapore", Error: "dial tcp: i/o timeout"}})
	h.probe(4, nil, infra.CheckPartial, infra.CheckOK, []string{"Singapore"}, []string{"Europe", "Home"})
	jobs := h.drain()
	if len(jobs) != 1 {
		t.Fatalf("partial: %d deliveries", len(jobs))
	}
	r := render(Template{}, jobs[0].ev, nil, false)
	if r.Severity != SevWarning || r.Title != "Probe failing regionally: Public URL" ||
		!strings.Contains(r.Body, "fails from 1 of 3 locations (Singapore) and succeeds from Europe, Home") ||
		!strings.Contains(r.Body, "Last error: Singapore: dial tcp: i/o timeout") {
		t.Fatalf("partial rendered %s %q / %q", r.Severity, r.Title, r.Body)
	}

	h.now = t0.Add(2 * time.Minute)
	h.probe(4, nil, infra.CheckDown, infra.CheckPartial, []string{"Europe", "Home", "Singapore"}, nil)
	jobs = h.drain()
	if len(jobs) != 2 {
		t.Fatalf("down: %d deliveries", len(jobs))
	}
	for _, j := range jobs {
		r := render(Template{}, j.ev, nil, false)
		if r.Severity != SevCritical || r.Title != "Probe failing from every location: Public URL" || j.ev.Fields["Scope"] != "all locations" {
			t.Fatalf("down rendered %s %q", r.Severity, r.Title)
		}
		if j.ev.Fields["FailingFor"] != "2m" {
			t.Fatalf("failing for %v", j.ev.Fields["FailingFor"])
		}
	}
	if !slices.ContainsFunc(jobs, func(j *job) bool { return j.ruleID == downOnly }) {
		t.Fatal("down-only rule did not fire for down")
	}

	h.now = t0.Add(9 * time.Minute)
	h.probe(4, nil, infra.CheckOK, infra.CheckDown, nil, []string{"Europe", "Home", "Singapore"})
	jobs = h.drain()
	if len(jobs) != 1 || jobs[0].ev.Trigger != TrigProbeRecovered || jobs[0].ev.Fields["Previous"] != "down" || jobs[0].ev.Fields["DownFor"] != "9m" {
		t.Fatalf("recovered: %+v", jobs)
	}
	// unknown -> ok without a failure is not a recovery.
	h.probe(5, nil, infra.CheckOK, infra.CheckUnknown, nil, []string{"Home"})
	if n := len(h.drain()); n != 0 {
		t.Fatal("recovery without failure")
	}
}

func TestProbeFailureHoldWaitsForPersistentFailure(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigProbeFailure, ChannelIDs: []int64{ch}, Conditions: Conditions{HoldMinutes: 5}})
	h.rule(RuleInput{Trigger: TrigProbeRecovered, ChannelIDs: []int64{ch}, Conditions: Conditions{HoldMinutes: 5}})
	t0 := h.now
	h.probe(6, nil, infra.CheckDown, infra.CheckOK, []string{"Home"}, nil)
	h.now = t0.Add(time.Minute)
	h.probe(6, nil, infra.CheckOK, infra.CheckDown, nil, []string{"Home"})
	h.now = t0.Add(10 * time.Minute)
	h.s.checkInfraHolds(h.ctx)
	if n := len(h.drain()); n != 0 {
		t.Fatalf("flap notified %d times", n)
	}
	h.probe(6, nil, infra.CheckDown, infra.CheckOK, []string{"Home"}, nil)
	// Still failing (results went stale) when the hold is due.
	h.now = t0.Add(12 * time.Minute)
	h.probe(6, nil, infra.CheckUnknown, infra.CheckDown, nil, nil)
	h.now = t0.Add(15 * time.Minute)
	h.s.checkInfraHolds(h.ctx)
	if n := len(h.drain()); n != 0 {
		t.Fatal("notified while the status is unknown")
	}
	h.probe(6, nil, infra.CheckDown, infra.CheckUnknown, []string{"Home"}, nil)
	jobs := h.drain()
	if len(jobs) != 1 || jobs[0].ev.Fields["FailingFor"] != "5m" {
		t.Fatalf("after hold: %+v", jobs)
	}
}

func TestInfraMaintenanceSuppressesLinkedAlerts(t *testing.T) {
	h := newHarness(t)
	start := h.now
	h.s.opts.Maintenance = fixedMaintenance{server: h.server, from: start.Add(-time.Minute), to: start.Add(30 * time.Minute)}
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigHostCPU, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0)})
	h.rule(RuleInput{Trigger: TrigProbeFailure, ChannelIDs: []int64{ch}})

	h.metrics(1, i64p(h.server), h.now, cpu(99))
	h.now = start.Add(time.Minute)
	h.metrics(1, i64p(h.server), h.now, cpu(99))
	h.probe(2, i64p(h.server), infra.CheckDown, infra.CheckOK, []string{"Home"}, nil)
	if n := len(h.drain()); n != 0 {
		t.Fatalf("maintenance: %d deliveries", n)
	}
	sup := 0
	for _, d := range h.deliveries("suppressed") {
		if d.Reason == "maintenance" {
			sup++
		}
	}
	if sup != 2 {
		t.Fatalf("suppressed rows: %d (want one per alert)", sup)
	}
	// Unlinked agents are not covered by the server's window.
	h.metrics(9, nil, h.now, cpu(99))
	if n := len(h.drain()); n != 1 {
		t.Fatalf("unlinked agent during maintenance: %d", n)
	}
	// A resource condition that still holds after the window notifies.
	h.now = start.Add(40 * time.Minute)
	h.metrics(1, i64p(h.server), h.now, cpu(99))
	if n := len(h.drain()); n != 1 {
		t.Fatalf("after maintenance: %d", n)
	}
}

func TestInfraTriggerFieldsMatchSamples(t *testing.T) {
	for _, ti := range Triggers() {
		if !ti.Infrastructure {
			continue
		}
		if !ti.Available || defaults[ti.ID].title == "" {
			t.Fatalf("%s: not available or no default template", ti.ID)
		}
		f, ok := infraSample(ti.ID)
		if !ok {
			t.Fatalf("%s: no sample", ti.ID)
		}
		common := map[string]bool{}
		for _, c := range CommonFields {
			common[c.Name] = true
		}
		documented := map[string]bool{}
		for _, fd := range ti.Fields {
			documented[fd.Name] = true
			if !common[fd.Name] {
				if _, ok := f[fd.Name]; !ok {
					t.Fatalf("%s: documented field %s missing from the sample", ti.ID, fd.Name)
				}
			}
		}
		for k := range f {
			if !documented[k] {
				t.Fatalf("%s: sample field %s is not documented", ti.ID, k)
			}
		}
	}
}

func TestHostCPUReportGapRestartsHold(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigHostCPU, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0),
		Conditions: Conditions{ThresholdPercent: 90, HoldMinutes: 10}})
	t0 := h.now
	h.metrics(7, nil, t0, cpu(95))
	// The agent stopped reporting for longer than its stale limit; the
	// readings before the gap do not count towards the hold.
	h.metrics(7, nil, t0.Add(9*time.Minute), cpu(95))
	h.metrics(7, nil, t0.Add(12*time.Minute), cpu(95))
	if n := len(h.drain()); n != 0 {
		t.Fatalf("hold counted across a reporting gap: %d", n)
	}
	h.metrics(7, nil, t0.Add(15*time.Minute), cpu(95))
	h.metrics(7, nil, t0.Add(19*time.Minute), cpu(95))
	if n := len(h.drain()); n != 1 {
		t.Fatalf("after 10 minutes of reports: %d", n)
	}
}
