package emby

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

const localCatalogSchema = `
CREATE TABLE MediaItems (
 Id INTEGER PRIMARY KEY, Type INTEGER, Name TEXT, DateCreated INTEGER,
 ProductionYear INTEGER, RunTimeTicks INTEGER, Container TEXT, Size INTEGER,
 TotalBitrate INTEGER, Width INTEGER, Height INTEGER, SeriesId TEXT,
 AlbumId TEXT, ParentId TEXT, Path TEXT, ProviderIds TEXT, IndexNumber INTEGER,
 ParentIndexNumber INTEGER, ExtraType TEXT, PresentationUniqueKey TEXT
);
CREATE TABLE AncestorIds2 (ItemId INTEGER, AncestorId INTEGER);
CREATE TABLE MediaStreams2 (ItemId INTEGER, StreamIndex INTEGER, StreamType INTEGER, Codec TEXT, IsDefault INTEGER, Height INTEGER, Width INTEGER, BitRate INTEGER, ColorTransfer TEXT, ExtendedVideoType INTEGER);
CREATE TABLE ItemLinks2 (ItemId INTEGER, Type INTEGER, LinkedId INTEGER, LinkOrder INTEGER);
CREATE TABLE ItemPeople2 (ItemId INTEGER, PersonId INTEGER, PersonType INTEGER, ListOrder INTEGER);
`

func makeCatalogDB(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, embyLibraryDB)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, query := range []string{
		localCatalogSchema,
		`INSERT INTO MediaItems (Id,Type,Name,Path) VALUES (77,3,'Actual movie root','/media/movies')`,
		`INSERT INTO MediaItems (Id,Type,Name,DateCreated,ProductionYear,RunTimeTicks,Container,Size,TotalBitrate,Width,Height,Path,ProviderIds,PresentationUniqueKey) VALUES (101,5,'First',1700000000,2024,10000000,'mkv',1234,4567,1920,1080,'/media/movies/first.mkv','Imdb=tt1|Tmdb=42','movie-first')`,
		`INSERT INTO MediaItems (Id,Type,Name) VALUES (201,21,'Drama'),(301,23,'First Actor')`,
		`INSERT INTO MediaStreams2 VALUES (101,0,2,'hevc',1,1920,1080,4567,'',100),(101,1,1,'eac3',1,NULL,NULL,0,'',NULL)`,
		`INSERT INTO ItemLinks2 VALUES (101,2,201,0)`,
		`INSERT INTO ItemPeople2 VALUES (101,301,0,0)`,
		`INSERT INTO MediaItems (Id,Type,Name,DateCreated,Path) VALUES (102,5,'Second',1700000001,'/media/movies/second.mkv')`,
		`INSERT INTO MediaItems (Id,Type,Name,DateCreated,Path) VALUES (103,5,'Wrong virtual ancestor',1700000002,'/media/not-this/third.mkv')`,
		`INSERT INTO AncestorIds2 VALUES (101,77)`,
		`INSERT INTO AncestorIds2 VALUES (102,77)`,
		`INSERT INTO AncestorIds2 VALUES (103,3001)`,
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

const localCatalogFolders = `{"Items":[{"Name":"Movies","CollectionType":"movies","ItemId":"3001","Id":"3001","Locations":["/media/movies"]}]}`

func localCatalogProvider(t *testing.T, localDB string) (*fakeEmby, *Provider) {
	t.Helper()
	f := newFake(t)
	f.json("GET", "/Library/VirtualFolders/Query", []byte(localCatalogFolders))
	f.json("GET", "/System/Info", []byte(`{"Version":"4.11.0.21"}`))
	p := f.provider(t, testKey)
	p.cfg.LocalDB = localDB
	t.Cleanup(func() { _ = p.Close() })
	return f, p
}

func TestLocalCatalogScopesConfiguredLocationsAndPinsCursor(t *testing.T) {
	dir := t.TempDir()
	f, p := localCatalogProvider(t, makeCatalogDB(t, dir))

	first, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "3001", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != 1 || first.Items[0].ID != "101" || first.Items[0].ProviderIDs.IMDb != "tt1" || first.Next == "" {
		t.Fatalf("first local page = %+v", first)
	}
	if first.Items[0].VideoCodec != "hevc" || first.Items[0].HDR != "HDR10" || first.Items[0].Width != 1920 || first.Items[0].Height != 1080 || len(first.Items[0].Genres) != 1 || first.Items[0].Genres[0] != "Drama" || len(first.Items[0].Actors) != 1 || first.Items[0].Actors[0] != "First Actor" {
		t.Fatalf("local metadata = %+v", first.Items[0])
	}
	if !isLocalCatalogCursor(first.Next) {
		t.Fatalf("local cursor = %q", first.Next)
	}
	decoded, err := decodeLocalCatalogCursor(first.Next)
	if err != nil || decoded.library != "3001" || len(decoded.roots) != 1 || decoded.roots[0] != 77 {
		t.Fatalf("local cursor scope = %+v, %v", decoded, err)
	}
	second, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "3001", Cursor: first.Next, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Items) != 1 || second.Items[0].ID != "102" {
		t.Fatalf("second local page = %+v", second)
	}
	if len(second.Items) == 1 && second.Items[0].ID == "103" {
		t.Fatal("used virtual library id as an item ancestor")
	}
	if _, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "other-library", Cursor: first.Next, Limit: 1}); err == nil {
		t.Fatal("local cursor was accepted for a different library")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	folderQueries := 0
	for _, r := range f.reqs {
		if r.Method == http.MethodGet && r.URL.Path == "/emby/Library/VirtualFolders/Query" {
			folderQueries++
		}
	}
	if folderQueries != 1 {
		t.Fatalf("virtual folder queries = %d, want 1; resumed local cursor must use saved roots", folderQueries)
	}
}

func TestLocalCatalogDuplicatePresentationKeyUsesBoundedAPIEnrichment(t *testing.T) {
	dir := t.TempDir()
	path := makeCatalogDB(t, dir)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE MediaItems SET PresentationUniqueKey='movie-first' WHERE Id=102`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	f, p := localCatalogProvider(t, path)
	mode := "complete"
	f.handle("GET", "/Items", func(w http.ResponseWriter, r *http.Request) {
		if mode == "missing" && r.URL.Query().Get("Ids") != "" {
			_, _ = w.Write([]byte(`{"Items":[]}`))
			return
		}
		switch r.URL.Query().Get("Ids") {
		case "101":
			_, _ = w.Write([]byte(`{"Items":[{"Id":"101","Name":"Canonical first","Type":"Movie","MediaSources":[{"Size":200},{"Size":300}]}]}`))
		case "102":
			_, _ = w.Write([]byte(`{"Items":[{"Id":"102","Name":"Canonical second","Type":"Movie","MediaSources":[{"Size":700},{"Size":800}]}]}`))
		default:
			_, _ = w.Write([]byte(`{"Items":[{"Id":"api-fallback","Name":"API fallback","Type":"Movie"}]}`))
		}
	})

	first, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "3001", Limit: 1})
	if err != nil || len(first.Items) != 1 || first.Items[0].ID != "101" || first.Items[0].Title != "Canonical first" || first.Items[0].SizeBytes == nil || *first.Items[0].SizeBytes != 500 || first.Next == "" {
		t.Fatalf("first duplicate catalog page = %+v, %v", first, err)
	}
	if r := f.lastReq("GET", "/Items"); r == nil || r.URL.Query().Get("Ids") != "101" {
		t.Fatalf("first duplicate enrichment request = %#v", r)
	}
	second, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "3001", Cursor: first.Next, Limit: 1})
	if err != nil || len(second.Items) != 1 || second.Items[0].ID != "102" || second.Items[0].Title != "Canonical second" || second.Items[0].SizeBytes == nil || *second.Items[0].SizeBytes != 1500 {
		t.Fatalf("second duplicate catalog page = %+v, %v", second, err)
	}
	if r := f.lastReq("GET", "/Items"); r == nil || r.URL.Query().Get("Ids") != "102" {
		t.Fatalf("second duplicate enrichment request = %#v", r)
	}

	mode = "missing"
	page, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "3001", Limit: 1})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "api-fallback" {
		t.Fatalf("incomplete first-page enrichment fallback = %+v, %v", page, err)
	}
	if _, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "3001", Cursor: first.Next, Limit: 1}); err == nil {
		t.Fatal("resumed local cursor silently changed source after incomplete enrichment")
	}
}

func TestLocalCatalogFirstPageFallsBackButResumeNeverChangesSource(t *testing.T) {
	f, p := localCatalogProvider(t, filepath.Join(t.TempDir(), embyLibraryDB))
	f.json("GET", "/Items", []byte(`{"Items":[{"Id":"api-1","Name":"API","Type":"Movie"}]}`))
	page, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "3001"})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "api-1" {
		t.Fatalf("first-page fallback = %+v, %v", page, err)
	}
	if f.lastReq("GET", "/Items") == nil {
		t.Fatal("first local failure did not call API")
	}

	dir := t.TempDir()
	_, p = localCatalogProvider(t, makeCatalogDB(t, dir))
	local, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "3001", Limit: 1})
	if err != nil || local.Next == "" {
		t.Fatalf("initial local page = %+v, %v", local, err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, embyLibraryDB)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "3001", Cursor: local.Next}); err == nil {
		t.Fatal("resumed local cursor silently changed source")
	}
}

func TestLocalCatalogVersionGateFallsBackOnlyBeforeCursorAndRechecksResume(t *testing.T) {
	dir := t.TempDir()
	f, p := localCatalogProvider(t, makeCatalogDB(t, dir))
	version := "4.10.9.0"
	f.handle("GET", "/System/Info", func(w http.ResponseWriter, _ *http.Request) {
		if version == "4.11.0.21" {
			_, _ = w.Write([]byte(`{"Version":"4.11.0.21"}`))
			return
		}
		_, _ = w.Write([]byte(`{"Version":"4.10.9.0"}`))
	})
	f.json("GET", "/Items", []byte(`{"Items":[{"Id":"api-version","Name":"API fallback","Type":"Movie"}]}`))

	fallback, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "3001", Limit: 1})
	if err != nil || len(fallback.Items) != 1 || fallback.Items[0].ID != "api-version" {
		t.Fatalf("unsupported version first page = %+v, %v", fallback, err)
	}
	version = "4.11.0.21"
	local, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "3001", Limit: 1})
	if err != nil || local.Next == "" || local.Items[0].ID != "101" {
		t.Fatalf("verified version local page = %+v, %v", local, err)
	}
	version = "4.10.9.0"
	if _, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "3001", Cursor: local.Next, Limit: 1}); err == nil {
		t.Fatal("resumed local cursor ignored changed unsupported server version")
	}
}

func TestLegacyAPICursorDoesNotUseLocalDatabase(t *testing.T) {
	dir := t.TempDir()
	f, p := localCatalogProvider(t, makeCatalogDB(t, dir))
	f.json("GET", "/Items", []byte(`{"Items":[{"Id":"api-2","Name":"API continuation","Type":"Movie"}]}`))
	page, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "3001", Cursor: "v=1&o=0&t=Movie", Limit: 1})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "api-2" {
		t.Fatalf("legacy API cursor = %+v, %v", page, err)
	}
	if r := f.lastReq("GET", "/Items"); r == nil || r.URL.Query().Get("StartIndex") != "0" {
		t.Fatalf("legacy cursor did not use API: %#v", r)
	}
}

func TestLocalCatalogRejectsUnserializableLocationCount(t *testing.T) {
	locations := make([]string, 129)
	if _, err := localCatalogRoots(context.Background(), nil, locations); err == nil {
		t.Fatal("accepted more library locations than a local cursor can preserve")
	}
}

func TestCatalogDBIsReadOnly(t *testing.T) {
	dir := t.TempDir()
	_, p := localCatalogProvider(t, makeCatalogDB(t, dir))
	db, err := p.catalogDB()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM MediaItems`); err == nil {
		t.Fatal("local catalog database accepted a write")
	}
}

func TestLocalCatalogMapsEpisodeAndUnknownHDRFallsBack(t *testing.T) {
	dir := t.TempDir()
	path := makeCatalogDB(t, dir)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`INSERT INTO MediaItems (Id,Type,Name,Path) VALUES (88,3,'Actual TV root','/media/tv')`,
		`INSERT INTO MediaItems (Id,Type,Name,Path) VALUES (400,6,'Sample Series','/media/tv/sample')`,
		`INSERT INTO MediaItems (Id,Type,Name,SeriesId,IndexNumber,ParentIndexNumber,Path) VALUES (401,8,'Pilot','400',1,2,'/media/tv/sample/pilot.mkv')`,
		`INSERT INTO AncestorIds2 VALUES (400,88),(401,88)`,
		`INSERT INTO MediaStreams2 VALUES (401,0,2,'h264',1,1280,720,1000,'',0)`,
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	f, p := localCatalogProvider(t, path)
	f.json("GET", "/Library/VirtualFolders/Query", []byte(`{"Items":[{"Name":"Shows","CollectionType":"tvshows","ItemId":"3002","Id":"3002","Locations":["/media/tv"]}]}`))
	page, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "3002", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var episode *providers.LibraryItem
	for i := range page.Items {
		if page.Items[i].ID == "401" {
			episode = &page.Items[i]
		}
	}
	if episode == nil || episode.Type != providers.ItemEpisode || episode.ParentID != "400" || episode.ParentTitle != "Sample Series" || episode.SeasonNumber == nil || *episode.SeasonNumber != 2 || episode.EpisodeNumber == nil || *episode.EpisodeNumber != 1 || episode.VideoCodec != "h264" || episode.Width != 1280 || episode.Height != 720 || episode.HDR != "SDR" {
		t.Fatalf("episode = %+v", episode)
	}

	db, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE MediaStreams2 SET ExtendedVideoType=999 WHERE ItemId=101`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	f.json("GET", "/Library/VirtualFolders/Query", []byte(localCatalogFolders))
	f.json("GET", "/Items", []byte(`{"Items":[{"Id":"api-hdr","Name":"API fallback","Type":"Movie"}]}`))
	page, err = p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "3001", Limit: 1})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "api-hdr" {
		t.Fatalf("unknown HDR fallback = %+v, %v", page, err)
	}
}

var _ = http.MethodGet

func TestLocalCatalogUnknownHDRUsesAPIWithoutChangingCursor(t *testing.T) {
	path := makeCatalogDB(t, t.TempDir())
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE MediaStreams2 SET ExtendedVideoType=999 WHERE ItemId=101; INSERT INTO MediaStreams2 VALUES (102,0,2,'hevc',1,1920,1080,1000,'',999)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	f, p := localCatalogProvider(t, path)
	f.handle("GET", "/Items", func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("Ids")
		if (id != "101" && id != "102") || r.URL.Query().Get("StartIndex") != "" {
			t.Errorf("unexpected fallback query: %v", r.URL.Query())
			http.Error(w, "bad query", 400)
			return
		}
		_, _ = w.Write([]byte(`{"Items":[{"Id":"` + id + `","Type":"Movie","Name":"Canonical HDR","MediaStreams":[{"Type":"Video","Codec":"hevc","ExtendedVideoType":"Hdr10Plus","Width":1920,"Height":1080}]}]}`))
	})
	first, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "3001", Limit: 1})
	if err != nil || len(first.Items) != 1 || first.Items[0].HDR != "HDR10+" || !isLocalCatalogCursor(first.Next) {
		t.Fatalf("first page: %+v, %v", first, err)
	}
	second, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "3001", Cursor: first.Next, Limit: 1})
	if err != nil || len(second.Items) != 1 || second.Items[0].ID != "102" || second.Items[0].HDR != "HDR10+" {
		t.Fatalf("resumed page: %+v, %v", second, err)
	}
	f.json("GET", "/Items", []byte(`{"Items":[]}`))
	if _, err = p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "3001", Cursor: first.Next, Limit: 1}); err == nil {
		t.Fatal("incomplete canonical response must preserve checkpoint")
	}
}
