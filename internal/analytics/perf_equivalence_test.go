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

// TestConcurrencyIndexGivesSameResults checks that the plays_end search
// (migration 0014) returns exactly what a full scan returns, on a synthetic
// dataset with active plays, for several ranges, buckets and filters.
func TestConcurrencyIndexGivesSameResults(t *testing.T) {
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
	type c struct {
		f      Filter
		bucket string
	}
	ny, _ := time.LoadLocation("America/New_York")
	var cases []c
	for _, days := range []int{1, 7, 30, 120, 400} {
		for _, bucket := range []string{"hour", "day"} {
			if bucket == "hour" && days > 30 {
				continue
			}
			base := Filter{From: now.AddDate(0, 0, -days), To: now.Add(time.Hour), Loc: time.UTC}
			cases = append(cases, c{base, bucket})
			one := base
			one.ServerID = res.ServerIDs[1]
			cases = append(cases, c{one, bucket})
			scoped := base
			scoped.ServerScope = []int64{res.ServerIDs[0], res.ServerIDs[2]}
			scoped.Loc = ny
			cases = append(cases, c{scoped, bucket})
		}
	}
	// A window in the past.
	cases = append(cases, c{Filter{From: now.AddDate(0, 0, -60), To: now.AddDate(0, 0, -45), Loc: time.UTC}, "day"})

	withIndex := make([][]ConcurrencyPoint, len(cases))
	for i, cs := range cases {
		if withIndex[i], err = s.Concurrency(ctx, cs.f, cs.bucket); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.W.Exec(`DROP INDEX plays_end`); err != nil {
		t.Fatal(err)
	}
	nonZero := 0
	for i, cs := range cases {
		got, err := s.Concurrency(ctx, cs.f, cs.bucket)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, withIndex[i]) {
			t.Fatalf("case %d (%+v %s): index result differs from full scan", i, cs.f, cs.bucket)
		}
		for _, p := range got {
			if p.Peak > 0 {
				nonZero++
				break
			}
		}
	}
	if nonZero < len(cases)-1 {
		t.Fatalf("dataset too sparse: only %d of %d cases have plays", nonZero, len(cases))
	}
}
