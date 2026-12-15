package notify

import (
	"testing"
	"time"
)

type fixedMaintenance struct {
	server   int64
	from, to time.Time
}

func (m fixedMaintenance) InMaintenance(serverID int64, at time.Time) bool {
	return serverID == m.server && !at.Before(m.from) && at.Before(m.to)
}

func TestMaintenanceSuppressesAvailabilityNotifications(t *testing.T) {
	h := newHarness(t)
	h.s.opts.Maintenance = fixedMaintenance{server: h.server, from: h.now.Add(-time.Minute), to: h.now.Add(time.Hour)}
	ch := h.webhook("hook")
	h.rule(RuleInput{Trigger: TrigServerOffline, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0),
		Escalation: &Escalation{AfterMinutes: 5, ChannelIDs: []int64{ch}}})
	h.rule(RuleInput{Trigger: TrigServerRestored, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0)})
	h.rule(RuleInput{Trigger: TrigPlayStarted, ChannelIDs: []int64{ch}, CooldownSeconds: intp(0)})

	start := h.now
	h.status(h.server, "offline")
	if n := len(h.drain()); n != 0 {
		t.Fatalf("offline during maintenance queued %d deliveries", n)
	}
	h.now = start.Add(10 * time.Minute)
	h.s.checkEscalations(h.ctx)
	if n := len(h.drain()); n != 0 {
		t.Fatal("escalation sent during maintenance")
	}
	h.status(h.server, "online")
	if n := len(h.drain()); n != 0 {
		t.Fatal("restored sent during maintenance")
	}
	sup := 0
	for _, d := range h.deliveries("suppressed") {
		if d.Reason == "maintenance" {
			sup++
		}
	}
	if sup < 2 {
		t.Fatalf("suppressed maintenance rows: %d", sup)
	}

	// Other servers and other triggers are unaffected.
	h.status(h.other, "offline")
	if n := len(h.drain()); n != 1 {
		t.Fatalf("other server offline: %d deliveries", n)
	}
	h.play("play.started", 1, "alice")
	if n := len(h.drain()); n != 1 {
		t.Fatalf("play started during maintenance: %d deliveries", n)
	}

	// After the window, notifications flow again.
	h.now = start.Add(2 * time.Hour)
	h.status(h.server, "offline")
	if n := len(h.drain()); n != 1 {
		t.Fatalf("offline after maintenance: %d deliveries", n)
	}
}
