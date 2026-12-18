package notify

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
	"github.com/TaakoOfficial/waywatch/internal/infra"
)

func TestTemperatureSourcesSensorsAndHysteresis(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigTemperature, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0),
		Conditions: Conditions{ThresholdCelsius: 80, Hysteresis: 5, TempSources: []string{"sensor"}}})
	gpuOnly := h.rule(RuleInput{Name: "gpu", Trigger: TrigTemperature, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0),
		Conditions: Conditions{TempSources: []string{"gpu"}, Sensors: []string{"gpu 0"}}})
	pkg := "coretemp Package id 0"
	temps := func(c, g float64) {
		h.now = h.now.Add(time.Minute)
		h.metrics(1, nil, h.now, val(agentproto.TempCelsius, pkg, c), val(agentproto.GPUTempCelsius, "GPU 0", g), val(agentproto.GPUTempCelsius, "GPU 1", 99))
	}
	temps(82, 70)
	jobs := h.drain()
	if len(jobs) != 1 || jobs[0].ev.Fields["Sensor"] != pkg || jobs[0].ev.Fields["Celsius"] != 82.0 || jobs[0].ev.Fields["Source"] != "sensor" {
		t.Fatalf("sensor: %+v", jobs)
	}
	r := render(Template{}, jobs[0].ev, nil, false)
	if !strings.Contains(r.Body, "Temperature sensor coretemp Package id 0 on nas (Home) is at 82 °C, at or above the 80 °C threshold.") {
		t.Fatalf("body %q", r.Body)
	}
	// Within the hysteresis band the episode stays open; below it re-arms.
	temps(77, 70)
	temps(81, 70)
	if n := len(h.drain()); n != 0 {
		t.Fatalf("re-armed inside the hysteresis band: %d", n)
	}
	temps(74, 70)
	temps(81, 90) // GPU 0 over the default 85 °C; GPU 1 is filtered out
	jobs = h.drain()
	if len(jobs) != 2 || !slices.ContainsFunc(jobs, func(j *job) bool { return j.ruleID == gpuOnly && j.ev.Fields["Sensor"] == "GPU 0" }) {
		t.Fatalf("after re-arm: %d", len(jobs))
	}
	// Validation.
	for _, c := range []Conditions{{ThresholdCelsius: 200}, {Hysteresis: 90}, {TempSources: []string{"disk"}}} {
		if _, err := h.s.Store.CreateRule(h.ctx, RuleInput{Name: "x", Trigger: TrigTemperature, ChannelIDs: []int64{ch}, Conditions: c}); err == nil {
			t.Fatalf("accepted %+v", c)
		}
	}
}

func TestSwapOnlyWhenReported(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigSwap, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0)})
	// A host without swap reports no percentage: never a match.
	h.metrics(1, nil, h.now, val(agentproto.SwapTotalBytes, "", 0), cpu(99))
	if n := len(h.drain()); n != 0 {
		t.Fatal("host without swap matched")
	}
	// Windows reports only the percentage.
	h.metrics(2, nil, h.now, val(agentproto.SwapPercent, "", 95))
	jobs := h.drain()
	if len(jobs) != 1 || jobs[0].ev.Fields["Used"] != "" || jobs[0].ev.Fields["Percent"] != 95.0 {
		t.Fatalf("swap: %+v", jobs)
	}
}

func TestNetworkThroughputDirectionsAndCounterResets(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigNetThroughput, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0),
		Conditions: Conditions{MinMbps: 100, Directions: []string{"tx"}, Interfaces: []string{"ETH0"}, HoldMinutes: 4}})
	t0 := h.now
	report := func(m time.Duration, vals ...map[string]float64) int {
		h.now = t0.Add(m * time.Minute)
		h.metrics(1, nil, h.now, toVals(vals...)...)
		return len(h.drain())
	}
	// 15 MB/s = 120 Mbit/s sent on eth0; received traffic and eth1 do not count.
	busy := map[string]float64{agentproto.NetTxBPS + "|eth0": 15e6, agentproto.NetRxBPS + "|eth0": 50e6, agentproto.NetTxBPS + "|eth1": 50e6}
	if report(0, busy) != 0 || report(2, busy) != 0 {
		t.Fatal("fired before the hold")
	}
	// The agent restarted (or a counter went backwards): no rate in this
	// sample. Missing data restarts the pending hold instead of counting.
	if report(3, map[string]float64{agentproto.CPUPercent + "|": 5}) != 0 {
		t.Fatal("missing rate fired")
	}
	if report(5, busy) != 0 || report(8, busy) != 0 {
		t.Fatal("hold counted across the missing sample")
	}
	if n := report(9, busy); n != 1 {
		t.Fatalf("after the hold: %d", n)
	}
	if _, err := h.s.Store.CreateRule(h.ctx, RuleInput{Name: "x", Trigger: TrigNetThroughput, ChannelIDs: []int64{ch}}); err == nil {
		t.Fatal("throughput rule without min_mbps accepted")
	}
	if _, err := h.s.Store.CreateRule(h.ctx, RuleInput{Name: "x", Trigger: TrigNetThroughput, ChannelIDs: []int64{ch},
		Conditions: Conditions{MinMbps: 0.01}}); err == nil {
		t.Fatal("throughput rule below 0.1 Mbit/s accepted")
	}
}

func toVals(maps ...map[string]float64) []infra.LatestValue {
	var out []infra.LatestValue
	for _, m := range maps {
		for k, v := range m {
			metric, label, _ := strings.Cut(k, "|")
			out = append(out, val(metric, label, v))
		}
	}
	return out
}

func TestNetworkErrorsPerMinute(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigNetErrors, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0), Conditions: Conditions{MinErrorsPerMinute: 5}})
	// The harness agent reports every 120 s: 8 errors are 4 per minute.
	h.metrics(1, nil, h.now, val(agentproto.NetRxErrors, "eth0", 8))
	if n := len(h.drain()); n != 0 {
		t.Fatal("4 errors/min fired at 5")
	}
	h.now = h.now.Add(2 * time.Minute)
	h.metrics(1, nil, h.now, val(agentproto.NetRxErrors, "eth0", 12))
	jobs := h.drain()
	if len(jobs) != 1 || jobs[0].ev.Fields["ErrorsPerMinute"] != 6.0 || jobs[0].ev.Fields["Errors"] != int64(12) {
		t.Fatalf("errors: %+v", jobs)
	}
	r := render(Template{}, jobs[0].ev, nil, false)
	if !strings.Contains(r.Body, "6 receive errors per minute (12 in the last report)") {
		t.Fatalf("body %q", r.Body)
	}
	// Negative values (never sent by the agent) are not data.
	h.now = h.now.Add(2 * time.Minute)
	h.metrics(1, nil, h.now, val(agentproto.NetRxErrors, "eth1", -50))
	if n := len(h.drain()); n != 0 {
		t.Fatal("negative error count matched")
	}
}

func TestContainerCPUAndMemory(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	a := h.addAgent("docker host")
	h.rule(RuleInput{Trigger: TrigContainerCPU, ServerIDs: []int64{h.server}, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0),
		Conditions: Conditions{ThresholdPercent: 150, Containers: []string{"0123456789abcdef0123"}}})
	h.rule(RuleInput{Trigger: TrigContainerMemory, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0), Conditions: Conditions{ThresholdMiB: 1024}})
	sample := []infra.LatestValue{val(agentproto.ContainerCPU, "0123456789ab", 180), val(agentproto.ContainerCPU, "ffffffffffff", 400),
		val(agentproto.ContainerMem, "0123456789ab", 1.5*gib)}
	// Not linked: the server-limited CPU rule does not apply.
	h.metrics(a, nil, h.now, sample...)
	jobs := h.drain()
	if len(jobs) != 1 || jobs[0].ev.Trigger != TrigContainerMemory || jobs[0].ev.Fields["Used"] != "1.5 GiB" {
		t.Fatalf("unlinked: %+v", jobs)
	}
	// Linked to Home: the CPU rule matches the filtered container only.
	h.metrics(a+1, i64p(h.server), h.now, sample...)
	jobs = h.drain()
	cpuJobs := 0
	for _, j := range jobs {
		if j.ev.Trigger == TrigContainerCPU {
			cpuJobs++
			if j.ev.Fields["Container"] != "0123456789ab" || j.ev.ServerName != "Home" {
				t.Fatalf("container cpu: %+v", j.ev.Fields)
			}
		}
	}
	if cpuJobs != 1 {
		t.Fatalf("container cpu deliveries: %d", cpuJobs)
	}
	if _, err := h.s.Store.CreateRule(h.ctx, RuleInput{Name: "x", Trigger: TrigContainerMemory, ChannelIDs: []int64{ch}}); err == nil {
		t.Fatal("container memory without threshold accepted")
	}
	if _, err := h.s.Store.CreateRule(h.ctx, RuleInput{Name: "x", Trigger: TrigContainerCPU, ChannelIDs: []int64{ch}, Conditions: Conditions{ThresholdPercent: 20000}}); err == nil {
		t.Fatal("container cpu above the limit accepted")
	}
	if _, err := h.s.Store.CreateRule(h.ctx, RuleInput{Name: "x", Trigger: TrigSwap, ChannelIDs: []int64{ch}, Conditions: Conditions{Containers: []string{"a"}}}); err == nil {
		t.Fatal("containers accepted for swap")
	}
}

func TestContainerStateIsListedUnavailable(t *testing.T) {
	for _, ti := range Triggers() {
		if ti.ID == "container_state" {
			if ti.Available || !strings.Contains(ti.Reason, "cgroup") {
				t.Fatalf("%+v", ti)
			}
			return
		}
	}
	t.Fatal("container_state not listed")
}
