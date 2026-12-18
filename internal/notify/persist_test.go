package notify

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/infra"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

// fakeInfra is the stored infrastructure state as resyncInfra reads it.
type fakeInfra struct {
	mu     sync.Mutex
	agents []infra.Agent
	checks []infra.ProbeStatusEvent
}

func (f *fakeInfra) ListAgents(context.Context) ([]infra.Agent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]infra.Agent{}, f.agents...), nil
}

func (f *fakeInfra) CurrentProbeStatuses(context.Context) ([]infra.ProbeStatusEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]infra.ProbeStatusEvent{}, f.checks...), nil
}

func (f *fakeInfra) setAgent(id int64, lastSeen time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ls := lastSeen.UnixMilli()
	a := infra.Agent{ID: id, Name: "edge", Location: "Frankfurt", IntervalSeconds: 30, LastSeenAt: &ls}
	for i := range f.agents {
		if f.agents[i].ID == id {
			f.agents[i] = a
			return
		}
	}
	f.agents = append(f.agents, a)
}

func (f *fakeInfra) setCheck(id int64, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := infra.ProbeStatusEvent{CheckID: id, CheckName: "Public URL", Kind: "http", Target: "https://media.example.test/health", Status: status,
		FailingLocations: []string{}, OKLocations: []string{"Home"}}
	if status != infra.CheckOK {
		p.FailingLocations, p.OKLocations = []string{"Home"}, []string{}
	}
	for i := range f.checks {
		if f.checks[i].CheckID == id {
			f.checks[i] = p
			return
		}
	}
	f.checks = append(f.checks, p)
}

// restart simulates stopping the engine and starting a new one from the same
// database. clean runs the shutdown checkpoint first; without it the stop
// is a crash.
func (h *harness) restart(clean bool) {
	h.t.Helper()
	if clean {
		h.s.checkpoint(h.ctx)
	}
	old := h.s
	box, _ := security.NewSecretBox(make([]byte, 32))
	h.s = NewService(old.Store.db, box, h.hub, old.servers, slog.New(slog.NewTextHandler(io.Discard, nil)), old.opts)
	h.s.now = func() time.Time { return h.now }
	h.s.infraSrc = old.infraSrc
	if err := h.s.Reload(h.ctx); err != nil {
		h.t.Fatal(err)
	}
	h.s.loadServers(h.ctx)
	if err := h.s.restore(h.ctx); err != nil {
		h.t.Fatal(err)
	}
}

// ensureAgent inserts agent rows with fixed ids: state of agents that do
// not exist is pruned at start.
func (h *harness) ensureAgent(ids ...int64) {
	h.t.Helper()
	for _, id := range ids {
		if _, err := h.s.Store.db.W.ExecContext(h.ctx, `INSERT OR IGNORE INTO infra_agents(id,name,created_at,updated_at) VALUES(?,?,?,?)`, id, "edge", 1, 1); err != nil {
			h.t.Fatal(err)
		}
	}
}

// ensureCheck inserts a probe check row with a fixed id.
func (h *harness) ensureCheck(id int64) {
	h.t.Helper()
	if _, err := h.s.Store.db.W.ExecContext(h.ctx, `INSERT OR IGNORE INTO infra_probe_checks(id,name,kind,target,interval_seconds,timeout_ms,config,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?)`, id, "Public URL", "http", "https://media.example.test/health", 60, 5000, "{}", 1, 1); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) stateRows(kind string) int {
	h.t.Helper()
	var n int
	if err := h.s.Store.db.R.QueryRowContext(h.ctx, `SELECT COUNT(*) FROM alert_state WHERE engine='notify' AND kind=?`, kind).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func TestRestartKeepsCooldownAndDeduplication(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigPlayStarted, ChannelIDs: []int64{ch}, CooldownSeconds: intp(600)})
	h.play(events.TopicPlayStarted, 1, "alice")
	if n := len(h.drain()); n != 1 {
		t.Fatalf("first play: %d", n)
	}
	h.restart(false)
	h.now = h.now.Add(time.Minute)
	h.play(events.TopicPlayStarted, 1, "alice") // the same occurrence again
	h.play(events.TopicPlayStarted, 2, "alice") // within the cooldown
	if n := len(h.drain()); n != 0 {
		t.Fatalf("after restart: %d deliveries (cooldown or deduplication lost)", n)
	}
	reasons := map[string]int{}
	for _, d := range h.deliveries(StatusSuppressed) {
		reasons[d.Reason]++
	}
	if reasons["duplicate"] != 1 || reasons["cooldown"] != 1 {
		t.Fatalf("suppressed: %v", reasons)
	}
	h.now = h.now.Add(10 * time.Minute)
	h.restart(true)
	h.play(events.TopicPlayStarted, 3, "alice")
	if n := len(h.drain()); n != 1 {
		t.Fatalf("after the cooldown: %d", n)
	}
}

func TestRestartKeepsPendingEscalationAndSendsItOnce(t *testing.T) {
	h := newHarness(t)
	main, esc := h.webhook("main"), h.webhook("oncall")
	h.rule(RuleInput{Trigger: TrigServerOffline, ChannelIDs: []int64{main}, Escalation: &Escalation{AfterMinutes: 10, ChannelIDs: []int64{esc}}})
	t0 := h.now
	if _, err := h.s.servers.SetStatus(h.ctx, h.server, "offline", "refused", 0, false); err != nil {
		t.Fatal(err)
	}
	h.s.Store.db.W.ExecContext(h.ctx, `UPDATE servers SET status_changed_at=? WHERE id=?`, t0.UnixMilli(), h.server)
	h.status(h.server, "offline")
	if n := len(h.drain()); n != 1 {
		t.Fatalf("offline: %d", n)
	}
	if h.stateRows(kindEscalation) != 1 {
		t.Fatal("escalation not stored")
	}

	h.now = t0.Add(5 * time.Minute)
	h.restart(false)
	h.now = t0.Add(12 * time.Minute)
	// Due, but no poll since the restart: the server may have come back.
	h.s.checkEscalations(h.ctx)
	if n := len(h.drain()); n != 0 {
		t.Fatalf("escalated before a poll confirmed the outage: %d", n)
	}
	// After a restart the tracker reports "degraded" once, then offline: the
	// same outage, so no second offline notification.
	h.status(h.server, "degraded")
	h.status(h.server, "offline")
	if n := len(h.drain()); n != 0 {
		t.Fatalf("outage notified again after the restart: %d", n)
	}
	h.s.checkEscalations(h.ctx)
	jobs := h.drain()
	if len(jobs) != 1 || !jobs[0].ev.Escalation || jobs[0].channelID != esc || jobs[0].ev.Fields["OfflineFor"] != "12m" {
		t.Fatalf("escalation after restart: %+v", jobs)
	}
	h.restart(true)
	h.now = t0.Add(30 * time.Minute)
	h.status(h.server, "offline")
	h.s.checkEscalations(h.ctx)
	if n := len(h.drain()); n != 0 {
		t.Fatalf("escalation sent twice: %d", n)
	}
	if h.stateRows(kindEscalation) != 0 {
		t.Fatal("sent escalation still stored")
	}
}

func TestRestartDropsEscalationWhenServerCameBack(t *testing.T) {
	h := newHarness(t)
	main, esc := h.webhook("main"), h.webhook("oncall")
	h.rule(RuleInput{Trigger: TrigServerOffline, ChannelIDs: []int64{main}, Escalation: &Escalation{AfterMinutes: 10, ChannelIDs: []int64{esc}}})
	h.s.servers.SetStatus(h.ctx, h.server, "offline", "refused", 0, false)
	h.status(h.server, "offline")
	h.drain()
	h.restart(false)
	h.now = h.now.Add(20 * time.Minute)
	h.status(h.server, "online") // the first poll after the restart
	h.s.checkEscalations(h.ctx)
	for _, j := range h.drain() {
		if j.ev.Escalation {
			t.Fatal("escalated a server that came back")
		}
	}
}

func TestRestartHostEpisodeIsNotSentAgain(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	h.ensureAgent(7)
	h.rule(RuleInput{Trigger: TrigHostCPU, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0)})
	h.metrics(7, nil, h.now, cpu(95))
	if n := len(h.drain()); n != 1 {
		t.Fatalf("first: %d", n)
	}
	for _, clean := range []bool{true, false} {
		h.restart(clean)
		h.now = h.now.Add(2 * time.Minute)
		h.metrics(7, nil, h.now, cpu(97))
		if n := len(h.drain()); n != 0 {
			t.Fatalf("episode sent again after restart (clean %v)", clean)
		}
	}
	h.now = h.now.Add(2 * time.Minute)
	h.metrics(7, nil, h.now, cpu(20))
	h.restart(false)
	h.now = h.now.Add(2 * time.Minute)
	h.metrics(7, nil, h.now, cpu(95))
	if n := len(h.drain()); n != 1 {
		t.Fatalf("re-armed before the restart: %d", n)
	}
}

func TestRestartHoldContinuesOnlyIfDataResumesInTime(t *testing.T) {
	setup := func() (*harness, time.Time) {
		h := newHarness(t)
		h.ensureAgent(7)
		ch := h.webhook("hook")
		h.rule(RuleInput{Trigger: TrigHostCPU, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0), Conditions: Conditions{HoldMinutes: 10}})
		t0 := h.now
		for _, m := range []time.Duration{0, 2, 4} {
			h.now = t0.Add(m * time.Minute)
			h.metrics(7, nil, h.now, cpu(95))
		}
		return h, t0
	}
	// Clean stop at 4 min, quick restart: the hold started at 0 continues.
	h, t0 := setup()
	h.restart(true)
	for _, m := range []time.Duration{6, 8} {
		h.now = t0.Add(m * time.Minute)
		h.metrics(7, nil, h.now, cpu(95))
	}
	if n := len(h.drain()); n != 0 {
		t.Fatal("fired before the hold")
	}
	h.now = t0.Add(10 * time.Minute)
	h.metrics(7, nil, h.now, cpu(95))
	if n := len(h.drain()); n != 1 {
		t.Fatalf("hold across a clean restart: %d", n)
	}

	// Crash at 4 min: the stored last reading is the hold's start (0), and
	// the first reading after the restart comes 8 min later, more than the
	// stale limit (3 x 120 s + 15 s): the hold starts again.
	h, t0 = setup()
	h.restart(false)
	h.now = t0.Add(8 * time.Minute)
	h.metrics(7, nil, h.now, cpu(95))
	h.now = t0.Add(12 * time.Minute)
	h.metrics(7, nil, h.now, cpu(95))
	if n := len(h.drain()); n != 0 {
		t.Fatal("hold counted across the downtime")
	}
	h.now = t0.Add(18 * time.Minute)
	h.metrics(7, nil, h.now, cpu(95))
	if n := len(h.drain()); n != 1 {
		t.Fatalf("restarted hold: %d", n)
	}

	// The condition no longer holds when data resumes: the hold is gone.
	h, t0 = setup()
	h.restart(true)
	h.now = t0.Add(5 * time.Minute)
	h.metrics(7, nil, h.now, cpu(10))
	h.now = t0.Add(6 * time.Minute)
	h.metrics(7, nil, h.now, cpu(95))
	h.now = t0.Add(10 * time.Minute)
	h.metrics(7, nil, h.now, cpu(95))
	if n := len(h.drain()); n != 0 {
		t.Fatal("hold survived a reading below the threshold")
	}
}

func TestRestartAgentOfflineHoldWaitsForCurrentState(t *testing.T) {
	h := newHarness(t)
	src := &fakeInfra{}
	h.s.UseInfra(src)
	h.ensureAgent(3, 5)
	h.ensureCheck(9)
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigAgentOffline, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0), Conditions: Conditions{HoldMinutes: 10}})
	h.rule(RuleInput{Trigger: TrigAgentOnline, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0)})
	t0 := h.now
	lastSeen := t0.Add(-time.Minute)
	src.setAgent(3, lastSeen)
	h.agentState(3, infra.StatusOffline, infra.StatusOnline, lastSeen)
	if h.stateRows(kindHold) != 1 {
		t.Fatal("hold not stored")
	}
	h.now = t0.Add(3 * time.Minute)
	h.restart(false)
	h.now = t0.Add(11 * time.Minute)
	h.s.checkInfraHolds(h.ctx)
	if n := len(h.drain()); n != 0 {
		t.Fatal("restored hold fired before the agent's state was read again")
	}
	h.s.resyncInfra(h.ctx) // Waywatch has run 8 min: the agent is still offline
	h.s.checkInfraHolds(h.ctx)
	jobs := h.drain()
	if len(jobs) != 1 || jobs[0].ev.Trigger != TrigAgentOffline || jobs[0].ev.Fields["OfflineFor"] != "12m" || jobs[0].ev.Fields["Agent"] != "edge" {
		t.Fatalf("offline after restart: %+v", jobs)
	}
	// Another restart neither resends nor loses the outage.
	h.now = t0.Add(20 * time.Minute)
	h.restart(true)
	h.now = t0.Add(25 * time.Minute)
	h.s.resyncInfra(h.ctx)
	h.s.checkInfraHolds(h.ctx)
	if n := len(h.drain()); n != 0 {
		t.Fatalf("offline sent again: %d", n)
	}
	// The agent comes back while Waywatch is stopped.
	h.restart(true)
	src.setAgent(3, h.now)
	h.agentState(3, infra.StatusOnline, infra.StatusOffline, h.now) // infra publishes it after the restart
	jobs = h.drain()
	if len(jobs) != 1 || jobs[0].ev.Trigger != TrigAgentOnline {
		t.Fatalf("back online: %+v", jobs)
	}
	h.s.resyncInfra(h.ctx)
	if n := len(h.drain()); n != 0 {
		t.Fatal("back online notified twice")
	}
}

func TestResyncFindsOutagesAndRecoveriesWhileStopped(t *testing.T) {
	h := newHarness(t)
	src := &fakeInfra{}
	h.s.UseInfra(src)
	h.ensureAgent(3, 5)
	h.ensureCheck(9)
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigAgentOffline, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0)})
	h.rule(RuleInput{Trigger: TrigAgentOnline, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0)})
	h.rule(RuleInput{Trigger: TrigProbeFailure, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0)})
	h.rule(RuleInput{Trigger: TrigProbeRecovered, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0)})
	t0 := h.now
	// Seen online and the check failing before the stop.
	h.metrics(5, nil, t0, cpu(10))
	h.probe(9, nil, infra.CheckDown, infra.CheckOK, []string{"Home"}, nil)
	if n := len(h.drain()); n != 1 {
		t.Fatalf("probe failure: %d", n)
	}
	h.now = t0.Add(time.Hour)
	h.restart(false)
	src.setAgent(5, t0) // has not reported since
	src.setCheck(9, infra.CheckOK)
	// Right after the start agents have had no chance to report: not offline yet.
	h.s.resyncInfra(h.ctx)
	jobs := h.drain()
	if len(jobs) != 1 || jobs[0].ev.Trigger != TrigProbeRecovered || jobs[0].ev.Fields["DownFor"] != "" || jobs[0].ev.Fields["Previous"] != "down" {
		t.Fatalf("first resync: %+v", jobs)
	}
	h.now = t0.Add(time.Hour + 3*time.Minute)
	h.s.resyncInfra(h.ctx)
	jobs = h.drain()
	if len(jobs) != 1 || jobs[0].ev.Trigger != TrigAgentOffline || jobs[0].ev.Fields["OfflineFor"] != "1h 03m" {
		t.Fatalf("outage while stopped: %+v", jobs)
	}
	h.s.resyncInfra(h.ctx)
	h.agentState(5, infra.StatusOffline, infra.StatusOnline, t0) // the late hub event
	if n := len(h.drain()); n != 0 {
		t.Fatal("outage handled twice")
	}
	// A deleted agent's state is dropped.
	src.agents = nil
	h.s.resyncInfra(h.ctx)
	if h.stateRows(kindAgent) != 0 {
		t.Fatal("deleted agent kept")
	}
}

func TestStatePrunedForDeletedRulesAndAgents(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	a := h.addAgent("nas")
	r := h.rule(RuleInput{Trigger: TrigHostCPU, ChannelIDs: []int64{ch}})
	h.metrics(a, nil, h.now, cpu(99))
	h.drain()
	if h.stateRows(kindEpisode) != 1 || h.stateRows(kindCooldown) != 1 || h.stateRows(kindAgent) != 1 {
		t.Fatal("state not stored")
	}
	if err := h.s.Store.DeleteRule(h.ctx, r); err != nil {
		t.Fatal(err)
	}
	h.s.pruneState(h.ctx)
	if h.stateRows(kindEpisode) != 0 || h.stateRows(kindCooldown) != 0 || h.stateRows(kindDedup) != 0 {
		t.Fatal("rows of a deleted rule kept")
	}
	if _, err := h.s.Store.db.W.ExecContext(h.ctx, `DELETE FROM infra_agents WHERE id=?`, a); err != nil {
		t.Fatal(err)
	}
	h.s.pruneState(h.ctx)
	if h.stateRows(kindAgent) != 0 {
		t.Fatal("rows of a deleted agent kept")
	}
	// Old rows age out.
	h.play(events.TopicPlayStarted, 1, "x")
	h.now = h.now.Add(25 * time.Hour)
	h.s.pruneState(h.ctx)
	if h.stateRows(kindDedup) != 0 {
		t.Fatal("old dedup rows kept")
	}
}

func TestWritesOnlyOnStateChanges(t *testing.T) {
	h := newHarness(t)
	ch := h.webhook("hook")
	h.ensureAgent(1)
	h.rule(RuleInput{Trigger: TrigHostCPU, ChannelIDs: []int64{ch}, Conditions: Conditions{HoldMinutes: 60}})
	h.metrics(1, nil, h.now, cpu(95))
	var before int64
	h.s.Store.db.R.QueryRowContext(h.ctx, `SELECT MAX(updated_at) FROM alert_state`).Scan(&before)
	for i := 1; i <= 8; i++ { // 8 reports within 9 minutes: below the checkpoint interval
		h.now = h.now.Add(time.Minute)
		h.metrics(1, nil, h.now, cpu(95))
	}
	var after int64
	h.s.Store.db.R.QueryRowContext(h.ctx, `SELECT MAX(updated_at) FROM alert_state`).Scan(&after)
	if after != before {
		t.Fatal("state written although nothing changed")
	}
	h.now = h.now.Add(2 * time.Minute)
	h.metrics(1, nil, h.now, cpu(95))
	h.s.Store.db.R.QueryRowContext(h.ctx, `SELECT MAX(updated_at) FROM alert_state`).Scan(&after)
	if after == before {
		t.Fatal("open episode not checkpointed after 10 minutes")
	}
	if !strings.Contains(h.s.st.infra.episodes[edgeKey(h.s.cfg.Load().rules[TrigHostCPU][0], 1)+"|cpu"].since.String(), "2026") {
		t.Fatal("episode missing")
	}
}
