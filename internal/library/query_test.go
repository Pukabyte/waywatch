package library

import (
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func (h *harness) play(item string, at time.Time, method, reasons string) {
	h.t.Helper()
	if reasons == "" {
		reasons = "[]"
	}
	if _, err := h.db.W.Exec(`INSERT INTO plays(server_id,started_at,stopped_at,last_seen_at,watched_ms,play_method,state,outcome,item_remote_id,
		transcode_reasons,title) VALUES(?,?,?,?,60000,?,'ended','completed',?,?,'x')`, h.id, at.UnixMilli(), at.Add(time.Hour).UnixMilli(),
		at.Add(time.Hour).UnixMilli(), method, item, reasons); err != nil {
		h.t.Fatal(err)
	}
}

// seed syncs a small library: three movies (two of them the same film),
// a series with two episodes, and an old unwatched movie.
func seed(t *testing.T) *harness {
	h := newHarness(t)
	old := movie("m4", "Old", 1990, 4000, "Drama")
	old.AddedAt = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	dup := movie("m5", "alpha ", 2001, 500, "Action")
	dup.ProviderIDs.IMDb = "ttm1"
	h.fake.set("movies", movie("m1", "Alpha", 2001, 1000, "Action", "Drama"), movie("m2", "Beta", 2002, 2000, "Comedy"), old, dup)
	ep1 := episode("e1", "s1", "Pilot", 1, 1)
	ep2 := episode("e2", "s1", "Second", 1, 2)
	h.fake.set("shows", providers.LibraryItem{ID: "s1", Type: providers.ItemSeries, Title: "Show s1", Genres: []string{"Comedy"}, Actors: []string{"Ann"}},
		ep1, ep2)
	h.run()
	return h
}

func TestOverviewAndItems(t *testing.T) {
	h := seed(t)
	o, err := h.svc.Overview(h.ctx, Filter{}, 12)
	if err != nil {
		t.Fatal(err)
	}
	if o.Items != 6 || o.Series != 1 || o.ItemsWithSize != 4 || o.SizeBytes != 7500 {
		t.Fatalf("overview totals = %+v", o)
	}
	if len(o.Resolution) != 2 || o.Resolution[0].Label != "1080p" || o.Resolution[0].Items != 4 {
		t.Fatalf("resolution = %+v", o.Resolution)
	}
	if len(o.HDR) != 2 || len(o.Growth) != 12 || o.Growth[len(o.Growth)-1].Items != 6 {
		t.Fatalf("hdr = %+v growth = %+v", o.HDR, o.Growth)
	}
	if len(o.Recent) != 6 {
		t.Fatalf("recent = %d", len(o.Recent))
	}
	items, total, err := h.svc.Items(h.ctx, Filter{}, ItemQuery{Q: "alp", Sort: "size", Limit: 10})
	if err != nil || total != 2 || items[0].RemoteID != "m1" {
		t.Fatalf("items = %+v total %d err %v", items, total, err)
	}
	if _, _, err := h.svc.Items(h.ctx, Filter{}, ItemQuery{Sort: "nope"}); err == nil {
		t.Fatal("bad sort accepted")
	}
	// Out of scope: nothing.
	items, total, _ = h.svc.Items(h.ctx, Filter{Scope: []int64{}}, ItemQuery{})
	if total != 0 || len(items) != 0 {
		t.Fatal("empty scope returned items")
	}
	o, _ = h.svc.Overview(h.ctx, Filter{Scope: []int64{h.id + 100}}, 12)
	if o.Items != 0 || len(o.Libraries) != 0 {
		t.Fatal("other scope returned totals")
	}
}

func TestWatchLists(t *testing.T) {
	h := seed(t)
	from := h.now.Add(-24 * time.Hour)
	for range 3 {
		h.play("m1", h.now.Add(-time.Hour), "direct_play", "")
	}
	h.play("m2", h.now.Add(-time.Hour), "direct_play", "")
	h.play("e1", h.now.Add(-time.Hour), "direct_play", "")
	h.play("e2", h.now.Add(-time.Hour), "direct_play", "")
	h.play("gone", h.now.Add(-time.Hour), "direct_play", "") // not a tracked item
	f := Filter{From: from, To: h.now}

	most, err := h.svc.Watch(h.ctx, f, WatchQuery{Kind: "most"})
	if err != nil || most.Items[0].RemoteID != "m1" || most.Items[0].Plays != 3 {
		t.Fatalf("most = %+v %v", most, err)
	}
	if most.Coverage.Plays != 7 || most.Coverage.Matched != 6 {
		t.Fatalf("coverage = %+v", most.Coverage)
	}
	least, _ := h.svc.Watch(h.ctx, f, WatchQuery{Kind: "least", Type: "movie"})
	if least.Items[0].RemoteID != "m2" || len(least.Items) != 2 {
		t.Fatalf("least = %+v", least.Items)
	}
	series, _ := h.svc.Watch(h.ctx, f, WatchQuery{Kind: "most", Type: "series"})
	if len(series.Items) != 1 || series.Items[0].Plays != 2 {
		t.Fatalf("series = %+v", series.Items)
	}
	never, _ := h.svc.Watch(h.ctx, f, WatchQuery{Kind: "never", MinAgeDays: 30})
	// m4 (added 2024) and m5 (added 2025) were never played.
	if never.Total != 2 || never.SizeBytes != 4500 || never.Items[0].RemoteID != "m4" || never.HistoryStart == nil {
		t.Fatalf("never = %+v", never)
	}
	if _, err := h.svc.Watch(h.ctx, f, WatchQuery{Kind: "sometimes"}); err == nil {
		t.Fatal("bad kind accepted")
	}
}

func TestPopularUsesSeriesTagsForEpisodes(t *testing.T) {
	h := seed(t)
	h.play("m1", h.now.Add(-time.Hour), "direct_play", "")
	h.play("e1", h.now.Add(-time.Hour), "direct_play", "")
	h.play("e2", h.now.Add(-time.Hour), "direct_play", "")
	p, err := h.svc.Popular(h.ctx, Filter{From: h.now.Add(-24 * time.Hour), To: h.now}, "genre", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Tags) != 3 || p.Tags[0].Name != "Comedy" || p.Tags[0].Plays != 2 || p.Tags[0].Items != 1 || p.Tagged != 3 {
		t.Fatalf("popular = %+v", p)
	}
	a, _ := h.svc.Popular(h.ctx, Filter{From: h.now.Add(-24 * time.Hour), To: h.now}, "actor", 10)
	if len(a.Tags) != 1 || a.Tags[0].Name != "Ann" || a.Tagged != 2 {
		t.Fatalf("actors = %+v", a)
	}
}

func TestTranscodingAndRecommendations(t *testing.T) {
	h := seed(t)
	for range 3 {
		h.play("e1", h.now.Add(-time.Hour), "transcode", `["VideoRangeTypeNotSupported"]`)
	}
	h.play("e1", h.now.Add(-time.Hour), "direct_play", "")
	h.play("m1", h.now.Add(-time.Hour), "transcode", `["AudioCodecNotSupported"]`)
	h.play("m1", h.now.Add(-time.Hour), "direct_play", "")
	f := Filter{From: h.now.Add(-24 * time.Hour), To: h.now}
	tr, err := h.svc.Transcoding(h.ctx, f, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Items) != 2 || tr.Items[0].RemoteID != "e1" || tr.Items[0].Transcodes != 3 || tr.Items[0].Plays != 4 {
		t.Fatalf("items = %+v", tr.Items)
	}
	if tr.HDR[0].Label != "HDR10" || tr.HDR[0].Transcodes != 3 {
		t.Fatalf("hdr = %+v", tr.HDR)
	}
	rec, err := h.svc.Recommendations(h.ctx, f, 3, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.Items) != 1 || rec.Items[0].RemoteID != "e1" || rec.Items[0].Reason != "hdr" || rec.Items[0].Advice == "" ||
		len(rec.Items[0].Reasons) != 1 {
		t.Fatalf("recommendations = %+v", rec.Items)
	}
}

func TestReasonCategory(t *testing.T) {
	for in, want := range map[string]string{
		"VideoCodecNotSupported":       "video_codec",
		"AudioCodecNotSupported":       "audio_codec",
		"ContainerBitrateExceedsLimit": "bitrate",
		"ContainerNotSupported":        "container",
		"SubtitleCodecNotSupported":    "subtitles",
		"VideoRangeTypeNotSupported":   "hdr",
		"VideoResolutionNotSupported":  "resolution",
		"DirectPlayError":              "other",
	} {
		if got := ReasonCategory(in); got != want {
			t.Errorf("%s = %s, want %s", in, got, want)
		}
	}
}

func TestDuplicatesAndChanges(t *testing.T) {
	h := seed(t)
	d, err := h.svc.Duplicates(h.ctx, Filter{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	// m1 and m5 match by IMDb id and by title + year: one group.
	if len(d.Groups) != 1 || d.Groups[0].Match != "imdb" || len(d.Groups[0].Items) != 2 || d.Groups[0].SizeBytes != 1500 {
		t.Fatalf("duplicates = %+v", d.Groups)
	}
	ep := episode("e3", "s1", "Pilot again", 1, 1)
	h.fake.set("shows", providers.LibraryItem{ID: "s1", Type: providers.ItemSeries, Title: "Show s1"},
		episode("e1", "s1", "Pilot", 1, 1), episode("e2", "s1", "Second", 1, 2), ep)
	h.run()
	d, _ = h.svc.Duplicates(h.ctx, Filter{}, 10)
	if len(d.Groups) != 2 || d.Groups[1].Match != "episode" || d.Groups[1].Key != "Show s1 S01E01" {
		t.Fatalf("duplicates = %+v", d.Groups)
	}
	ch, err := h.svc.Changes(h.ctx, Filter{}, "added", 0, 10)
	if err != nil || len(ch) != 1 || ch[0].Title != "Pilot again" || ch[0].LibraryID != "shows" {
		t.Fatalf("changes = %+v %v", ch, err)
	}
	ch, _ = h.svc.Changes(h.ctx, Filter{Scope: []int64{}}, "", 0, 10)
	if len(ch) != 0 {
		t.Fatal("empty scope returned changes")
	}
}
