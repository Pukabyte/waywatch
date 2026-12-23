package itemtags

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

var ctx = context.Background()

func open(t *testing.T, items int) *database.DB {
	t.Helper()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	exec(t, db, `INSERT INTO servers(id,name,provider,url,credential_enc,created_at,updated_at) VALUES(1,'s','emby','http://s',x'00',1,1)`)
	exec(t, db, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?) INSERT INTO library_items(id,server_id,remote_id,item_type,
		first_seen_at,last_seen_at) SELECT i,1,'r'||i,'movie',1,1 FROM n`, items)
	return db
}

func exec(t *testing.T, db *database.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.W.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func set(t *testing.T, db *database.DB, item int64, fresh bool, genres, actors []string) {
	t.Helper()
	if err := db.Tx(ctx, func(tx *sql.Tx) error { return Set(ctx, tx, item, fresh, genres, actors) }); err != nil {
		t.Fatal(err)
	}
}

func column(t *testing.T, db *database.DB, q string) []string {
	t.Helper()
	rows, err := db.R.Query(q)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// tags lists every item's names, wherever they are stored.
func tags(t *testing.T, db *database.DB) []string {
	t.Helper()
	return column(t, db, `SELECT item_id||'|'||kind||'|'||hex(name) AS v FROM library_item_tags UNION ALL
		SELECT p.item_id||'|'||CASE p.kind WHEN 1 THEN 'genre' ELSE 'actor' END||'|'||hex(n.name) FROM library_item_names p
		JOIN library_names n ON n.id=p.name_id AND n.kind=p.kind ORDER BY v`)
}

// oldTags gives items names the way versions before migration 0029 did,
// including names that differ only in case, are empty or are cut within a
// character.
func oldTags(t *testing.T, db *database.DB, items int) {
	t.Helper()
	for i := 1; i <= items; i++ {
		for _, v := range [][2]string{{"genre", "Drama"}, {"genre", "drama"}, {"genre", fmt.Sprint("G", i%7)}, {"actor", "Drama"},
			{"actor", fmt.Sprint("Actor ", i/3)}, {"actor", fmt.Sprint("Guest ", i)}, {"actor", ""}, {"actor", "Ren\xc3"}} {
			exec(t, db, `INSERT INTO library_item_tags(item_id,kind,name) VALUES(?,?,?)`, i, v[0], v[1])
		}
	}
}

func TestConvertKeepsEveryName(t *testing.T) {
	db := open(t, 100)
	oldTags(t, db, 100)
	want := tags(t, db)
	if len(want) != 800 {
		t.Fatalf("%d names", len(want))
	}
	total, steps := int64(0), 0
	for {
		n, _, err := convertOnce(ctx, db, 50)
		if err != nil {
			t.Fatal(err)
		}
		if got := tags(t, db); !reflect.DeepEqual(got, want) {
			t.Fatalf("after step %d the names differ", steps)
		}
		if both := column(t, db, `SELECT item_id FROM library_item_tags INTERSECT SELECT item_id FROM library_item_names`); len(both) != 0 {
			t.Fatalf("items %v are in both tables", both)
		}
		if n == 0 {
			break
		}
		total += n
		steps++
	}
	if total != 800 || steps < 10 {
		t.Fatalf("moved %d rows in %d steps", total, steps)
	}
	// Each name is stored once per kind; case is kept apart.
	if n := column(t, db, `SELECT COUNT(*) FROM library_names WHERE name='Drama' COLLATE NOCASE`); n[0] != "3" {
		t.Fatalf("Drama is stored %s times", n[0])
	}
	if p, err := isPending(ctx, db); p || err != nil {
		t.Fatalf("still pending: %v %v", p, err)
	}
}

// A sync, a removal and a restart may all happen while the conversion runs.
func TestConvertWithChangesInBetween(t *testing.T) {
	db := open(t, 100)
	oldTags(t, db, 60)
	if _, _, err := convertOnce(ctx, db, 100); err != nil {
		t.Fatal(err)
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := Convert(stopped, db); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped conversion: %v", err)
	}
	if left := column(t, db, `SELECT COUNT(DISTINCT item_id) FROM library_item_tags`); left[0] == "0" || left[0] == "60" {
		t.Fatalf("%s items left, want some", left[0])
	}
	set(t, db, 2, false, []string{"New"}, nil)                          // converted already
	set(t, db, 50, false, []string{"New", "New"}, []string{"Guest 50"}) // not yet
	set(t, db, 90, true, []string{"New"}, []string{"Guest 1"})
	set(t, db, 51, false, nil, nil) // lost every name
	exec(t, db, `DELETE FROM library_items WHERE id IN (3,52)`)
	want := tags(t, db)
	if _, err := Convert(ctx, db); err != nil {
		t.Fatal(err)
	}
	if got := tags(t, db); !reflect.DeepEqual(got, want) {
		t.Fatalf("names = %v\nwant %v", got, want)
	}
	for item, n := range map[int]int{2: 1, 3: 0, 4: 8, 50: 2, 51: 0, 52: 0, 53: 8, 90: 2} {
		if got := column(t, db, fmt.Sprintf(`SELECT name_id FROM library_item_names WHERE item_id=%d`, item)); len(got) != n {
			t.Errorf("item %d has %d names, want %d", item, len(got), n)
		}
	}
}

// A row that cannot be moved must stop the conversion, not disappear.
func TestConvertRefusesUnknownKind(t *testing.T) {
	db := open(t, 1)
	exec(t, db, `INSERT INTO library_item_tags(item_id,kind,name) VALUES(1,'studio','X')`)
	if _, err := Convert(ctx, db); err == nil {
		t.Fatal("no error")
	}
	if n := column(t, db, `SELECT COUNT(*) FROM library_item_tags`); n[0] != "1" {
		t.Fatal("the row is gone")
	}
}

func TestNextBatch(t *testing.T) {
	for _, c := range []struct {
		batch int
		took  time.Duration
		want  int
	}{{1000, 10 * time.Millisecond, 2000}, {1000, 60 * time.Millisecond, 1000}, {1000, time.Second, 500}, {300, time.Second, minConvertBatch},
		{8000, 0, maxConvertBatch}} {
		if got := nextBatch(c.batch, c.took); got != c.want {
			t.Errorf("after %d rows in %s: %d, want %d", c.batch, c.took, got, c.want)
		}
	}
}

func TestPrune(t *testing.T) {
	db := open(t, 3)
	names := func() string {
		return strings.Join(column(t, db, `SELECT name FROM library_names ORDER BY name`), " ")
	}
	prune := func(want int64) {
		t.Helper()
		if n, err := Prune(ctx, db); err != nil || n != want {
			t.Fatalf("pruned %d, %v; want %d", n, err, want)
		}
	}
	set(t, db, 1, true, nil, []string{"A", "B"})
	set(t, db, 2, true, nil, []string{"B", "C"})
	set(t, db, 3, true, nil, []string{"D"})
	prune(0)
	set(t, db, 1, false, nil, []string{"B"})
	exec(t, db, `DELETE FROM library_items WHERE id IN (2,3)`)
	prune(0) // marks A, C and D
	if got := names(); got != "A B C D" {
		t.Fatalf("names = %s", got)
	}
	set(t, db, 1, false, nil, []string{"B", "C"}) // C is wanted again
	prune(2)
	if got := names(); got != "B C" {
		t.Fatalf("names = %s", got)
	}
	// Used again and dropped again: marked anew, not deleted at once.
	set(t, db, 1, false, nil, []string{"B"})
	prune(0)
	prune(1)
	if got := names(); got != "B" {
		t.Fatalf("names = %s", got)
	}
	exec(t, db, `DELETE FROM library_items`)
	prune(0)
	prune(1)
	set(t, db, 1, true, nil, nil)

	// Names are left alone while old rows wait to be moved.
	exec(t, db, `INSERT INTO library_names(kind,name,unused) VALUES(0,'Z',1)`)
	exec(t, db, `INSERT INTO library_items(id,server_id,remote_id,item_type,first_seen_at,last_seen_at) VALUES(1,1,'r1','movie',1,1)`)
	exec(t, db, `INSERT INTO library_item_tags(item_id,kind,name) VALUES(1,'actor','Z')`)
	prune(0)
	if _, err := Convert(ctx, db); err != nil {
		t.Fatal(err)
	}
	prune(0)
	prune(0)
	if got := names(); got != "Z" {
		t.Fatalf("names = %s", got)
	}
}
