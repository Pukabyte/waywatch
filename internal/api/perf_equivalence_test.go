package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/analytics"
	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/benchdata"
	"github.com/TaakoOfficial/waywatch/internal/config"
	"github.com/TaakoOfficial/waywatch/internal/database"
)

// TestHistoryQueriesMatchReference checks the indexed history count and the
// watched-time sort (docs/performance.md) against plain reference queries on
// a synthetic dataset that includes active and short plays.
func TestHistoryQueriesMatchReference(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	res, err := benchdata.Generate(ctx, db, benchdata.Spec{Servers: 3, UsersPerServer: 25, Plays: 3000, ActivePlays: 40, Days: 90, Now: now, Seed: 5})
	if err != nil {
		t.Fatal(err)
	}
	// Attempts too short to count, which the default and active lists leave out.
	if _, err := db.W.Exec(`UPDATE plays SET state='short' WHERE state='ended' AND id%50=0`); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := New(Deps{Config: &config.Config{}, DB: db, Analytics: analytics.New(db), Log: log, Version: "test"})
	admin := &auth.Principal{AccountID: 1, Permissions: []auth.Permission{auth.PermAll}}
	scoped := &auth.Principal{AccountID: 2, Permissions: []auth.Permission{auth.PermAll}, ServerScope: []int64{res.ServerIDs[0], res.ServerIDs[2]}}
	nobody := &auth.Principal{AccountID: 3, Permissions: []auth.Permission{auth.PermAll}, ServerScope: []int64{}}
	from := now.AddDate(0, 0, -20).UnixMilli()
	queries := []string{"", "include_active=1", fmt.Sprintf("server_id=%d", res.ServerIDs[1]), fmt.Sprintf("server_id=%d&include_active=1", res.ServerIDs[0]),
		"user_id=3", "user_id=3&include_active=1", fmt.Sprintf("from=%d", from), fmt.Sprintf("from=%d&to=%d&include_active=1", from, now.UnixMilli()),
		"provider=emby", "provider=silo&include_active=1", "method=transcode", "type=episode&outcome=completed", "q=Film+00", "q=bench-user-000&include_active=1",
		"method=direct_stream&server_id=2", "outcome=abandoned", "outcome=interrupted&include_active=1", fmt.Sprintf("type=track&from=%d", from),
		"user_id=3&method=transcode", "type=movie&offset=40", "method=nothing", "short=1", "short=1&server_id=2",
		"sort=watched_desc", "sort=watched_desc&offset=100", "sort=watched_desc&server_id=2", "sort=watched_desc&include_active=1", "sort=started_asc&limit=500"}

	list := func(p *auth.Principal, q string) (total int64, ids []int64) {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/v1/history?"+q, nil)
		r = r.WithContext(context.WithValue(r.Context(), principalKey, p))
		w := httptest.NewRecorder()
		if err := s.listHistory(w, r); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		var out struct {
			Total int64        `json:"total"`
			Items []HistoryRow `json:"items"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		for _, it := range out.Items {
			ids = append(ids, it.ID)
		}
		return out.Total, ids
	}
	reference := func(p *auth.Principal, q string) int64 {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/v1/history?"+q, nil)
		where, args, err := historyFilter(r, p)
		if err != nil {
			t.Fatal(err)
		}
		var n int64
		if err := db.R.QueryRow(`SELECT COUNT(*) FROM plays p JOIN servers s ON s.id=p.server_id WHERE `+where, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	type result struct {
		total int64
		ids   []int64
	}
	before := map[string]result{}
	for _, p := range []*auth.Principal{admin, scoped, nobody} {
		for _, q := range queries {
			total, ids := list(p, q)
			if want := reference(p, q); total != want {
				t.Fatalf("scope %v, %q: total %d, reference %d", p.ServerScope, q, total, want)
			}
			before[fmt.Sprint(p.AccountID, q)] = result{total, ids}
		}
	}
	// Without the indexes of migrations 0014 and 0020 the same pages come back.
	for _, ix := range []string{"plays_end_cover", "plays_ended_watched", "plays_ended_stats", "plays_ended_user",
		"plays_ended_method", "plays_ended_type", "plays_ended_outcome", "plays_ended_item", "plays_ended_series"} {
		if _, err := db.W.Exec(`DROP INDEX ` + ix); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []*auth.Principal{admin, scoped, nobody} {
		for _, q := range queries {
			total, ids := list(p, q)
			if b := before[fmt.Sprint(p.AccountID, q)]; total != b.total || !reflect.DeepEqual(ids, b.ids) {
				t.Fatalf("scope %v, %q: differs without the index", p.ServerScope, q)
			}
		}
	}
	if b := before[fmt.Sprint(admin.AccountID, "")]; b.total < 2900 || len(b.ids) != 50 {
		t.Fatalf("unexpected default page: total %d, %d items", b.total, len(b.ids))
	}
}

// TestUserListMatchesReference checks the paged user list (the page is chosen
// before play totals are computed; docs/performance.md) against the plain
// query that computes totals for every user and then sorts.
func TestUserListMatchesReference(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	res, err := benchdata.Generate(ctx, db, benchdata.Spec{Servers: 3, UsersPerServer: 70, Plays: 3000, ActivePlays: 20, Days: 90, Now: now, Seed: 9})
	if err != nil {
		t.Fatal(err)
	}
	// Ties on the sort key: two users with the same name and activity time.
	if _, err := db.W.Exec(`UPDATE media_users SET name='same name', last_activity_at=NULL WHERE id IN (4, 90, 150)`); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := New(Deps{Config: &config.Config{}, DB: db, Analytics: analytics.New(db), Log: log, Version: "test"})
	admin := &auth.Principal{AccountID: 1, Permissions: []auth.Permission{auth.PermAll}}
	scoped := &auth.Principal{AccountID: 2, Permissions: []auth.Permission{auth.PermAll}, ServerScope: []int64{res.ServerIDs[1]}}
	nobody := &auth.Principal{AccountID: 3, Permissions: []auth.Permission{auth.PermAll}, ServerScope: []int64{}}
	queries := []string{"", "limit=500", "offset=50", "limit=7&offset=200", fmt.Sprintf("server_id=%d", res.ServerIDs[2]),
		"q=bench-user-00", "q=same", "offset=1000"}
	type page struct {
		Total int64       `json:"total"`
		Items []MediaUser `json:"items"`
	}
	check := func(p *auth.Principal, q string) {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/v1/users?"+q, nil)
		r = r.WithContext(context.WithValue(r.Context(), principalKey, p))
		w := httptest.NewRecorder()
		if err := s.listUsers(w, r); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		var got page
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}

		// Reference: totals for every matching user, then sort and page.
		where, args := scopeClause(p, "u.server_id")
		if v := r.URL.Query().Get("server_id"); v != "" {
			where += " AND u.server_id=" + v
		}
		if v := r.URL.Query().Get("q"); v != "" {
			where += " AND u.name LIMIT_LIKE"
			args = append(args, "%"+v+"%")
		}
		where = strings.Replace(where, "LIMIT_LIKE", `LIKE ? ESCAPE '\'`, 1)
		limit := clampInt(r.URL.Query().Get("limit"), 50, 1, 500)
		offset := clampInt(r.URL.Query().Get("offset"), 0, 0, 1_000_000)
		rows, err := db.R.Query(mediaUserSelect+` WHERE `+where+` ORDER BY COALESCE(u.last_activity_at,0) DESC, u.name, u.id LIMIT ? OFFSET ?`,
			append(args, limit, offset)...)
		if err != nil {
			t.Fatal(err)
		}
		want := page{Items: []MediaUser{}}
		for rows.Next() {
			u, err := scanMediaUser(rows)
			if err != nil {
				t.Fatal(err)
			}
			want.Items = append(want.Items, u)
		}
		rows.Close()
		if err := db.R.QueryRow(`SELECT COUNT(*) FROM media_users u WHERE `+where, args...).Scan(&want.Total); err != nil {
			t.Fatal(err)
		}
		wb, _ := json.Marshal(want)
		gb, _ := json.Marshal(got)
		if string(wb) != string(gb) {
			t.Fatalf("scope %v, %q:\n got %s\nwant %s", p.ServerScope, q, gb, wb)
		}
		if p == admin && q == "" && (len(got.Items) != 50 || got.Items[0].Plays == 0) {
			t.Fatalf("unexpected default page: %s", gb)
		}
	}
	for _, p := range []*auth.Principal{admin, scoped, nobody} {
		for _, q := range queries {
			check(p, q)
		}
	}
	// The reference does not need the per-user index of migration 0014;
	// without it both must still agree.
	if _, err := db.W.Exec(`DROP INDEX plays_ended_user`); err != nil {
		t.Fatal(err)
	}
	for _, q := range queries {
		check(admin, q)
	}
}
