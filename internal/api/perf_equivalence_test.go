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
// a synthetic dataset that includes active plays.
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
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := New(Deps{Config: &config.Config{}, DB: db, Analytics: analytics.New(db), Log: log, Version: "test"})
	admin := &auth.Principal{AccountID: 1, Permissions: []auth.Permission{auth.PermAll}}
	scoped := &auth.Principal{AccountID: 2, Permissions: []auth.Permission{auth.PermAll}, ServerScope: []int64{res.ServerIDs[0], res.ServerIDs[2]}}
	nobody := &auth.Principal{AccountID: 3, Permissions: []auth.Permission{auth.PermAll}, ServerScope: []int64{}}
	from := now.AddDate(0, 0, -20).UnixMilli()
	queries := []string{"", "include_active=1", fmt.Sprintf("server_id=%d", res.ServerIDs[1]), fmt.Sprintf("server_id=%d&include_active=1", res.ServerIDs[0]),
		"user_id=3", "user_id=3&include_active=1", fmt.Sprintf("from=%d", from), fmt.Sprintf("from=%d&to=%d&include_active=1", from, now.UnixMilli()),
		"provider=emby", "provider=silo&include_active=1", "method=transcode", "type=episode&outcome=completed", "q=Film+00", "q=bench-user-000&include_active=1",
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
	// Without the indexes of migration 0014 the same pages come back.
	for _, ix := range []string{"plays_end", "plays_ended_watched", "plays_ended_stats"} {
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
