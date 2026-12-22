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
	cursor, err := url.ParseQuery(page.Next)
	if err != nil || cursor.Get("v") != "2" || cursor.Get("n") != "50" || cursor.Get("p") != "1" || cursor.Get("c") != "eyJvZmZzZXQiOjN9" {
		t.Fatalf("next cursor %q", page.Next)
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

func TestLibraryItemsCursorKeepsBoundLimit(t *testing.T) {
	f, srv := newFakeSilo(t)
	var limits []string
	f.routes["/api/v2/admin/catalog/items"] = func(w http.ResponseWriter, r *http.Request) {
		limit, cursor := r.URL.Query().Get("limit"), r.URL.Query().Get("cursor")
		limits = append(limits, limit)
		// The real Silo cursor is signed against the request limit. This fake
		// rejects a mismatched retry exactly as the live server does.
		if cursor == "cursor-100" && limit != "100" || cursor == "cursor-200" && limit != "200" {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"type":"invalid_cursor","status":400}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[],"page":{"has_more":true,"next_cursor":"next-cursor"}}`))
	}
	p := newTestProvider(t, srv, testKey)

	// A v2 cursor ignores the caller's new incremental page size.
	v2 := url.Values{"v": {"2"}, "p": {"0"}, "n": {"100"}, "c": {"cursor-100"}}.Encode()
	page, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{Cursor: v2, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.last("/api/v2/admin/catalog/items").URL.Query().Get("limit"); got != "100" {
		t.Fatalf("v2 resumed with limit %q, want 100", got)
	}
	next, err := url.ParseQuery(page.Next)
	if err != nil || next.Get("v") != "2" || next.Get("n") != "100" {
		t.Fatalf("v2 next cursor %q", page.Next)
	}

	// A legacy cursor tries the current capped limit first, preserving a valid
	// old 200-page cursor.
	legacy200 := url.Values{"v": {"1"}, "p": {"0"}, "c": {"cursor-200"}}.Encode()
	page, err = p.LibraryItems(context.Background(), providers.LibraryItemsRequest{Cursor: legacy200, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.last("/api/v2/admin/catalog/items").URL.Query().Get("limit"); got != "200" {
		t.Fatalf("legacy 200 resumed with limit %q, want 200", got)
	}
	next, err = url.ParseQuery(page.Next)
	if err != nil || next.Get("v") != "2" || next.Get("n") != "200" {
		t.Fatalf("legacy 200 next cursor %q", page.Next)
	}

	// Old sync cursors normally used 100. A changed requested limit gives one
	// safe 400 retry at that historic value, then upgrades to v2.
	legacy100 := url.Values{"v": {"1"}, "p": {"0"}, "c": {"cursor-100"}}.Encode()
	page, err = p.LibraryItems(context.Background(), providers.LibraryItemsRequest{Cursor: legacy100, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	if len(limits) < 4 || limits[len(limits)-2] != "200" || limits[len(limits)-1] != "100" {
		t.Fatalf("legacy 100 retry limits %v, want ... 200, 100", limits)
	}
	next, err = url.ParseQuery(page.Next)
	if err != nil || next.Get("v") != "2" || next.Get("n") != "100" {
		t.Fatalf("legacy 100 next cursor %q", page.Next)
	}
}

func TestLibraryItemsLegacyCursorRetryIsBounded(t *testing.T) {
	f, srv := newFakeSilo(t)
	var limits []string
	f.routes["/api/v2/admin/catalog/items"] = func(w http.ResponseWriter, r *http.Request) {
		limits = append(limits, r.URL.Query().Get("limit"))
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"type":"invalid_cursor","status":400}`))
	}
	p := newTestProvider(t, srv, testKey)

	legacy := url.Values{"v": {"1"}, "p": {"0"}, "c": {"old-cursor"}}.Encode()
	if _, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{Cursor: legacy, Limit: 500}); statusOf(err) != http.StatusBadRequest {
		t.Fatalf("legacy retry error = %v, want HTTP 400", err)
	}
	if !slices.Equal(limits, []string{"200", "100"}) {
		t.Fatalf("legacy retry limits %v, want [200 100]", limits)
	}

	invalid := url.Values{"v": {"2"}, "p": {"0"}, "n": {"201"}, "c": {"old-cursor"}}.Encode()
	if _, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{Cursor: invalid}); providers.KindOf(err) != providers.ErrProtocol {
		t.Fatalf("invalid v2 limit error = %v, want protocol", err)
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
