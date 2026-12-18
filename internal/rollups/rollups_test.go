package rollups

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

func openDB(t *testing.T) *database.DB {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.W.Exec(`INSERT INTO servers(id,name,provider,url,credential_enc,created_at,updated_at) VALUES(1,'a','jellyfin','http://a.invalid',x'00',0,0),(2,'b','emby','http://b.invalid',x'00',0,0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.Exec(`INSERT INTO media_users(id,server_id,remote_id,name,first_seen_at,last_seen_at) VALUES(7,1,'u7','Ann',0,0)`); err != nil {
		t.Fatal(err)
	}
	return db
}

func ms(s string) int64 {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t.UnixMilli()
}

func marks(t *testing.T, db *database.DB) [][2]int64 {
	t.Helper()
	rows, err := db.R.Query(`SELECT grain, start FROM play_rollup_dirty ORDER BY grain, start`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := [][2]int64{}
	for rows.Next() {
		var g, s int64
		rows.Scan(&g, &s)
		out = append(out, [2]int64{g, s})
	}
	return out
}

func exec(t *testing.T, db *database.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.W.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// TestTriggersMarkDays checks which writes mark a day for recomputation.
func TestTriggersMarkDays(t *testing.T) {
	db := openDB(t)
	day1, day2 := ms("2026-03-10T00:00:00Z"), ms("2026-03-12T00:00:00Z")
	clear := func() { exec(t, db, `DELETE FROM play_rollup_dirty`) }
	expect := func(what string, want ...int64) {
		t.Helper()
		got := []int64{}
		for _, m := range marks(t, db) {
			got = append(got, m[1])
		}
		if want == nil {
			want = []int64{}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: marked %v, want %v", what, got, want)
		}
		clear()
	}
	exec(t, db, `INSERT INTO plays(id,server_id,media_user_id,started_at,last_seen_at,state) VALUES(1,1,7,?,?,'playing')`, day1+5000, day1+5000)
	expect("active play inserted")
	exec(t, db, `UPDATE plays SET last_seen_at=last_seen_at+1, watched_ms=10, user_name='Ann' WHERE id=1`)
	expect("active play polled")
	exec(t, db, `UPDATE plays SET state='ended', outcome='completed' WHERE id=1`)
	expect("play ended", day1)
	exec(t, db, `UPDATE plays SET ip_address='' WHERE id=1`)
	expect("address blanked")
	exec(t, db, `UPDATE plays SET started_at=? WHERE id=1`, day2+1)
	expect("play moved", day1, day2)
	exec(t, db, `INSERT INTO plays(id,server_id,started_at,last_seen_at,state) VALUES(2,2,?,?,'ended'),(3,2,?,?,'ended')`, day1+1, day1+1, day1+2, day1+2)
	expect("plays imported", day1)
	exec(t, db, `DELETE FROM media_users WHERE id=7`) // forget user: media_user_id set to NULL
	expect("user forgotten", day2)
	exec(t, db, `DELETE FROM plays WHERE id=2`)
	expect("play deleted", day1)
	exec(t, db, `DELETE FROM servers WHERE id=2`) // cascade
	expect("server removed", day1)
}

func TestMakePlan(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	plan := func(from, to int64) Plan {
		t.Helper()
		p, err := MakePlan(ctx, db.R, from, to)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	feb, mar, apr, may := ms("2026-02-01T00:00:00Z"), ms("2026-03-01T00:00:00Z"), ms("2026-04-01T00:00:00Z"), ms("2026-05-01T00:00:00Z")
	from, to := ms("2026-01-30T10:00:00Z"), ms("2026-05-03T07:30:00Z")
	got := plan(from, to)
	want := Plan{
		Direct: []Span{{from, ms("2026-01-31T00:00:00Z")}, {ms("2026-05-03T00:00:00Z"), to}},
		Days:   []Span{{ms("2026-01-31T00:00:00Z"), feb}, {may, ms("2026-05-03T00:00:00Z")}},
		Months: []Span{{feb, may}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("clean plan\n got %+v\nwant %+v", got, want)
	}
	if c := got.Covered(); !reflect.DeepEqual(c, []Span{{ms("2026-01-31T00:00:00Z"), ms("2026-05-03T00:00:00Z")}}) {
		t.Fatalf("covered %+v", c)
	}
	// A marked day inside March, and March's month rows out of date.
	d := ms("2026-03-15T00:00:00Z")
	exec(t, db, `INSERT INTO play_rollup_dirty(grain,start) VALUES(1,?),(2,?)`, d, apr)
	got = plan(from, to)
	want = Plan{
		Direct: []Span{{from, ms("2026-01-31T00:00:00Z")}, {d, d + Day}, {ms("2026-05-03T00:00:00Z"), to}},
		Days:   []Span{{ms("2026-01-31T00:00:00Z"), feb}, {mar, d}, {d + Day, may}, {may, ms("2026-05-03T00:00:00Z")}},
		Months: []Span{{feb, mar}},
	}
	want.Days = MergeSpans(want.Days)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("marked plan\n got %+v\nwant %+v", got, want)
	}
	// Ranges inside one day, empty ranges and ranges before 1970.
	for _, r := range [][2]int64{{d + 5, d + 500}, {d, d}, {-3 * Day, 2 * Day}} {
		p := plan(r[0], r[1])
		if len(p.Days)+len(p.Months) != 0 && r[0] >= 0 {
			t.Fatalf("%v: %+v", r, p)
		}
		if r[0] < 0 && (len(p.Direct) == 0 || p.Direct[0] != (Span{-3 * Day, 0})) {
			t.Fatalf("before 1970: %+v", p)
		}
	}
}

// TestRefresh checks day, hour and month rows and which months are left
// to day rows.
func TestRefresh(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	jan := ms("2026-01-05T10:20:00Z")
	feb := ms("2026-02-07T23:59:59Z")
	exec(t, db, `INSERT INTO plays(server_id,media_user_id,user_name,started_at,last_seen_at,state,outcome,play_method,watched_ms,item_type,item_remote_id,title,series_title,transcode_reasons)
		VALUES(1,7,'Ann',?,?,'ended','completed','transcode',100,'episode','e1','Pilot','Show','["A","B"]'),
		      (1,7,'Ann',?,?,'ended','abandoned','direct_play',50,'episode','e2','Two','Show','[]'),
		      (2,NULL,'',?,?,'ended',NULL,'transcode',7,'movie','m1','Film','','oops')`,
		jan, jan, jan+Hour, jan+Hour, feb, feb)
	now := time.UnixMilli(ms("2026-02-20T00:00:00Z"))
	n, err := Refresh(ctx, db, now)
	if err != nil || n != 3 { // two days and January
		t.Fatalf("refreshed %d, %v", n, err)
	}
	if m := marks(t, db); !reflect.DeepEqual(m, [][2]int64{{2, ms("2026-02-01T00:00:00Z")}}) {
		t.Fatalf("marks after refresh: %v (the current month stays marked)", m)
	}
	var hours, plays, watched int64
	db.R.QueryRow(`SELECT COUNT(*), SUM(plays), SUM(watched_ms) FROM play_rollup_hours`).Scan(&hours, &plays, &watched)
	if hours != 3 || plays != 3 || watched != 157 {
		t.Fatalf("hour rows: %d rows, %d plays, %d watched", hours, plays, watched)
	}
	row := func(dim string, grain int, key string) (label string, p, w int64) {
		t.Helper()
		db.R.QueryRow(`SELECT COALESCE(MAX(label),''), COALESCE(SUM(plays),0), COALESCE(SUM(watched_ms),0) FROM play_rollups WHERE dim=? AND grain=? AND key=?`, dim, grain, key).Scan(&label, &p, &w)
		return
	}
	for _, c := range []struct {
		dim   string
		grain int
		key   string
		label string
		plays int64
	}{
		// Users, devices, items and series: month rows only.
		{DimUser, GrainMonth, "7", "Ann", 2}, {DimUser, GrainDay, "7", "", 0}, {DimItemPrefix + "movie", GrainDay, "m1", "", 0},
		{DimShow, GrainMonth, "Show", "e2", 2}, {DimItemPrefix + "episode", GrainMonth, "e1", "Pilot", 1},
		{DimReason, GrainDay, "A", "A", 1}, {DimReason, GrainDay, "unreported", "Not reported", 1},
		{DimOutcome, GrainDay, "", "unknown", 1}, {DimMethod, GrainMonth, "transcode", "transcode", 1},
	} {
		label, p, _ := row(c.dim, c.grain, c.key)
		if label != c.label || p != c.plays {
			t.Fatalf("%s/%d/%s: label %q plays %d", c.dim, c.grain, c.key, label, p)
		}
	}
	// February ends: its month rows are built.
	if n, err := Refresh(ctx, db, now.AddDate(0, 1, 0)); err != nil || n != 1 {
		t.Fatalf("refreshed %d, %v", n, err)
	}
	if m := marks(t, db); len(m) != 0 {
		t.Fatalf("marks %v", m)
	}
	if l, p, _ := row(DimItemPrefix+"movie", GrainMonth, "m1"); p != 1 || l != "Film" {
		t.Fatalf("february month rows missing")
	}
	// Deleting every play empties the rollups.
	exec(t, db, `DELETE FROM plays`)
	if _, err := Refresh(ctx, db, now.AddDate(0, 1, 0)); err != nil {
		t.Fatal(err)
	}
	var left int
	db.R.QueryRow(`SELECT (SELECT COUNT(*) FROM play_rollups) + (SELECT COUNT(*) FROM play_rollup_hours)`).Scan(&left)
	if left != 0 {
		t.Fatalf("%d rollup rows left", left)
	}
}

func TestWorkerStops(t *testing.T) {
	db := openDB(t)
	exec(t, db, `INSERT INTO plays(server_id,started_at,last_seen_at,state) VALUES(1,?,?,'ended')`, ms("2026-01-05T10:20:00Z"), 0)
	w := NewWorker(db, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	if err := w.Start(ctx); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		var n int
		db.R.QueryRow(`SELECT COUNT(*) FROM play_rollup_dirty WHERE grain=1`).Scan(&n)
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker did not refresh")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	w.Wait()
}
