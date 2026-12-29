package rules

import (
	"strings"
	"testing"
	"time"
)

func TestManyPlays(t *testing.T) {
	h := newHarness(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := h.db.W.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO media_users(id,server_id,remote_id,name,first_seen_at,last_seen_at) VALUES(1,1,'u1','keith',0,0),(2,1,'u2','ann',0,0)`)
	add := func(n int, user int, name, itemType, state, ip string, ago time.Duration) {
		for range n {
			exec(`INSERT INTO plays(server_id,media_user_id,user_name,item_type,state,ip_address,started_at,last_seen_at) VALUES(1,?,?,?,?,?,?,0)`,
				user, name, itemType, state, ip, h.now.Add(-ago).UnixMilli())
		}
	}
	add(8, 1, "keith", "movie", "short", "203.0.113.9", time.Hour)
	add(3, 1, "keith", "episode", "ended", "203.0.113.9", 2*time.Hour)
	add(20, 1, "keith", "movie", "short", "203.0.113.9", 30*time.Hour) // before the window
	add(20, 2, "ann", "track", "ended", "203.0.113.7", time.Hour)      // music is filtered out
	add(5, 2, "ann", "movie", "ended", "203.0.113.7", time.Hour)

	in := RuleInput{Condition: CondManyPlays, Params: Params{"max_plays": 10, "window_minutes": 1440}, Actions: []Action{{Kind: ActNotify, ChannelIDs: []int64{1}}},
		Filters: Filters{ItemTypes: []string{"movie", "episode"}}}
	off := false
	in.DryRun = &off
	r := h.rule(in, nil)

	res, err := h.e.TestNow(h.ctx, r, h.admin)
	if err != nil || len(res.Matches) != 1 || res.Matches[0].Value != 11 || res.Scanned != 36 {
		t.Fatalf("test now: %+v %v", res, err)
	}
	h.e.evaluate(h.ctx, h.now)
	h.e.evaluate(h.ctx, h.now.Add(2*attemptsRefresh)) // same episode: no second notice
	if len(h.notifier.notices) != 1 {
		t.Fatalf("notices = %+v", h.notifier.notices)
	}
	if s := h.notifier.notices[0].Summary; !strings.HasPrefix(s, "keith on Home started 11 plays") || !strings.Contains(s, "8 of them") || strings.Contains(s, "203.0.113") {
		t.Fatalf("summary = %q", s)
	}
	// Exceptions apply to the counted plays.
	in.Exceptions.IPRanges = []string{"203.0.113.9/32"}
	if res, err = h.e.TestNow(h.ctx, h.rule(in, nil), h.admin); err != nil || len(res.Matches) != 0 {
		t.Fatalf("with exception: %+v %v", res, err)
	}
}
