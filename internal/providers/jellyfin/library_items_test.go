package jellyfin

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

const libFolders = `[
  {"Name":"Movies","CollectionType":"movies","ItemId":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
  {"Name":"Shows","CollectionType":"tvshows","ItemId":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},
  {"Name":"Collections","CollectionType":"boxsets","ItemId":"cccccccccccccccccccccccccccccccc"}
]`

func TestLibraryItemsMapsFixture(t *testing.T) {
	fs := newFakeServer(t)
	fs.json("GET /Library/VirtualFolders", libFolders)
	fs.fixture("GET /Items", "library_items.json")
	p := newTestProvider(t, fs, testKey)

	page, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if page.Next != "" {
		t.Fatalf("a short page must be the last one, got next %q", page.Next)
	}
	if page.Total == nil || *page.Total != 3 {
		t.Fatalf("total = %v", page.Total)
	}
	if len(page.Items) != 3 {
		t.Fatalf("items = %d", len(page.Items))
	}
	movie := page.Items[0]
	if movie.Type != providers.ItemMovie || movie.Title != "Example Feature" || movie.Year == nil || *movie.Year != 2019 {
		t.Fatalf("movie = %+v", movie)
	}
	if movie.VideoCodec != "hevc" || movie.Width != 3840 || movie.Height != 2160 || movie.HDR != "DOVI" || movie.Container != "mkv" {
		t.Fatalf("movie format = %+v", movie)
	}
	if !slices.Equal(movie.AudioCodecs, []string{"truehd", "ac3"}) {
		t.Fatalf("audio codecs = %v", movie.AudioCodecs)
	}
	// Two versions: the size is the sum, the bitrate and codecs come from the first.
	if movie.SizeBytes == nil || *movie.SizeBytes != 18253611008+4294967296 || movie.Bitrate != 19595000 {
		t.Fatalf("size/bitrate = %v %d", movie.SizeBytes, movie.Bitrate)
	}
	if movie.RuntimeMS != 7452000 || !movie.AddedAt.Equal(time.Date(2025, 11, 3, 18, 22, 41, 0, time.UTC)) {
		t.Fatalf("runtime/added = %d %v", movie.RuntimeMS, movie.AddedAt)
	}
	if !slices.Equal(movie.Genres, []string{"Drama", "Thriller"}) || !slices.Equal(movie.Actors, []string{"Sample Actor One", "Sample Actor Two"}) {
		t.Fatalf("genres/actors = %v %v", movie.Genres, movie.Actors)
	}
	if movie.ProviderIDs != (providers.ProviderIDs{IMDb: "tt0000001", TMDb: "100001"}) {
		t.Fatalf("provider ids = %+v", movie.ProviderIDs)
	}
	series := page.Items[1]
	if series.Type != providers.ItemSeries || series.ProviderIDs.TVDb != "300001" || !slices.Equal(series.Actors, []string{"Sample Series Lead"}) {
		t.Fatalf("series = %+v", series)
	}
	ep := page.Items[2]
	if ep.Type != providers.ItemEpisode || ep.ParentID != series.ID || ep.ParentTitle != "Example Show" ||
		ep.SeasonNumber == nil || *ep.SeasonNumber != 1 || ep.EpisodeNumber == nil || *ep.EpisodeNumber != 1 {
		t.Fatalf("episode = %+v", ep)
	}
	if ep.SizeBytes != nil {
		t.Fatalf("a size the server did not report must stay unknown, got %d", *ep.SizeBytes)
	}
	if ep.HDR != "SDR" || ep.Height != 1080 || len(ep.Genres) != 0 {
		t.Fatalf("episode format = %+v", ep)
	}

	reqs := fs.requests("GET", "/Items")
	if len(reqs) != 1 {
		t.Fatalf("requests = %d", len(reqs))
	}
	q, _ := url.ParseQuery(reqs[0].Query)
	for k, want := range map[string]string{
		"parentId": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "recursive": "true", "includeItemTypes": "Series,Episode",
		"excludeLocationTypes": "Virtual", "fields": libraryItemFields, "startIndex": "0", "limit": "50",
		"enableTotalRecordCount": "true", "enableImages": "false", "enableUserData": "false",
		"sortBy": "DateCreated,SortName", "sortOrder": "Ascending",
	} {
		if q.Get(k) != want {
			t.Errorf("%s = %q, want %q", k, q.Get(k), want)
		}
	}
	if q.Has("userId") || strings.Contains(q.Get("fields"), "Path") {
		t.Errorf("unexpected query %s", reqs[0].Query)
	}
}

func TestLibraryItemsPagesWithCursor(t *testing.T) {
	fs := newFakeServer(t)
	fs.json("GET /Library/VirtualFolders", libFolders)
	const total = 5
	fs.handle("GET /Items", func(w http.ResponseWriter, r *http.Request) {
		start := r.URL.Query().Get("startIndex")
		limit := r.URL.Query().Get("limit")
		var s, l int
		fmt.Sscan(start, &s)
		fmt.Sscan(limit, &l)
		items, n := "", 0
		for i := s; i < min(s+l, total); i++ {
			if items != "" {
				items += ","
			}
			items += fmt.Sprintf(`{"Id":"%032x","Name":"Movie %d","Type":"Movie"}`, i+1, i)
			n++
		}
		// Jellyfin 12.4 answers enableTotalRecordCount=false with the
		// number of items on the page (seen live on 2026-12-18).
		count := total
		if r.URL.Query().Get("enableTotalRecordCount") == "false" {
			count = n
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"Items":[%s],"TotalRecordCount":%d,"StartIndex":%d}`, items, count, s)
	})
	p := newTestProvider(t, fs, testKey)
	var got []string
	cursor := ""
	for range 10 {
		page, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Cursor: cursor, Limit: 2})
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range page.Items {
			got = append(got, it.Title)
		}
		// Only the first page carries the total of the whole listing.
		if cursor == "" && (page.Total == nil || *page.Total != total) {
			t.Fatalf("first page total = %v", page.Total)
		}
		if cursor != "" && page.Total != nil {
			t.Fatalf("later page total = %d, want none", *page.Total)
		}
		if page.Next == "" {
			break
		}
		cursor = page.Next
	}
	if len(got) != total || got[0] != "Movie 0" || got[4] != "Movie 4" {
		t.Fatalf("got %v", got)
	}
	// The collection type is resolved once, on the first page.
	if n := len(fs.requests("GET", "/Library/VirtualFolders")); n != 1 {
		t.Fatalf("VirtualFolders requested %d times", n)
	}
	reqs := fs.requests("GET", "/Items")
	q, _ := url.ParseQuery(reqs[1].Query)
	if q.Get("includeItemTypes") != "Movie" || q.Get("startIndex") != "2" || q.Get("enableTotalRecordCount") != "false" {
		t.Fatalf("second page query %s", reqs[1].Query)
	}
}

func TestLibraryItemsSkipsBoxSetsAndRejectsBadInput(t *testing.T) {
	fs := newFakeServer(t)
	fs.json("GET /Library/VirtualFolders", libFolders)
	p := newTestProvider(t, fs, testKey)
	ctx := context.Background()

	page, err := p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: "cccccccccccccccccccccccccccccccc"})
	if err != nil || len(page.Items) != 0 || page.Next != "" {
		t.Fatalf("box set library: %+v %v", page, err)
	}
	if len(fs.requests("GET", "/Items")) != 0 {
		t.Fatal("a box set library must not be listed")
	}
	if _, err := p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: "dddddddddddddddddddddddddddddddd"}); providers.KindOf(err) != providers.ErrNotFound {
		t.Fatalf("unknown library: %v", err)
	}
	if _, err := p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: "../x"}); providers.KindOf(err) != providers.ErrProtocol {
		t.Fatalf("bad id: %v", err)
	}
	if _, err := p.LibraryItems(ctx, providers.LibraryItemsRequest{}); providers.KindOf(err) != providers.ErrUnsupported {
		t.Fatalf("all libraries: %v", err)
	}
	for _, c := range []string{"garbage", "v=1&o=-1&t=Movie", "v=1&o=3&t=Movie,Person", "v=2&o=0&t=Movie"} {
		if _, err := p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Cursor: c}); providers.KindOf(err) != providers.ErrProtocol {
			t.Errorf("cursor %q: %v", c, err)
		}
	}
}

func TestLibraryItemsChangedSinceQuery(t *testing.T) {
	fs := newFakeServer(t)
	fs.json("GET /Library/VirtualFolders", libFolders)
	fs.json("GET /Items", `{"Items":[],"TotalRecordCount":0}`)
	p := newTestProvider(t, fs, testKey)
	if !p.SupportsChangedSince() {
		t.Fatal("SupportsChangedSince should be true")
	}
	since := time.Date(2026, 12, 21, 10, 0, 0, 0, time.FixedZone("x", 3600)) // 09:00 UTC
	if _, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", ChangedSince: since}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}); err != nil {
		t.Fatal(err)
	}
	reqs := fs.requests("GET", "/Items")
	if len(reqs) != 2 {
		t.Fatalf("requests: %d", len(reqs))
	}
	q0, _ := url.ParseQuery(reqs[0].Query)
	q1, _ := url.ParseQuery(reqs[1].Query)
	for _, k := range []string{"minDateLastSaved", "minDateLastSavedForUser"} {
		if got := q0.Get(k); got != "2026-12-21T09:00:00.0000000Z" {
			t.Fatalf("%s = %q", k, got)
		}
		if q1.Has(k) {
			t.Fatalf("%s sent without ChangedSince", k)
		}
	}
}
