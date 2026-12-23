package library

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/itemtags"
	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// itemNames lists the names of an item, wherever they are stored.
func (h *harness) itemNames(remote string) string {
	h.t.Helper()
	return strings.Join(h.rowsOf(`SELECT v FROM (SELECT o.kind||':'||o.name AS v FROM library_item_tags o JOIN library_items i ON i.id=o.item_id WHERE i.remote_id=?1
		UNION ALL SELECT CASE p.kind WHEN 1 THEN 'genre:' ELSE 'actor:' END||n.name FROM library_item_names p JOIN library_names n ON n.id=p.name_id
		JOIN library_items i ON i.id=p.item_id WHERE i.remote_id=?1) ORDER BY v`, remote), " ")
}

// unconvert moves the names of items matching cond back to where versions
// before migration 0029 kept them.
func (h *harness) unconvert(cond string) {
	h.t.Helper()
	for _, q := range []string{
		`INSERT INTO library_item_tags SELECT p.item_id, CASE p.kind WHEN 1 THEN 'genre' ELSE 'actor' END, n.name FROM library_item_names p
			JOIN library_names n ON n.id=p.name_id WHERE p.` + cond,
		`DELETE FROM library_item_names WHERE ` + cond,
	} {
		if _, err := h.db.W.Exec(q); err != nil {
			h.t.Fatal(err)
		}
	}
}

func TestSyncNames(t *testing.T) {
	h := newHarness(t)
	want := func(when, item, names string) {
		t.Helper()
		if got := h.itemNames(item); got != names {
			t.Fatalf("%s: %s has %q, want %q", when, item, got, names)
		}
	}
	a, b := movie("m1", "Alpha", 2001, 1000, " Drama ", "Drama", "drama"), movie("m2", "Beta", 2002, 2000, "Drama")
	for i := range 25 {
		b.Actors = append(b.Actors, fmt.Sprintf("P%02d", i))
	}
	h.fake.set("movies", a, b)
	h.run()
	want("first sync", "m1", "genre:Drama genre:drama")
	if n := h.count(`SELECT COUNT(*) FROM library_item_names p JOIN library_items i ON i.id=p.item_id WHERE i.remote_id='m2' AND p.kind=0`); n != 20 {
		t.Fatalf("%d actors kept, want 20", n)
	}
	h.run()
	want("unchanged", "m1", "genre:Drama genre:drama")

	// Changed while its names are still in the old table.
	h.unconvert("item_id>0")
	h.run()
	want("unchanged, not converted", "m1", "genre:Drama genre:drama")
	a.Genres, a.Actors = []string{"Crime"}, []string{"Ann"}
	h.fake.set("movies", a, b)
	h.run()
	want("changed", "m1", "actor:Ann genre:Crime")
	if n := h.count(`SELECT COUNT(*) FROM library_item_tags o JOIN library_items i ON i.id=o.item_id WHERE i.remote_id='m1'`); n != 0 {
		t.Fatal("the old names of a changed item are still there")
	}

	// Removed items keep their names, and have them when they come back.
	h.fake.set("movies", a)
	h.run()
	h.run()
	if h.count(`SELECT COUNT(*) FROM library_items WHERE remote_id='m2' AND removed_at IS NOT NULL`) != 1 {
		t.Fatal("m2 was not removed")
	}
	names := h.itemNames("m2")
	if !strings.HasSuffix(names, " genre:Drama") {
		t.Fatalf("removed item has %q", names)
	}
	if _, err := itemtags.Convert(h.ctx, h.db); err != nil {
		t.Fatal(err)
	}
	h.fake.set("movies", a, b)
	h.run()
	want("restored", "m2", names)
}

// Popular gives what the query over one table with every name gave before
// migration 0029, whatever part of the library is converted.
func TestPopularMatchesPlainQuery(t *testing.T) {
	h := newHarness(t)
	r := rand.New(rand.NewPCG(1, 2))
	pick := func(prefix string, n, of int) (out []string) {
		for range n {
			out = append(out, fmt.Sprint(prefix, r.IntN(of)))
		}
		return out
	}
	var movies, shows []providers.LibraryItem
	for i := range 60 {
		m := movie(fmt.Sprint("m", i), "M", 2000, 1, pick("g", r.IntN(4), 8)...)
		m.Actors = pick("G", r.IntN(6), 30) // some differ from a genre only in case
		movies = append(movies, m)
		e := episode(fmt.Sprint("e", i), fmt.Sprint("s", i%6), "E", 1, i)
		if i%3 == 0 {
			e.Genres, e.Actors = pick("G", 2, 8), pick("a", 2, 30)
		}
		shows = append(shows, e)
	}
	for i := range 5 { // the sixth series is not listed
		shows = append(shows, providers.LibraryItem{ID: fmt.Sprint("s", i), Type: providers.ItemSeries, Title: "S", Genres: pick("g", i, 8), Actors: pick("a", 3, 30)})
	}
	h.fake.set("movies", movies...)
	h.fake.set("shows", shows...)
	h.svc.opts.PageSize = 100
	h.run()
	for range 400 {
		h.play(pick([]string{"m", "e"}[r.IntN(2)], 1, 65)[0], h.now.Add(-time.Duration(r.IntN(40))*time.Hour), "direct_play", "")
	}
	if _, err := h.db.W.Exec(`UPDATE plays SET watched_ms=id*7%50*1000`); err != nil {
		t.Fatal(err)
	}
	f := Filter{From: h.now.Add(-24 * time.Hour), To: h.now}
	const plain = `WITH tags AS (SELECT item_id, kind, name FROM library_item_tags UNION ALL SELECT p.item_id, CASE p.kind WHEN 1 THEN 'genre' ELSE 'actor' END, n.name
			FROM library_item_names p JOIN library_names n ON n.id=p.name_id),
		pl AS (SELECT i.id AS item_id, i.server_id, i.parent_remote_id, p.watched_ms FROM plays p
			JOIN library_items i ON i.server_id=p.server_id AND i.remote_id=p.item_remote_id
			WHERE p.state='ended' AND p.started_at>=?1 AND p.started_at<?2),
		src AS MATERIALIZED (SELECT pl.watched_ms, CASE WHEN EXISTS (SELECT 1 FROM tags t WHERE t.item_id=pl.item_id AND t.kind=?3)
			THEN pl.item_id ELSE (SELECT s.id FROM library_items s WHERE s.server_id=pl.server_id AND s.remote_id=pl.parent_remote_id
			AND pl.parent_remote_id<>'') END AS tag_item FROM pl) `
	for _, cond := range []string{"", "item_id%3=0", "item_id<70", "item_id>0"} {
		if cond != "" {
			h.unconvert(cond)
		}
		for _, kind := range []string{"genre", "actor"} {
			for _, limit := range []int{4, 100} {
				got, err := h.svc.Popular(h.ctx, f, kind, limit)
				if err != nil {
					t.Fatal(err)
				}
				list := []string{}
				for _, tag := range got.Tags {
					list = append(list, fmt.Sprint(tag.Name, "|", tag.Plays, "|", tag.WatchedMS, "|", tag.Items))
				}
				want := h.rowsOf(plain+`SELECT t.name||'|'||COUNT(*)||'|'||COALESCE(SUM(src.watched_ms),0)||'|'||COUNT(DISTINCT src.tag_item) FROM src JOIN tags t
					ON t.item_id=src.tag_item AND t.kind=?3 GROUP BY t.name ORDER BY COUNT(*) DESC, SUM(src.watched_ms) DESC, t.name LIMIT ?4`,
					f.From.UnixMilli(), f.To.UnixMilli(), kind, limit)
				if len(want) < 4 || !reflect.DeepEqual(list, want) {
					t.Fatalf("%q %s = %v\nwant %v", cond, kind, list, want)
				}
				tagged := h.rowsOf(plain+`SELECT COUNT(*) FROM src WHERE EXISTS (SELECT 1 FROM tags t WHERE t.item_id=src.tag_item AND t.kind=?3)`,
					f.From.UnixMilli(), f.To.UnixMilli(), kind)
				if tagged[0] != fmt.Sprint(got.Tagged) {
					t.Fatalf("%q %s: %d tagged, want %s", cond, kind, got.Tagged, tagged[0])
				}
			}
		}
	}
}

// Neither query may start from every name or every item of the library.
func TestLibraryPlans(t *testing.T) {
	h := seed(t)
	plan := func(q string, args ...any) string {
		t.Helper()
		rows, err := h.db.R.Query(`EXPLAIN QUERY PLAN `+q, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := ""
		for rows.Next() {
			var a, b, c int
			var d string
			if err := rows.Scan(&a, &b, &c, &d); err != nil {
				t.Fatal(err)
			}
			out += d + "\n"
		}
		return out
	}
	f := Filter{From: h.now.Add(-24 * time.Hour), To: h.now}
	src, args := popularSource(f, itemtags.Actor)
	p := plan(src+popularRanking(itemtags.Actor), append(args, 10)...)
	for _, want := range []string{"SEARCH t USING PRIMARY KEY (item_id=? AND kind=?)", "SEARCH n USING INTEGER PRIMARY KEY (rowid=?)",
		"SEARCH o USING PRIMARY KEY (item_id=? AND kind=?)", "SEARCH hn USING PRIMARY KEY (item_id=? AND kind=?)"} {
		if !strings.Contains(p, want) {
			t.Errorf("popular does not %s:\n%s", want, p)
		}
	}
	for _, bad := range []string{"SCAN t ", "SCAN t\n", "SCAN n\n", "SCAN n ", "SCAN o\n", "SCAN o ", "SCAN i\n", "SCAN i "} {
		if strings.Contains(p, bad) {
			t.Errorf("popular reads a whole table (%q):\n%s", bad, p)
		}
	}
	w, wargs := Filter{ServerID: h.id}.where("i.server_id")
	p = plan(`SELECT COUNT(*)`+presentSeries+` WHERE `+w+` AND i.removed_at IS NULL AND i.item_type='series'`+neverSeries, wargs...)
	if !strings.Contains(p, "SEARCH i USING COVERING INDEX library_items_requestable (item_type=?") &&
		!strings.Contains(p, "SEARCH i USING INDEX library_items_requestable (item_type=?") {
		t.Errorf("never watched series are not read from their index:\n%s", p)
	}
}
