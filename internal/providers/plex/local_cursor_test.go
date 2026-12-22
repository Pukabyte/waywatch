package plex

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/localdb"
)

func itemIDs(items []providers.LibraryItem) []string {
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	return ids
}

func TestLocalLibraryItemsKeysetHandlesHolesAndAdditions(t *testing.T) {
	path := buildPlexDB(t, plexSchema+`
INSERT INTO metadata_items (id,library_section_id,parent_id,metadata_type,title,"index",duration,year,added_at,user_thumb_url,user_art_url,deleted_at) VALUES
 (11,1,NULL,1,'Next',NULL,1,2000,1700000001,'','',NULL),
 (12,1,NULL,1,'Deleted',NULL,1,2000,1700000002,'','',1700000003),
 (13,1,NULL,1,'After hole',NULL,1,2000,1700000004,'','',NULL);`)
	p := localProvider(t, path)
	ctx := context.Background()

	first, err := p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: "1", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := itemIDs(first.Items), []string{"10"}; !reflect.DeepEqual(got, want) || first.Next == "" || first.Total == nil || *first.Total != 3 {
		t.Fatalf("first = %+v, ids=%v", first, got)
	}
	if !isLocalLibCursor(first.Next) {
		t.Fatalf("first cursor = %q, want source-pinned local cursor", first.Next)
	}

	// An item inserted behind the cursor is intentionally outside this pass;
	// a new id after it is included. Deleting id 11 leaves no OFFSET hole.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE metadata_items SET deleted_at = 1700000005 WHERE id = 11;
INSERT INTO metadata_items (id,library_section_id,parent_id,metadata_type,title,"index",duration,year,added_at,user_thumb_url,user_art_url,deleted_at) VALUES (25,1,NULL,1,'New',NULL,1,2000,1700000006,'','',NULL);`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	second, err := p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: "1", Cursor: first.Next, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := itemIDs(second.Items), []string{"13"}; !reflect.DeepEqual(got, want) || second.Total != nil || second.Next == "" {
		t.Fatalf("second = %+v, ids=%v", second, got)
	}
	third, err := p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: "1", Cursor: second.Next, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := itemIDs(third.Items), []string{"25"}; !reflect.DeepEqual(got, want) || third.Next != "" || third.Total != nil {
		t.Fatalf("third = %+v, ids=%v", third, got)
	}
}

func TestLocalCursorBindsEpochChangedSince(t *testing.T) {
	c := localLibCursor{libraryID: "1", types: []string{"1"}, filtered: true, since: 0}.encode()
	if c != "v2l:1:1:0:0:0" {
		t.Fatalf("epoch cursor = %q", c)
	}
	if _, err := decodeLocalLibCursor(c, "1", time.Unix(0, 0)); err != nil {
		t.Fatalf("epoch cursor was rejected: %v", err)
	}
	if _, err := decodeLocalLibCursor(c, "1", time.Time{}); err == nil {
		t.Fatal("filtered epoch cursor accepted without its filter")
	}
}

func TestLocalLibraryItemsCursorBindingAndLegacyTransition(t *testing.T) {
	p := localProvider(t, buildPlexDB(t, plexSchema))
	ctx := context.Background()

	// The old API cursor remains usable through its active phase, but the
	// series-to-episode boundary has no offset debt and becomes source-pinned.
	page, err := p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: "2", Cursor: "v1:2,4:0:0", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := itemIDs(page.Items), []string{"20"}; !reflect.DeepEqual(got, want) || !isLocalLibCursor(page.Next) {
		t.Fatalf("legacy page = %+v, ids=%v", page, got)
	}
	if _, err := p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: "1", Cursor: page.Next, Limit: 1}); providers.KindOf(err) != providers.ErrProtocol {
		t.Fatalf("cross-library cursor error = %v", err)
	}
	if _, err := p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: "2", Cursor: "v2l:2:2,4:1:0:-", Limit: 1, ChangedSince: time.Unix(1700000000, 0)}); providers.KindOf(err) != providers.ErrProtocol {
		t.Fatalf("changed-since cursor error = %v", err)
	}
}

func TestLocalLibraryItemsPinnedCursorDoesNotFallback(t *testing.T) {
	_, srv := newFakePlex(t)
	t.Cleanup(srv.Close)
	pr, err := New(providers.Config{BaseURL: srv.URL, Credential: providers.Credential{APIKey: testToken}, HTTP: srv.Client(), LocalDB: filepath.Join(t.TempDir(), "missing.db")})
	if err != nil {
		t.Fatal(err)
	}
	p := pr.(*Provider)
	t.Cleanup(func() { _ = p.Close() })

	_, err = p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "1", Cursor: "v2l:1:1:0:0:-", Limit: 1})
	if !errors.Is(err, localdb.ErrUnavailable) {
		t.Fatalf("pinned local failure = %v, want local database error", err)
	}
}
