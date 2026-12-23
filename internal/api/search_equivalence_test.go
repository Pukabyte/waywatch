package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/analytics"
	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/benchdata"
	"github.com/TaakoOfficial/waywatch/internal/config"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/rollups"
)

// TestHistorySearchMatchesLike checks history text search through the
// trigram index (plays_search, migration 0020) against a plain LIKE scan,
// before and after plays are inserted, renamed and deleted, both while the
// changed plays wait in plays_search_queue and once they are indexed, with text
// with mixed case, non-ASCII letters, LIKE wildcards and quotes.
func TestHistorySearchMatchesLike(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	res, err := benchdata.Generate(ctx, db, benchdata.Spec{Servers: 2, UsersPerServer: 15, Plays: 2000, ActivePlays: 10, Days: 60, Now: now, Seed: 4})
	if err != nil {
		t.Fatal(err)
	}
	texts := []string{"École Normale", "ÉCOLE normale", "100% Pure_Film", `Say "Hi"`, "naïve Café", "ÅSA", "Ab", "abc", "Straße"}
	for i, tx := range texts {
		if _, err := db.W.Exec(`INSERT INTO plays(server_id,started_at,last_seen_at,stopped_at,state,outcome,title,series_title,user_name,device_name)
			VALUES(?,?,?,?,'ended','completed',?,?,?,?)`, res.ServerIDs[i%2], now.Add(-time.Duration(i)*time.Hour).UnixMilli(),
			now.UnixMilli(), now.UnixMilli(), tx, []string{"", "Series " + tx}[i%2], "user "+fmt.Sprint(i), []string{"TV", tx}[i%2]); err != nil {
			t.Fatal(err)
		}
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := New(Deps{Config: &config.Config{}, DB: db, Analytics: analytics.New(db), Log: log, Version: "test"})
	admin := &auth.Principal{AccountID: 1, Permissions: []auth.Permission{auth.PermAll}}
	searches := []string{"école", "ÉCOLE", "cole", "100%", "%", "_", "e_F", `"Hi"`, `"`, "Ab", "ab", "a", "Ï", "naïve", "CAFÉ", "café",
		"Film 00", "film 01", "bench-user-001", "Synthetic Series 00", "Episode 1", "zzz", "  Straße ", "STRASSE", "Shield", "o N"}

	list := func(q string) (int64, []int64) {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/v1/history?"+q, nil)
		r = r.WithContext(context.WithValue(r.Context(), principalKey, admin))
		w := httptest.NewRecorder()
		if err := s.listHistory(w, r); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		var out struct {
			Total int64        `json:"total"`
			Items []HistoryRow `json:"items"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		ids := []int64{}
		for _, it := range out.Items {
			ids = append(ids, it.ID)
		}
		return out.Total, ids
	}
	reference := func(v, extra, order string) (int64, []int64) {
		t.Helper()
		v = strings.TrimSpace(v)
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(v) + "%"
		cond := `(title LIKE ? ESCAPE '\' OR series_title LIKE ? ESCAPE '\' OR user_name LIKE ? ESCAPE '\' OR device_name LIKE ? ESCAPE '\')` + extra
		var n int64
		if err := db.R.QueryRow(`SELECT COUNT(*) FROM plays WHERE `+cond, like, like, like, like).Scan(&n); err != nil {
			t.Fatal(err)
		}
		rows, err := db.R.Query(`SELECT id FROM plays WHERE `+cond+` ORDER BY `+order, like, like, like, like)
		if err != nil {
			t.Fatal(err)
		}
		ids := []int64{}
		for rows.Next() {
			var id int64
			rows.Scan(&id)
			ids = append(ids, id)
		}
		rows.Close()
		return n, ids
	}
	check := func(stage string) {
		t.Helper()
		matched := 0
		for _, v := range searches {
			for _, c := range []struct{ q, extra, order string }{
				{"", " AND state='ended'", "started_at DESC, id DESC LIMIT 50"},
				{"&include_active=1", "", "started_at DESC, id DESC LIMIT 50"},
				{"&method=transcode", " AND state='ended' AND play_method='transcode'", "started_at DESC, id DESC LIMIT 50"},
				{"&sort=watched_desc&offset=3&limit=7", " AND state='ended'", "watched_ms DESC, id DESC LIMIT 7 OFFSET 3"},
				{"&sort=started_asc&provider=emby", " AND state='ended' AND server_id IN (SELECT id FROM servers WHERE provider='emby')", "started_at ASC, id ASC LIMIT 50"},
			} {
				total, ids := list("q=" + url.QueryEscape(v) + c.q)
				wantTotal, wantIDs := reference(v, c.extra, c.order)
				if total != wantTotal || !reflect.DeepEqual(ids, wantIDs) {
					t.Fatalf("%s: q=%q%s: got %d %v, want %d %v", stage, v, c.q, total, ids, wantTotal, wantIDs)
				}
				if total > 0 {
					matched++
				}
			}
		}
		if matched < 30 {
			t.Fatalf("%s: only %d searches matched anything", stage, matched)
		}
	}
	queued := func() int {
		t.Helper()
		var n int
		if err := db.R.QueryRow(`SELECT COUNT(*) FROM plays_search_queue`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// The plays added above are queued, the generated ones indexed.
	if queued() != len(texts) {
		t.Fatalf("queued %d plays, want %d", queued(), len(texts))
	}
	check("generated")

	r := rand.New(rand.NewPCG(1, 2))
	for round := range 2 {
		for range 200 {
			id := 1 + r.Int64N(2000)
			var err error
			switch r.IntN(4) {
			case 0:
				_, err = db.W.Exec(`UPDATE plays SET title=? WHERE id=?`, texts[r.IntN(len(texts))], id)
			case 1:
				_, err = db.W.Exec(`UPDATE plays SET user_name=?, device_name=device_name WHERE id=?`, "Renamed "+texts[r.IntN(len(texts))], id)
			case 2:
				_, err = db.W.Exec(`DELETE FROM plays WHERE id=?`, id)
			case 3:
				_, err = db.W.Exec(`INSERT INTO plays(server_id,started_at,last_seen_at,state,title,series_title,user_name,device_name)
					SELECT server_id,started_at+1,last_seen_at,state,series_title,title,device_name,user_name FROM plays WHERE id=?`, id)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		if round == 0 {
			// Removing a server deletes its plays by cascade.
			if _, err := db.W.Exec(`DELETE FROM servers WHERE id=?`, res.ServerIDs[1]); err != nil {
				t.Fatal(err)
			}
		}
		if queued() == 0 {
			t.Fatal("no play queued after edits")
		}
		check(fmt.Sprintf("edited %d, queued", round))
		if _, err := rollups.IndexSearch(ctx, db); err != nil {
			t.Fatal(err)
		}
		if queued() != 0 {
			t.Fatalf("%d plays still queued", queued())
		}
		check(fmt.Sprintf("edited %d, indexed", round))
	}
	// Every play is found by its own current title.
	rows, err := db.R.Query(`SELECT id, title FROM plays WHERE length(title) >= 3`)
	if err != nil {
		t.Fatal(err)
	}
	type play struct {
		id    int64
		title string
	}
	var all []play
	for rows.Next() {
		var p play
		rows.Scan(&p.id, &p.title)
		all = append(all, p)
	}
	rows.Close()
	for _, p := range all {
		var n int
		if err := db.R.QueryRow(`SELECT COUNT(*) FROM plays_search WHERE plays_search MATCH ? AND rowid=?`, database.TrigramMatch(p.title), p.id).Scan(&n); err != nil || n != 1 {
			t.Fatalf("play %d (%q) not in the search index: %d, %v", p.id, p.title, n, err)
		}
	}
}
