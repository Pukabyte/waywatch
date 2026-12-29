package api

import (
	"fmt"
	"testing"
)

func TestShortAttempts(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	sid := e.addServer(a, "Home")
	u := e.mediaUser(sid, "keith", false, 2)
	for i := range 3 {
		if _, err := e.db.W.Exec(`INSERT INTO plays(server_id,media_user_id,user_name,title,item_type,started_at,last_seen_at,state) VALUES(?,?,'keith','Probe','movie',?,?,'short')`, sid, u, 5000+i, 5000+i); err != nil {
			t.Fatal(err)
		}
	}
	list := func(query string) (total int, items int) {
		t.Helper()
		var out struct {
			Total int
			Items []struct{ State string }
		}
		if code := a.do("GET", "/api/v1/history"+query, nil, &out); code != 200 {
			t.Fatalf("%s: %d", query, code)
		}
		return out.Total, len(out.Items)
	}
	for query, want := range map[string]int{"": 2, "?include_active=1": 2, "?short=1": 3, "?short=1&type=movie": 3, "?short=1&q=Probe": 3, "?q=Probe": 0,
		fmt.Sprintf("?user_id=%d", u): 2, fmt.Sprintf("?short=1&user_id=%d", u): 3} {
		if total, n := list(query); total != want || n != want {
			t.Errorf("history%s: total %d, %d items, want %d", query, total, n, want)
		}
	}
	var prof struct {
		Stats struct {
			Plays int
			Short int `json:"short_plays"`
		}
	}
	a.do("GET", fmt.Sprintf("/api/v1/users/%d", u), nil, &prof)
	if prof.Stats.Plays != 2 || prof.Stats.Short != 3 {
		t.Fatalf("profile = %+v", prof)
	}

	var set struct {
		Min int `json:"min_watch_seconds"`
	}
	if code := a.do("PUT", "/api/v1/history/settings", map[string]int{"min_watch_seconds": 45}, &set); code != 200 || set.Min != 45 {
		t.Fatalf("put: %d %+v", code, set)
	}
	if code := a.do("GET", "/api/v1/history/settings", nil, &set); code != 200 || set.Min != 45 {
		t.Fatalf("get: %d %+v", code, set)
	}
	for _, bad := range []any{map[string]int{"min_watch_seconds": -1}, map[string]int{"min_watch_seconds": 3601}, map[string]int{}} {
		if code := a.do("PUT", "/api/v1/history/settings", bad, nil); code != 400 {
			t.Errorf("%v: %d", bad, code)
		}
	}
	if code := e.token(a, "history.view").do("PUT", "/api/v1/history/settings", map[string]int{"min_watch_seconds": 0}, nil); code != 403 {
		t.Errorf("without settings.manage: %d", code)
	}
	if code := e.account(a, "scopedshort", "admin", []int64{sid}).do("PUT", "/api/v1/history/settings", map[string]int{"min_watch_seconds": 0}, nil); code != 403 {
		t.Errorf("scoped account: %d", code)
	}

	// Forgetting a user removes the attempts too.
	if code := a.do("POST", fmt.Sprintf("/api/v1/privacy/users/%d/forget", u), map[string]any{"confirm": true}, nil); code != 200 {
		t.Fatalf("forget: %d", code)
	}
	var left int
	if err := e.db.R.QueryRow(`SELECT COUNT(*) FROM plays WHERE server_id=?`, sid).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d plays left after forgetting, %v", left, err)
	}
}
