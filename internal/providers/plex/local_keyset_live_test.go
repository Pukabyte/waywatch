package plex

import (
	"context"
	"net/http"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// This opt-in check never prints item metadata, ids, paths or credentials.
// It compares a deep legacy local page with its new keyset equivalent.
func TestLocalKeysetLiveParity(t *testing.T) {
	path := os.Getenv("WAYWATCH_PLEX_CATALOG_DB")
	if path == "" {
		t.Skip("set WAYWATCH_PLEX_CATALOG_DB for a read-only live check")
	}
	pr, err := New(providers.Config{BaseURL: "http://127.0.0.1:1", HTTP: &http.Client{Timeout: time.Second}, Credential: providers.Credential{APIKey: "unused-local-only"}, LocalDB: path})
	if err != nil {
		t.Fatal("provider initialization failed")
	}
	p := pr.(*Provider)
	defer p.Close()
	db, err := p.localHandle()
	if err != nil {
		t.Fatal("local DB unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const section = "10"
	var n int64
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM metadata_items WHERE library_section_id=? AND metadata_type=4 AND deleted_at IS NULL`, section).Scan(&n); err != nil {
		t.Fatal("sample count unavailable")
	}
	if n < 200 {
		t.Skip("deep episode sample unavailable")
	}
	offset := int(n * 3 / 4)
	var previous int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM metadata_items WHERE library_section_id=? AND metadata_type=4 AND deleted_at IS NULL ORDER BY id LIMIT 1 OFFSET ?`, section, offset-1).Scan(&previous); err != nil {
		t.Fatal("sample cursor unavailable")
	}
	req := providers.LibraryItemsRequest{LibraryID: section, Limit: 100, Cursor: (libCursor{types: []string{"2", "4"}, phase: 1, offset: offset}).encode()}
	legacy, err := p.localLibraryItems(ctx, db, req)
	if err != nil {
		t.Fatal("legacy local page failed")
	}
	req.Cursor = (localLibCursor{libraryID: section, types: []string{"2", "4"}, phase: 1, lastID: previous}).encode()
	page, err := p.localLibraryItems(ctx, db, req)
	if err != nil {
		t.Fatal("keyset local page failed")
	}
	if len(page.Items) != 100 || !reflect.DeepEqual(legacy.Items, page.Items) {
		t.Fatal("deep local pages differ")
	}
	if !isLocalLibCursor(page.Next) {
		t.Fatal("keyset continuation was not source pinned")
	}
	t.Logf("Matched all normalized fields for %d deep-page items in a %d-item phase", len(page.Items), n)
}
