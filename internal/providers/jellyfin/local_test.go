package jellyfin

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/localdb"
)

const (
	idLibMovies = "aaaaaaaa000000000000000000000001"
	idLibTV     = "aaaaaaaa000000000000000000000002"
	idMovie     = "bbbbbbbb000000000000000000000001"
	idSeries    = "bbbbbbbb000000000000000000000002"
	idEpisode   = "bbbbbbbb000000000000000000000003"
)

// dashUpper is how EF Core's SQLite provider writes a Guid.
func dashUpper(n string) string {
	n = strings.ToUpper(n)
	return n[0:8] + "-" + n[8:12] + "-" + n[12:16] + "-" + n[16:20] + "-" + n[20:]
}

func execAll(t *testing.T, db *sql.DB, stmts ...string) {
	t.Helper()
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("%v\n%s", err, s)
		}
	}
}

// newJellyfinDB builds a small jellyfin.db with the 10.11 table and column
// names the local reader uses.
func newJellyfinDB(t *testing.T, extra ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "jellyfin.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	execAll(t, db,
		`CREATE TABLE BaseItems (Id TEXT PRIMARY KEY, Type TEXT, Name TEXT, SortName TEXT, ProductionYear INTEGER, RunTimeTicks INTEGER,
			DateCreated TEXT, Container TEXT, Path TEXT, Width INTEGER, Height INTEGER, IndexNumber INTEGER, ParentIndexNumber INTEGER,
			SeriesName TEXT, SeriesId TEXT, Size INTEGER, TotalBitrate INTEGER, IsVirtualItem INTEGER, TopParentId TEXT,
			PrimaryVersionId TEXT, ExtraType INTEGER, OwnerId TEXT)`,
		`CREATE TABLE AncestorIds (ItemId TEXT, ParentItemId TEXT)`,
		`CREATE TABLE MediaStreamInfos (ItemId TEXT, StreamIndex INTEGER, StreamType INTEGER, Codec TEXT, Width INTEGER, Height INTEGER,
			IsDefault INTEGER, VideoRange TEXT, VideoRangeType TEXT, ColorTransfer TEXT, DvProfile INTEGER)`,
		`CREATE TABLE ItemValues (ItemValueId TEXT, Type INTEGER, Value TEXT, CleanValue TEXT)`,
		`CREATE TABLE ItemValuesMap (ItemId TEXT, ItemValueId TEXT)`,
		`CREATE TABLE BaseItemProviders (ItemId TEXT, ProviderId TEXT, ProviderValue TEXT)`,
		`CREATE TABLE Peoples (Id TEXT, Name TEXT, PersonType TEXT)`,
		`CREATE TABLE PeopleBaseItemMap (ItemId TEXT, PeopleId TEXT, SortOrder INTEGER, ListOrder INTEGER, Role TEXT)`,
	)
	l1, l2, m, s, e := dashUpper(idLibMovies), dashUpper(idLibTV), dashUpper(idMovie), dashUpper(idSeries), dashUpper(idEpisode)
	execAll(t, db,
		`INSERT INTO BaseItems (Id, Type, Name, SortName, ProductionYear, RunTimeTicks, DateCreated, Container, Path, Width, Height, Size, TotalBitrate, IsVirtualItem, TopParentId)
		 VALUES ('`+m+`', 'MediaBrowser.Controller.Entities.Movies.Movie', 'Alpha', 'alpha', 2020, 72000000000, '2024-03-01 10:00:00.1234567',
		 'mov,mp4,m4a,3gp,3g2,mj2', '/media/alpha.mp4', 3840, 2160, 5000, 8000000, 0, '`+l1+`')`,
		`INSERT INTO BaseItems (Id, Type, Name, SortName, ProductionYear, DateCreated, IsVirtualItem, TopParentId)
		 VALUES ('`+s+`', 'MediaBrowser.Controller.Entities.TV.Series', 'Show', 'show', 2019, '2024-02-01 09:00:00', 0, '`+l2+`')`,
		`INSERT INTO BaseItems (Id, Type, Name, SortName, ProductionYear, RunTimeTicks, DateCreated, Container, Path, Width, Height,
			IndexNumber, ParentIndexNumber, SeriesName, SeriesId, Size, TotalBitrate, IsVirtualItem, TopParentId)
		 VALUES ('`+e+`', 'MediaBrowser.Controller.Entities.TV.Episode', 'Pilot', 'pilot', 2019, 18000000000, '2024-02-02 09:00:00.5',
		 'mkv', '/media/show/s01e03.mkv', 1920, 1080, 3, 1, 'Show', '`+s+`', 700, 2000000, 0, NULL)`,
		// The episode reaches its library through AncestorIds only.
		`INSERT INTO AncestorIds VALUES ('`+e+`', '`+l2+`')`,
		`INSERT INTO MediaStreamInfos VALUES ('`+m+`', 0, 1, 'HEVC', 3840, 2160, 1, 'HDR', 'HDR10', 'smpte2084', NULL)`,
		`INSERT INTO MediaStreamInfos VALUES ('`+m+`', 1, 0, 'EAC3', NULL, NULL, 1, NULL, NULL, NULL, NULL)`,
		`INSERT INTO MediaStreamInfos VALUES ('`+m+`', 2, 0, 'ac3', NULL, NULL, 0, NULL, NULL, NULL, NULL)`,
		`INSERT INTO MediaStreamInfos VALUES ('`+m+`', 3, 0, 'EAC3', NULL, NULL, 0, NULL, NULL, NULL, NULL)`,
		`INSERT INTO MediaStreamInfos VALUES ('`+m+`', 4, 2, 'subrip', NULL, NULL, 0, NULL, NULL, NULL, NULL)`,
		`INSERT INTO MediaStreamInfos VALUES ('`+e+`', 0, 1, 'h264', 1920, 1080, 1, 'SDR', 'SDR', 'bt709', NULL)`,
		`INSERT INTO MediaStreamInfos VALUES ('`+e+`', 1, 0, 'aac', NULL, NULL, 1, NULL, NULL, NULL, NULL)`,
		`INSERT INTO ItemValues VALUES ('v1', 2, 'Action', 'action'), ('v2', 2, 'Drama', 'drama'), ('v3', 3, 'StudioX', 'studiox')`,
		`INSERT INTO ItemValuesMap VALUES ('`+m+`', 'v2'), ('`+m+`', 'v1'), ('`+m+`', 'v3')`,
		`INSERT INTO BaseItemProviders VALUES ('`+m+`', 'Imdb', 'tt1'), ('`+m+`', 'Tmdb', '2'), ('`+s+`', 'Tvdb', '77')`,
		`INSERT INTO Peoples VALUES ('p1', 'Ann', 'Actor'), ('p2', 'Bob', 'Director'), ('p3', 'Cy', 'Actor')`,
		`INSERT INTO PeopleBaseItemMap VALUES ('`+m+`', 'p3', 3, 2, ''), ('`+m+`', 'p1', 0, 0, ''), ('`+m+`', 'p2', 1, 1, '')`,
	)
	execAll(t, db, extra...)
	return path
}

const apiStreams = `[{"Type":"Video","Codec":"HEVC","Width":3840,"Height":2160,"IsDefault":true,"VideoRange":"HDR","VideoRangeType":"HDR10","ColorTransfer":"smpte2084"},
 {"Type":"Audio","Codec":"EAC3","IsDefault":true},{"Type":"Audio","Codec":"ac3"},{"Type":"Audio","Codec":"EAC3"},{"Type":"Subtitle","Codec":"subrip"}]`

var apiMovies = `{"Items":[{"Id":"` + idMovie + `","Name":"Alpha","Type":"Movie","ProductionYear":2020,"RunTimeTicks":72000000000,
 "Container":"mov,mp4,m4a,3gp,3g2,mj2","Width":3840,"Height":2160,"DateCreated":"2024-03-01T10:00:00.1234567Z","Genres":["Action","Drama"],
 "People":[{"Name":"Ann","Type":"Actor"},{"Name":"Bob","Type":"Director"},{"Name":"Cy","Type":"Actor"}],
 "ProviderIds":{"Imdb":"tt1","Tmdb":"2"},
 "MediaSources":[{"Container":"mp4","Size":5000,"Bitrate":8000000,"RunTimeTicks":72000000000,"MediaStreams":` + apiStreams + `}],
 "MediaStreams":` + apiStreams + `}],"TotalRecordCount":1}`

var apiTV = `{"Items":[{"Id":"` + idSeries + `","Name":"Show","Type":"Series","ProductionYear":2019,"DateCreated":"2024-02-01T09:00:00.0000000Z",
 "ProviderIds":{"Tvdb":"77"}},
 {"Id":"` + idEpisode + `","Name":"Pilot","Type":"Episode","ProductionYear":2019,"RunTimeTicks":18000000000,"Container":"mkv","Width":1920,"Height":1080,
 "SeriesName":"Show","SeriesId":"` + idSeries + `","IndexNumber":3,"ParentIndexNumber":1,"DateCreated":"2024-02-02T09:00:00.5000000Z",
 "MediaSources":[{"Container":"mkv","Size":700,"Bitrate":2000000,"MediaStreams":[{"Type":"Video","Codec":"h264","Width":1920,"Height":1080,"IsDefault":true,"VideoRange":"SDR","VideoRangeType":"SDR","ColorTransfer":"bt709"},{"Type":"Audio","Codec":"aac","IsDefault":true}]}],
 "MediaStreams":[{"Type":"Video","Codec":"h264","Width":1920,"Height":1080,"IsDefault":true,"VideoRange":"SDR","VideoRangeType":"SDR","ColorTransfer":"bt709"},{"Type":"Audio","Codec":"aac","IsDefault":true}]}],
 "TotalRecordCount":2}`

const apiFolders = `[{"Name":"Movies","CollectionType":"movies","ItemId":"` + idLibMovies + `"},{"Name":"TV","CollectionType":"tvshows","ItemId":"` + idLibTV + `"}]`

// itemsServer answers GET /Items by parentId, like the real server would for
// this fixture, and counts for limit=1 count queries.
func itemsServer(t *testing.T) *fakeServer {
	t.Helper()
	fs := newFakeServer(t)
	fs.json("GET /Library/VirtualFolders", apiFolders)
	fs.handle("GET /Items", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body := `{"Items":[],"TotalRecordCount":0}`
		switch r.URL.Query().Get("parentId") {
		case idLibMovies:
			body = apiMovies
		case idLibTV:
			body = apiTV
		}
		if r.URL.Query().Get("limit") == "1" { // a count query
			body = `{"Items":[],"TotalRecordCount":1}`
		}
		_, _ = w.Write([]byte(body))
	})
	return fs
}

func localProvider(t *testing.T, fs *fakeServer, dbPath string) *Provider {
	t.Helper()
	p := newTestProvider(t, fs, testKey)
	p.local = newLocalState(dbPath)
	if p.local != nil {
		t.Cleanup(p.local.close)
	}
	return p
}

func TestLocalLibraryItemsMatchesAPI(t *testing.T) {
	for _, lib := range []string{idLibMovies, idLibTV} {
		apiFS := itemsServer(t)
		want, err := newTestProvider(t, apiFS, testKey).LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: lib})
		if err != nil {
			t.Fatal(err)
		}

		fs := itemsServer(t)
		got, err := localProvider(t, fs, newJellyfinDB(t)).LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: lib})
		if err != nil {
			t.Fatal(err)
		}
		if n := len(fs.requests("GET", "/Items")); n != 0 {
			t.Fatalf("library %s: %d API item requests, want 0 (read should be local)", lib, n)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("library %s: local result differs from API result\nlocal: %+v\napi:   %+v", lib, got, want)
		}
		if len(got.Items) == 0 || got.Total == nil {
			t.Fatalf("library %s: empty result %+v", lib, got)
		}
	}
}

func TestLocalLibraryItemsPaging(t *testing.T) {
	fs := itemsServer(t)
	p := localProvider(t, fs, newJellyfinDB(t))
	first, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: idLibTV, Limit: 1})
	if err != nil || len(first.Items) != 1 || first.Next == "" || first.Total == nil || *first.Total != 2 {
		t.Fatalf("first page: %+v %v", first, err)
	}
	if first.Items[0].ID != idSeries { // older DateCreated first
		t.Fatalf("order: %+v", first.Items)
	}
	second, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: idLibTV, Limit: 1, Cursor: first.Next})
	if err != nil || len(second.Items) != 1 || second.Items[0].ID != idEpisode || second.Total != nil {
		t.Fatalf("second page: %+v %v", second, err)
	}
	if n := len(fs.requests("GET", "/Items")); n != 0 {
		t.Fatalf("%d API item requests", n)
	}
}

func TestLocalFallsBackToAPI(t *testing.T) {
	missingTable := filepath.Join(t.TempDir(), "other.db")
	db, err := sql.Open("sqlite", missingTable)
	if err != nil {
		t.Fatal(err)
	}
	execAll(t, db, `CREATE TABLE TypedBaseItems (guid BLOB)`)
	db.Close()

	wrongColumn := newJellyfinDB(t)
	db, _ = sql.Open("sqlite", wrongColumn)
	execAll(t, db, `ALTER TABLE BaseItems DROP COLUMN SeriesName`)
	db.Close()

	extras := newJellyfinDB(t, `UPDATE BaseItems SET ExtraType = 1 WHERE Name = 'Alpha'`)

	listContainer := newJellyfinDB(t, `UPDATE BaseItems SET Container = 'matroska,webm' WHERE Name = 'Alpha'`)

	for name, path := range map[string]string{
		"unmatched container list": listContainer,
		"missing file":             filepath.Join(t.TempDir(), "nope.db"),
		"old schema":               missingTable,
		"missing col":              wrongColumn,
		"has extras":               extras,
		"not a sqlite":             writeJunk(t),
		"unset on init":            "",
	} {
		fs := itemsServer(t)
		p := localProvider(t, fs, path)
		got, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: idLibMovies})
		if err != nil || len(got.Items) != 1 || got.Items[0].ID != idMovie {
			t.Fatalf("%s: %+v %v", name, got, err)
		}
		if n := len(fs.requests("GET", "/Items")); n != 1 {
			t.Fatalf("%s: %d API item requests, want 1", name, n)
		}
	}
}

func writeJunk(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "junk.db")
	if err := os.WriteFile(p, []byte("this is not a database, just text padded out to be longer than a header......"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLocalSkipsMusicLibraries(t *testing.T) {
	// Tracks need an AlbumId the database does not hold: always the API.
	fs := itemsServer(t)
	fs.json("GET /Library/VirtualFolders", `[{"Name":"Music","CollectionType":"music","ItemId":"`+idLibMovies+`"}]`)
	p := localProvider(t, fs, newJellyfinDB(t))
	if _, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: idLibMovies}); err != nil {
		t.Fatal(err)
	}
	if n := len(fs.requests("GET", "/Items")); n != 1 {
		t.Fatalf("%d API item requests, want 1", n)
	}
}

func TestLocalLibraryCounts(t *testing.T) {
	fs := itemsServer(t)
	fs.json("GET /Library/VirtualFolders", `[{"Name":"Movies","CollectionType":"movies","ItemId":"`+idLibMovies+`"},
		{"Name":"TV","CollectionType":"tvshows","ItemId":"`+idLibTV+`"},{"Name":"Sets","CollectionType":"boxsets","ItemId":"cccccccc000000000000000000000001"}]`)
	libs, err := localProvider(t, fs, newJellyfinDB(t)).Libraries(context.Background())
	if err != nil || len(libs) != 3 {
		t.Fatalf("%+v %v", libs, err)
	}
	// Movies: 1 movie. TV: 1 episode (series are not counted). Box sets: API.
	if *libs[0].ItemCount != 1 || *libs[1].ItemCount != 1 {
		t.Fatalf("counts: %d %d", *libs[0].ItemCount, *libs[1].ItemCount)
	}
	reqs := fs.requests("GET", "/Items")
	if len(reqs) != 1 || !strings.Contains(reqs[0].Query, "BoxSet") {
		t.Fatalf("API count requests: %+v", reqs)
	}
	if libs[0].Kind != "movies" || libs[1].Kind != "tvshows" || libs[0].ID != idLibMovies {
		t.Fatalf("%+v", libs)
	}
}

func TestLocalHistoryMatchesAPI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "playback_reporting.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	execAll(t, db,
		`CREATE TABLE PlaybackActivity (DateCreated DATETIME, UserId TEXT, ItemId TEXT, ItemType TEXT, ItemName TEXT, PlaybackMethod TEXT, ClientName TEXT, DeviceName TEXT, PlayDuration INT)`,
		`INSERT INTO PlaybackActivity VALUES ('2024-05-01 20:15:03.1234567', 'u1', '`+idMovie+`', 'Movie', 'Alpha', 'DirectPlay', 'Web', 'Chrome', 1234)`,
		`INSERT INTO PlaybackActivity VALUES ('2024-05-02 21:00:00', 'u2', '`+idEpisode+`', 'Episode', 'Show - s01e03 - Pilot', 'Transcode (v:h264 a:direct)', 'Android', 'Pixel', 60)`,
	)
	db.Close()

	apiFS := newFakeServer(t)
	apiFS.json("GET /Users", `[{"Id":"u1","Name":"Ann"},{"Id":"u2","Name":"Bo"}]`)
	apiFS.json("POST /user_usage_stats/submit_custom_query", `{"colums":["rowid","DateCreated","UserId","ItemId","ItemType","ItemName","PlaybackMethod","ClientName","DeviceName","PlayDuration"],
	 "results":[["1","2024-05-01 20:15:03.1234567","u1","`+idMovie+`","Movie","Alpha","DirectPlay","Web","Chrome","1234"],
	 ["2","2024-05-02 21:00:00","u2","`+idEpisode+`","Episode","Show - s01e03 - Pilot","Transcode (v:h264 a:direct)","Android","Pixel","60"]],"message":""}`)
	collect := func(p *Provider) []providers.HistoricalPlay {
		var out []providers.HistoricalPlay
		err := p.ImportHistory(context.Background(), providers.HistoryImportOptions{Location: time.UTC}, func(h providers.HistoricalPlay) error {
			out = append(out, h)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	want := collect(newTestProvider(t, apiFS, testKey))

	fs := newFakeServer(t)
	fs.json("GET /Users", `[{"Id":"u1","Name":"Ann"},{"Id":"u2","Name":"Bo"}]`)
	p := localProvider(t, fs, filepath.Join(filepath.Dir(path), "jellyfin.db")) // the plugin file sits beside it
	got := collect(p)
	if n := len(fs.requests("POST", "/user_usage_stats/submit_custom_query")); n != 0 {
		t.Fatalf("%d plugin API requests, want 0", n)
	}
	if len(got) != 2 || !reflect.DeepEqual(got, want) {
		t.Fatalf("local history differs\nlocal: %+v\napi:   %+v", got, want)
	}
}

func TestLocalHistoryFallsBackWithoutPluginDB(t *testing.T) {
	fs := newFakeServer(t) // no plugin route: the API answers 404 -> unsupported
	p := localProvider(t, fs, filepath.Join(t.TempDir(), "jellyfin.db"))
	err := p.ImportHistory(context.Background(), providers.HistoryImportOptions{}, func(providers.HistoricalPlay) error { return nil })
	if providers.KindOf(err) != providers.ErrUnsupported {
		t.Fatalf("want the API's unsupported error, got %v", err)
	}
	if n := len(fs.requests("POST", "/user_usage_stats/submit_custom_query")); n != 1 {
		t.Fatalf("%d plugin API requests, want 1", n)
	}
}

func TestDBSlotReopensNoMoreThanOncePerMinute(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	opens := 0
	s := &dbSlot{path: "x", now: func() time.Time { return now }, open: func(string) (*sql.DB, error) {
		opens++
		if opens == 1 {
			return nil, errors.New("locked")
		}
		return sql.Open("sqlite", filepath.Join(t.TempDir(), "x.db"))
	}}
	ok := func(context.Context, *sql.DB) error { return nil }
	if _, err := s.get(context.Background(), "f", ok); err == nil {
		t.Fatal("first open should fail")
	}
	now = now.Add(30 * time.Second)
	if _, err := s.get(context.Background(), "f", ok); err == nil || opens != 1 {
		t.Fatalf("reopened within a minute: opens=%d err=%v", opens, err)
	}
	now = now.Add(31 * time.Second)
	db, err := s.get(context.Background(), "f", ok)
	if err != nil || opens != 2 {
		t.Fatalf("opens=%d err=%v", opens, err)
	}
	// A failed read closes the handle and starts the back-off again.
	s.fail(db, errors.New("boom"))
	if _, err := s.get(context.Background(), "f", ok); err == nil || opens != 2 {
		t.Fatalf("reopened right after a failure: opens=%d err=%v", opens, err)
	}
	// Validation runs once per feature per handle.
	now = now.Add(2 * time.Minute)
	calls := 0
	count := func(context.Context, *sql.DB) error { calls++; return nil }
	for range 3 {
		if _, err := s.get(context.Background(), "g", count); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("validate ran %d times", calls)
	}
}

func TestGuidCodecBlobAndText(t *testing.T) {
	// .NET Guid 00112233-4455-6677-8899-aabbccddeeff as Guid.ToByteArray().
	blob := []byte{0x33, 0x22, 0x11, 0x00, 0x55, 0x44, 0x77, 0x66, 0x88, 0x99, 0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	const n = "00112233445566778899aabbccddeeff"
	if got, err := fromDB(blob); err != nil || got != n {
		t.Fatalf("blob -> %q %v", got, err)
	}
	if v, err := (guidCodec{blob: true}).toDB(n); err != nil || !reflect.DeepEqual(v, blob) {
		t.Fatalf("blob <- %v %v", v, err)
	}
	if got, _ := fromDB("00112233-4455-6677-8899-AABBCCDDEEFF"); got != n {
		t.Fatalf("text -> %q", got)
	}
	if v, _ := (guidCodec{dashed: true, upper: true}).toDB(n); v != "00112233-4455-6677-8899-AABBCCDDEEFF" {
		t.Fatalf("text <- %v", v)
	}
	if _, err := fromDB("not a guid"); err == nil {
		t.Fatal("expected an error")
	}
}

func TestLocalReadsNeverWrite(t *testing.T) {
	path := newJellyfinDB(t)
	db, err := localdb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`DELETE FROM BaseItems`); err == nil {
		t.Fatal("the handle accepted a write")
	}
}

func TestLocalLibraryItemsChangedSince(t *testing.T) {
	m, s := dashUpper(idMovie), dashUpper(idSeries)
	// Movie saved 2026-12-21 10:00:00.5, series saved earlier, episode has no
	// DateLastSaved (unreported: always returned).
	path := newJellyfinDB(t,
		`ALTER TABLE BaseItems ADD COLUMN DateLastSaved TEXT`,
		`UPDATE BaseItems SET DateLastSaved = '2026-12-21 10:00:00.5' WHERE Id = '`+m+`'`,
		`UPDATE BaseItems SET DateLastSaved = '2026-12-20 09:59:59.9999999' WHERE Id = '`+s+`'`,
	)
	since := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	list := func(lib string, req providers.LibraryItemsRequest) providers.LibraryItemsPage {
		t.Helper()
		fs := itemsServer(t)
		req.LibraryID = lib
		got, err := localProvider(t, fs, path).LibraryItems(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if n := len(fs.requests("GET", "/Items")); n != 0 {
			t.Fatalf("%d API item requests, want 0", n)
		}
		return got
	}
	got := list(idLibMovies, providers.LibraryItemsRequest{ChangedSince: since})
	if len(got.Items) != 1 || got.Items[0].ID != idMovie || got.Total == nil || *got.Total != 1 {
		t.Fatalf("movies since: %+v", got)
	}
	got = list(idLibMovies, providers.LibraryItemsRequest{ChangedSince: since.Add(time.Second)})
	if len(got.Items) != 0 {
		t.Fatalf("movies after the save: %+v", got.Items)
	}
	// TV: series is older than since, the episode has no DateLastSaved.
	got = list(idLibTV, providers.LibraryItemsRequest{ChangedSince: since})
	if len(got.Items) != 1 || got.Items[0].ID != idEpisode || got.Next != "" || *got.Total != 1 {
		t.Fatalf("tv since: %+v", got)
	}
	// Zero ChangedSince lists everything.
	if got = list(idLibTV, providers.LibraryItemsRequest{}); len(got.Items) != 2 {
		t.Fatalf("unfiltered: %+v", got.Items)
	}
}

func TestLocalChangedSinceWithoutColumnUsesAPI(t *testing.T) {
	fs := itemsServer(t)
	p := localProvider(t, fs, newJellyfinDB(t)) // no DateLastSaved column
	got, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: idLibMovies, ChangedSince: time.Now()})
	if err != nil || len(got.Items) == 0 {
		t.Fatalf("%+v %v", got, err)
	}
	reqs := fs.requests("GET", "/Items")
	if len(reqs) == 0 || !strings.Contains(reqs[0].Query, "minDateLastSaved=") {
		t.Fatalf("expected the API fallback to carry the filter: %+v", reqs)
	}
}
