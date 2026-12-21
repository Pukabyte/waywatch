package plex

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// sectionRoute serves a section listing by the requested metadata type.
func sectionRoute(t *testing.T, byType map[string]string) http.HandlerFunc {
	bodies := map[string][]byte{}
	for typ, name := range byType {
		bodies[typ] = fixture(t, name)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		b, ok := bodies[r.URL.Query().Get("type")]
		if !ok {
			t.Errorf("unexpected type %q", r.URL.Query().Get("type"))
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
	}
}

func TestLibraryItemsMovies(t *testing.T) {
	f, srv := newFakePlex(t)
	var got []*http.Request
	h := sectionRoute(t, map[string]string{"1": "library_movies.synthesized.json"})
	f.routes["/library/sections/1/all"] = func(w http.ResponseWriter, r *http.Request) { got = append(got, r); h(w, r) }
	p := newTestProvider(t, srv, testToken)

	page, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("%d listing requests", len(got))
	}
	q := got[0].URL.Query()
	if q.Get("type") != "1" || q.Get("X-Plex-Container-Start") != "0" || q.Get("X-Plex-Container-Size") != "100" || q.Get("excludeFields") != "file" {
		t.Errorf("query %v", q)
	}
	if page.Next != "" || page.Total == nil || *page.Total != 4 {
		t.Errorf("next %q total %v", page.Next, page.Total)
	}
	if len(page.Items) != 3 {
		t.Fatalf("items %+v", page.Items)
	}

	a := page.Items[0]
	if a.ID != "3001" || a.Type != providers.ItemMovie || a.LibraryID != "1" || a.Title != "The Quiet Orchard" || a.Year == nil || *a.Year != 2019 ||
		!a.AddedAt.Equal(time.Unix(1700000000, 0)) || a.RuntimeMS != 6120000 {
		t.Errorf("movie basics %+v", a)
	}
	if a.Container != "mkv" || a.VideoCodec != "hevc" || a.Width != 3840 || a.Height != 2160 || a.HDR != "HDR10" || a.Bitrate != 42_000_000 {
		t.Errorf("movie format %+v", a)
	}
	if strings.Join(a.AudioCodecs, ",") != "eac3,ac3" {
		t.Errorf("audio codecs %v", a.AudioCodecs)
	}
	if a.SizeBytes == nil || *a.SizeBytes != 38_000_000_000 {
		t.Errorf("size (sum of both versions) %v", a.SizeBytes)
	}
	if strings.Join(a.Genres, ",") != "Drama,Mystery" || len(a.Actors) != maxActors || a.Actors[0] != "Actor 01" || a.Actors[19] != "Actor 20" {
		t.Errorf("genres %v actors %v", a.Genres, a.Actors)
	}
	if a.ProviderIDs != (providers.ProviderIDs{IMDb: "tt0000001", TMDb: "101", TVDb: "9001"}) {
		t.Errorf("provider ids %+v", a.ProviderIDs)
	}

	b := page.Items[1]
	if b.ID != "3002" || b.Year == nil || *b.Year != 2008 || b.AddedAt.IsZero() || b.Container != "avi" || b.Width != 720 || b.Bitrate != 1_500_000 ||
		strings.Join(b.AudioCodecs, ",") != "mp3" {
		t.Errorf("string-typed movie %+v", b)
	}
	if b.HDR != "" || b.SizeBytes != nil || b.RuntimeMS != 0 || b.Genres != nil || b.ProviderIDs != (providers.ProviderIDs{}) {
		t.Errorf("unreported values must stay empty: %+v", b)
	}
	if c := page.Items[2]; c.ID != "3003" || c.Type != providers.ItemVideo || c.Container != "" || c.Year != nil {
		t.Errorf("clip %+v", c)
	}
}

func TestLibraryItemsShowsListSeriesThenEpisodes(t *testing.T) {
	f, srv := newFakePlex(t)
	f.routes["/library/sections/2/all"] = sectionRoute(t, map[string]string{"2": "library_shows.synthesized.json", "4": "library_episodes.synthesized.json"})
	p := newTestProvider(t, srv, testToken)
	ctx := context.Background()

	first, err := p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: "2", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != 1 || first.Next != "v1:2,4:1:0" || first.Total == nil || *first.Total != 4 {
		t.Fatalf("first page %+v next %q total %v", first.Items, first.Next, first.Total)
	}
	series := first.Items[0]
	if series.ID != "4000" || series.Type != providers.ItemSeries || series.Title != "Harbour Lights" || series.Year == nil || *series.Year != 2021 ||
		strings.Join(series.Genres, ",") != "Crime" || len(series.Actors) != 2 || series.ProviderIDs.TVDb != "424242" || series.ProviderIDs.IMDb != "tt0000002" {
		t.Errorf("series %+v", series)
	}

	second, err := p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: "2", Cursor: first.Next, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if second.Next != "" || second.Total != nil || len(second.Items) != 2 {
		t.Fatalf("second page %+v next %q", second.Items, second.Next)
	}
	e := second.Items[0]
	if e.ID != "4001" || e.Type != providers.ItemEpisode || e.ParentID != series.ID || e.ParentTitle != "Harbour Lights" ||
		e.SeasonNumber == nil || *e.SeasonNumber != 2 || e.EpisodeNumber == nil || *e.EpisodeNumber != 3 ||
		e.SizeBytes == nil || *e.SizeBytes != 5_800_000_000 || e.ProviderIDs.IMDb != "tt0000003" {
		t.Errorf("episode %+v", e)
	}
	if e2 := second.Items[1]; e2.ParentID != "4000" || e2.SeasonNumber == nil || *e2.SeasonNumber != 1 || e2.EpisodeNumber == nil || *e2.EpisodeNumber != 1 {
		t.Errorf("string-typed episode %+v", e2)
	}
	// The ids match the ids live sessions report (ratingKey).
	if mapItem(&metadataDTO{RatingKey: "4001", Type: "episode"}).ID != e.ID {
		t.Error("library ids differ from session ids")
	}
}

func TestLibraryItemsTracksAndPhotos(t *testing.T) {
	f, srv := newFakePlex(t)
	f.routes["/library/sections/3/all"] = sectionRoute(t, map[string]string{"10": "library_tracks.synthesized.json"})
	p := newTestProvider(t, srv, testToken)
	ctx := context.Background()

	page, err := p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: "3"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Next != "" {
		t.Fatalf("tracks %+v (podcasts are not tracked)", page.Items)
	}
	tr := page.Items[0]
	if tr.Type != providers.ItemTrack || tr.ParentID != "7000" || tr.ParentTitle != "Night Ferry" || tr.Container != "flac" || tr.VideoCodec != "" ||
		strings.Join(tr.AudioCodecs, ",") != "flac" || tr.Bitrate != 1_010_000 || tr.Width != 0 || tr.HDR != "" {
		t.Errorf("track %+v", tr)
	}

	// A photo library has nothing to track and is not listed.
	page, err = p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: "4"})
	if err != nil || len(page.Items) != 0 || page.Next != "" || page.Items == nil {
		t.Errorf("photos: %+v %v", page, err)
	}
	if f.count("/library/sections/4/all") != 0 {
		t.Error("photo section was listed")
	}
}

// pagedSection serves n generated movies, honouring the documented paging
// arguments but never returning more than maxPer items per response.
func pagedSection(n, maxPer int, withTotal bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		start, _ := strconv.Atoi(q.Get("X-Plex-Container-Start"))
		size, _ := strconv.Atoi(q.Get("X-Plex-Container-Size"))
		if size > maxPer {
			size = maxPer
		}
		var rows []string
		for i := start; i < n && i < start+size; i++ {
			rows = append(rows, fmt.Sprintf(`{"ratingKey":"%d","type":"movie","title":"Movie %d"}`, 10000+i, i))
		}
		total := ""
		if withTotal {
			total = fmt.Sprintf(`"totalSize":%d,`, n)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"MediaContainer":{%s"offset":%d,"size":%d,"Metadata":[%s]}}`, total, start, len(rows), strings.Join(rows, ","))
	}
}

func readAll(t *testing.T, p *Provider, lib string, limit int) ([]string, int) {
	t.Helper()
	var ids []string
	cursor, pages := "", 0
	for {
		page, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: lib, Cursor: cursor, Limit: limit})
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, it := range page.Items {
			ids = append(ids, it.ID)
		}
		if page.Next == "" {
			return ids, pages
		}
		if len(page.Next) > 64 {
			t.Fatalf("cursor too long: %q", page.Next)
		}
		cursor = page.Next
		if pages > 100 {
			t.Fatal("paging does not end")
		}
	}
}

func TestLibraryItemsPaging(t *testing.T) {
	cases := []struct {
		name      string
		n, maxPer int
		withTotal bool
		limit     int
		pages     int
	}{
		{"full pages", 250, 1000, true, 100, 3},
		{"server returns fewer than asked", 250, 60, true, 100, 5},
		{"no total reported", 250, 1000, false, 100, 3},
		{"exact multiple without total", 200, 1000, false, 100, 3},
		{"limit capped at 200", 450, 1000, true, 5000, 3},
		{"empty library", 0, 1000, true, 100, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, srv := newFakePlex(t)
			f.routes["/library/sections/1/all"] = pagedSection(c.n, c.maxPer, c.withTotal)
			p := newTestProvider(t, srv, testToken)
			ids, pages := readAll(t, p, "1", c.limit)
			seen := map[string]bool{}
			for _, id := range ids {
				seen[id] = true
			}
			if len(ids) != c.n || len(seen) != c.n || pages != c.pages {
				t.Errorf("%d ids (%d distinct) in %d pages, want %d in %d", len(ids), len(seen), pages, c.n, c.pages)
			}
		})
	}
}

func TestLibraryItemsErrors(t *testing.T) {
	f, srv := newFakePlex(t)
	f.routes["/library/sections/1/all"] = pagedSection(10, 100, true)
	p := newTestProvider(t, srv, testToken)
	ctx := context.Background()
	kind := func(req providers.LibraryItemsRequest) providers.ErrorKind {
		_, err := p.LibraryItems(ctx, req)
		assertNoToken(t, err)
		if err == nil {
			return ""
		}
		return providers.KindOf(err)
	}
	if k := kind(providers.LibraryItemsRequest{}); k != providers.ErrUnsupported {
		t.Errorf("all libraries: %s", k)
	}
	for _, id := range []string{"../status/sessions", "1/all", "1?x=1", strings.Repeat("9", 65)} {
		if k := kind(providers.LibraryItemsRequest{LibraryID: id}); k != providers.ErrProtocol {
			t.Errorf("library id %q: %s", id, k)
		}
	}
	if k := kind(providers.LibraryItemsRequest{LibraryID: "99"}); k != providers.ErrNotFound {
		t.Errorf("unknown section: %s", k)
	}
	for _, c := range []string{"x", "v2:1:0:0", "v1:3:0:0", "v1:1:1:0", "v1:1:0:-5", "v1:1:0:99999999999", "v1:2,4,1:0:0", "v1:1:0:" + strings.Repeat("1", 70)} {
		if k := kind(providers.LibraryItemsRequest{LibraryID: "1", Cursor: c}); k != providers.ErrProtocol {
			t.Errorf("cursor %q: %s", c, k)
		}
	}
	// The library disappeared between pages.
	if k := kind(providers.LibraryItemsRequest{LibraryID: "2", Cursor: "v1:2,4:1:0"}); k != providers.ErrNotFound {
		t.Errorf("removed library: %s", k)
	}
	// A shared user's token.
	f.forbidden["/library/sections/all"] = true
	if k := kind(providers.LibraryItemsRequest{LibraryID: "1"}); k != providers.ErrUnauthorized {
		t.Errorf("forbidden: %s", k)
	}
}

func TestLibCursorRoundTrip(t *testing.T) {
	for _, c := range []libCursor{{types: []string{"1"}}, {types: []string{"2", "4"}, phase: 1, offset: 12345}, {types: []string{"10"}, offset: libItemsMaxOffset}} {
		got, err := decodeLibCursor(c.encode())
		if err != nil || strings.Join(got.types, ",") != strings.Join(c.types, ",") || got.phase != c.phase || got.offset != c.offset {
			t.Errorf("%+v -> %q -> %+v %v", c, c.encode(), got, err)
		}
	}
}

func TestLibraryItemsChangedSinceQuery(t *testing.T) {
	f, srv := newFakePlex(t)
	var got []*http.Request
	h := sectionRoute(t, map[string]string{"1": "library_movies.synthesized.json"})
	f.routes["/library/sections/1/all"] = func(w http.ResponseWriter, r *http.Request) { got = append(got, r); h(w, r) }
	p := newTestProvider(t, srv, testToken)
	if !p.SupportsChangedSince() {
		t.Fatal("SupportsChangedSince should be true")
	}
	since := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	for _, s := range []time.Time{since, {}} {
		if _, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "1", ChangedSince: s}); err != nil {
			t.Fatal(err)
		}
	}
	if len(got) != 2 {
		t.Fatalf("%d requests", len(got))
	}
	// Raw query: the operator is part of the parameter name.
	if want := strconv.FormatInt(since.Unix()-1, 10); got[0].URL.Query().Get("updatedAt>>") != want {
		t.Errorf("updatedAt>> = %q, want %s (query %s)", got[0].URL.Query().Get("updatedAt>>"), want, got[0].URL.RawQuery)
	}
	if strings.Contains(got[1].URL.RawQuery, "updatedAt") {
		t.Errorf("filter sent without ChangedSince: %s", got[1].URL.RawQuery)
	}
}
