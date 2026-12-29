package rules

import (
	"strings"
	"testing"
	"time"
)

func TestSharedAndDisabledAddresses(t *testing.T) {
	h := newHarness(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := h.db.W.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	old, recent := h.now.AddDate(0, 0, -200).UnixMilli(), h.now.AddDate(0, 0, -2).UnixMilli()
	user := func(id int, name string, disabled bool, since int64) {
		exec(`INSERT INTO media_users(id,server_id,remote_id,name,is_disabled,first_seen_at,last_seen_at) VALUES(?,1,?,?,?,?,0)`, id, name, name, disabled, since)
	}
	play := func(id int, ip string) {
		exec(`INSERT INTO plays(server_id,media_user_id,state,ip_address,started_at,last_seen_at) VALUES(1,?,'ended',?,?,0)`, id, ip, h.now.Add(-time.Hour).UnixMilli())
	}
	user(1, "banned", true, old)
	user(2, "alt", false, recent)
	user(3, "sibling", false, old)
	user(4, "stranger", false, recent)
	play(1, "203.0.113.9")
	play(2, "203.0.113.9")
	play(3, "203.0.113.9")
	play(4, "198.51.100.1")
	play(1, "192.168.1.5") // a proxy or the local network says nothing
	play(4, "192.168.1.5")

	in := func(c ConditionKind, p Params) RuleInput {
		return RuleInput{Condition: c, Params: p, Actions: []Action{{Kind: ActNotify, ChannelIDs: []int64{1}}}}
	}
	test := func(in RuleInput) []TestMatch {
		t.Helper()
		res, err := h.e.TestNow(h.ctx, h.rule(in, nil), h.admin)
		if err != nil {
			t.Fatal(err)
		}
		return res.Matches
	}
	m := test(in(CondDisabledAddress, Params{}))
	if len(m) != 1 || !strings.HasPrefix(m[0].Subject, "alt") || !strings.Contains(m[0].Summary, "banned on Home") || strings.Contains(m[0].Summary, "203.0") {
		t.Fatalf("new accounts: %+v", m)
	}
	if m = test(in(CondDisabledAddress, Params{"new_within_days": 0})); len(m) != 2 {
		t.Fatalf("every account: %+v", m)
	}
	// A user filter picks the accounts to watch, not the disabled ones.
	only := in(CondDisabledAddress, Params{})
	only.Filters.Users = []string{"alt"}
	if m = test(only); len(m) != 1 {
		t.Fatalf("filtered: %+v", m)
	}
	if m = test(in(CondSharedAddress, Params{"max_people": 2})); len(m) != 1 || m[0].Value != 3 || strings.Contains(m[0].Subject+m[0].SubjectKey+m[0].Summary, "203.0") {
		t.Fatalf("shared: %+v", m)
	}
	if m = test(in(CondSharedAddress, Params{"max_people": 3})); len(m) != 0 {
		t.Fatalf("at the limit: %+v", m)
	}
	except := in(CondSharedAddress, Params{"max_people": 2})
	except.Exceptions.IPRanges = []string{"203.0.113.0/24"}
	if m = test(except); len(m) != 0 {
		t.Fatalf("excepted range: %+v", m)
	}

	live := in(CondDisabledAddress, Params{})
	off := false
	live.DryRun = &off
	h.rule(live, nil)
	h.e.evaluate(h.ctx, h.now)
	h.e.evaluate(h.ctx, h.now.Add(2*addressesRefresh)) // same episode
	if len(h.notifier.notices) != 1 {
		t.Fatalf("notices = %+v", h.notifier.notices)
	}
}
