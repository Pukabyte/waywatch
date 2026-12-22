package emby

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// Opt-in, read-only parity check. Credentials and real item metadata are never
// logged. A bounded sample is evidence for those rows, not full-scan parity.
func TestLocalCatalogLiveParity(t *testing.T) {
	path, base, key := os.Getenv("WAYWATCH_EMBY_CATALOG_DB"), os.Getenv("WAYWATCH_EMBY_CATALOG_BASE"), os.Getenv("WAYWATCH_EMBY_CATALOG_KEY")
	if path == "" || base == "" || key == "" {
		t.Skip("set WAYWATCH_EMBY_CATALOG_DB, BASE and KEY for a read-only live check")
	}
	v, err := New(providers.Config{BaseURL: base, Credential: providers.Credential{APIKey: key}, LocalDB: path, HTTP: &http.Client{Timeout: 30 * time.Second}})
	if err != nil {
		t.Fatal("provider initialization failed")
	}
	p := v.(*Provider)
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if cursor := os.Getenv("WAYWATCH_EMBY_CATALOG_CURSOR"); cursor != "" {
		scope, e := decodeLocalCatalogCursor(cursor)
		if e != nil {
			t.Fatal("invalid saved cursor")
		}
		page, e := p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: scope.library, Cursor: cursor, Limit: 100})
		if e != nil || len(page.Items) == 0 || !isLocalCatalogCursor(page.Next) {
			t.Fatal("saved local checkpoint did not resume")
		}
		t.Logf("Saved local checkpoint resumed: %d items", len(page.Items))
		return
	}
	var folders virtualFolderQuery
	if err := p.client.Do(ctx, http.MethodGet, "/Library/VirtualFolders/Query", nil, nil, &folders); err != nil {
		t.Fatal("library configuration unavailable")
	}
	checked := map[string]bool{}
	pages, items := 0, 0
	for _, f := range folders.Items {
		kind := lower(f.CollectionType)
		if (kind != "movies" && kind != "tvshows") || checked[kind] {
			continue
		}
		checked[kind] = true
		id := f.ItemID
		if id == "" {
			id = f.ID
		}
		cursor := ""
		for n := 0; n < 3; n++ {
			if n == 2 {
				if kind != "tvshows" {
					break
				}
				db, err := p.catalogDB()
				if err != nil {
					t.Fatal("local DB unavailable")
				}
				var firstEpisode int64
				if err := db.QueryRowContext(ctx, "SELECT COALESCE(MIN(Id),0) FROM MediaItems WHERE Type=8").Scan(&firstEpisode); err != nil {
					t.Fatal("episode sample unavailable")
				}
				if firstEpisode == 0 {
					break
				}
				scope, e := decodeLocalCatalogCursor(cursor)
				if e != nil {
					t.Fatal("episode sample cursor scope unavailable")
				}
				scope.id = firstEpisode - 1
				cursor = scope.encode()
			}
			page, err := p.localCatalogItems(ctx, providers.LibraryItemsRequest{LibraryID: id, Cursor: cursor, Limit: 25})
			if err != nil {
				t.Fatalf("local %s page %d: %v", kind, n, err)
			}
			if len(page.Items) == 0 {
				break
			}
			ids := make([]string, len(page.Items))
			for i, it := range page.Items {
				ids[i] = it.ID
			}
			var res libItemQuery
			q := url.Values{"Ids": {strings.Join(ids, ",")}, "Fields": {embyItemFields + ",ProductionYear"}, "EnableImages": {"false"}, "EnableUserData": {"false"}}
			if err := p.client.Do(ctx, http.MethodGet, "/Items", q, nil, &res); err != nil {
				t.Fatal("API parity lookup unavailable")
			}
			byID := map[string]providers.LibraryItem{}
			for i := range res.Items {
				if it, ok := mapLibItem(&res.Items[i]); ok {
					byID[it.ID] = it
				}
			}
			for _, got := range page.Items {
				want, ok := byID[got.ID]
				if !ok {
					t.Fatalf("API omitted a sampled %s item", kind)
				}
				if !reflect.DeepEqual(got, want) {
					g, w := reflect.ValueOf(got), reflect.ValueOf(want)
					for i := 0; i < g.NumField(); i++ {
						if !reflect.DeepEqual(g.Field(i).Interface(), w.Field(i).Interface()) {
							t.Errorf("%s parity mismatch in field %s", kind, g.Type().Field(i).Name)
						}
					}
				}
				items++
			}
			pages++
			cursor = page.Next
			if cursor == "" {
				break
			}
		}
	}
	if pages == 0 {
		t.Fatal("no supported pages sampled")
	}
	t.Logf("Compared %d pages and %d items across %d library kinds", pages, items, len(checked))
}
