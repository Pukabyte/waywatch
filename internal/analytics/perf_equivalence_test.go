package analytics

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/benchdata"
	"github.com/TaakoOfficial/waywatch/internal/database"
)

// perfIndexes are the indexes migrations 0014 and 0020 add for performance only.
var perfIndexes = []string{"plays_end_cover", "plays_ended_watched", "plays_ended_stats", "plays_ended_user", "plays_ended_item", "plays_ended_series"}

// TestPerformanceIndexesGiveSameResults computes every statistic with the
// indexes of migration 0014, drops them, and checks that the results are
// identical, on a synthetic dataset with active plays, several ranges,
// buckets, time zones and server filters.
func TestPerformanceIndexesGiveSameResults(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	res, err := benchdata.Generate(ctx, db, benchdata.Spec{Servers: 3, UsersPerServer: 25, Plays: 4000, ActivePlays: 30, Days: 120, Now: now, Seed: 3})
	if err != nil {
		t.Fatal(err)
	}
	s := New(db)
	ny, _ := time.LoadLocation("America/New_York")
	var filters []Filter
	for _, days := range []int{1, 7, 30, 120, 400} {
		base := Filter{From: now.AddDate(0, 0, -days), To: now.Add(time.Hour), Loc: time.UTC}
		one := base
		one.ServerID = res.ServerIDs[1]
		scoped := base
		scoped.ServerScope = []int64{res.ServerIDs[0], res.ServerIDs[2]}
		scoped.Loc = ny
		none := base
		none.ServerScope = []int64{}
		filters = append(filters, base, one, scoped, none)
	}
	filters = append(filters, Filter{From: now.AddDate(0, 0, -60), To: now.AddDate(0, 0, -45), Loc: time.UTC})

	compute := func() []any {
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
			if f.To.Sub(f.From) <= 31*24*time.Hour {
				add(s.Timeseries(ctx, f, "hour"))
				add(s.Concurrency(ctx, f, "hour"))
			}
			add(s.Concurrency(ctx, f, "day"))
			for _, d := range []string{"user", "server", "provider", "client", "device", "method", "item_type", "video_codec", "outcome",
				"hour_of_day", "day_of_week", "day_hour", "source_resolution", "stream_resolution", "transcode_reason"} {
				add(s.Breakdown(ctx, f, d, 25))
			}
			for _, k := range []string{"movie", "show", "episode", "track"} {
				add(s.Top(ctx, f, k, TopByPlays, 25))
			}
			add(s.Availability(ctx, f))
		}
		return out
	}
	with := compute()
	var summary *Summary
	for _, v := range with {
		if sm, ok := v.(*Summary); ok && sm.Plays > 1000 {
			summary = sm
		}
	}
	if summary == nil {
		t.Fatal("dataset too small: no range has more than 1000 plays")
	}
	for _, ix := range perfIndexes {
		if _, err := db.W.Exec(`DROP INDEX ` + ix); err != nil {
			t.Fatal(err)
		}
	}
	without := compute()
	if len(with) != len(without) {
		t.Fatalf("%d results with the indexes, %d without", len(with), len(without))
	}
	for i := range with {
		if !reflect.DeepEqual(with[i], without[i]) {
			t.Fatalf("result %d differs:\n with    %+v\n without %+v", i, with[i], without[i])
		}
	}
}
