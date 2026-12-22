package library

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"testing"
	"time"
)

// rowsOf returns a query's rows as text, for comparing two queries.
func (h *harness) rowsOf(q string, args ...any) []string {
	h.t.Helper()
	rows, err := h.db.R.Query(q, args...)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	out := []string{}
	for rows.Next() {
		vals, ptrs := make([]any, len(cols)), make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, fmt.Sprint(vals...))
	}
	return out
}

func (h *harness) checkTotals(when string) {
	h.t.Helper()
	got := h.rowsOf(`SELECT * FROM library_totals ORDER BY 1,2,3,4,5,6,7,8`)
	want := h.rowsOf(`SELECT server_id,library_remote_id,item_type,resolution,video_codec,hdr,container,audio_codecs,COUNT(*),COUNT(size_bytes),
		COALESCE(SUM(size_bytes),0),COALESCE(SUM(runtime_ms),0) FROM library_items WHERE removed_at IS NULL GROUP BY 1,2,3,4,5,6,7,8 ORDER BY 1,2,3,4,5,6,7,8`)
	if !reflect.DeepEqual(got, want) {
		h.t.Fatalf("%s: library_totals = %v\nwant %v", when, got, want)
	}
	got = h.rowsOf(`SELECT * FROM library_months WHERE items<>0 ORDER BY 1,2,3`)
	want = h.rowsOf(`SELECT server_id,strftime('%Y-%m',COALESCE(added_at,first_seen_at)/1000,'unixepoch'),
		COALESCE(strftime('%Y-%m',removed_at/1000,'unixepoch'),''),COUNT(*) FROM library_items WHERE item_type<>'series' GROUP BY 1,2,3 ORDER BY 1,2,3`)
	if !reflect.DeepEqual(got, want) {
		h.t.Fatalf("%s: library_months = %v\nwant %v", when, got, want)
	}
}

// TestScaledQueriesMatchPlainOnes edits a library at random and compares the
// kept totals, and the numbers derived from them by subtraction, with
// straightforward queries over every item.
func TestScaledQueriesMatchPlainOnes(t *testing.T) {
	h := seed(t)
	r := rand.New(rand.NewPCG(1, 2))
	pick := func(v ...string) string { return v[r.IntN(len(v))] }
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := h.db.W.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	day := int64(86400000)
	now := h.now.UnixMilli()
	maybe := func(v int64) any {
		if r.IntN(4) == 0 {
			return nil
		}
		return v
	}
	for i := range 400 {
		exec(`INSERT INTO library_items(server_id,remote_id,library_remote_id,item_type,title,added_at,first_seen_at,last_seen_at,removed_at,
			resolution,video_codec,container,audio_codecs,size_bytes,runtime_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			h.id, fmt.Sprintf("r%d", i), pick("movies", "shows", ""), pick("movie", "episode", "track", "series"), fmt.Sprintf("T%d", r.IntN(300)),
			maybe(now-r.Int64N(700)*day), now-r.Int64N(200)*day, now, []any{nil, nil, nil, now - r.Int64N(60)*day}[r.IntN(4)],
			pick("4K", "1080p"), pick("hevc", "h264"), pick("mkv", "mp4"), pick("aac", "aac,ac3"), maybe(r.Int64N(1e10)), maybe(r.Int64N(1e7)))
	}
	for range 500 {
		h.playDur(fmt.Sprintf("r%d", r.IntN(600)), h.now.Add(-time.Duration(r.IntN(300*24))*time.Hour), int64(r.IntN(3))*1000, int64(r.IntN(3000)))
	}
	h.checkTotals("after inserts")
	for i := range 400 {
		id := fmt.Sprintf("r%d", r.IntN(400))
		switch r.IntN(7) {
		case 0:
			exec(`DELETE FROM library_items WHERE remote_id=?`, id)
		case 1:
			exec(`UPDATE library_items SET removed_at=? WHERE remote_id=?`, now-r.Int64N(60)*day, id)
		case 2:
			exec(`UPDATE library_items SET removed_at=NULL WHERE remote_id=?`, id)
		case 3:
			exec(`UPDATE library_items SET size_bytes=?, runtime_ms=? WHERE remote_id=?`, maybe(r.Int64N(1e10)), maybe(r.Int64N(1e7)), id)
		case 4:
			exec(`UPDATE library_items SET library_remote_id=?, resolution=?, video_codec='av1' WHERE remote_id=?`, pick("movies", "shows"), pick("4K", ""), id)
		case 5:
			exec(`UPDATE library_items SET added_at=? WHERE remote_id=?`, maybe(now-r.Int64N(700)*day), id)
		case 6:
			exec(`UPDATE library_items SET item_type=? WHERE remote_id=?`, pick("movie", "series", "track"), id)
		}
		if i%50 == 0 {
			h.checkTotals(fmt.Sprintf("after edit %d", i))
		}
	}
	h.checkTotals("after edits")

	for _, days := range []int{5, 90, 200} {
		cutoff := h.now.Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
		for _, typ := range []string{"", "movie", "track"} {
			cold := `FROM library_items i LEFT JOIN plays p ON p.server_id=i.server_id AND p.item_remote_id=i.remote_id AND p.state='ended'
				WHERE i.removed_at IS NULL AND i.item_type<>'series' AND (?='' OR i.item_type=?) AND COALESCE(i.added_at,i.first_seen_at)<?
				GROUP BY i.id HAVING MAX(p.started_at) IS NULL OR MAX(p.started_at)<?`
			c, err := h.svc.Cold(h.ctx, Filter{}, ColdQuery{Days: days, Type: typ})
			if err != nil {
				t.Fatal(err)
			}
			want := h.rowsOf(`SELECT COUNT(*),COALESCE(SUM(never),0),COALESCE(SUM(size),0),COALESCE(SUM(size IS NULL),0) FROM
				(SELECT i.size_bytes AS size, MAX(p.started_at) IS NULL AS never `+cold+`)`, typ, typ, cutoff, cutoff)[0]
			if got := fmt.Sprint(c.Total, c.NeverWatched, c.SizeBytes, c.WithoutSize); got != want || int64(len(c.Items)) != c.Total {
				t.Fatalf("cold %d %q = %s (%d listed), want %s", days, typ, got, len(c.Items), want)
			}
			w, err := h.svc.Watch(h.ctx, Filter{From: h.now.Add(-time.Hour), To: h.now}, WatchQuery{Kind: "never", Type: typ, MinAgeDays: days, Limit: 1000})
			if err != nil {
				t.Fatal(err)
			}
			want = h.rowsOf(`SELECT COUNT(*),COALESCE(SUM(size),0) FROM (SELECT i.size_bytes AS size, MAX(p.started_at) AS last `+cold+`) WHERE last IS NULL`,
				typ, typ, cutoff, cutoff)[0]
			if got := fmt.Sprint(w.Total, w.SizeBytes); got != want || int64(len(w.Items)) != w.Total {
				t.Fatalf("never %d %q = %s (%d listed), want %s", days, typ, got, len(w.Items), want)
			}
		}
		f := Filter{From: h.now.Add(-100 * 24 * time.Hour), To: h.now}
		st, err := h.svc.LibraryStats(h.ctx, f, days)
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, l := range st.Libraries {
			got = append(got, fmt.Sprint(l.LibraryID, l.Items, l.SizeBytes, l.WithoutSize, l.Plays, l.WatchedMS, l.WatchedItems, l.NeverWatched,
				l.ColdItems, l.ColdSizeBytes, l.ColdNoSize))
		}
		want := []string{}
		for _, lib := range st.Libraries {
			var v [10]int64
			if err := h.db.R.QueryRow(`SELECT COUNT(*),COALESCE(SUM(size),0),COALESCE(SUM(size IS NULL),0),SUM(rplays),SUM(rms),SUM(rplays>0),SUM(last IS NULL),
				SUM(cold),COALESCE(SUM(CASE WHEN cold THEN size END),0),SUM(cold AND size IS NULL) FROM (SELECT i.size_bytes AS size, MAX(p.started_at) AS last,
				COALESCE(SUM(p.started_at>=?1 AND p.started_at<?2),0) AS rplays, COALESCE(SUM(CASE WHEN p.started_at>=?1 AND p.started_at<?2 THEN p.watched_ms END),0) AS rms,
				(MAX(p.started_at) IS NULL OR MAX(p.started_at)<?3) AND COALESCE(i.added_at,i.first_seen_at)<?3 AS cold
				FROM library_items i LEFT JOIN plays p ON p.server_id=i.server_id AND p.item_remote_id=i.remote_id AND p.state='ended'
				WHERE i.removed_at IS NULL AND i.item_type<>'series' AND i.library_remote_id=?4 GROUP BY i.id)`,
				f.From.UnixMilli(), f.To.UnixMilli(), cutoff, lib.LibraryID).
				Scan(&v[0], &v[1], &v[2], &v[3], &v[4], &v[5], &v[6], &v[7], &v[8], &v[9]); err != nil {
				t.Fatal(err)
			}
			want = append(want, fmt.Sprint(lib.LibraryID, v[0], v[1], v[2], v[3], v[4], v[5], v[6], v[7], v[8], v[9]))
		}
		if !reflect.DeepEqual(got, want) || len(got) < 2 {
			t.Fatalf("library stats %d days = %v\nwant %v", days, got, want)
		}
	}

	// Removing a server deletes its items through a foreign key.
	exec(`DELETE FROM servers WHERE id=?`, h.id)
	h.checkTotals("after removing the server")
	if n := len(h.rowsOf(`SELECT 1 FROM library_totals`)); n != 0 {
		t.Fatalf("%d totals left after removing the server", n)
	}
}

func TestListSorts(t *testing.T) {
	h := seed(t)
	h.play("m1", h.now.Add(-3*time.Hour), "direct_play", "")
	h.play("m1", h.now.Add(-2*time.Hour), "direct_play", "")
	h.play("m2", h.now.Add(-time.Hour), "direct_play", "")
	f := Filter{From: h.now.Add(-24 * time.Hour), To: h.now}
	for _, name := range []string{"added", "size", "runtime", "title"} {
		up, n, err := h.svc.Items(h.ctx, Filter{}, ItemQuery{Sort: name + "_asc"})
		if err != nil {
			t.Fatal(err)
		}
		down, _, err := h.svc.Items(h.ctx, Filter{}, ItemQuery{Sort: name + "_desc"})
		if err != nil || int64(len(up)) != n || len(down) != len(up) {
			t.Fatalf("%s: %d up, %d down, total %d, %v", name, len(up), len(down), n, err)
		}
		if name != "size" {
			continue
		}
		for _, list := range [][]Item{up, down} {
			for i := 1; i < len(list); i++ {
				a, b := list[i-1].SizeBytes, list[i].SizeBytes
				if a == nil && b != nil {
					t.Fatal("an unknown size sorts before a known one")
				}
				if a != nil && b != nil && (*a > *b) == (&list[0] == &up[0]) && *a != *b {
					t.Fatalf("size order wrong: %d then %d", *a, *b)
				}
			}
		}
	}
	first := func(kind, sort string) string {
		t.Helper()
		w, err := h.svc.Watch(h.ctx, f, WatchQuery{Kind: kind, Sort: sort})
		if err != nil || len(w.Items) == 0 {
			t.Fatalf("%s %s: %v", kind, sort, err)
		}
		return w.Items[0].RemoteID
	}
	for sort, want := range map[string]string{"plays_desc": "m1", "plays_asc": "m2", "last_played": "m2", "last_played_asc": "m1", "watched": "m1"} {
		if got := first("most", sort); got != want {
			t.Errorf("most watched by %s starts with %s, want %s", sort, got, want)
		}
	}
	for _, bad := range []string{"nope", "size_up", "size;drop"} {
		if _, _, err := h.svc.Items(h.ctx, Filter{}, ItemQuery{Sort: bad}); err == nil {
			t.Errorf("items sort %q accepted", bad)
		}
		if _, err := h.svc.Watch(h.ctx, f, WatchQuery{Kind: "most", Sort: bad}); err == nil {
			t.Errorf("watch sort %q accepted", bad)
		}
		if _, err := h.svc.Cold(h.ctx, f, ColdQuery{Sort: bad}); err == nil {
			t.Errorf("cold sort %q accepted", bad)
		}
	}
}
