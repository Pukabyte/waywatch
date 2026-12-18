package analytics

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/benchdata"
	"github.com/TaakoOfficial/waywatch/internal/database"
)

// TestConcurrencyMatchesReference compares Concurrency (plays read in
// parallel parts, swept bucket by bucket) with the previous single-query
// implementation kept below as concurrencyReference, for several part
// counts, buckets, time zones, ranges and server filters, on a synthetic
// dataset with active plays plus hand-made edge cases: plays of zero length,
// plays whose end is before their start, back-to-back plays, and starts and
// stops exactly on bucket boundaries and on the end of the range.
func TestConcurrencyMatchesReference(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	res, err := benchdata.Generate(ctx, db, benchdata.Spec{Servers: 3, UsersPerServer: 25, Plays: 6000, ActivePlays: 40, Days: 400, Now: now, Seed: 5})
	if err != nil {
		t.Fatal(err)
	}
	sid := res.ServerIDs
	day := now.Truncate(24 * time.Hour)
	ms := func(t time.Time) int64 { return t.UnixMilli() }
	edge := func(server int64, start, stop int64, state string) {
		t.Helper()
		var stopped any = stop
		if state != "ended" {
			stopped = nil
		}
		if _, err := db.W.Exec(`INSERT INTO plays(server_id,started_at,stopped_at,last_seen_at,watched_ms,play_method,state,outcome,title,item_type,user_name)
			VALUES(?,?,?,?,1,'direct_play',?,'completed','edge','movie','u')`, server, start, stopped, stop, state); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 30 {
		d := day.AddDate(0, 0, -i*7)
		edge(sid[0], ms(d), ms(d), "ended")                                           // zero length on a day boundary
		edge(sid[1], ms(d.Add(time.Hour)), ms(d.Add(30*time.Minute)), "ended")        // ends before it starts
		edge(sid[2], ms(d.Add(-time.Hour)), ms(d), "ended")                           // stops on a boundary
		edge(sid[2], ms(d), ms(d.Add(time.Hour)), "ended")                            // back-to-back with it
		edge(sid[0], ms(d.Add(-48*time.Hour)), ms(d.Add(72*time.Hour)), "ended")      // spans several days
		edge(sid[1], ms(d.Add(90*time.Minute)), ms(d.Add(90*time.Minute))+1, "ended") // one millisecond
	}
	for range 5 {
		edge(sid[0], ms(now.Add(-time.Hour)), ms(now), "ended") // ties at the end of a range
		edge(sid[1], ms(now.Add(-2*time.Hour)), ms(now.Add(time.Minute)), "playing")
	}
	ny, _ := time.LoadLocation("America/New_York")
	ktm, _ := time.LoadLocation("Asia/Kathmandu")
	var filters []Filter
	for _, loc := range []*time.Location{time.UTC, ny, ktm} {
		for _, r := range [][2]time.Time{
			{now.AddDate(0, 0, -1), now},
			{now.AddDate(0, 0, -7), now.Add(time.Hour)},
			{now.AddDate(0, 0, -30), now},
			{now.AddDate(0, 0, -365), now},
			{now.AddDate(0, 0, -500), now.AddDate(0, 0, 2)},
			{day.AddDate(0, 0, -14), day},
			{now.AddDate(0, 0, -60), now.AddDate(0, 0, -45)},
			{now, now},
			{now, now.Add(time.Millisecond)},
		} {
			base := Filter{From: r[0], To: r[1], Loc: loc}
			one := base
			one.ServerID = sid[1]
			scoped := base
			scoped.ServerScope = []int64{sid[0], sid[2]}
			none := base
			none.ServerScope = []int64{}
			filters = append(filters, base, one, scoped, none)
		}
	}
	s := New(db)
	compared := 0
	for _, f := range filters {
		for _, bucket := range []string{"hour", "day"} {
			if bucket == "hour" && f.To.Sub(f.From) > 40*24*time.Hour {
				continue
			}
			want, werr := concurrencyReference(ctx, db, f, bucket)
			for _, parts := range []int{0, 1, 2, 3, 4, 7} {
				s.parts = parts
				got, gerr := s.Concurrency(ctx, f, bucket)
				if fmt.Sprint(werr) != fmt.Sprint(gerr) {
					t.Fatalf("%+v %s parts=%d: error %v, want %v", f, bucket, parts, gerr, werr)
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("%+v %s parts=%d:\n got  %v\n want %v", f, bucket, parts, got, want)
				}
				compared++
			}
		}
	}
	// The comparison must cover real peaks, not only empty ranges.
	pts, _ := concurrencyReference(ctx, db, Filter{From: now.AddDate(0, 0, -30), To: now, Loc: time.UTC}, "day")
	if slices.MaxFunc(pts, func(a, b ConcurrencyPoint) int { return a.Peak - b.Peak }).Peak < 3 {
		t.Fatalf("dataset too sparse: peaks %v", pts)
	}
	if _, err := s.Concurrency(ctx, Filter{From: now.AddDate(0, 0, -400), To: now, Loc: time.UTC}, "hour"); err == nil {
		t.Fatal("too many buckets accepted")
	}
	t.Logf("%d results compared", compared)
}

// concurrencyReference is the previous implementation of Concurrency: one
// query and one sort of every edge.
func concurrencyReference(ctx context.Context, db *database.DB, f Filter, bucket string) ([]ConcurrencyPoint, error) {
	s := &Service{db: db}
	if bucket != "hour" && bucket != "day" {
		return nil, fmt.Errorf("%w: bucket must be hour or day", ErrBadRequest)
	}
	first, err := BucketStart(f.From, bucket, f.Loc)
	if err != nil {
		return nil, err
	}
	var points []ConcurrencyPoint
	for t := first; t.Before(f.To); t = nextBucket(t, bucket) {
		if len(points) >= maxBuckets {
			return nil, fmt.Errorf("%w: range too large for bucket %q", ErrBadRequest, bucket)
		}
		points = append(points, ConcurrencyPoint{T: t.UnixMilli()})
	}
	// Plays overlapping the range, including ones still active. The search
	// runs on the plays_end_cover index (when each play ended, with its
	// start and server, so the table is not read); the unary + keeps
	// SQLite from choosing the started_at or server indexes instead, whose
	// "started before the end of the range" side covers the whole history.
	w := []string{"+p.started_at<?", "COALESCE(p.stopped_at, p.last_seen_at)>=?"}
	args := []any{f.To.UnixMilli(), first.UnixMilli()}
	if f.ServerID > 0 {
		w = append(w, "+p.server_id=?")
		args = append(args, f.ServerID)
	}
	if f.ServerScope != nil {
		if len(f.ServerScope) == 0 {
			return points, nil
		}
		w = append(w, "+p.server_id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(f.ServerScope)), ",")+")")
		for _, id := range f.ServerScope {
			args = append(args, id)
		}
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT p.started_at, COALESCE(p.stopped_at, p.last_seen_at) FROM plays p WHERE `+strings.Join(w, " AND "), args...)
	if err != nil {
		return nil, err
	}
	// Edges are packed into one integer, time*2 plus 1 for a start, so a
	// plain integer sort orders them by time with stops before starts at
	// the same instant (back-to-back plays are not concurrent).
	var edges []int64
	for rows.Next() {
		var a, b int64
		if err := rows.Scan(&a, &b); err != nil {
			rows.Close()
			return nil, err
		}
		if b < a {
			b = a
		}
		edges = append(edges, a*2+1, b*2)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.Sort(edges)
	if len(points) == 0 {
		return points, nil
	}
	bucketOf := func(ms int64) int {
		// Binary search: last point with T <= ms.
		i := sort.Search(len(points), func(i int) bool { return points[i].T > ms }) - 1
		return i
	}
	cur := 0
	lastIdx := -1 // last bucket whose running level has been applied
	for _, packed := range edges {
		t, d := packed>>1, -1
		if packed&1 == 1 {
			d = +1
		}
		idx := bucketOf(t) // -1 when before the first bucket
		if idx >= len(points) {
			idx = len(points) - 1
		}
		// Buckets reached since the previous edge start at the running level.
		for k := lastIdx + 1; k <= idx; k++ {
			if cur > points[k].Peak {
				points[k].Peak = cur
			}
		}
		if idx > lastIdx {
			lastIdx = idx
		}
		cur += d
		if idx >= 0 && cur > points[idx].Peak {
			points[idx].Peak = cur
		}
	}
	for k := lastIdx + 1; k < len(points); k++ {
		if cur > points[k].Peak {
			points[k].Peak = cur
		}
	}
	return points, nil
}
