package emby

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// TestLocalCatalogLiveBenchmark is opt-in and read-only. It compares one
// warmed local continuation page with an API lookup for exactly the same ids.
// It deliberately does not claim full-scan or deep-offset performance.
func TestLocalCatalogLiveBenchmark(t *testing.T) {
	path, base, key := os.Getenv("WAYWATCH_EMBY_CATALOG_DB"), os.Getenv("WAYWATCH_EMBY_CATALOG_BASE"), os.Getenv("WAYWATCH_EMBY_CATALOG_KEY")
	output := os.Getenv("WAYWATCH_EMBY_CATALOG_BENCHMARK_OUTPUT")
	if path == "" || base == "" || key == "" || output == "" {
		t.Skip("set Emby catalog database, base, key and benchmark output path")
	}
	v, err := New(providers.Config{BaseURL: base, Credential: providers.Credential{APIKey: key}, LocalDB: path, HTTP: &http.Client{Timeout: 30 * time.Second}})
	if err != nil {
		t.Fatal("provider initialization failed")
	}
	p := v.(*Provider)
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	info, err := p.systemInfo(ctx)
	if err != nil {
		t.Fatal("server version unavailable")
	}

	var folders virtualFolderQuery
	if err := p.client.Do(ctx, http.MethodGet, "/Library/VirtualFolders/Query", nil, nil, &folders); err != nil {
		t.Fatal("library configuration unavailable")
	}
	type sample struct {
		kind, library, cursor string
		ids                   []string
	}
	var samples []sample
	var tvFirst *providers.LibraryItemsPage
	var tvLibrary string
	seen := map[string]bool{}
	for _, folder := range folders.Items {
		kind := lower(folder.CollectionType)
		if seen[kind] || (kind != "movies" && kind != "tvshows") {
			continue
		}
		seen[kind] = true
		library := folder.ItemID
		if library == "" {
			library = folder.ID
		}
		first, err := p.localCatalogItems(ctx, providers.LibraryItemsRequest{LibraryID: library, Limit: 100})
		if err != nil || first.Next == "" {
			t.Fatalf("prepare %s sample: %v", kind, err)
		}
		page, err := p.localCatalogItems(ctx, providers.LibraryItemsRequest{LibraryID: library, Cursor: first.Next, Limit: 100})
		if err != nil || len(page.Items) != 100 {
			t.Fatalf("prepare %s continuation: %v (%d items)", kind, err, len(page.Items))
		}
		ids := make([]string, len(page.Items))
		for i, item := range page.Items {
			ids[i] = item.ID
		}
		samples = append(samples, sample{kind: kind, library: library, cursor: first.Next, ids: ids})
		if kind == "tvshows" {
			copy := first
			tvFirst, tvLibrary = &copy, library
		}
	}
	// An episode page exercises the nested TV-item branch when this server has
	// episodes. It is optional because small libraries need not have one.
	if tvFirst != nil {
		db, err := p.catalogDB()
		if err != nil {
			t.Fatal("local database unavailable")
		}
		scope, err := decodeLocalCatalogCursor(tvFirst.Next)
		if err != nil {
			t.Fatal("episode cursor unavailable")
		}
		var episode int64
		marks := strings.TrimSuffix(strings.Repeat("?,", len(scope.roots)), ",")
		args := make([]any, len(scope.roots))
		for i, root := range scope.roots {
			args[i] = root
		}
		if err := db.QueryRowContext(ctx, "SELECT COALESCE(MIN(m.Id),0) FROM MediaItems m JOIN AncestorIds2 a ON a.ItemId=m.Id WHERE m.Type=8 AND a.AncestorId IN ("+marks+")", args...).Scan(&episode); err != nil {
			t.Fatal("episode sample unavailable")
		}
		if episode != 0 {
			scope.id = episode - 1
			// Establish the in-scope episode page first; timing starts on the
			// following keyset page, just like the movie and TV samples.
			seed, err := p.localCatalogItems(ctx, providers.LibraryItemsRequest{LibraryID: tvLibrary, Cursor: scope.encode(), Limit: 100})
			if err != nil || seed.Next == "" {
				t.Fatalf("prepare episode seed: %v", err)
			}
			page, err := p.localCatalogItems(ctx, providers.LibraryItemsRequest{LibraryID: tvLibrary, Cursor: seed.Next, Limit: 100})
			if err != nil || len(page.Items) != 100 {
				t.Fatalf("prepare episode continuation: %v (%d items)", err, len(page.Items))
			}
			ids := make([]string, len(page.Items))
			for i, item := range page.Items {
				ids[i] = item.ID
			}
			samples = append(samples, sample{kind: "tvshows_episode", library: tvLibrary, cursor: seed.Next, ids: ids})
		}
	}
	if len(samples) == 0 {
		t.Fatal("no supported Emby libraries")
	}

	type timing struct {
		Kind   string  `json:"kind"`
		Method string  `json:"method"`
		Round  int     `json:"round"`
		Items  int     `json:"items"`
		Millis float64 `json:"millis"`
	}
	results := make([]timing, 0, len(samples)*6)
	apiPage := func(s sample) ([]providers.LibraryItem, error) {
		var response libItemQuery
		query := url.Values{"Ids": {strings.Join(s.ids, ",")}, "Fields": {embyItemFields}, "EnableImages": {"false"}, "EnableUserData": {"false"}}
		if err := p.client.Do(ctx, http.MethodGet, "/Items", query, nil, &response); err != nil {
			return nil, err
		}
		items := make([]providers.LibraryItem, 0, len(response.Items))
		for i := range response.Items {
			if item, ok := mapLibItem(&response.Items[i]); ok {
				items = append(items, item)
			}
		}
		return items, nil
	}
	for round := 0; round < 3; round++ {
		for _, s := range samples {
			order := []string{"local", "api"}
			if round%2 == 1 {
				order = []string{"api", "local"}
			}
			for _, method := range order {
				start := time.Now()
				var items []providers.LibraryItem
				var err error
				if method == "local" {
					var page providers.LibraryItemsPage
					page, err = p.localCatalogItems(ctx, providers.LibraryItemsRequest{LibraryID: s.library, Cursor: s.cursor, Limit: 100})
					items = page.Items
				} else {
					items, err = apiPage(s)
				}
				elapsed := time.Since(start)
				if err != nil || len(items) != len(s.ids) {
					t.Fatalf("%s %s round %d: %v (%d items)", s.kind, method, round, err, len(items))
				}
				if method == "local" {
					apiItems, err := apiPage(s)
					if err != nil || !sameItems(items, apiItems) {
						t.Fatalf("%s local parity: %v", s.kind, err)
					}
				}
				results = append(results, timing{Kind: s.kind, Method: method, Round: round + 1, Items: len(items), Millis: float64(elapsed) / float64(time.Millisecond)})
			}
		}
	}
	type summary struct {
		Kind   string    `json:"kind"`
		Method string    `json:"method"`
		Items  int       `json:"items"`
		Runs   []float64 `json:"runs_ms"`
		Min    float64   `json:"min_ms"`
		Median float64   `json:"median_ms"`
		Max    float64   `json:"max_ms"`
	}
	groups := map[string][]timing{}
	for _, result := range results {
		groups[result.Kind+"/"+result.Method] = append(groups[result.Kind+"/"+result.Method], result)
	}
	summaries := make([]summary, 0, len(groups))
	for _, group := range groups {
		runs := make([]float64, len(group))
		for i, result := range group {
			runs[i] = result.Millis
		}
		sorted := append([]float64(nil), runs...)
		for i := range sorted {
			for j := i + 1; j < len(sorted); j++ {
				if sorted[j] < sorted[i] {
					sorted[i], sorted[j] = sorted[j], sorted[i]
				}
			}
		}
		summaries = append(summaries, summary{Kind: group[0].Kind, Method: group[0].Method, Items: group[0].Items, Runs: runs, Min: sorted[0], Median: sorted[len(sorted)/2], Max: sorted[len(sorted)-1]})
	}
	report := struct {
		CheckedAtUTC string    `json:"checked_at_utc"`
		Version      string    `json:"version"`
		Method       string    `json:"method"`
		Results      []timing  `json:"results"`
		Summaries    []summary `json:"summaries"`
	}{time.Now().UTC().Format(time.RFC3339), info.Version, "matched warmed continuation pages vs API /Items?Ids for identical ids; every local result asserted equal after mapLibItem. Excludes first-page setup, full scans, and deep-offset API pagination.", results, summaries}
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil || os.WriteFile(output, encoded, 0o600) != nil {
		t.Fatal("write sanitized benchmark receipt failed")
	}
	t.Logf("wrote %d matched observations", len(results))
}

func sameItems(a, b []providers.LibraryItem) bool {
	if len(a) != len(b) {
		return false
	}
	byID := make(map[string]providers.LibraryItem, len(b))
	for _, item := range b {
		byID[item.ID] = item
	}
	for _, item := range a {
		if want, ok := byID[item.ID]; !ok || !reflect.DeepEqual(item, want) {
			return false
		}
	}
	return true
}
