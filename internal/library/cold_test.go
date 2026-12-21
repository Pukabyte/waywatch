package library

import (
	"testing"
	"time"
)

func (h *harness) playDur(item string, at time.Time, durMS, posMS int64) {
	h.t.Helper()
	if _, err := h.db.W.Exec(`INSERT INTO plays(server_id,started_at,stopped_at,last_seen_at,watched_ms,play_method,state,outcome,item_remote_id,
		title,media_duration_ms,max_position_ms) VALUES(?,?,?,?,60000,'direct_play','ended','completed',?,'x',?,?)`,
		h.id, at.UnixMilli(), at.Add(time.Hour).UnixMilli(), at.Add(time.Hour).UnixMilli(), item, durMS, posMS); err != nil {
		h.t.Fatal(err)
	}
}

func TestColdContent(t *testing.T) {
	h := seed(t)
	h.play("m1", h.now.Add(-10*24*time.Hour), "direct_play", "")
	h.play("m2", h.now.Add(-200*24*time.Hour), "direct_play", "")
	h.playDur("e1", h.now.Add(-time.Hour), 1000, 500)
	h.playDur("e1", h.now.Add(-2*time.Hour), 1000, 1500) // capped at 100%
	h.play("gone", h.now.Add(-time.Hour), "direct_play", "")

	c, err := h.svc.Cold(h.ctx, Filter{}, ColdQuery{Days: 90})
	if err != nil {
		t.Fatal(err)
	}
	// m2 (last played 200 days ago), m4 and m5 (never played). The episodes were
	// first seen today and have no server date, so they are too new.
	if c.Total != 3 || c.NeverWatched != 2 || c.SizeBytes != 6500 || c.WithoutSize != 0 || len(c.Items) != 3 {
		t.Fatalf("cold = %+v", c)
	}
	if c.Items[0].RemoteID != "m4" || c.Items[1].RemoteID != "m2" || c.Items[1].Plays != 1 || c.Items[1].LastPlayedAt == nil {
		t.Fatalf("cold order = %+v", c.Items)
	}
	if c.Items[2].SizeBytes == nil {
		t.Fatalf("unsized item should sort last: %+v", c.Items[3])
	}
	// Five plays ever, four of tracked items; one cannot be attributed.
	if c.Coverage.Plays != 5 || c.Coverage.Matched != 4 || c.HistoryStart == nil {
		t.Fatalf("coverage = %+v", c.Coverage)
	}
	lim, _ := h.svc.Cold(h.ctx, Filter{}, ColdQuery{Days: 90, Limit: 1})
	if len(lim.Items) != 1 || lim.Total != 3 {
		t.Fatalf("limit = %+v", lim)
	}
	mv, _ := h.svc.Cold(h.ctx, Filter{}, ColdQuery{Days: 90, Type: "movie", LibraryID: "movies"})
	if mv.Total != 3 {
		t.Fatalf("movies = %+v", mv.Total)
	}
	short, _ := h.svc.Cold(h.ctx, Filter{}, ColdQuery{Days: 5})
	if short.Total != 4 { // m1 (10 days ago) is cold at 5 days too
		t.Fatalf("5 days = %d", short.Total)
	}
	none, _ := h.svc.Cold(h.ctx, Filter{Scope: []int64{}}, ColdQuery{})
	if none.Total != 0 || len(none.Items) != 0 {
		t.Fatal("empty scope returned items")
	}
	if _, err := h.svc.Cold(h.ctx, Filter{}, ColdQuery{Type: "series"}); err == nil {
		t.Fatal("bad type accepted")
	}
}

func TestLibraryStatsAndCompletion(t *testing.T) {
	h := seed(t)
	h.playDur("m1", h.now.Add(-time.Hour), 1000, 500)
	h.playDur("m1", h.now.Add(-2*time.Hour), 1000, 1000)
	h.play("m2", h.now.Add(-200*24*time.Hour), "direct_play", "")
	h.play("e1", h.now.Add(-time.Hour), "direct_play", "")
	f := Filter{From: h.now.Add(-24 * time.Hour), To: h.now}

	st, err := h.svc.LibraryStats(h.ctx, f, 90)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Libraries) != 2 {
		t.Fatalf("libraries = %+v", st.Libraries)
	}
	var movies, shows LibraryStat
	for _, l := range st.Libraries {
		if l.LibraryID == "movies" {
			movies = l
		} else {
			shows = l
		}
	}
	if movies.Items != 4 || movies.Plays != 2 || movies.WatchedItems != 1 || movies.NeverWatched != 2 || movies.ColdItems != 3 ||
		movies.ColdSizeBytes != 6500 || movies.ColdNoSize != 0 || movies.SizeBytes != 7500 {
		t.Fatalf("movies = %+v", movies)
	}
	if movies.Completion == nil || *movies.Completion != 75 || movies.Top == nil || movies.Top.RemoteID != "m1" || movies.Top.Plays != 2 {
		t.Fatalf("movies completion/top = %+v %+v", movies.Completion, movies.Top)
	}
	if shows.Items != 2 || shows.Plays != 1 || shows.Completion != nil || shows.Top == nil || shows.Top.RemoteID != "e1" {
		t.Fatalf("shows = %+v", shows)
	}
	empty, _ := h.svc.LibraryStats(h.ctx, Filter{Scope: []int64{}, From: f.From, To: f.To}, 90)
	if len(empty.Libraries) != 0 {
		t.Fatal("empty scope returned libraries")
	}

	w, err := h.svc.Watch(h.ctx, f, WatchQuery{Kind: "most", Type: "movie"})
	if err != nil || w.Items[0].Completion == nil || *w.Items[0].Completion != 75 {
		t.Fatalf("watch completion = %+v %v", w.Items, err)
	}
}
