package library

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func (h *harness) queued() int {
	h.t.Helper()
	var n int
	if err := h.db.R.QueryRow(`SELECT COUNT(*) FROM library_search_queue`).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func (h *harness) index() {
	h.t.Helper()
	if _, err := h.svc.IndexSearch(h.ctx); err != nil {
		h.t.Fatal(err)
	}
	if n := h.queued(); n != 0 {
		h.t.Fatalf("%d items still queued", n)
	}
}

// checkIndex compares the index with the items: every item is found by its
// own title, no other item is, and the parent titles are the present ones.
func (h *harness) checkIndex(when string) {
	h.t.Helper()
	if _, err := h.db.W.Exec(`CREATE VIRTUAL TABLE temp.fresh USING fts5(title, tokenize='trigram', detail='none', content='', columnsize=0)`); err != nil {
		h.t.Fatal(err)
	}
	defer func() { _, _ = h.db.W.Exec(`DROP TABLE temp.fresh`) }()
	if _, err := h.db.W.Exec(`INSERT INTO temp.fresh(rowid,title) SELECT id,title FROM library_items`); err != nil {
		h.t.Fatal(err)
	}
	terms := func(table, schema string) (out []string) {
		h.t.Helper()
		if _, err := h.db.W.Exec(`CREATE VIRTUAL TABLE temp.v USING fts5vocab(` + schema + `, ` + table + `, 'instance')`); err != nil {
			h.t.Fatal(err)
		}
		defer func() { _, _ = h.db.W.Exec(`DROP TABLE temp.v`) }()
		rows, err := h.db.W.Query(`SELECT term||':'||doc FROM temp.v ORDER BY term, doc`)
		if err != nil {
			h.t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				h.t.Fatal(err)
			}
			out = append(out, s)
		}
		if err := rows.Err(); err != nil {
			h.t.Fatal(err)
		}
		return out
	}
	got, want := terms("library_search", "main"), terms("fresh", "temp")
	if !reflect.DeepEqual(got, want) {
		h.t.Fatalf("%s: the index holds %d entries, a fresh one %d, or they differ", when, len(got), len(want))
	}
	missing := h.rowsOf(`SELECT DISTINCT parent_title FROM library_items i WHERE removed_at IS NULL AND item_type<>'series' AND parent_title<>''
		AND NOT EXISTS (SELECT 1 FROM library_search_parents p WHERE p.title=i.parent_title)`)
	if len(missing) > 0 {
		h.t.Fatalf("%s: parent titles %v not listed", when, missing)
	}
}

// TestSearchMatchesLike compares item search with the plain LIKE condition
// over every item while the library changes at random: with everything
// queued, partly indexed and fully indexed.
func TestSearchMatchesLike(t *testing.T) {
	h := seed(t)
	second := h.id + 1
	if _, err := h.db.W.Exec(`INSERT INTO servers(id,name,provider,url,credential_enc,created_at,updated_at) VALUES(?,'Second','jellyfin','http://second',x'',1,1)`, second); err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewPCG(3, 4))
	special := []string{"École Normale", "ÉCOLE normale", "100% Pure_Film", `Say "Hi"`, "naïve Café", "ÅSA", "Ab", "abc", "ABC", "Straße", `C:\Temp\x`,
		"日本語タイトル", "Привет Мир", "привет мир", "", "a", "It's", "AND OR NOT", "tab\there", "Kelvin K sign", "ſtart", "😀😀😀 party", "a\xffbroken\xfe"}
	title := func() string {
		if r.IntN(3) == 0 {
			return special[r.IntN(len(special))]
		}
		return fmt.Sprintf("Item %d", r.IntN(4000))
	}
	parent := func() string {
		switch r.IntN(4) {
		case 0:
			return ""
		case 1:
			return "Show " + special[r.IntN(len(special))]
		}
		return []string{"Series ", "SERIES "}[r.IntN(2)] + fmt.Sprint(r.IntN(200))
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := h.db.W.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	now := h.now.UnixMilli()
	maybe := func(v int64) any {
		if r.IntN(4) == 0 {
			return nil
		}
		return v
	}
	n := 0
	add := func() {
		n++
		exec(`INSERT INTO library_items(server_id,remote_id,library_remote_id,item_type,title,parent_title,season_number,episode_number,added_at,
			first_seen_at,last_seen_at,removed_at,size_bytes,runtime_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			[]int64{h.id, second}[r.IntN(2)], fmt.Sprintf("x%d", n), []string{"movies", "shows"}[r.IntN(2)],
			[]string{"movie", "episode", "episode", "track", "series"}[r.IntN(5)], title(), parent(), maybe(r.Int64N(3)), maybe(r.Int64N(9)),
			maybe(now-r.Int64N(1000)), now-r.Int64N(1000), now, []any{nil, nil, nil, now - r.Int64N(1000)}[r.IntN(4)], maybe(r.Int64N(50)), maybe(r.Int64N(50)))
	}
	exec(`BEGIN`)
	for range 2500 {
		add()
	}
	exec(`COMMIT`)

	searches := []string{"école", "ÉCOLE", "cole", "100%", "%", "_", "e_F", `"Hi"`, `"`, `\`, `\Temp\`, "ab", "abc", "a", "Ï", "naïve", "CAFÉ", "café",
		"item 12", "ITEM 399", "Item 3999", "series 12", "Series 199", "Show", "how A", "zzz", "  Straße ", "STRASSE", "o N", "日本語", "日本", "タイトル",
		"привет", "Привет", "it's", "AND OR", "NOT", "b\th", "K sign", "k SIGN", "start", "ſta", "😀😀😀", "😀😀", "broken", "a\xffb", "abc\x00d",
		"Item", "m 1", strings.Repeat("long ", 40)}
	filters := []struct {
		f     Filter
		q     ItemQuery
		where string
	}{
		{Filter{}, ItemQuery{}, "item_type<>'series'"},
		{Filter{ServerID: second}, ItemQuery{Sort: "title"}, fmt.Sprintf("item_type<>'series' AND server_id=%d", second)},
		{Filter{Scope: []int64{h.id}}, ItemQuery{Sort: "size_asc", Limit: 7, Offset: 3}, fmt.Sprintf("item_type<>'series' AND server_id=%d", h.id)},
		{Filter{Scope: []int64{}}, ItemQuery{}, "0"},
		{Filter{}, ItemQuery{Type: "episode", Sort: "title_desc", Limit: 5}, "item_type='episode'"},
		{Filter{}, ItemQuery{Type: "movie", LibraryID: "shows", Sort: "runtime", Offset: 2}, "item_type='movie' AND library_remote_id='shows'"},
		{Filter{}, ItemQuery{Type: "series", Sort: "added_asc"}, "item_type='series'"},
		{Filter{}, ItemQuery{Removed: true, Sort: "removed"}, "item_type<>'series'"},
		{Filter{}, ItemQuery{Removed: true, Type: "series"}, "item_type='series'"},
	}
	used := map[bool]int{}
	stage := 0
	// check runs every search with every filter, or with a third of the
	// filters, another third at each stage.
	check := func(when string, every bool) {
		t.Helper()
		stage++
		for si, v := range searches {
			for fi, c := range filters {
				if !every && (si+fi+stage)%3 != 0 {
					continue
				}
				c.q.Q = v
				like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.TrimSpace(v)) + "%"
				where := c.where + ` AND removed_at IS ` + map[bool]string{true: "NOT NULL", false: "NULL"}[c.q.Removed] +
					` AND (title LIKE ? ESCAPE '\' OR parent_title LIKE ? ESCAPE '\')`
				order, err := orderBy(c.q.Sort)
				if err != nil {
					t.Fatal(err)
				}
				limit := c.q.Limit
				if limit == 0 {
					limit = 50
				}
				all := h.rowsOf(`SELECT id FROM library_items i NOT INDEXED WHERE `+where+order, like, like)
				want := all[min(c.q.Offset, len(all)):min(c.q.Offset+limit, len(all))]
				items, total, err := h.svc.Items(h.ctx, c.f, c.q)
				if err != nil {
					t.Fatalf("%s: %q %+v: %v", when, v, c.q, err)
				}
				got := []string{}
				for _, it := range items {
					got = append(got, fmt.Sprint(it.ID))
				}
				if total != int64(len(all)) || !reflect.DeepEqual(got, want) {
					t.Fatalf("%s: %q %+v = %d %v\nwant %d %v", when, v, c.q, total, got, len(all), want)
				}
			}
			like := "%" + strings.TrimSpace(v) + "%"
			_, ok, err := h.svc.searchIDs(h.ctx, strings.TrimSpace(v), like, "1", nil)
			if err != nil {
				t.Fatal(err)
			}
			used[ok]++
		}
	}

	check("all queued", false)
	if used[true] != 0 {
		t.Fatalf("%d searches used the index with everything queued", used[true])
	}
	if _, _, err := h.svc.indexOnce(h.ctx); err != nil || h.queued() == 0 {
		t.Fatalf("one batch left %d queued: %v", h.queued(), err)
	}
	check("half indexed", false)
	h.index()
	h.checkIndex("indexed")
	clear(used)
	check("indexed", true)
	if used[true] < 20 || used[false] < 5 {
		t.Fatalf("%d searches used the index, %d the scan: both should be tested", used[true], used[false])
	}

	for round := range 2 {
		for range 90 {
			id := 1 + r.IntN(n)
			switch r.IntN(7) {
			case 0:
				exec(`UPDATE library_items SET title=? WHERE id=?`, title(), id)
			case 1:
				exec(`UPDATE library_items SET parent_title=? WHERE id=?`, parent(), id)
			case 2:
				exec(`DELETE FROM library_items WHERE id=?`, id)
			case 3:
				exec(`UPDATE library_items SET removed_at=? WHERE id=?`, now, id)
			case 4:
				exec(`UPDATE library_items SET removed_at=NULL WHERE id=?`, id)
			case 5:
				exec(`UPDATE library_items SET item_type=? WHERE id=?`, []string{"movie", "series", "episode"}[r.IntN(3)], id)
			case 6:
				// The highest id is used again by the next insert.
				exec(`DELETE FROM library_items WHERE id=(SELECT MAX(id) FROM library_items)`)
				add()
			}
		}
		if n := h.queued(); n == 0 || n > minCandidates {
			t.Fatalf("%d items queued after edits", n)
		}
		clear(used)
		check(fmt.Sprintf("edited %d, queued", round), false)
		if used[true] == 0 {
			t.Fatal("no search used the index with a short queue")
		}
		h.index()
		h.checkIndex(fmt.Sprintf("edited %d", round))
		check(fmt.Sprintf("edited %d, indexed", round), false)
	}

	// Removing a server deletes its items through a foreign key.
	exec(`DELETE FROM servers WHERE id=?`, second)
	check("server removed, queued", false)
	h.index()
	h.checkIndex("server removed")
	check("server removed, indexed", false)
	exec(`DELETE FROM library_items`)
	h.index()
	h.checkIndex("emptied")
	if left := h.rowsOf(`SELECT title FROM library_search_parents`); len(left) != 0 {
		t.Fatalf("parent titles %v kept without items", left)
	}
}

// TestSyncQueuesOnlyChangedTitles checks that seeing an item again, or a
// change that leaves its titles alone, causes no indexing work.
func TestSyncQueuesOnlyChangedTitles(t *testing.T) {
	h := seed(t)
	if n := h.queued(); n != 7 {
		t.Fatalf("%d new items queued, want 7", n)
	}
	h.index()
	h.run()
	if n := h.queued(); n != 0 {
		t.Fatalf("%d unchanged items queued", n)
	}
	h.fake.set("movies", movie("m1", "Alpha", 2001, 9999, "Action"), movie("m2", "Beta II", 2002, 2000, "Comedy"), movie("m4", "Old", 1990, 4000, "Drama"),
		movie("m5", "alpha ", 2001, 500, "Action"))
	h.run()
	if got := h.rowsOf(`SELECT i.remote_id||' '||q.indexed FROM library_search_queue q JOIN library_items i ON i.id=q.id`); !reflect.DeepEqual(got, []string{"m2 Beta"}) {
		t.Fatalf("queued %v, want only the renamed m2", got)
	}
	h.index()
	items, total, err := h.svc.Items(h.ctx, Filter{}, ItemQuery{Q: "eta ii"})
	if err != nil || total != 1 || items[0].RemoteID != "m2" || items[0].Type != string(providers.ItemMovie) {
		t.Fatalf("items = %+v total %d err %v", items, total, err)
	}
}

// TestSearchPlans guards the join order: Waywatch keeps no statistics, so
// SQLite could start from the library instead of the candidates.
func TestSearchPlans(t *testing.T) {
	h := seed(t)
	plan := func(q string, args ...any) string {
		t.Helper()
		return strings.Join(h.rowsOf(`EXPLAIN QUERY PLAN `+q, args...), "\n")
	}
	for name, c := range map[string]struct {
		plan string
		want []string
	}{
		"parents": {plan(parentCandidates, "%a%", 10), []string{"SCAN p", "SEARCH i USING INDEX library_items_by_title (parent_title=?)"}},
		"titles":  {plan(titleCandidates, `"abc"`, 10), []string{"SCAN library_search VIRTUAL TABLE"}},
		"filter": {plan(`SELECT i.id FROM `+idList+` WHERE i.server_id=? AND i.item_type<>'series' AND i.item_type=? AND i.removed_at IS NULL AND (i.title LIKE ? OR i.parent_title LIKE ?)`,
			"[1]", 1, "movie", "%a%", "%a%"), []string{"SCAN c VIRTUAL TABLE", "SEARCH i USING INTEGER PRIMARY KEY (rowid=?)"}},
		"page": {plan(`SELECT `+itemCols+pageFrom(idList, "1", " ORDER BY i.size_bytes DESC, i.id DESC", "LIMIT ? OFFSET ?"), "[1]", 10, 0),
			[]string{"SCAN c VIRTUAL TABLE", "SEARCH i USING INTEGER PRIMARY KEY (rowid=?)", "SCAN x"}},
	} {
		at := 0
		for _, w := range c.want {
			i := strings.Index(c.plan[at:], w)
			if i < 0 {
				t.Errorf("%s: no %q in order in\n%s", name, w, c.plan)
				break
			}
			at += i
		}
		if strings.Contains(c.plan, "SCAN i") {
			t.Errorf("%s reads the whole library:\n%s", name, c.plan)
		}
	}
}
