package metrics

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/benchdata"
	"github.com/TaakoOfficial/waywatch/internal/database"
)

// TestPlayTotalsMatchGroupBy checks the Go-side play totals against the
// plain GROUP BY they replace, on a synthetic dataset with active plays.
func TestPlayTotalsMatchGroupBy(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := benchdata.Generate(ctx, db, benchdata.Spec{Servers: 4, UsersPerServer: 20, Plays: 3000, ActivePlays: 25, Days: 60,
		Now: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), Seed: 9}); err != nil {
		t.Fatal(err)
	}
	// An imported play with an unusual method still counts.
	if _, err := db.W.Exec(`UPDATE plays SET play_method='unknown' WHERE id IN (5, 3010)`); err != nil {
		t.Fatal(err)
	}
	c := &Collector{db: db}
	snap := &dbSnapshot{ok: map[string]bool{}, polls: map[int64]pollRow{}, users: map[int64]int64{}}
	if err := c.readPlays(ctx, snap); err != nil {
		t.Fatal(err)
	}
	rows, err := db.R.Query(`SELECT server_id, play_method, COUNT(*), COALESCE(SUM(watched_ms),0) FROM plays GROUP BY server_id, play_method`)
	if err != nil {
		t.Fatal(err)
	}
	var want []playsRow
	for rows.Next() {
		var r playsRow
		if err := rows.Scan(&r.server, &r.method, &r.plays, &r.watched); err != nil {
			t.Fatal(err)
		}
		want = append(want, r)
	}
	rows.Close()
	if len(want) < 10 || !reflect.DeepEqual(snap.plays, want) {
		t.Fatalf("totals differ:\n got %+v\nwant %+v", snap.plays, want)
	}
}
