package rules

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
)

// restart simulates stopping the engine and starting a new one from the same
// database; clean runs the shutdown checkpoint first.
func (h *harness) restart(clean bool) {
	h.t.Helper()
	if clean {
		h.e.checkpointState(h.ctx)
	}
	box, _ := security.NewSecretBox(make([]byte, 32))
	src := h.e.infra
	h.e = New(h.db, events.NewHub(), h.live, servers.NewStore(h.db, box), h.notifier, h.auth, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{})
	h.e.now = func() time.Time { return h.now }
	h.e.infra = src
	if err := h.e.Reload(h.ctx); err != nil {
		h.t.Fatal(err)
	}
	if err := h.e.restoreState(h.ctx); err != nil {
		h.t.Fatal(err)
	}
	h.e.refreshServers(h.ctx)
}

// step advances the clock and observes alice playing the given session ids
// (none: no sessions).
func (h *harness) step(d time.Duration, ids ...string) {
	h.now = h.now.Add(d)
	list := make([]sessions.LiveSession, 0, len(ids))
	for _, id := range ids {
		list = append(list, live(id, "alice", 0))
	}
	h.observe(list...)
}

func TestRestartDoesNotRefireOpenEpisode(t *testing.T) {
	h := newHarness(t)
	h.rule(RuleInput{Condition: CondConcurrentStreams, Params: Params{"max_streams": 1.0}, HoldSeconds: 60, CooldownSeconds: ptr(0),
		DryRun: ptr(false), Actions: notifyAction}, nil)
	h.step(0, "a", "b")
	h.step(30*time.Second, "a", "b")
	h.step(40*time.Second, "a", "b")
	if len(h.notifier.notices) != 1 {
		t.Fatalf("before restart: %d notices", len(h.notifier.notices))
	}
	h.restart(false)
	// The first evaluation after the restart has no sessions yet: the
	// restored episode waits instead of ending.
	h.now = h.now.Add(20 * time.Second)
	h.e.evaluate(h.ctx, h.now)
	h.step(30*time.Second, "a", "b")
	h.step(time.Minute, "a", "b")
	if len(h.notifier.notices) != 1 {
		t.Fatalf("open episode notified again after restart: %d", len(h.notifier.notices))
	}
	// It ends normally once the condition clears.
	h.step(15 * time.Second)
	h.step(15*time.Second, "a", "b")
	h.step(time.Minute, "a", "b")
	if len(h.notifier.notices) != 2 {
		t.Fatalf("new episode: %d", len(h.notifier.notices))
	}
}

func TestRestartHoldResumesOnlyWithinGap(t *testing.T) {
	for _, tc := range []struct {
		name   string
		clean  bool
		down   time.Duration
		resume bool
	}{
		{"clean quick restart", true, 30 * time.Second, true},
		{"long downtime", true, 5 * time.Minute, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.rule(RuleInput{Condition: CondConcurrentStreams, Params: Params{"max_streams": 1.0}, HoldSeconds: 120, CooldownSeconds: ptr(0),
				DryRun: ptr(false), Actions: notifyAction}, nil)
			h.step(0, "a", "b")
			h.step(60*time.Second, "a", "b")
			h.restart(tc.clean)
			h.step(tc.down, "a", "b")
			h.step(time.Minute+time.Second, "a", "b")
			fired := len(h.notifier.notices) == 1
			if fired != tc.resume {
				t.Fatalf("fired %v, want %v", fired, tc.resume)
			}
		})
	}
}

func TestRestartKeepsCooldown(t *testing.T) {
	h := newHarness(t)
	h.rule(RuleInput{Condition: CondConcurrentStreams, Params: Params{"max_streams": 1.0}, CooldownSeconds: ptr(3600),
		DryRun: ptr(false), Actions: notifyAction}, nil)
	h.step(0, "a", "b")
	h.step(15 * time.Second)
	if len(h.notifier.notices) != 1 {
		t.Fatal("first")
	}
	h.restart(false)
	h.step(time.Minute, "a", "b")
	if len(h.notifier.notices) != 1 {
		t.Fatal("cooldown lost on restart")
	}
	cooldown := 0
	for _, e := range h.log() {
		if e.Status == StatusCooldown {
			cooldown++
		}
	}
	if cooldown != 1 {
		t.Fatalf("cooldown log entries %d", cooldown)
	}
}

func TestRestoredEpisodeEndsAfterGraceAndStaleVersionsDropped(t *testing.T) {
	h := newHarness(t)
	r := h.rule(RuleInput{Condition: CondConcurrentStreams, Params: Params{"max_streams": 1.0}, CooldownSeconds: ptr(0),
		DryRun: ptr(false), Actions: notifyAction}, nil)
	h.step(0, "a", "b")
	h.restart(true)
	h.step(restoreGrace + time.Second) // never matched again within the grace
	h.step(15*time.Second, "a", "b")
	if len(h.notifier.notices) != 2 {
		t.Fatalf("after grace: %d", len(h.notifier.notices))
	}
	// Editing the rule makes its stored episodes stale.
	var n int
	r.UpdatedAt++
	if err := h.e.Store.Update(h.ctx, r.ID, r); err != nil {
		t.Fatal(err)
	}
	h.restart(false)
	h.db.R.QueryRowContext(h.ctx, `SELECT COUNT(*) FROM alert_state WHERE engine='rules' AND kind='episode'`).Scan(&n)
	if n != 0 {
		t.Fatalf("stale episode rows: %d", n)
	}
	if err := h.e.Store.Delete(h.ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	h.e.pruneState(h.ctx)
	h.db.R.QueryRowContext(h.ctx, `SELECT COUNT(*) FROM alert_state WHERE engine='rules'`).Scan(&n)
	if n != 0 {
		t.Fatalf("rows of a deleted rule: %d", n)
	}
}

func TestNewInfraConditions(t *testing.T) {
	now := t0.Add(time.Hour)
	w := infraWorld(
		host(1, 1, now, lv(agentproto.TempCelsius, "coretemp Package id 0", 90), lv(agentproto.GPUTempCelsius, "GPU 0", 70),
			lv(agentproto.SwapPercent, "", 95), lv(agentproto.NetTxBPS, "eth0", 20e6), lv(agentproto.NetRxBPS, "eth0", 1e6),
			lv(agentproto.NetRxErrors, "eth0", 5), lv(agentproto.ContainerCPU, "0123456789ab", 250), lv(agentproto.ContainerMem, "0123456789ab", 2<<30)),
		host(2, 0, now, lv(agentproto.CPUPercent, "", 10)), // reports none of them
	)
	check := func(in RuleInput, eval Evaluator, want ...string) {
		t.Helper()
		r := mustRule(t, in)
		if got := subjects(eval(r, w)); !eq(got, want) {
			t.Fatalf("%s: %v, want %v", in.Condition, got, want)
		}
	}
	check(RuleInput{Condition: CondHostTemperature}, evalHostTemperature, "agent:1:temp:sensor:coretemp Package id 0")
	check(RuleInput{Condition: CondHostTemperature, Params: Params{"source": "gpu", "max_celsius": 60.0}}, evalHostTemperature, "agent:1:temp:gpu:GPU 0")
	check(RuleInput{Condition: CondHostSwap}, evalHostSwap, "agent:1")
	check(RuleInput{Condition: CondNetworkThroughput, Params: Params{"min_mbps": 100.0}}, evalNetworkThroughput, "agent:1:net:tx:eth0")
	check(RuleInput{Condition: CondNetworkThroughput, Params: Params{"min_mbps": 100.0, "direction": "rx"}}, evalNetworkThroughput)
	// 5 errors in a 30 s interval are 10 per minute.
	check(RuleInput{Condition: CondNetworkErrors, Params: Params{"min_errors_per_minute": 10.0}}, evalNetworkErrors, "agent:1:net:rx:eth0")
	check(RuleInput{Condition: CondNetworkErrors, Params: Params{"min_errors_per_minute": 11.0}}, evalNetworkErrors)
	check(RuleInput{Condition: CondContainerCPU, Params: Params{"max_percent": 200.0, "containers": []any{"0123456789abcdef"}}}, evalContainerCPU, "agent:1:container:0123456789ab")
	check(RuleInput{Condition: CondContainerMemory, Params: Params{"max_mib": 1024.0}}, evalContainerMemory, "agent:1:container:0123456789ab")
	check(RuleInput{Condition: CondContainerMemory, Params: Params{"max_mib": 1024.0}, Filters: Filters{ServerIDs: []int64{2}}}, evalContainerMemory)
	if _, err := Normalize(RuleInput{Name: "x", Condition: CondNetworkThroughput, Actions: notifyAction}); err == nil {
		t.Fatal("throughput without min_mbps accepted")
	}
	if _, err := Normalize(RuleInput{Name: "x", Condition: CondContainerCPU, Actions: []Action{{Kind: ActStop}}}); err == nil {
		t.Fatal("stop accepted for an infrastructure condition")
	}
	if d, _ := Lookup(CondContainerState); d.Available || d.Reason == "" {
		t.Fatal("container_state must be listed unavailable with a reason")
	}
}
