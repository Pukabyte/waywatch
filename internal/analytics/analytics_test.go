package analytics

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

func setup(t *testing.T) (*Service, *database.DB) {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.W.Exec(`INSERT INTO servers(id,name,provider,url,credential_enc,created_at,updated_at) VALUES(1,'A','jellyfin','http://a',x'00',0,0)`)
	return New(db), db
}

func addPlay(t *testing.T, db *database.DB, start, stop time.Time, method string, watchedMS int64) {
	t.Helper()
	_, err := db.W.Exec(`INSERT INTO plays(server_id,started_at,stopped_at,last_seen_at,watched_ms,play_method,state,outcome,title,item_type,user_name)
		VALUES(1,?,?,?,?,?,'ended','completed','x','movie','u')`, start.UnixMilli(), stop.UnixMilli(), stop.UnixMilli(), watchedMS, method)
	if err != nil {
		t.Fatal(err)
	}
}

func TestTimeseriesTimezoneBuckets(t *testing.T) {
	s, db := setup(t)
	ny, _ := time.LoadLocation("America/New_York")
	// 2026-12-02 03:00 UTC = 2026-12-01 22:00 New York.
	start := time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)
	addPlay(t, db, start, start.Add(time.Hour), "transcode", 3_600_000)
	f := Filter{From: time.Date(2026, 12, 1, 0, 0, 0, 0, ny), To: time.Date(2026, 12, 3, 0, 0, 0, 0, ny), Loc: ny}
	pts, err := s.Timeseries(context.Background(), f, "day")
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 2 || pts[0].Plays != 1 || pts[0].Transcode != 1 || pts[1].Plays != 0 {
		t.Fatalf("points = %+v", pts)
	}
}

func TestConcurrencyPeak(t *testing.T) {
	s, db := setup(t)
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	addPlay(t, db, base, base.Add(2*time.Hour), "direct_play", 1)                                  // 10-12
	addPlay(t, db, base.Add(30*time.Minute), base.Add(90*time.Minute), "direct_play", 1)           // 10:30-11:30
	addPlay(t, db, base.Add(2*time.Hour), base.Add(3*time.Hour), "direct_play", 1)                 // 12-13, back-to-back with first
	addPlay(t, db, base.Add(-5*time.Hour), base.Add(5*time.Hour+30*time.Minute), "direct_play", 1) // spans whole range, started before
	f := Filter{From: base, To: base.Add(4 * time.Hour), Loc: time.UTC}
	pts, err := s.Concurrency(context.Background(), f, "hour")
	if err != nil {
		t.Fatal(err)
	}
	want := []int{3, 3, 2, 2} // 10h: long+A+B; 11h: long+A+B(until 11:30); 12h: long+C (A ends as C starts); 13h: long only... C ends 13:00
	got := []int{}
	for _, p := range pts {
		got = append(got, p.Peak)
	}
	if len(got) != 4 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("peaks = %v, want prefix %v", got, want[:3])
	}
	if got[3] != 2 { // 13:00 edge: C stop and long still active -> level 2 at bucket start
		t.Fatalf("bucket 13h peak = %d", got[3])
	}
}

func TestBreakdownHourOfDayFilled(t *testing.T) {
	s, db := setup(t)
	base := time.Date(2026, 12, 1, 21, 15, 0, 0, time.UTC)
	addPlay(t, db, base, base.Add(time.Hour), "direct_play", 10)
	items, err := s.Breakdown(context.Background(), Filter{From: base.Add(-time.Hour), To: base.Add(time.Hour), Loc: time.UTC}, "hour_of_day", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 24 || items[21].Plays != 1 {
		t.Fatalf("items=%v", items)
	}
	// 1 December 2026 is a Tuesday: day 1 counted from Monday.
	items, err = s.Breakdown(context.Background(), Filter{From: base.Add(-time.Hour), To: base.Add(time.Hour), Loc: time.UTC}, "day_hour", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 168 || items[45].Plays != 1 || items[45].Key != "45" || items[45].Label != "Tuesday 21:00" {
		t.Fatalf("%d items, slot 45 = %+v", len(items), items[45])
	}
	if _, err := s.Breakdown(context.Background(), Filter{From: base, To: base, Loc: time.UTC}, "nope", 5); err == nil {
		t.Fatal("unknown dimension accepted")
	}
}
