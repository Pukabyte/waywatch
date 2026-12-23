package people

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/itemtags"
)

// genreFixture stores the genres of items with an id up to old the way it was
// done before migration 0029, as in a conversion that is not finished.
func genreFixture(t *testing.T, old int64) (*fixture, int64) {
	t.Helper()
	f := newFixture(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := f.db.W.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	item := func(id, server int64, remote, kind, parent string, genres ...string) {
		exec(`INSERT INTO library_items(id,server_id,remote_id,item_type,parent_remote_id,first_seen_at,last_seen_at) VALUES(?,?,?,?,?,1,1)`,
			id, server, remote, kind, parent)
		if id <= old {
			exec(`INSERT INTO library_item_tags(item_id,kind,name) VALUES(?,'actor','Someone')`, id)
			for _, g := range genres {
				exec(`INSERT INTO library_item_tags(item_id,kind,name) VALUES(?,'genre',?)`, id, g)
			}
			return
		}
		if err := f.db.Tx(context.Background(), func(tx *sql.Tx) error {
			return itemtags.Set(context.Background(), tx, id, true, genres, []string{"Someone"})
		}); err != nil {
			t.Fatal(err)
		}
	}
	item(1, 1, "film", "movie", "", "Drama", "Crime")
	item(2, 1, "show", "series", "", "Comedy")
	item(3, 1, "ep1", "episode", "show")          // uses the series' genre
	item(4, 1, "ep2", "episode", "show", "Drama") // has its own
	item(5, 1, "plain", "movie", "")              // none at all
	item(6, 2, "film", "movie", "", "Horror")     // same id on another server
	play := func(server int64, user, remote string) {
		exec(`INSERT INTO plays(server_id,media_user_id,user_name,item_remote_id,started_at,last_seen_at,watched_ms,state) VALUES(?,?,?,?,1,2,10,'ended')`,
			server, f.users[user], user, remote)
	}
	for _, r := range []string{"film", "film", "ep1", "ep2", "plain", "gone"} {
		play(1, "alice@1", r)
	}
	play(2, "Alice @2", "film")
	play(1, "bob@1", "film") // someone else
	id, _, err := f.st.Create(context.Background(), "Alice", "", []int64{f.users["alice@1"], f.users["Alice @2"]})
	if err != nil {
		t.Fatal(err)
	}
	return f, id
}

func TestProfileGenres(t *testing.T) {
	for _, old := range []int64{0, 2, 3, 6} {
		t.Run(fmt.Sprintf("%d items not converted", old), func(t *testing.T) { testProfileGenres(t, old) })
	}
}

func testProfileGenres(t *testing.T, old int64) {
	f, id := genreFixture(t, old)
	pr, err := f.st.Profile(context.Background(), id, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []CountStat{{"Drama", 3, 30}, {"Crime", 2, 20}, {"Comedy", 1, 10}, {"Horror", 1, 10}}
	if !reflect.DeepEqual(pr.Genres, want) || pr.GenrePlays != 5 {
		t.Fatalf("genres = %+v from %d plays, want %+v from 5", pr.Genres, pr.GenrePlays, want)
	}
	pr, err = f.st.Profile(context.Background(), id, []int64{2})
	if err != nil {
		t.Fatal(err)
	}
	if want := []CountStat{{"Horror", 1, 10}}; !reflect.DeepEqual(pr.Genres, want) || pr.GenrePlays != 1 {
		t.Fatalf("scoped genres = %+v from %d plays", pr.Genres, pr.GenrePlays)
	}
}

// A person's page must read that person's items, never the whole library.
func TestProfileGenresStartFromPlays(t *testing.T) {
	f, _ := genreFixture(t, 0)
	rows, err := f.db.R.Query(`EXPLAIN QUERY PLAN ` + genreQuery("(1,2)"))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var a, b, c int
		var d string
		if err := rows.Scan(&a, &b, &c, &d); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, d)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(plan, "\n")
	if !strings.Contains(all, "SEARCH li USING") || !strings.Contains(all, "(server_id=? AND remote_id=?)") ||
		strings.Contains(all, "SCAN li ") || strings.Contains(all+"\n", "SCAN li\n") || strings.Contains(all, "SCAN n\n") ||
		!strings.Contains(all, "SEARCH t USING PRIMARY KEY (item_id=? AND kind=?)") ||
		!strings.Contains(all, "SEARCH o USING PRIMARY KEY (item_id=? AND kind=?)") {
		t.Fatalf("plan reads the whole library:\n%s", all)
	}
}

func TestProfileActivity(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	alice := f.users["alice@1"]
	if _, err := f.db.W.Exec(`DELETE FROM plays`); err != nil {
		t.Fatal(err)
	}
	for _, p := range []struct {
		device, client, kind, outcome, method, state string
		at                                           int64
	}{
		{"TV", "Emby", "movie", "completed", "transcode", "ended", 100},
		{"TV", "Emby", "episode", "stopped", "direct_play", "ended", 300},
		{"TV", "Web", "movie", "completed", "direct_play", "ended", 200},
		{"Phone", "Emby", "movie", "stopped", "direct_play", "ended", 50},
		{"Phone", "Emby", "movie", "", "transcode", "playing", 900}, // not finished
	} {
		if _, err := f.db.W.Exec(`INSERT INTO plays(server_id,media_user_id,user_name,device_name,client,item_type,outcome,play_method,state,started_at,last_seen_at,watched_ms)
			VALUES(1,?,'alice',?,?,?,?,?,?,?,1000,10)`, alice, p.device, p.client, p.kind, p.outcome, p.method, p.state, p.at); err != nil {
			t.Fatal(err)
		}
	}
	id, _, err := f.st.Create(ctx, "Alice", "", []int64{alice})
	if err != nil {
		t.Fatal(err)
	}
	pr, err := f.st.Profile(ctx, id, nil)
	if err != nil {
		t.Fatal(err)
	}
	pct, first, last := 25.0, int64(50), int64(300)
	if want := (Totals{Plays: 4, WatchedMS: 40, Completed: 2, TranscodePct: &pct, FirstPlayAt: &first, LastPlayAt: &last}); !reflect.DeepEqual(pr.Totals, want) {
		t.Errorf("totals = %+v, want %+v", pr.Totals, want)
	}
	if want := []DeviceStat{{"TV", "Emby", 2, 20, 300}, {"TV", "Web", 1, 10, 200}, {"Phone", "Emby", 1, 10, 50}}; !reflect.DeepEqual(pr.Devices, want) {
		t.Errorf("devices = %+v, want %+v", pr.Devices, want)
	}
	if want := []CountStat{{"Emby", 3, 30}, {"Web", 1, 10}}; !reflect.DeepEqual(pr.Clients, want) {
		t.Errorf("clients = %+v, want %+v", pr.Clients, want)
	}
	if want := []CountStat{{"movie", 3, 30}, {"episode", 1, 10}}; !reflect.DeepEqual(pr.Types, want) {
		t.Errorf("types = %+v, want %+v", pr.Types, want)
	}
}
