package rules

import (
	"strings"
	"testing"
	"time"
)

func addrSess(id, user, device, addr string, startMin int) Session {
	s := sess(1, id, user, "Web", device, "direct_play", "playing", startMin)
	s.Address = addr
	return s
}

func recentWorld(live []Session, recent ...Session) *World {
	w := world(live...)
	w.Recent = recent
	return w
}

func TestDistinctAddresses(t *testing.T) {
	r := mustRule(t, RuleInput{Condition: CondDistinctAddresses, Params: Params{"max_addresses": 2, "window_minutes": 120}})
	w := recentWorld(nil,
		addrSess("a", "alice", "tv", "203.0.113.1", 10),
		addrSess("b", "alice", "phone", "203.0.113.2", 20),
		addrSess("c", "alice", "pad", "203.0.113.3", 30),
		addrSess("d", "alice", "old", "203.0.113.4", -300), // outside the window
		addrSess("e", "bob", "tv", "198.51.100.1", 10),
		addrSess("f", "bob", "tv", "198.51.100.1", 20),
	)
	ms := r.matches(t, w)
	if len(ms) != 1 || ms[0].Value != 3 {
		t.Fatalf("matches = %+v", ms)
	}
	if strings.Contains(ms[0].Summary, "203.0.113") {
		t.Fatalf("summary leaks an address: %s", ms[0].Summary)
	}
	// A live session counts even when it started before the window.
	w = recentWorld([]Session{addrSess("old-live", "bob", "x", "198.51.100.9", -600)},
		addrSess("e", "bob", "tv", "198.51.100.1", 10), addrSess("f", "bob", "tv", "198.51.100.2", 20))
	if ms := r.matches(t, w); len(ms) != 1 || ms[0].Value != 3 {
		t.Fatalf("live session missing: %+v", ms)
	}
	// The same play in Sessions and Recent is counted once.
	same := addrSess("same", "carol", "tv", "192.0.2.1", 10)
	same.PlayID = 7
	if ms := r.matches(t, recentWorld([]Session{same}, same)); len(ms) != 0 {
		t.Fatalf("duplicate play counted twice: %+v", ms)
	}
	// Sessions without an address add nothing.
	if ms := r.matches(t, recentWorld(nil, addrSess("x", "dan", "a", "", 1), addrSess("y", "dan", "b", "", 2), addrSess("z", "dan", "c", "", 3))); len(ms) != 0 {
		t.Fatalf("empty addresses matched: %+v", ms)
	}
}

func (r *Rule) matches(t *testing.T, w *World) []Match {
	t.Helper()
	def, _ := Lookup(r.Condition)
	return def.Evaluate(r, w)
}

func TestDistinctDevices(t *testing.T) {
	r := mustRule(t, RuleInput{Condition: CondDistinctDevices, Params: Params{"max_devices": 2, "window_minutes": 600}})
	w := recentWorld(nil,
		addrSess("a", "alice", "tv", "", 10), addrSess("b", "alice", "phone", "", 20), addrSess("c", "alice", "pad", "", 30),
		addrSess("d", "alice", "pad", "", 40), addrSess("e", "bob", "tv", "", 10))
	ms := r.matches(t, w)
	if len(ms) != 1 || ms[0].Value != 3 || ms[0].Unit != "devices" {
		t.Fatalf("matches = %+v", ms)
	}
	// Plays without a device are not counted.
	nodev := addrSess("n", "bob", "", "", 15)
	nodev.DeviceID = ""
	if ms := r.matches(t, recentWorld(nil, nodev, nodev, nodev)); len(ms) != 0 {
		t.Fatalf("matched without devices: %+v", ms)
	}
}

func TestSharingScore(t *testing.T) {
	r := mustRule(t, RuleInput{Condition: CondSharingScore, Params: Params{"min_score": 40, "window_minutes": 1440}})
	// 3 addresses (20) + 3 devices (10) + 2 now (15) = 45.
	live1 := addrSess("l1", "alice", "tv", "203.0.113.1", 50)
	live2 := addrSess("l2", "alice", "phone", "203.0.113.2", 55)
	past := addrSess("p1", "alice", "pad", "203.0.113.3", 5)
	ms := r.matches(t, recentWorld([]Session{live1, live2}, live1, live2, past))
	if len(ms) != 1 || ms[0].Value != 45 || ms[0].Threshold != 40 || ms[0].Unit != "points" {
		t.Fatalf("matches = %+v", ms)
	}
	for _, want := range []string{"3 addresses", "= 20", "3 devices", "= 10", "2 addresses streaming now", "= 15", "not evidence"} {
		if !strings.Contains(ms[0].Summary, want) {
			t.Errorf("summary lacks %q: %s", want, ms[0].Summary)
		}
	}
	if strings.Contains(ms[0].Summary, "203.0.113") {
		t.Fatal("summary leaks an address")
	}
	// A quiet account scores nothing and one address never scores.
	if ms := r.matches(t, recentWorld(nil, addrSess("q", "bob", "tv", "198.51.100.1", 5))); len(ms) != 0 {
		t.Fatalf("quiet account matched: %+v", ms)
	}
}

func TestSharingScoreCaps(t *testing.T) {
	r := mustRule(t, RuleInput{Condition: CondSharingScore, Params: Params{"min_score": 100, "window_minutes": 1440}})
	var live []Session
	for i := 0; i < 8; i++ {
		live = append(live, addrSess(string(rune('a'+i)), "alice", "dev"+string(rune('a'+i)), "203.0.113."+string(rune('1'+i)), 10+i))
	}
	ms := r.matches(t, recentWorld(live, live...))
	if len(ms) != 1 || ms[0].Value != 100 {
		t.Fatalf("matches = %+v", ms)
	}
	if got := stepScore(0, 10, 50) + stepScore(1, 10, 50); got != 0 {
		t.Fatalf("stepScore of 0 or 1 = %d", got)
	}
}

func TestSharingAcrossLinked(t *testing.T) {
	r := mustRule(t, RuleInput{Condition: CondDistinctAddresses, Params: Params{"max_addresses": 1, "window_minutes": 600, "across_linked": true}})
	a := addrSess("a", "alice", "tv", "203.0.113.1", 10)
	b := addrSess("b", "alice2", "tv2", "203.0.113.2", 20)
	b.ServerID = 2
	w := recentWorld(nil, a, b)
	if ms := r.matches(t, w); len(ms) != 0 {
		t.Fatalf("unlinked accounts matched together: %+v", ms)
	}
	w.Persons = map[string]Person{"1:id-alice": {ID: 5, Name: "Alice"}, "2:id-alice2": {ID: 5, Name: "Alice"}}
	if ms := r.matches(t, w); len(ms) != 1 || ms[0].Value != 2 {
		t.Fatalf("linked accounts: %+v", ms)
	}
}

func TestSharingConditionsAreObservations(t *testing.T) {
	for _, k := range []ConditionKind{CondDistinctAddresses, CondDistinctDevices, CondSharingScore} {
		def, ok := Lookup(k)
		if !ok || !def.Available || !def.Observation || !def.Recent {
			t.Fatalf("%s: %+v", k, def)
		}
		if len(def.Actions) != 1 || def.Actions[0] != ActNotify {
			t.Fatalf("%s allows %v", k, def.Actions)
		}
		if _, err := Normalize(RuleInput{Name: "x", Condition: k, Actions: []Action{{Kind: ActStop}}}); err == nil {
			t.Fatalf("%s accepted a stop action", k)
		}
	}
}

func (h *harness) playFrom(server int64, user, device, addr string, startMin, endMin int) {
	h.t.Helper()
	start, end := t0.Add(time.Duration(startMin)*time.Minute).UnixMilli(), t0.Add(time.Duration(endMin)*time.Minute).UnixMilli()
	if _, err := h.db.W.ExecContext(h.ctx, `INSERT INTO plays(server_id,remote_session_id,user_name,device_name,client,ip_address,title,item_type,play_method,started_at,stopped_at,last_seen_at,state)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,'ended')`, server, "", user, device, "Web", addr, "Film", "movie", "direct_play", start, end, end); err != nil {
		h.t.Fatal(err)
	}
}

func TestSharingReplayAndNow(t *testing.T) {
	h := newHarness(t)
	h.now = t0.Add(3 * time.Hour)
	h.playFrom(1, "alice", "tv", "203.0.113.1", 0, 30)
	h.playFrom(1, "alice", "phone", "203.0.113.2", 60, 90)
	h.playFrom(1, "alice", "pad", "203.0.113.3", 120, 150)
	h.playFrom(1, "bob", "tv", "198.51.100.1", 0, 30)

	r, err := Normalize(RuleInput{Name: "x", Condition: CondDistinctAddresses, Params: Params{"max_addresses": 2, "window_minutes": 600},
		CooldownSeconds: ptr(0), Actions: notifyAction})
	if err != nil {
		t.Fatal(err)
	}
	res, err := h.e.Replay(h.ctx, r, 1, h.admin)
	if err != nil {
		t.Fatal(err)
	}
	if res.Fired != 1 || !res.Matches[0].At.Equal(t0.Add(120*time.Minute)) {
		t.Fatalf("fired = %d matches = %+v", res.Fired, res.Matches)
	}
	if strings.Contains(res.Matches[0].Summary, "203.0.113") {
		t.Fatal("replay summary leaks an address")
	}
	// A narrow window forgets the first play, so the third address is the second.
	r.Params["window_minutes"] = 90.0
	if res, _ = h.e.Replay(h.ctx, r, 1, h.admin); res.Fired != 0 {
		t.Fatalf("narrow window fired %d times", res.Fired)
	}
	res, err = h.e.TestNow(h.ctx, r, h.admin)
	if err != nil {
		t.Fatal(err)
	}
	if res.Fired != 0 {
		t.Fatalf("now: %+v", res.Matches)
	}
	r.Params["window_minutes"] = 600.0
	if res, _ = h.e.TestNow(h.ctx, r, h.admin); res.Fired != 1 {
		t.Fatalf("now with wide window: %+v", res.Matches)
	}
}

func TestEngineRemembersRecentPlays(t *testing.T) {
	h := newHarness(t)
	h.now = t0.Add(time.Hour)
	f := false
	h.rule(RuleInput{Name: "addr", Condition: CondDistinctAddresses, Params: Params{"max_addresses": 1, "window_minutes": 600},
		DryRun: &f, CooldownSeconds: ptr(0), Actions: notifyAction}, h.admin)
	a, b := live("s1", "alice", 10), live("s2", "alice", 20)
	a.RemoteAddress, b.RemoteAddress = "203.0.113.1", "203.0.113.2"
	h.observe(a)
	if len(h.notifier.notices) != 0 {
		t.Fatal("one address fired")
	}
	// The first session has ended; only the second is live, but the engine
	// still remembers the first one's address.
	h.observe(b)
	if len(h.notifier.notices) != 1 {
		t.Fatalf("notices = %d, want 1", len(h.notifier.notices))
	}
	if len(h.e.recent) != 2 {
		t.Fatalf("recent memory = %d", len(h.e.recent))
	}
	h.now = t0.Add(10 * 24 * time.Hour)
	h.e.recentList(h.now, false)
	if len(h.e.recent) != 0 {
		t.Fatalf("old plays not pruned: %d", len(h.e.recent))
	}
}
