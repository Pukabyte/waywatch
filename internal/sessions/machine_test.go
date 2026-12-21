package sessions

import (
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

var t0 = time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)

const min = int64(60_000)

func sess(id, item string, posMS int64, state providers.PlayState) providers.Session {
	return providers.Session{
		ID: id, UserID: "u1", UserName: "alice", DeviceID: "dev1", DeviceName: "TV", Client: "Jellyfin Web",
		Item:       providers.MediaItem{ID: item, Type: providers.ItemMovie, Title: "Film " + item, DurationMS: 100 * min},
		State:      state,
		PositionMS: posMS,
		Method:     providers.MethodDirectPlay,
		Source:     providers.StreamInfo{Bitrate: 8_000_000},
	}
}

func at(sec int) time.Time { return t0.Add(time.Duration(sec) * time.Second) }

func only(t *testing.T, chs []Change, kind ChangeKind) Change {
	t.Helper()
	if len(chs) != 1 || chs[0].Kind != kind {
		t.Fatalf("want one %v change, got %+v", kind, kinds(chs))
	}
	return chs[0]
}

func kinds(chs []Change) []string {
	var out []string
	for _, c := range chs {
		out = append(out, c.Kind.String())
	}
	return out
}

func hasEvent(c Change, k EventKind) bool {
	for _, e := range c.Events {
		if e.Kind == k {
			return true
		}
	}
	return false
}

func TestStartPlayStop(t *testing.T) {
	m := NewMachine(1, DefaultConfig())
	only(t, m.Observe(at(0), []providers.Session{sess("s", "a", 0, providers.StatePlaying)}), ChangeStarted)
	for i := 1; i <= 6; i++ {
		only(t, m.Observe(at(i*10), []providers.Session{sess("s", "a", int64(i)*10_000, providers.StatePlaying)}), ChangeUpdated)
	}
	end := only(t, m.Observe(at(70), nil), ChangeEnded)
	p := end.Play
	if p.WatchedMS != 60_000 || p.PausedMS != 0 {
		t.Fatalf("watched=%d paused=%d", p.WatchedMS, p.PausedMS)
	}
	if !p.StoppedAt.Equal(at(60)) {
		t.Fatalf("stopped at %v, want last seen", p.StoppedAt)
	}
	if p.Outcome != OutcomeAbandoned || p.EndReason != EndStopped {
		t.Fatalf("outcome=%s reason=%s", p.Outcome, p.EndReason)
	}
	if b := p.EstimatedBytes(); b == nil || *b != 8_000_000/8*60 {
		t.Fatalf("bytes=%v", b)
	}
}

func TestPausedTimeNotWatched(t *testing.T) {
	m := NewMachine(1, DefaultConfig())
	m.Observe(at(0), []providers.Session{sess("s", "a", 0, providers.StatePlaying)})
	m.Observe(at(10), []providers.Session{sess("s", "a", 10_000, providers.StatePlaying)})
	c := only(t, m.Observe(at(20), []providers.Session{sess("s", "a", 14_000, providers.StatePaused)}), ChangeUpdated)
	if !hasEvent(c, EvPause) {
		t.Fatal("no pause event")
	}
	m.Observe(at(320), []providers.Session{sess("s", "a", 14_000, providers.StatePaused)})
	c = only(t, m.Observe(at(330), []providers.Session{sess("s", "a", 20_000, providers.StatePlaying)}), ChangeUpdated)
	if !hasEvent(c, EvResume) {
		t.Fatal("no resume event")
	}
	p := c.Play
	if p.WatchedMS != 20_000 {
		t.Fatalf("watched=%d want 20000", p.WatchedMS)
	}
	// 6s paused in first pause interval, 300s, then 4s of the resume interval.
	if p.PausedMS != 310_000 {
		t.Fatalf("paused=%d want 310000", p.PausedMS)
	}
	if p.PauseCount != 1 {
		t.Fatalf("pause count=%d", p.PauseCount)
	}
}

func TestForwardSeekNotCounted(t *testing.T) {
	m := NewMachine(1, DefaultConfig())
	m.Observe(at(0), []providers.Session{sess("s", "a", 0, providers.StatePlaying)})
	c := only(t, m.Observe(at(10), []providers.Session{sess("s", "a", 40*min, providers.StatePlaying)}), ChangeUpdated)
	if !hasEvent(c, EvSeek) || c.Play.WatchedMS != 0 || c.Play.SeekCount != 1 {
		t.Fatalf("seek not detected: watched=%d seeks=%d", c.Play.WatchedMS, c.Play.SeekCount)
	}
	c = only(t, m.Observe(at(20), []providers.Session{sess("s", "a", 40*min+10_000, providers.StatePlaying)}), ChangeUpdated)
	if c.Play.WatchedMS != 10_000 {
		t.Fatalf("watched=%d", c.Play.WatchedMS)
	}
}

func TestBackwardSeekNotCounted(t *testing.T) {
	m := NewMachine(1, DefaultConfig())
	m.Observe(at(0), []providers.Session{sess("s", "a", 10*min, providers.StatePlaying)})
	c := only(t, m.Observe(at(10), []providers.Session{sess("s", "a", 2*min, providers.StatePlaying)}), ChangeUpdated)
	if !hasEvent(c, EvSeek) || c.Play.WatchedMS != 0 {
		t.Fatal("backward seek mishandled")
	}
	if c.Play.MaxPositionMS != 10*min || c.Play.LastPositionMS != 2*min {
		t.Fatal("positions wrong")
	}
}

func TestCompletedThreshold(t *testing.T) {
	m := NewMachine(1, DefaultConfig())
	m.Observe(at(0), []providers.Session{sess("s", "a", 89*min, providers.StatePlaying)})
	m.Observe(at(60), []providers.Session{sess("s", "a", 90*min, providers.StatePlaying)})
	c := only(t, m.Observe(at(70), nil), ChangeEnded)
	if c.Play.Outcome != OutcomeCompleted {
		t.Fatalf("outcome=%s", c.Play.Outcome)
	}
}

func TestItemChangeInSameSessionEndsAndStarts(t *testing.T) {
	m := NewMachine(1, DefaultConfig())
	m.Observe(at(0), []providers.Session{sess("s", "ep1", 99*min, providers.StatePlaying)})
	chs := m.Observe(at(10), []providers.Session{sess("s", "ep2", 0, providers.StatePlaying)})
	if len(chs) != 2 {
		t.Fatalf("changes=%v", kinds(chs))
	}
	var started, ended bool
	for _, c := range chs {
		started = started || (c.Kind == ChangeStarted && c.Play.Item.ID == "ep2")
		ended = ended || (c.Kind == ChangeEnded && c.Play.Item.ID == "ep1" && c.Play.Outcome == OutcomeCompleted)
	}
	if !started || !ended {
		t.Fatalf("autoplay transition wrong: %v", kinds(chs))
	}
}

func TestDuplicateSnapshotIsIdempotent(t *testing.T) {
	m := NewMachine(1, DefaultConfig())
	s := sess("s", "a", 0, providers.StatePlaying)
	m.Observe(at(0), []providers.Session{s})
	s.PositionMS = 10_000
	m.Observe(at(10), []providers.Session{s})
	c := only(t, m.Observe(at(10), []providers.Session{s}), ChangeUpdated) // same snapshot again
	if c.Play.WatchedMS != 10_000 {
		t.Fatalf("duplicate counted: watched=%d", c.Play.WatchedMS)
	}
}

func TestConcurrentPlaysSameUser(t *testing.T) {
	m := NewMachine(1, DefaultConfig())
	a := sess("s1", "a", 0, providers.StatePlaying)
	b := sess("s2", "b", 0, providers.StatePlaying)
	b.DeviceID = "dev2"
	chs := m.Observe(at(0), []providers.Session{a, b})
	if len(chs) != 2 || len(m.Active()) != 2 {
		t.Fatalf("got %v", kinds(chs))
	}
}

func TestSessionIDChangeContinuesPlay(t *testing.T) {
	m := NewMachine(1, DefaultConfig())
	m.Observe(at(0), []providers.Session{sess("old", "a", 0, providers.StatePlaying)})
	c := only(t, m.Observe(at(10), []providers.Session{sess("new", "a", 10_000, providers.StatePlaying)}), ChangeUpdated)
	if c.Play.SessionID != "new" || c.Play.WatchedMS != 10_000 {
		t.Fatalf("session=%s watched=%d", c.Play.SessionID, c.Play.WatchedMS)
	}
	if len(m.Active()) != 1 {
		t.Fatal("duplicate play created")
	}
}

func TestServerOfflineGraceThenInterrupted(t *testing.T) {
	m := NewMachine(1, DefaultConfig())
	m.Observe(at(0), []providers.Session{sess("s", "a", 0, providers.StatePlaying)})
	m.Observe(at(10), []providers.Session{sess("s", "a", 10_000, providers.StatePlaying)})
	if chs := m.Unreachable(at(20)); len(chs) != 0 {
		t.Fatal("ended before grace")
	}
	if chs := m.Unreachable(at(200)); len(chs) != 0 {
		t.Fatal("ended before grace")
	}
	c := only(t, m.Unreachable(at(400)), ChangeEnded)
	if c.Play.Outcome != OutcomeInterrupted || !c.Play.StoppedAt.Equal(at(10)) {
		t.Fatalf("outcome=%s stopped=%v", c.Play.Outcome, c.Play.StoppedAt)
	}
}

func TestBriefOutageContinuesAsEstimated(t *testing.T) {
	m := NewMachine(1, DefaultConfig())
	m.Observe(at(0), []providers.Session{sess("s", "a", 0, providers.StatePlaying)})
	m.Unreachable(at(10))
	c := only(t, m.Observe(at(120), []providers.Session{sess("s", "a", 120_000, providers.StatePlaying)}), ChangeUpdated)
	if !c.Play.Estimated || !hasEvent(c, EvGap) {
		t.Fatal("gap not flagged")
	}
	if c.Play.WatchedMS != 120_000 {
		t.Fatalf("plausible advance over gap not counted: %d", c.Play.WatchedMS)
	}
	end := only(t, m.Observe(at(130), nil), ChangeEnded)
	if end.Play.Outcome != OutcomeEstimated {
		t.Fatalf("outcome=%s", end.Play.Outcome)
	}
}

func TestRestoreAfterAppRestart(t *testing.T) {
	m := NewMachine(1, DefaultConfig())
	m.Observe(at(0), []providers.Session{sess("s", "a", 0, providers.StatePlaying)})
	m.Observe(at(10), []providers.Session{sess("s", "a", 10_000, providers.StatePlaying)})
	// Waywatch restarts; session still running.
	m2 := NewMachine(1, DefaultConfig())
	m2.Restore(m.Active())
	c := only(t, m2.Observe(at(40), []providers.Session{sess("s", "a", 40_000, providers.StatePlaying)}), ChangeUpdated)
	if !c.Play.Estimated || c.Play.WatchedMS != 40_000 {
		t.Fatalf("estimated=%v watched=%d", c.Play.Estimated, c.Play.WatchedMS)
	}

	// Waywatch restarts; session gone.
	m3 := NewMachine(1, DefaultConfig())
	m3.Restore(m.Active())
	e := only(t, m3.Observe(at(400), nil), ChangeEnded)
	if e.Play.EndReason != EndAppRestart || e.Play.Outcome != OutcomeEstimated || !e.Play.StoppedAt.Equal(at(10)) {
		t.Fatalf("reason=%s outcome=%s stopped=%v", e.Play.EndReason, e.Play.Outcome, e.Play.StoppedAt)
	}
}

func TestStallSuspectedAndStale(t *testing.T) {
	cfg := DefaultConfig()
	cfg.StaleAfter = 2 * time.Minute
	m := NewMachine(1, cfg)
	m.Observe(at(0), []providers.Session{sess("s", "a", 5000, providers.StatePlaying)})
	m.Observe(at(10), []providers.Session{sess("s", "a", 5000, providers.StatePlaying)})
	c := only(t, m.Observe(at(20), []providers.Session{sess("s", "a", 5000, providers.StatePlaying)}), ChangeUpdated)
	if !hasEvent(c, EvStallSuspected) {
		t.Fatal("no stall event after 2 frozen intervals")
	}
	var ended *Change
	for i := 3; i <= 14; i++ {
		for _, ch := range m.Observe(at(i*10), []providers.Session{sess("s", "a", 5000, providers.StatePlaying)}) {
			if ch.Kind == ChangeEnded {
				c := ch
				ended = &c
			}
		}
		if ended != nil {
			break
		}
	}
	if ended == nil || ended.Play.EndReason != EndStale {
		t.Fatal("stale play not ended")
	}
	// Still frozen: stays ignored, no new play.
	if chs := m.Observe(at(200), []providers.Session{sess("s", "a", 5000, providers.StatePlaying)}); len(chs) != 0 {
		t.Fatalf("frozen stale session produced %v", kinds(chs))
	}
	// Moves again: new play.
	only(t, m.Observe(at(210), []providers.Session{sess("s", "a", 15000, providers.StatePlaying)}), ChangeStarted)
}

func TestUnknownDurationOutcome(t *testing.T) {
	m := NewMachine(1, DefaultConfig())
	s := sess("s", "live", 0, providers.StatePlaying)
	s.Item.DurationMS = 0
	m.Observe(at(0), []providers.Session{s})
	c := only(t, m.Observe(at(10), nil), ChangeEnded)
	if c.Play.Outcome != OutcomeUnknown || c.Play.CompletionPct() != nil {
		t.Fatalf("outcome=%s", c.Play.Outcome)
	}
}

func TestMethodChangeEvent(t *testing.T) {
	m := NewMachine(1, DefaultConfig())
	m.Observe(at(0), []providers.Session{sess("s", "a", 0, providers.StatePlaying)})
	s := sess("s", "a", 10_000, providers.StatePlaying)
	s.Method = providers.MethodTranscode
	c := only(t, m.Observe(at(10), []providers.Session{s}), ChangeUpdated)
	if !hasEvent(c, EvMethodChange) || c.Play.Method != providers.MethodTranscode {
		t.Fatal("method change missed")
	}
}

func TestIdleSessionsIgnored(t *testing.T) {
	m := NewMachine(1, DefaultConfig())
	idle := providers.Session{ID: "idle", UserID: "u"}
	if chs := m.Observe(at(0), []providers.Session{idle}); len(chs) != 0 {
		t.Fatal("idle session tracked")
	}
}

// sessAt is a session whose position report carries a provider timestamp
// (as Silo's position_updated_at does).
func sessAt(posMS int64, state providers.PlayState, reportedAt time.Time) providers.Session {
	s := sess("s", "a", posMS, state)
	s.PositionAt = reportedAt
	return s
}

func TestRepeatedPositionReportNotAStall(t *testing.T) {
	m := NewMachine(1, DefaultConfig())
	m.Observe(at(0), []providers.Session{sessAt(0, providers.StatePlaying, at(0))})
	// The server repeats its last report for 30 s: no new information.
	for i := 1; i <= 3; i++ {
		c := only(t, m.Observe(at(i*10), []providers.Session{sessAt(0, providers.StatePlaying, at(0))}), ChangeUpdated)
		if hasEvent(c, EvStallSuspected) || len(c.Events) != 0 {
			t.Fatalf("poll %d: unexpected events %+v", i, c.Events)
		}
	}
	// A fresh report 30 s later shows 30 s of progress: counted once, in full,
	// and not treated as a forward seek.
	c := only(t, m.Observe(at(40), []providers.Session{sessAt(30_000, providers.StatePlaying, at(30))}), ChangeUpdated)
	if hasEvent(c, EvSeek) {
		t.Fatal("coarse report treated as a seek")
	}
	if c.Play.WatchedMS != 30_000 || c.Play.SeekCount != 0 {
		t.Fatalf("watched=%d seeks=%d", c.Play.WatchedMS, c.Play.SeekCount)
	}
	// Repeating that report again does not double count.
	c = only(t, m.Observe(at(50), []providers.Session{sessAt(30_000, providers.StatePlaying, at(30))}), ChangeUpdated)
	if c.Play.WatchedMS != 30_000 {
		t.Fatalf("double counted: watched=%d", c.Play.WatchedMS)
	}
	if !c.Play.LastSeenAt.Equal(at(50)) {
		t.Fatalf("last seen not updated: %v", c.Play.LastSeenAt)
	}
}

func TestRepeatedReportWhilePausedCountsPause(t *testing.T) {
	m := NewMachine(1, DefaultConfig())
	m.Observe(at(0), []providers.Session{sessAt(0, providers.StatePlaying, at(0))})
	m.Observe(at(10), []providers.Session{sessAt(10_000, providers.StatePaused, at(10))})
	m.Observe(at(20), []providers.Session{sessAt(10_000, providers.StatePaused, at(10))})
	c := only(t, m.Observe(at(30), []providers.Session{sessAt(10_000, providers.StatePaused, at(10))}), ChangeUpdated)
	if c.Play.PausedMS != 20_000 || c.Play.WatchedMS != 10_000 {
		t.Fatalf("paused=%d watched=%d", c.Play.PausedMS, c.Play.WatchedMS)
	}
	end := only(t, m.Observe(at(40), nil), ChangeEnded)
	if end.Play.PausedMS != 20_000 {
		t.Fatalf("paused after stop=%d", end.Play.PausedMS)
	}
}

func TestNoFreshReportsGoesStale(t *testing.T) {
	cfg := DefaultConfig()
	m := NewMachine(1, cfg)
	m.Observe(at(0), []providers.Session{sessAt(0, providers.StatePlaying, at(0))})
	m.Observe(at(10), []providers.Session{sessAt(10_000, providers.StatePlaying, at(10))})
	var ended *Change
	for sec := 20; sec <= int(cfg.StaleAfter/time.Second)+40; sec += 10 {
		for _, c := range m.Observe(at(sec), []providers.Session{sessAt(10_000, providers.StatePlaying, at(10))}) {
			if c.Kind == ChangeEnded {
				ended = &c
			}
		}
		if ended != nil {
			break
		}
	}
	if ended == nil {
		t.Fatal("session reporting nothing new never went stale")
	}
	if ended.Play.EndReason != EndStale || !hasEvent(*ended, EvStale) {
		t.Fatalf("reason=%s events=%+v", ended.Play.EndReason, ended.Events)
	}
	if ended.Play.WatchedMS != 10_000 {
		t.Fatalf("watched=%d", ended.Play.WatchedMS)
	}
}

func TestCoarseProgressDoesNotStallDuringFrequentRefreshes(t *testing.T) {
	for _, step := range []time.Duration{250 * time.Millisecond, time.Second, 5 * time.Second} {
		t.Run(step.String(), func(t *testing.T) {
			m := NewMachine(1, DefaultConfig())
			start := at(0)
			m.Observe(start, []providers.Session{sess("s", "a", 0, providers.StatePlaying)})
			for elapsed := step; elapsed <= time.Minute; elapsed += step {
				pos := int64(elapsed/(10*time.Second)) * 10000
				c := only(t, m.Observe(start.Add(elapsed), []providers.Session{sess("s", "a", pos, providers.StatePlaying)}), ChangeUpdated)
				if hasEvent(c, EvStallSuspected) || c.Play.stallSuspected {
					t.Fatalf("false stall at %v", elapsed)
				}
			}
		})
	}
}

func TestFrozenProgressNeedsElapsedGraceAndEmitsOnce(t *testing.T) {
	m := NewMachine(1, DefaultConfig())
	m.Observe(at(0), []providers.Session{sess("s", "a", 1000, providers.StatePlaying)})
	events := 0
	for sec := 1; sec <= 30; sec++ {
		c := only(t, m.Observe(at(sec), []providers.Session{sess("s", "a", 1000, providers.StatePlaying)}), ChangeUpdated)
		if hasEvent(c, EvStallSuspected) {
			events++
			if sec != 20 {
				t.Fatalf("stall at %ds", sec)
			}
		}
		if c.Play.stallSuspected != (sec >= 20) {
			t.Fatalf("live flag at %ds", sec)
		}
	}
	if events != 1 {
		t.Fatalf("events=%d", events)
	}
	c := only(t, m.Observe(at(31), []providers.Session{sess("s", "a", 2000, providers.StatePlaying)}), ChangeUpdated)
	if c.Play.stallSuspected {
		t.Fatal("progress did not clear live warning")
	}
}

func TestStallGraceRestartsAfterPauseOrObservationGap(t *testing.T) {
	for _, mode := range []string{"pause", "gap"} {
		t.Run(mode, func(t *testing.T) {
			m := NewMachine(1, DefaultConfig())
			m.Observe(at(0), []providers.Session{sess("s", "a", 1000, providers.StatePlaying)})
			m.Observe(at(15), []providers.Session{sess("s", "a", 1000, providers.StatePlaying)})
			resume := 120
			if mode == "pause" {
				resume = 20
				m.Observe(at(16), []providers.Session{sess("s", "a", 1000, providers.StatePaused)})
				m.Observe(at(resume), []providers.Session{sess("s", "a", 1000, providers.StatePlaying)})
			} else {
				m.Observe(at(resume), []providers.Session{sess("s", "a", 1000, providers.StatePlaying)})
			}
			c := only(t, m.Observe(at(resume+5), []providers.Session{sess("s", "a", 1000, providers.StatePlaying)}), ChangeUpdated)
			if hasEvent(c, EvStallSuspected) || c.Play.stallSuspected {
				t.Fatal("previous frozen period leaked into grace")
			}
		})
	}
}
