package analytics

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/benchdata"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/rollups"
)

// rollupFilters are ranges and filters that exercise every part of a
// plan: partial days at both ends, whole days, whole months, ranges in the
// future, and time zones whose offsets are whole hours, half hours and
// three quarters of an hour (where hour rows straddle local buckets; Asia/
// Kathmandu is UTC+5:45).
func rollupFilters(now time.Time, servers []int64) []Filter {
	zones := []string{"UTC", "America/New_York", "Asia/Kathmandu"}
	var out []Filter
	for i, z := range zones {
		loc, err := time.LoadLocation(z)
		if err != nil {
			panic(err)
		}
		for _, r := range []struct{ from, to time.Time }{
			{now.AddDate(0, 0, -30), now},
			{now.AddDate(0, 0, -95).Add(17*time.Minute + 3*time.Second), now.Add(-2 * time.Hour)},
			{now.AddDate(0, 0, -400), now.Add(48 * time.Hour)},
			{time.Date(2026, 1, 1, 0, 0, 0, 0, loc), time.Date(2026, 4, 1, 0, 0, 0, 0, loc)},
			{time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)},
		} {
			base := Filter{From: r.from, To: r.to, Loc: loc}
			out = append(out, base)
			if i%2 == 0 {
				one := base
				one.ServerID = servers[1]
				out = append(out, one)
			} else {
				scoped := base
				scoped.ServerScope = []int64{servers[0], servers[2]}
				out = append(out, scoped)
			}
		}
	}
	none := out[0]
	none.ServerScope = []int64{}
	return append(out, none)
}

// statistics computes every rollup-backed statistic for the filters.
func statistics(t *testing.T, s *Service, filters []Filter) []any {
	t.Helper()
	ctx := context.Background()
	var out []any
	add := func(v any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	for _, f := range filters {
		add(s.Summary(ctx, f))
		for _, b := range []string{"day", "week", "month"} {
			add(s.Timeseries(ctx, f, b))
		}
		if f.To.Sub(f.From) <= 40*24*time.Hour {
			add(s.Timeseries(ctx, f, "hour"))
		}
		for _, d := range []string{"user", "server", "provider", "client", "device", "method", "item_type", "video_codec", "outcome",
			"hour_of_day", "day_of_week", "day_hour", "source_resolution", "stream_resolution", "transcode_reason"} {
			add(s.Breakdown(ctx, f, d, 8))
		}
		for _, k := range []string{"movie", "show", "episode", "track"} {
			for _, by := range []string{TopByPlays, TopByWatchTime, TopByViewers} {
				add(s.Top(ctx, f, k, by, 8))
			}
		}
	}
	return out
}

func compareStatistics(t *testing.T, stage string, rolled, direct *Service, filters []Filter) {
	t.Helper()
	start := time.Now()
	a := statistics(t, rolled, filters)
	mid := time.Now()
	b := statistics(t, direct, filters)
	t.Logf("%s: rollups %v, plays %v", stage, mid.Sub(start), time.Since(mid))
	if len(a) != len(b) {
		t.Fatalf("%s: %d results with rollups, %d without", stage, len(a), len(b))
	}
	for i := range a {
		if !reflect.DeepEqual(a[i], b[i]) {
			t.Fatalf("%s: result %d differs:\n rollups %+v\n plays   %+v", stage, i, a[i], b[i])
		}
	}
}

// TestRollupsMatchPlays checks that statistics computed with play rollups
// are identical to those computed from the plays alone: after a full
// refresh, after random changes through every kind of write (insert,
// update, delete, a play ending, a user forgotten, a server removed) while
// days are still marked, after a partial refresh and after a full one.
func TestRollupsMatchPlays(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 6, 1, 12, 34, 0, 0, time.UTC)
	plays := 6000
	if raceEnabled || testing.Short() {
		// The race detector makes every query many times slower; a smaller
		// history and a sample of the filters keep the run within CI limits
		// while still covering every zone and kind of range.
		plays = 1500
	}
	res, err := benchdata.Generate(ctx, db, benchdata.Spec{Servers: 4, UsersPerServer: 20, Plays: plays, ActivePlays: 20, Days: 420, Now: now, Seed: 7})
	if err != nil {
		t.Fatal(err)
	}
	rolled, direct := New(db), &Service{db: db, direct: true}
	filters := rollupFilters(now, res.ServerIDs)
	if raceEnabled || testing.Short() {
		var sample []Filter
		for i, f := range filters {
			if i%3 == 0 {
				sample = append(sample, f)
			}
		}
		filters = sample
	}

	var dirty, months, dayRows, monthRows int
	db.R.QueryRow(`SELECT COUNT(*) FROM play_rollup_dirty WHERE grain=1`).Scan(&dirty)
	db.R.QueryRow(`SELECT COUNT(*) FROM play_rollup_dirty WHERE grain=2`).Scan(&months)
	db.R.QueryRow(`SELECT COUNT(*) FROM play_rollups WHERE grain=1`).Scan(&dayRows)
	db.R.QueryRow(`SELECT COUNT(*) FROM play_rollups WHERE grain=2`).Scan(&monthRows)
	if dirty != 0 || months != 1 || dayRows == 0 || monthRows == 0 {
		t.Fatalf("after generation: %d marked days, %d marked months (want only the current one), %d day rows, %d month rows", dirty, months, dayRows, monthRows)
	}
	// The plans really use rollups.
	tx, _ := db.R.Begin()
	p, err := rollups.MakePlan(ctx, tx, now.AddDate(0, 0, -400).UnixMilli(), now.UnixMilli())
	tx.Rollback()
	if err != nil || len(p.Months) == 0 || len(p.Days) == 0 || len(p.Direct) != 2 {
		t.Fatalf("plan %+v, %v", p, err)
	}
	compareStatistics(t, "refreshed", rolled, direct, filters)

	r := rand.New(rand.NewPCG(11, 12))
	edit := func(round int) {
		t.Helper()
		var ids []int64
		rows, err := db.R.Query(`SELECT id FROM plays ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var id int64
			rows.Scan(&id)
			ids = append(ids, id)
		}
		rows.Close()
		pick := func() int64 { return ids[r.IntN(len(ids))] }
		exec := func(q string, args ...any) {
			t.Helper()
			if _, err := db.W.Exec(q, args...); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		for range 40 {
			switch r.IntN(9) {
			case 0: // deletion (history, privacy, retention, import rollback)
				exec(`DELETE FROM plays WHERE id=?`, pick())
			case 1: // a new finished play (live or imported), possibly long ago
				exec(`INSERT INTO plays(server_id,media_user_id,device_id,user_name,item_remote_id,item_type,title,series_title,client,device_name,
					started_at,stopped_at,last_seen_at,watched_ms,paused_ms,play_method,state,outcome,est_bytes,transcode_reasons,source_width,source_height,source_video_codec)
					SELECT server_id,media_user_id,device_id,user_name||?,item_remote_id,item_type,title,series_title,client,device_name,
					started_at-?,stopped_at-?,last_seen_at-?,watched_ms+7,paused_ms,play_method,'ended',outcome,est_bytes,transcode_reasons,source_width,source_height,source_video_codec
					FROM plays WHERE id=?`, fmt.Sprint(round), r.Int64N(30*86400000), 0, 0, pick())
			case 2: // edits that move a play or change what it counts as
				exec(`UPDATE plays SET started_at=started_at+?, play_method=?, outcome=? WHERE id=?`,
					r.Int64N(5*86400000)-2*86400000, []string{"direct_play", "transcode", "unknown", "weird"}[r.IntN(4)],
					[]any{"completed", "abandoned", nil, ""}[r.IntN(4)], pick())
			case 3:
				exec(`UPDATE plays SET watched_ms=watched_ms*2, title=title||'x', transcode_reasons=? WHERE id=?`,
					[]string{`["A","B"]`, `[]`, `not json`, `["A","A"]`}[r.IntN(4)], pick())
			case 4: // an active play ends
				exec(`UPDATE plays SET state='ended', outcome='completed', stopped_at=last_seen_at WHERE id IN (SELECT id FROM plays WHERE state<>'ended' LIMIT 1)`)
			case 5: // a finished play is reopened (not done by Waywatch today, but must stay exact)
				exec(`UPDATE plays SET state='playing', outcome=NULL WHERE id=?`, pick())
			case 6: // forget a user: media_user_id is cleared (ON DELETE SET NULL)
				exec(`DELETE FROM media_users WHERE id=(SELECT media_user_id FROM plays WHERE id=? AND media_user_id IS NOT NULL)`, pick())
			case 7: // a device removed
				exec(`DELETE FROM devices WHERE id=(SELECT device_id FROM plays WHERE id=? AND device_id IS NOT NULL)`, pick())
			case 8: // a play moved to another server
				exec(`UPDATE plays SET server_id=? WHERE id=?`, res.ServerIDs[r.IntN(len(res.ServerIDs))], pick())
			}
		}
	}
	for round := range 2 {
		edit(round)
		compareStatistics(t, fmt.Sprintf("round %d, marked", round), rolled, direct, filters)
		// A partial refresh: some days recomputed, months not yet.
		if err := db.Tx(ctx, func(tx *sql.Tx) error {
			_, err := rollups.RefreshDays(ctx, tx, 3)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		compareStatistics(t, fmt.Sprintf("round %d, partly refreshed", round), rolled, direct, filters)
		if _, err := rollups.Refresh(ctx, db, now); err != nil {
			t.Fatal(err)
		}
		compareStatistics(t, fmt.Sprintf("round %d, refreshed", round), rolled, direct, filters)
	}
	// Removing a server deletes its plays by cascade.
	if _, err := db.W.Exec(`DELETE FROM servers WHERE id=?`, res.ServerIDs[2]); err != nil {
		t.Fatal(err)
	}
	compareStatistics(t, "server removed", rolled, direct, filters)
	if _, err := rollups.Refresh(ctx, db, now.AddDate(0, 2, 0)); err != nil {
		t.Fatal(err)
	}
	compareStatistics(t, "server removed, refreshed", rolled, direct, filters)
	var left int
	db.R.QueryRow(`SELECT COUNT(*) FROM play_rollups WHERE server_id=?`, res.ServerIDs[2]).Scan(&left)
	if left != 0 {
		t.Fatalf("%d rollup rows left for a removed server", left)
	}
}
