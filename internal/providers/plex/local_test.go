package plex

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// plexSchema is a trimmed copy of the tables the local reads use. Text columns
// carry Plex's icu_root collation and are indexed with it, as in a real
// database.
const plexSchema = `
CREATE TABLE library_sections (id INTEGER PRIMARY KEY, name VARCHAR(255) COLLATE icu_root, section_type INTEGER);
CREATE TABLE metadata_items (id INTEGER PRIMARY KEY, library_section_id INTEGER, parent_id INTEGER, metadata_type INTEGER,
  title VARCHAR(255) COLLATE icu_root, "index" INTEGER, duration INTEGER, year INTEGER, added_at dt_datetime,
  user_thumb_url VARCHAR(255), user_art_url VARCHAR(255), deleted_at dt_datetime);
CREATE INDEX index_title ON metadata_items (library_section_id, title COLLATE icu_root);
CREATE TABLE media_items (id INTEGER PRIMARY KEY, metadata_item_id INTEGER, container VARCHAR(255), video_codec VARCHAR(255),
  audio_codec VARCHAR(255), width INTEGER, height INTEGER, duration INTEGER, deleted_at dt_datetime);
CREATE TABLE media_parts (id INTEGER PRIMARY KEY, media_item_id INTEGER, size INTEGER, deleted_at dt_datetime);
CREATE TABLE media_streams (id INTEGER PRIMARY KEY, media_item_id INTEGER, stream_type_id INTEGER, codec VARCHAR(255));
CREATE TABLE tags (id INTEGER PRIMARY KEY, tag VARCHAR(255) COLLATE icu_root, tag_type INTEGER);
CREATE TABLE taggings (id INTEGER PRIMARY KEY, metadata_item_id INTEGER, tag_id INTEGER, "index" INTEGER);
CREATE TABLE accounts (id INTEGER PRIMARY KEY, name VARCHAR(255) COLLATE icu_root);
CREATE TABLE metadata_item_views (id INTEGER PRIMARY KEY, account_id INTEGER, viewed_at dt_datetime);
CREATE TABLE devices (id INTEGER PRIMARY KEY, identifier VARCHAR(255), name VARCHAR(255), product VARCHAR(255), version VARCHAR(255), updated_at dt_datetime);

INSERT INTO library_sections VALUES (1,'Movies',1),(2,'TV',2),(3,'Music',8);
INSERT INTO metadata_items (id,library_section_id,parent_id,metadata_type,title,"index",duration,year,added_at,user_thumb_url,user_art_url,deleted_at) VALUES
 (10,1,NULL,1,'Heat',NULL,170000,1995,'2023-05-01 10:00:00','/library/metadata/10/thumb/1','',NULL),
 (20,2,NULL,2,'Show',NULL,NULL,2010,'2023-06-01 10:00:00','/t','',NULL),
 (21,2,20,3,'Season 1',1,NULL,NULL,'2023-06-01 10:00:00','','',NULL),
 (22,2,21,4,'Pilot',5,NULL,2010,'2023-06-02 10:00:00','','',NULL),
 (23,2,21,4,'Gone',6,NULL,2010,'2023-06-03 10:00:00','','','2023-07-01 00:00:00');
INSERT INTO media_items VALUES (100,10,'MKV','H264','dts',1920,1080,170000,NULL),(101,10,'mp4','hevc','aac',1280,720,170000,NULL),(102,22,'mp4','h264','aac',1280,720,1800000,NULL);
INSERT INTO media_parts VALUES (200,100,5000,NULL),(201,101,3000,NULL),(202,102,700,NULL);
INSERT INTO media_streams VALUES (1,100,1,'h264'),(2,100,2,'DTS'),(3,100,2,'ac3'),(4,100,2,'dts'),(5,101,2,'aac');
INSERT INTO tags VALUES (1,'Action',1),(2,'Al Pacino',6),(3,'Robert De Niro',6),(4,'imdb://tt0113277',314),(5,'tmdb://949',314),(6,'Ignored',4);
INSERT INTO taggings VALUES (1,10,1,0),(2,10,3,1),(3,10,2,0),(4,10,4,0),(5,10,5,1),(6,10,6,0);
INSERT INTO accounts VALUES (0,''),(1,'owner'),(2,'guest');
INSERT INTO metadata_item_views VALUES (1,2,'2024-01-02 03:04:05'),(2,2,'2023-01-01 00:00:00'),(3,1,1700000000);
INSERT INTO devices VALUES (1,'dev-a','Living room','Plex for Roku','9.1','2024-02-03 04:05:06');
`

func buildPlexDB(t *testing.T, schema string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "com.plexapp.plugins.library.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLocalDBDiagnosticsReportsFeatureFallback(t *testing.T) {
	path := buildPlexDB(t, `
CREATE TABLE library_sections (id INTEGER, name TEXT, section_type INTEGER);
CREATE TABLE metadata_items (id INTEGER, library_section_id INTEGER, metadata_type INTEGER);
CREATE TABLE accounts (id INTEGER, name TEXT);
CREATE TABLE devices (id INTEGER, identifier TEXT, name TEXT);`)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	features := localDBDiagnostics(context.Background(), path, db)
	states := map[string]string{}
	for _, feature := range features {
		states[feature.Name] = feature.State
		if feature.State == "fallback" && feature.Message != "Required local schema is unavailable; this feature will use the API." {
			t.Fatalf("unsafe fallback message: %q", feature.Message)
		}
	}
	if states["libraries"] != "local" || states["devices"] != "fallback" || states["history"] != "api" {
		t.Fatalf("states = %#v", states)
	}
}

func localProvider(t *testing.T, path string) *Provider {
	t.Helper()
	_, srv := newFakePlex(t)
	t.Cleanup(srv.Close)
	p, err := New(providers.Config{BaseURL: srv.URL, Credential: providers.Credential{APIKey: testToken}, HTTP: srv.Client(), LocalDB: path})
	if err != nil {
		t.Fatal(err)
	}
	pp := p.(*Provider)
	t.Cleanup(func() { pp.Close() })
	return pp
}

func dto(t *testing.T, js string) metadataDTO {
	t.Helper()
	var m metadataDTO
	if err := json.Unmarshal([]byte(js), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func ts(s string) int64 {
	tm, _ := time.Parse("2006-01-02 15:04:05", s)
	return tm.Unix()
}

func TestLocalLibraryItemsMatchAPIMapping(t *testing.T) {
	p := localProvider(t, buildPlexDB(t, plexSchema))
	ctx := context.Background()

	movie := dto(t, `{"ratingKey":"10","type":"movie","title":"Heat","year":1995,"addedAt":`+itoa(int(ts("2023-05-01 10:00:00")))+`,"duration":170000,
	 "Media":[{"container":"MKV","videoCodec":"H264","audioCodec":"dts","width":1920,"height":1080,"Part":[{"size":5000,"Stream":[{"streamType":1,"codec":"h264"},{"streamType":2,"codec":"DTS"},{"streamType":2,"codec":"ac3"},{"streamType":2,"codec":"dts"}]}]},
	           {"container":"mp4","videoCodec":"hevc","audioCodec":"aac","width":1280,"height":720,"Part":[{"size":3000}]}],
	 "Genre":[{"tag":"Action"}],"Role":[{"tag":"Al Pacino"},{"tag":"Robert De Niro"}],
	 "Guid":[{"id":"imdb://tt0113277"},{"id":"tmdb://949"}]}`)
	want, _ := mapLibraryItem(&movie, "1", "1")

	page, err := p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: "1", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Next != "" || page.Total == nil || *page.Total != 1 {
		t.Fatalf("movie page = %+v", page)
	}
	if !reflect.DeepEqual(page.Items[0], want) {
		t.Fatalf("movie item\n got %+v\nwant %+v", page.Items[0], want)
	}
	if want.SizeBytes == nil || *want.SizeBytes != 8000 || len(want.AudioCodecs) != 2 || len(want.Actors) != 2 {
		t.Fatalf("fixture expectation changed: %+v", want)
	}

	// Show section: series first, then episodes, paged one at a time.
	ep := dto(t, `{"ratingKey":"22","type":"episode","title":"Pilot","year":2010,"addedAt":`+itoa(int(ts("2023-06-02 10:00:00")))+`,"duration":1800000,
	 "index":5,"parentIndex":1,"grandparentRatingKey":"20","grandparentTitle":"Show",
	 "Media":[{"container":"mp4","videoCodec":"h264","audioCodec":"aac","width":1280,"height":720,"Part":[{"size":700,"Stream":[]}]}]}`)
	wantEp, _ := mapLibraryItem(&ep, "4", "2")
	wantEp.AudioCodecs = []string{"aac"} // no stream rows: falls back to the media's audio codec, as the API path does

	var ids []string
	var got []providers.LibraryItem
	cursor := ""
	for i := 0; i < 5; i++ {
		pg, err := p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: "2", Cursor: cursor, Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 && (pg.Total == nil || *pg.Total != 2) {
			t.Fatalf("total = %v, want 2 (deleted episode excluded)", pg.Total)
		}
		for _, it := range pg.Items {
			ids = append(ids, it.ID)
			got = append(got, it)
		}
		if pg.Next == "" {
			break
		}
		cursor = pg.Next
	}
	if !reflect.DeepEqual(ids, []string{"20", "22"}) {
		t.Fatalf("ids = %v", ids)
	}
	if got[0].Type != providers.ItemSeries || !reflect.DeepEqual(got[1], wantEp) {
		t.Fatalf("episode\n got %+v\nwant %+v", got[1], wantEp)
	}
}

func TestLocalLibrariesRecentUsersDevices(t *testing.T) {
	p := localProvider(t, buildPlexDB(t, plexSchema))
	ctx := context.Background()

	libs, err := p.Libraries(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(libs) != 3 || libs[0].ID != "1" || libs[0].Kind != "movies" || *libs[0].ItemCount != 1 ||
		libs[1].Kind != "tvshows" || *libs[1].ItemCount != 1 || libs[2].Kind != "music" || *libs[2].ItemCount != 0 {
		t.Fatalf("libraries = %+v", libs)
	}

	recent, err := p.RecentlyAdded(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	movie := dto(t, `{"ratingKey":"10","type":"movie","title":"Heat","year":1995,"addedAt":`+itoa(int(ts("2023-05-01 10:00:00")))+`,"duration":170000,"librarySectionID":1,"thumb":"/x"}`)
	ep := dto(t, `{"ratingKey":"22","type":"episode","title":"Pilot","year":2010,"addedAt":`+itoa(int(ts("2023-06-02 10:00:00")))+`,"duration":1800000,"librarySectionID":2,
	 "index":5,"parentIndex":1,"grandparentRatingKey":"20","grandparentTitle":"Show"}`)
	want := []providers.MediaItem{mapItem(&ep), mapItem(&movie)} // newest first
	if !reflect.DeepEqual(recent, want) {
		t.Fatalf("recent\n got %+v\nwant %+v", recent, want)
	}

	users, err := p.Users(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 2 || users[0].ID != "1" || !users[0].IsAdmin || users[1].Name != "guest" ||
		!users[1].LastActivity.Equal(time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)) || !users[0].LastActivity.Equal(time.Unix(1700000000, 0)) {
		t.Fatalf("users = %+v", users)
	}

	devs, err := p.Devices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(devs) != 1 || devs[0].ID != "dev-a" || devs[0].Client != "Plex for Roku" || devs[0].AppVersion != "9.1" || devs[0].LastActivity.IsZero() {
		t.Fatalf("devices = %+v", devs)
	}
}

func TestLocalFallsBackToAPI(t *testing.T) {
	_, srv := newFakePlex(t)
	defer srv.Close()
	api := newTestProvider(t, srv, testToken)
	wantLibs, err := api.Libraries(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	for name, path := range map[string]string{
		"missing file":    filepath.Join(t.TempDir(), "nope.db"),
		"unknown schema":  buildPlexDB(t, `CREATE TABLE library_sections (id INTEGER PRIMARY KEY);`),
		"not a sqlite db": "",
	} {
		t.Run(name, func(t *testing.T) {
			p, err := New(providers.Config{BaseURL: srv.URL, Credential: providers.Credential{APIKey: testToken}, HTTP: srv.Client(), LocalDB: path})
			if err != nil {
				t.Fatal(err)
			}
			pp := p.(*Provider)
			defer pp.Close()
			got, err := pp.Libraries(context.Background())
			if err != nil {
				t.Fatalf("fallback failed: %v", err)
			}
			if !reflect.DeepEqual(got, wantLibs) {
				t.Fatalf("got %+v, want the API result %+v", got, wantLibs)
			}
			// Users have no API path: unsupported, not a crash.
			if _, err := pp.Users(context.Background()); providers.KindOf(err) != providers.ErrUnsupported {
				t.Fatalf("users err = %v", err)
			}
		})
	}
}

func TestLocalReopenIsRateLimited(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "later.db")
	p := localProvider(t, missing)
	now := time.Unix(1_700_000_000, 0)
	p.now = func() time.Time { return now }
	if _, err := p.localHandle(); err == nil {
		t.Fatal("expected failure for a missing file")
	}
	// The file appears, but a retry inside a minute is refused.
	buildAt(t, missing)
	now = now.Add(30 * time.Second)
	if _, err := p.localHandle(); err == nil {
		t.Fatal("retried within a minute")
	}
	now = now.Add(31 * time.Second)
	if _, err := p.localHandle(); err != nil {
		t.Fatalf("reopen after a minute: %v", err)
	}
}

func buildAt(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE x (id INTEGER)`); err != nil {
		t.Fatal(err)
	}
}

func TestLocalLibraryItemsChangedSince(t *testing.T) {
	schema := plexSchema + `
ALTER TABLE metadata_items ADD COLUMN updated_at dt_datetime;
UPDATE metadata_items SET updated_at = 1700000100 WHERE id = 20;
UPDATE metadata_items SET updated_at = '2023-11-14 22:13:20' WHERE id = 22; -- 1700000000 (text form)
`
	p := localProvider(t, buildPlexDB(t, schema))
	ctx := context.Background()
	list := func(lib string, since int64) providers.LibraryItemsPage {
		t.Helper()
		var pg, all providers.LibraryItemsPage
		cursor := ""
		for i := 0; i < 5; i++ {
			var err error
			pg, err = p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: lib, Cursor: cursor, Limit: 1, ChangedSince: time.Unix(since, 0)})
			if err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				all.Total = pg.Total
			}
			all.Items = append(all.Items, pg.Items...)
			if pg.Next == "" {
				break
			}
			cursor = pg.Next
		}
		return all
	}
	ids := func(pg providers.LibraryItemsPage) []string {
		out := []string{}
		for _, it := range pg.Items {
			out = append(out, it.ID)
		}
		return out
	}
	// Movie 10 has no updated_at: always returned. Show 20 and episode 22 are
	// compared at second precision, inclusively.
	if got := list("1", 1900000000); !reflect.DeepEqual(ids(got), []string{"10"}) || *got.Total != 1 {
		t.Fatalf("movies: %v", ids(got))
	}
	if got := list("2", 1700000100); !reflect.DeepEqual(ids(got), []string{"20"}) || *got.Total != 1 {
		t.Fatalf("tv at 1700000100: %v", ids(got))
	}
	if got := list("2", 1700000000); !reflect.DeepEqual(ids(got), []string{"20", "22"}) {
		t.Fatalf("tv at 1700000000: %v", ids(got))
	}
	if got := list("2", 1700000101); len(got.Items) != 0 {
		t.Fatalf("tv after: %v", ids(got))
	}
}

func TestLocalChangedSinceWithoutColumnUsesAPI(t *testing.T) {
	f, srv := newFakePlex(t)
	t.Cleanup(srv.Close)
	f.routes["/library/sections/all"] = func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(fixture(t, "sections.synthesized.json"))
	}
	var got url.Values
	f.routes["/library/sections/1/all"] = func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query()
		_, _ = w.Write(fixture(t, "library_movies.synthesized.json"))
	}
	pr, err := New(providers.Config{BaseURL: srv.URL, Credential: providers.Credential{APIKey: testToken}, HTTP: srv.Client(),
		LocalDB: buildPlexDB(t, plexSchema)}) // no updated_at column
	if err != nil {
		t.Fatal(err)
	}
	p := pr.(*Provider)
	t.Cleanup(func() { p.Close() })
	if _, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "1", ChangedSince: time.Unix(1700000000, 0)}); err != nil {
		t.Fatal(err)
	}
	if got.Get("updatedAt>>") != "1699999999" {
		t.Fatalf("API fallback query: %v", got)
	}
}
