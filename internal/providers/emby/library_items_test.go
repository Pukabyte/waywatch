package emby

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

const embyFolders = `{"Items":[
 {"Name":"Movies","CollectionType":"movies","ItemId":"3001","Id":"3001"},
 {"Name":"Shows","CollectionType":"tvshows","ItemId":"3002","Id":"3002"},
 {"Name":"Collections","CollectionType":"boxsets","ItemId":"3003","Id":"3003"}],"TotalRecordCount":3}`

func TestLibraryItemsMapsFixture(t *testing.T) {
	f := newFake(t)
	f.json("GET", "/Library/VirtualFolders/Query", []byte(embyFolders))
	f.json("GET", "/Items", fixture(t, "items_library.synthesized.json"))
	p := f.provider(t, testKey)

	page, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "3002", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if page.Next != "" || page.Total == nil || *page.Total != 4 {
		t.Fatalf("next %q total %v", page.Next, page.Total)
	}
	if len(page.Items) != 3 {
		t.Fatalf("the virtual episode must be dropped: %d items", len(page.Items))
	}
	m := page.Items[0]
	if m.Type != providers.ItemMovie || m.VideoCodec != "hevc" || m.HDR != "HDR10" || m.Height != 2160 || m.Container != "mkv" {
		t.Fatalf("movie = %+v", m)
	}
	if m.SizeBytes == nil || *m.SizeBytes != 9663676416 || m.Bitrate != 12800000 || m.RuntimeMS != 6030000 {
		t.Fatalf("movie size = %v bitrate %d runtime %d", m.SizeBytes, m.Bitrate, m.RuntimeMS)
	}
	if !slices.Equal(m.AudioCodecs, []string{"eac3"}) || !slices.Equal(m.Actors, []string{"Sample Lead"}) || m.ProviderIDs.IMDb != "tt0000003" {
		t.Fatalf("movie metadata = %+v", m)
	}
	s := page.Items[1]
	if s.Type != providers.ItemSeries || s.ProviderIDs.TVDb != "300002" || !slices.Equal(s.Genres, []string{"Documentary"}) {
		t.Fatalf("series = %+v", s)
	}
	e := page.Items[2]
	if e.Type != providers.ItemEpisode || e.ParentID != "52000" || *e.SeasonNumber != 2 || *e.EpisodeNumber != 1 {
		t.Fatalf("episode = %+v", e)
	}
	if e.SizeBytes == nil || *e.SizeBytes != 1073741824 || e.VideoCodec != "h264" || e.Height != 720 || e.HDR != "SDR" || e.Bitrate != 3250000 {
		t.Fatalf("episode format = %+v", e)
	}
	q := f.lastReq("GET", "/Items").URL.Query()
	for k, want := range map[string]string{"ParentId": "3002", "Recursive": "true", "IncludeItemTypes": "Series,Episode",
		"Fields": embyItemFields, "StartIndex": "0", "Limit": "100", "SortBy": "DateCreated,SortName", "SortOrder": "Ascending"} {
		if q.Get(k) != want {
			t.Errorf("%s = %q, want %q", k, q.Get(k), want)
		}
	}
}

func TestLibraryItemsCursorAndBoxSets(t *testing.T) {
	f := newFake(t)
	f.json("GET", "/Library/VirtualFolders/Query", []byte(embyFolders))
	f.json("GET", "/Items", []byte(`{"Items":[{"Id":"1","Name":"A","Type":"Movie"},{"Id":"2","Name":"B","Type":"Movie"}],"TotalRecordCount":9}`))
	p := f.provider(t, testKey)
	ctx := context.Background()
	page, err := p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: "3001", Limit: 2})
	if err != nil || page.Next == "" || len(page.Items) != 2 {
		t.Fatalf("first page: %+v %v", page, err)
	}
	page, err = p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: "3001", Cursor: page.Next, Limit: 2})
	if err != nil || page.Total != nil {
		t.Fatalf("second page: %+v %v", page, err)
	}
	q := f.lastReq("GET", "/Items").URL.Query()
	if q.Get("StartIndex") != "2" || q.Get("IncludeItemTypes") != "Movie" {
		t.Fatalf("second page query %v", q)
	}
	page, err = p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: "3003"})
	if err != nil || len(page.Items) != 0 || page.Next != "" {
		t.Fatalf("box sets: %+v %v", page, err)
	}
	if _, err := p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: "3001", Cursor: "v=1&o=0&t=Person"}); providers.KindOf(err) != providers.ErrProtocol {
		t.Fatalf("forged cursor: %v", err)
	}
	if _, err := p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: "9999"}); providers.KindOf(err) != providers.ErrNotFound {
		t.Fatalf("unknown library: %v", err)
	}
}

func TestLibraryItemsChangedSince(t *testing.T) {
	f := newFake(t)
	f.json("GET", "/Library/VirtualFolders/Query", []byte(embyFolders))
	f.json("GET", "/Items", fixture(t, "items_library.synthesized.json"))
	p := f.provider(t, testKey)
	since := time.Date(2026, 12, 21, 11, 0, 0, 0, time.FixedZone("x", 3600)) // 10:00 UTC
	req := providers.LibraryItemsRequest{LibraryID: "3002", ChangedSince: since}

	// Unverified (the shipped state): not advertised and never sent.
	if p.SupportsChangedSince() {
		t.Fatal("SupportsChangedSince must be false while MinDateLastSaved is unverified")
	}
	if _, err := p.LibraryItems(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if q := f.lastReq("GET", "/Items").URL.Query(); q.Has("MinDateLastSaved") || q.Has("MinDateLastSavedForUser") {
		t.Fatalf("filter sent while unsupported: %v", q)
	}

	// The request format, once the mechanism is switched on.
	embyChangedSince = true
	t.Cleanup(func() { embyChangedSince = false })
	if !p.SupportsChangedSince() {
		t.Fatal("SupportsChangedSince should follow embyChangedSince")
	}
	if _, err := p.LibraryItems(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if got := f.lastReq("GET", "/Items").URL.Query().Get("MinDateLastSaved"); got != "2026-12-21T10:00:00.0000000Z" {
		t.Fatalf("MinDateLastSaved = %q", got)
	}
	if _, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "3002"}); err != nil {
		t.Fatal(err)
	}
	if f.lastReq("GET", "/Items").URL.Query().Has("MinDateLastSaved") {
		t.Fatal("filter sent without ChangedSince")
	}
}
