package silo

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func TestLibraryItemsFromCatalog(t *testing.T) {
	f, srv := newFakeSilo(t)
	f.json("/api/v2/admin/catalog/items", fixture(t, "admin_catalog_items.synthesized.json"))
	f.json("/api/v2/admin/catalog/capabilities", []byte(`{"allowed":true,"item_listing":true,"item_listing_max_content_ids":200,"item_change_events":true,"item_match_hints":false,"item_metadata":true,"item_metadata_reset":false,"item_file_paths":false,"item_posters":true,"metadata_listing":false,"image_slot_locks":false,"episode_stills":false,"revision":"r1","state":"ready"}`))
	p := newTestProvider(t, srv, testKey)

	page, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 3 || page.Next == "" {
		t.Fatalf("items %d next %q", len(page.Items), page.Next)
	}
	m := page.Items[0]
	if m.Type != providers.ItemMovie || m.LibraryID != "1" || m.HDR != "DOVI" || m.Height != 2160 || m.VideoCodec != "hevc" ||
		m.Bitrate != 41_000_000 || m.SizeBytes == nil || *m.SizeBytes != 30064771072+5368709120 || m.RuntimeMS != 0 {
		t.Fatalf("movie = %+v", m)
	}
	if !slices.Equal(m.Actors, []string{"Sample Star", "Sample Support"}) || m.ProviderIDs.TMDb != "100004" || !slices.Equal(m.AudioCodecs, []string{"truehd"}) {
		t.Fatalf("movie metadata = %+v", m)
	}
	if s := page.Items[1]; s.Type != providers.ItemSeries || s.ProviderIDs.TVDb != "300005" {
		t.Fatalf("series = %+v", s)
	}
	e := page.Items[2]
	if e.Type != providers.ItemEpisode || e.ParentID != "series-tvdb-300005" || e.SizeBytes != nil || e.HDR != "" || e.VideoCodec != "av1" {
		t.Fatalf("episode = %+v", e)
	}
	req := f.last("/api/v2/admin/catalog/items")
	if req.URL.Query().Get("include_people") != "true" || req.URL.Query().Has("library_id") {
		t.Fatalf("query %s", req.URL.RawQuery)
	}

	// The next page passes Silo's cursor through and keeps include_people.
	if _, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "2", Cursor: page.Next, Limit: 50}); err != nil {
		t.Fatal(err)
	}
	q := f.last("/api/v2/admin/catalog/items").URL.Query()
	if q.Get("cursor") != "eyJvZmZzZXQiOjN9" || q.Get("library_id") != "2" || q.Get("include_people") != "true" {
		t.Fatalf("second page query %v", q)
	}
	if _, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{Cursor: url.Values{"v": {"2"}}.Encode()}); providers.KindOf(err) != providers.ErrProtocol {
		t.Fatalf("bad cursor: %v", err)
	}
}

func TestLibraryItemsWithoutMetadataCapability(t *testing.T) {
	f, srv := newFakeSilo(t)
	f.forbidden["/api/v2/admin/catalog/capabilities"] = true
	p := newTestProvider(t, srv, testKey)
	if _, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "1"}); err != nil {
		t.Fatal(err)
	}
	if f.last("/api/v2/admin/catalog/items").URL.Query().Has("include_people") {
		t.Fatal("include_people sent without item_metadata")
	}
	f.forbidden["/api/v2/admin/catalog/items"] = true
	if _, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "1"}); providers.KindOf(err) != providers.ErrUnauthorized {
		t.Fatalf("forbidden: %v", err)
	}
}

// last returns the most recent request to path.
func (f *fakeSilo) last(path string) *http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.requests) - 1; i >= 0; i-- {
		if f.requests[i].URL.Path == path {
			return f.requests[i]
		}
	}
	f.t.Fatalf("no request to %s", path)
	return nil
}
