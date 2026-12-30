package silo

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/localdb"
)

// Nothing here talks to a real Silo database: a tiny database/sql driver
// answers each statement from canned rows, so the SQL text, row scanning,
// mapping, cursor and fallback code all run, but the SQL itself is not
// executed by PostgreSQL.

type fakeReply struct {
	cols []string
	rows [][]driver.Value
	err  error
}

type fakePG struct {
	mu      sync.Mutex
	handler func(q string, args []driver.NamedValue) fakeReply
	opens   int
	log     []string
	args    [][]driver.NamedValue
}

func (f *fakePG) connector() driver.Connector { return fakeConnector{f} }

type fakeConnector struct{ f *fakePG }

func (c fakeConnector) Connect(context.Context) (driver.Conn, error) { return &fakeConn{c.f}, nil }
func (c fakeConnector) Driver() driver.Driver                        { return nil }

type fakeConn struct{ f *fakePG }

func (c *fakeConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("prepare not used") }
func (c *fakeConn) Close() error                        { return nil }
func (c *fakeConn) Begin() (driver.Tx, error)           { return nil, errors.New("no transactions") }
func (c *fakeConn) CheckNamedValue(nv *driver.NamedValue) error {
	if _, ok := nv.Value.([]string); ok {
		return nil
	}
	v, err := driver.DefaultParameterConverter.ConvertValue(nv.Value)
	nv.Value = v
	return err
}
func (c *fakeConn) QueryContext(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	c.f.mu.Lock()
	c.f.log = append(c.f.log, q)
	c.f.args = append(c.f.args, args)
	h := c.f.handler
	c.f.mu.Unlock()
	r := h(q, args)
	if r.err != nil {
		return nil, r.err
	}
	return &fakeRows{r.cols, r.rows, 0}, nil
}

type fakeRows struct {
	cols []string
	rows [][]driver.Value
	i    int
}

func (r *fakeRows) Columns() []string { return r.cols }
func (r *fakeRows) Close() error      { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if r.i >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.i])
	r.i++
	return nil
}

var testNow = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

// schemaReply answers the information_schema probes with every column the
// adapter requires, or without the one named in missing ("table.column").
func schemaReply(q string, args []driver.NamedValue, missing string) (fakeReply, bool) {
	switch {
	case strings.Contains(q, "information_schema.tables"):
		return fakeReply{cols: []string{"count"}, rows: [][]driver.Value{{int64(1)}}}, true
	case strings.Contains(q, "information_schema.columns"):
		table := args[1].Value.(string)
		var out [][]driver.Value
		seen := map[string]bool{}
		for _, schema := range [][]pgTable{itemsSchema, itemsSinceSchema, libraryListSchema, usersSchema, historySchema} {
			for _, t := range schema {
				if t.name != table {
					continue
				}
				for _, c := range t.cols {
					if !seen[c] && table+"."+c != missing {
						seen[c] = true
						out = append(out, []driver.Value{c})
					}
				}
			}
		}
		return fakeReply{cols: []string{"c"}, rows: out}, true
	}
	return fakeReply{}, false
}

// localProvider returns a provider whose local database is the fake.
func localProvider(t *testing.T, f *fakePG, api *Provider) *Provider {
	t.Helper()
	now := testNow
	api.local = &localState{
		log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		dsn: "postgres://user:secret@db.invalid/silo",
		open: func(string) (*sql.DB, error) {
			f.mu.Lock()
			f.opens++
			f.mu.Unlock()
			return sql.OpenDB(f.connector()), nil
		},
		now: func() time.Time { return now },
	}
	t.Cleanup(func() { _ = api.local.close() })
	return api
}

func TestLocalDBOnlyForPostgresURLs(t *testing.T) {
	for _, v := range []string{"", "/data/silo.db", `C:\silo\library.db`} {
		if newLocalState(v) != nil {
			t.Fatalf("%q must not enable local reads", v)
		}
	}
	if newLocalState("postgres://u:p@h:5432/silo") == nil || newLocalState("postgresql://u@h/silo") == nil {
		t.Fatal("postgres URLs must enable local reads")
	}
}

// ---------------------------------------------------------------- items

var (
	t0 = time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)
	// A 4K Dolby Vision movie with two files, an episode, and a series.
	dvTracks = `[{"codec":"hevc","dv_profile":8,"video_range_type":"DOVIWithHDR10"}]`
	audio    = `[{"codec":"eac3","channels":6,"default":false},{"codec":"truehd","channels":8,"default":true}]`
)

func itemsHandler(missing string, onPage func(args []driver.NamedValue) [][]driver.Value) func(string, []driver.NamedValue) fakeReply {
	return func(q string, args []driver.NamedValue) fakeReply {
		if r, ok := schemaReply(q, args, missing); ok {
			return r
		}
		switch {
		case strings.Contains(q, "UNION ALL"):
			return fakeReply{cols: make([]string, 14), rows: onPage(args)}
		case strings.Contains(q, "FROM media_files mf"):
			return fakeReply{cols: make([]string, 11), rows: [][]driver.Value{
				{"movie-tmdb-949", int64(1), "2160p", "hevc", "truehd", true, "mkv", int64(41000), int64(30064771072), dvTracks, audio},
				{"movie-tmdb-949", int64(1), "1080p", "h264", "aac", false, "mp4", int64(8000), int64(5368709120), nil, nil},
				{"ep-1", int64(2), "1080p", "av1", "opus", false, "mkv", int64(5000), int64(1000), nil, nil},
			}}
		case strings.Contains(q, "FROM item_people"):
			return fakeReply{cols: make([]string, 2), rows: [][]driver.Value{
				{"movie-tmdb-949", "Sample Star"}, {"series-tvdb-1", "Series Lead"}, {"movie-tmdb-949", "Sample Support"},
			}}
		}
		return fakeReply{err: errors.New("unexpected statement: " + q)}
	}
}

func catalogRows() [][]driver.Value {
	return [][]driver.Value{
		{"movie-tmdb-949", "movie", "Heat", int64(1995), "tt0113277", "949", "", "", "", nil, nil, `["Crime","Drama","Crime"]`, t0, `[1,3]`},
		{"series-tvdb-1", "series", "Show", int64(2020), "", "", "1", "", "", nil, nil, nil, t0, `[2]`},
		{"ep-1", "episode", "Pilot", int64(2020), "", "", "55", "series-tvdb-1", "Show", int64(1), int64(1), nil, t0.Add(time.Hour), `[2]`},
	}
}

// apiShape is the AdminCatalogItem JSON the same three rows would have.
func apiShape() []catalogFullItem {
	y95, y20 := 1995, 2020
	s1, e1 := 1, 1
	return []catalogFullItem{
		{catalogItem: catalogItem{ContentID: "movie-tmdb-949", Type: "movie", Title: "Heat", Year: &y95, AddedAt: t0, LibraryIDs: []string{"1", "3"}},
			Genres: []string{"Crime", "Drama", "Crime"}, Cast: []castCredit{{"Sample Star"}, {"Sample Support"}},
			IMDbID: "tt0113277", TMDbID: "949",
			Versions: []catalogVersion{
				{LibraryID: "1", Container: "mkv", CodecVideo: "hevc", CodecAudio: "truehd", Resolution: "2160p", DynamicRange: "dolby_vision", BitrateKbps: 41000, FileSize: 30064771072},
				{LibraryID: "1", Container: "mp4", CodecVideo: "h264", CodecAudio: "aac", Resolution: "1080p", BitrateKbps: 8000, FileSize: 5368709120},
			}},
		{catalogItem: catalogItem{ContentID: "series-tvdb-1", Type: "series", Title: "Show", Year: &y20, AddedAt: t0, LibraryIDs: []string{"2"}},
			Cast: []castCredit{{"Series Lead"}}, TVDbID: "1"},
		{catalogItem: catalogItem{ContentID: "ep-1", Type: "episode", Title: "Pilot", Year: &y20, AddedAt: t0.Add(time.Hour), LibraryIDs: []string{"2"},
			SeriesTitle: "Show", SeasonNumber: &s1, EpisodeNumber: &e1},
			SeriesID: "series-tvdb-1", TVDbID: "55",
			Versions: []catalogVersion{{LibraryID: "2", Container: "mkv", CodecVideo: "av1", CodecAudio: "opus", Resolution: "1080p", BitrateKbps: 5000, FileSize: 1000}}},
	}
}

func TestLocalLibraryItemsMatchAPIMapping(t *testing.T) {
	_, srv := newFakeSilo(t)
	f := &fakePG{handler: itemsHandler("", func([]driver.NamedValue) [][]driver.Value { return catalogRows() })}
	p := localProvider(t, f, newTestProvider(t, srv, testKey))
	p.local.pause = 0

	page, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if page.Next != "" {
		t.Fatalf("next = %q on a short page", page.Next)
	}
	api := apiShape()
	if len(page.Items) != len(api) {
		t.Fatalf("items = %d", len(page.Items))
	}
	for i := range api {
		want, ok := mapCatalogItem(&api[i], "")
		if !ok || !reflect.DeepEqual(page.Items[i], want) {
			t.Fatalf("item %d:\n local %+v\n   api %+v", i, page.Items[i], want)
		}
	}
	m := page.Items[0]
	if m.ID != "movie-tmdb-949" || m.LibraryID != "1" || m.HDR != "DOVI" || m.Height != 2160 || m.Bitrate != 41_000_000 ||
		m.SizeBytes == nil || *m.SizeBytes != 30064771072+5368709120 || !slices.Equal(m.Genres, []string{"Crime", "Drama"}) {
		t.Fatalf("movie = %+v", m)
	}
	// Every query is read-only keyset paging with bind parameters.
	for _, q := range f.log {
		u := strings.ToUpper(q)
		if strings.Contains(u, "OFFSET") || strings.Contains(u, "INSERT") || strings.Contains(u, "UPDATE ") || strings.Contains(u, "DELETE") {
			t.Fatalf("unexpected statement: %s", q)
		}
	}
	pageSQL := catalogPageSQL(false, false)
	if !strings.Contains(pageSQL, `ORDER BY content_id COLLATE "C" LIMIT $2`) || !strings.Contains(pageSQL, "content_id > $1") || strings.Contains(strings.ToUpper(pageSQL), "OFFSET") {
		t.Fatal("page query is not keyset on content_id")
	}
	if !strings.Contains(catalogPageSQL(true, false), "sel.media_folder_id = $3") {
		t.Fatal("library filter missing")
	}
}

func TestLocalLibraryItemsCursorAndLimit(t *testing.T) {
	_, srv := newFakeSilo(t)
	var seen [][]driver.NamedValue
	f := &fakePG{}
	f.handler = itemsHandler("", func(args []driver.NamedValue) [][]driver.Value {
		seen = append(seen, args)
		return catalogRows() // three rows
	})
	p := localProvider(t, f, newTestProvider(t, srv, testKey))
	page, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "2", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 || page.Next == "" {
		t.Fatalf("items %d next %q", len(page.Items), page.Next)
	}
	if page.Items[0].LibraryID != "2" {
		t.Fatalf("request library must be used: %+v", page.Items[0])
	}
	if a := seen[0]; a[0].Value != "" || a[1].Value != int64(3) || a[2].Value != int64(2) {
		t.Fatalf("args = %v (want after \"\", limit+1 3, library 2)", a)
	}
	after, local, err := decodeLocalCursor(page.Next)
	if err != nil || !local || after != "series-tvdb-1" {
		t.Fatalf("cursor %q -> %q %v %v", page.Next, after, local, err)
	}
	if _, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "2", Cursor: page.Next, Limit: 2}); err != nil {
		t.Fatal(err)
	}
	if a := seen[1]; a[0].Value != "series-tvdb-1" {
		t.Fatalf("second page after = %v", a[0].Value)
	}
	// The limit is capped.
	if _, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{Limit: 100000}); err != nil {
		t.Fatal(err)
	}
	if a := seen[2]; a[1].Value != int64(pageLimit+1) {
		t.Fatalf("oversized limit used %v", a[1].Value)
	}
	// An API cursor is never read as a local one.
	if _, local, _ := decodeLocalCursor("v=1&p=1&c=abc"); local {
		t.Fatal("API cursor taken for a local one")
	}
}

func apiItemsProvider(t *testing.T) (*Provider, *fakeSilo) {
	f, srv := newFakeSilo(t)
	f.json("/api/v2/admin/catalog/items", fixture(t, "admin_catalog_items.synthesized.json"))
	f.json("/api/v2/admin/catalog/capabilities", []byte(`{"allowed":true,"item_listing":true,"item_metadata":true}`))
	return newTestProvider(t, srv, testKey), f
}

func TestLocalLibraryItemsFallBackToAPI(t *testing.T) {
	ctx := context.Background()
	for name, h := range map[string]func(string, []driver.NamedValue) fakeReply{
		"query error": func(q string, a []driver.NamedValue) fakeReply {
			if r, ok := schemaReply(q, a, ""); ok {
				return r
			}
			return fakeReply{err: errors.New("connection reset")}
		},
		"schema differs": itemsHandler("media_files.hdr", nil),
		"bad json": func(q string, a []driver.NamedValue) fakeReply {
			if r, ok := schemaReply(q, a, ""); ok {
				return r
			}
			return fakeReply{cols: make([]string, 14), rows: [][]driver.Value{{"m", "movie", "T", int64(1), "", "", "", "", "", nil, nil, "{not json", t0, "[1]"}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			api, _ := apiItemsProvider(t)
			p := localProvider(t, &fakePG{handler: h}, api)
			page, err := p.LibraryItems(ctx, providers.LibraryItemsRequest{Limit: 50})
			if err != nil {
				t.Fatal(err)
			}
			if len(page.Items) != 3 || page.Items[0].ID == "" || strings.Contains(page.Next, "src=pg") {
				t.Fatalf("API path not used: %+v next %q", page.Items, page.Next)
			}
		})
	}
}

func TestLocalCursorFailureIsReportedNotMixedWithAPI(t *testing.T) {
	api, _ := apiItemsProvider(t)
	f := &fakePG{handler: func(q string, a []driver.NamedValue) fakeReply {
		if r, ok := schemaReply(q, a, ""); ok {
			return r
		}
		return fakeReply{err: errors.New("boom")}
	}}
	p := localProvider(t, f, api)
	_, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{Cursor: encodeLocalCursor("m-1"), Limit: 10})
	if err == nil || !strings.Contains(err.Error(), "restart") {
		t.Fatalf("err = %v", err)
	}
}

func TestLocalReopensAtMostOncePerMinute(t *testing.T) {
	api, _ := apiItemsProvider(t)
	f := &fakePG{handler: func(q string, a []driver.NamedValue) fakeReply {
		return fakeReply{err: errors.New("down")}
	}}
	p := localProvider(t, f, api)
	clock := testNow
	p.local.now = func() time.Time { return clock }
	req := providers.LibraryItemsRequest{Limit: 50}
	for range 3 {
		if _, err := p.LibraryItems(context.Background(), req); err != nil {
			t.Fatal(err)
		}
	}
	if f.opens != 1 {
		t.Fatalf("opened %d times within the back-off", f.opens)
	}
	clock = clock.Add(2 * time.Minute)
	if _, err := p.LibraryItems(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if f.opens != 2 {
		t.Fatalf("opened %d times after the back-off", f.opens)
	}
}

func TestSchemaProbeRunsOncePerHandle(t *testing.T) {
	api, _ := apiItemsProvider(t)
	f := &fakePG{handler: itemsHandler("", func([]driver.NamedValue) [][]driver.Value { return nil })}
	p := localProvider(t, f, api)
	for range 3 {
		if _, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{Limit: 5}); err != nil {
			t.Fatal(err)
		}
	}
	probes := 0
	for _, q := range f.log {
		if strings.Contains(q, "information_schema.tables") {
			probes++
		}
	}
	if probes != len(itemsSchema) {
		t.Fatalf("table probes = %d, want one per table (%d)", probes, len(itemsSchema))
	}
}

func TestThrottleBetweenLocalQueries(t *testing.T) {
	api, _ := apiItemsProvider(t)
	f := &fakePG{handler: itemsHandler("", func([]driver.NamedValue) [][]driver.Value { return catalogRows() })}
	p := localProvider(t, f, api)
	p.local.pause = 20 * time.Millisecond
	p.local.now = time.Now
	start := time.Now()
	if _, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{Limit: 10}); err != nil {
		t.Fatal(err)
	}
	// page, files and credits are three statements: at least two pauses.
	if d := time.Since(start); d < 35*time.Millisecond {
		t.Fatalf("scan took %v, throttle not applied", d)
	}
}

func TestVersionMapping(t *testing.T) {
	cases := []struct {
		name string
		f    fileRow
		want catalogVersion
	}{
		{"tracks win over columns", fileRow{Folder: 3, CodecVideo: "x", CodecAudio: "aac", VideoTracks: []byte(`[{"codec":"av1","video_range":"SDR"}]`), AudioTracks: []byte(audio)},
			catalogVersion{LibraryID: "3", CodecVideo: "av1", CodecAudio: "truehd", DynamicRange: "sdr"}},
		{"hdr flag without tracks", fileRow{Folder: 1, CodecVideo: "hevc", CodecAudio: "ac3", HDR: true}, catalogVersion{LibraryID: "1", CodecVideo: "hevc", CodecAudio: "ac3", DynamicRange: "hdr_unknown"}},
		{"hdr10 plus", fileRow{VideoTracks: []byte(`[{"video_range_type":"HDR10Plus"}]`)}, catalogVersion{LibraryID: "0", DynamicRange: "hdr10_plus"}},
		{"hlg", fileRow{VideoTracks: []byte(`[{"color_transfer":"arib-std-b67"}]`)}, catalogVersion{LibraryID: "0", DynamicRange: "hlg"}},
		{"pq is hdr10", fileRow{VideoTracks: []byte(`[{"color_transfer":"smpte2084"}]`)}, catalogVersion{LibraryID: "0", DynamicRange: "hdr10"}},
		{"unknown codec track skipped", fileRow{AudioTracks: []byte(`[{"codec":"unknown","default":true},{"codec":"aac"}]`)}, catalogVersion{LibraryID: "0", CodecAudio: "aac"}},
	}
	for _, c := range cases {
		got, err := versionOf(c.f)
		if err != nil || got != c.want {
			t.Errorf("%s: got %+v err %v want %+v", c.name, got, err, c.want)
		}
	}
	if _, err := versionOf(fileRow{VideoTracks: []byte("{")}); err == nil {
		t.Error("malformed track json must be an error")
	}
}

func TestLocalRecentlyAdded(t *testing.T) {
	api, _ := apiItemsProvider(t)
	var windows []time.Time
	f := &fakePG{handler: func(q string, a []driver.NamedValue) fakeReply {
		if r, ok := schemaReply(q, a, ""); ok {
			return r
		}
		windows = append(windows, a[0].Value.(time.Time))
		return fakeReply{cols: make([]string, 14), rows: [][]driver.Value{catalogRows()[2], catalogRows()[0]}}
	}}
	p := localProvider(t, f, api)
	p.now = func() time.Time { return testNow }
	got, err := p.RecentlyAdded(context.Background(), 5)
	if err != nil {
		t.Fatal(err)
	}
	api2 := apiShape()
	want := []providers.MediaItem{mediaItemOf(api2[2].catalogItem), mediaItemOf(api2[0].catalogItem)}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	// Two rows are fewer than five, so the wider window is read as well.
	if len(windows) != 2 || !windows[0].Equal(testNow.Add(-30*24*time.Hour)) || !windows[1].Equal(testNow.Add(-365*24*time.Hour)) {
		t.Fatalf("windows = %v", windows)
	}
	if !strings.Contains(recentSQL(), "ORDER BY m.added_at DESC") || strings.Contains(strings.ToUpper(recentSQL()), "OFFSET") {
		t.Fatal("recent query shape")
	}
}

// ---------------------------------------------------------------- users, libraries

func TestLocalUsersMatchAPIMapping(t *testing.T) {
	api, _ := apiItemsProvider(t)
	last := time.Date(2026, 12, 1, 10, 0, 0, 0, time.FixedZone("x", 3600))
	f := &fakePG{handler: func(q string, a []driver.NamedValue) fakeReply {
		if r, ok := schemaReply(q, a, ""); ok {
			return r
		}
		return fakeReply{cols: make([]string, 5), rows: [][]driver.Value{
			{int64(1), "alice", "admin", true, last},
			{int64(7), "bob", "user", false, nil},
			{int64(9), "carol", "weird-role", true, nil},
		}}
	}}
	p := localProvider(t, f, api)
	got, err := p.Users(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	lu := last.UTC()
	want := []providers.User{
		userOf(adminUser{ID: "1", Username: "alice", Role: "admin", Enabled: true, LastActiveAt: &lu}),
		userOf(adminUser{ID: "7", Username: "bob", Role: "user"}),
		userOf(adminUser{ID: "9", Username: "carol", Role: "user", Enabled: true}),
	}
	if !reflect.DeepEqual(got, want) || !got[0].IsAdmin || !got[1].IsDisabled || got[2].IsAdmin {
		t.Fatalf("got %+v", got)
	}
}

func TestLocalLibrariesCounts(t *testing.T) {
	api, _ := apiItemsProvider(t)
	f := &fakePG{handler: func(q string, a []driver.NamedValue) fakeReply {
		if r, ok := schemaReply(q, a, ""); ok {
			return r
		}
		switch {
		case strings.Contains(q, "FROM media_folders"):
			return fakeReply{cols: make([]string, 4), rows: [][]driver.Value{
				{int64(1), "Movies", "movies", true}, {int64(2), "Shows", "series", true},
				{int64(3), "Music", "music", true}, {int64(4), "Old", "movies", false},
			}}
		case strings.Contains(q, "FROM media_item_libraries"):
			return fakeReply{cols: []string{"n"}, rows: [][]driver.Value{{int64(10 * a[0].Value.(int64))}}}
		case strings.Contains(q, "FROM episode_libraries"):
			return fakeReply{cols: []string{"n"}, rows: [][]driver.Value{{int64(5)}}}
		}
		return fakeReply{err: errors.New("unexpected " + q)}
	}}
	p := localProvider(t, f, api)
	got, err := p.Libraries(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	n15, n25 := int64(15), int64(25)
	want := []providers.Library{
		{ID: "1", Name: "Movies", Kind: "movies", ItemCount: &n15},
		{ID: "2", Name: "Shows", Kind: "tvshows", ItemCount: &n25},
		{ID: "3", Name: "Music", Kind: "music"},
		{ID: "4", Name: "Old", Kind: "movies"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	// Same id/name/kind the API path gives.
	for i, r := range []libraryRow{{1, "Movies", "movies", true}, {2, "Shows", "series", true}} {
		l := libraryOf(r)
		if got[i].ID != l.ID || got[i].Kind != libraryKind(l.Type) {
			t.Fatalf("library %d mapping differs", i)
		}
	}
}

// ---------------------------------------------------------------- history

func histRow(sessionID string, ended time.Time) []driver.Value {
	started := ended.Add(-time.Hour)
	return []driver.Value{
		sessionID, int64(7), "bob", "Kids", "ep-1", "Pilot", "episode", "transcode", // 1-8
		started, ended, float64(3000), float64(3600), true, // 9-13
		float64(2900), true, float64(60), // played, measured, paused
		"10.0.0.5", "dev-1", "Android", "Silo Android", "1.2", // 17-21
		"transcode", "direct", "stopped", // 22-24
		"Show", int64(1), int64(2), // 25-27
		"h264", "1080p", "aac", int64(2), "fmp4", int64(8000), "none", // 28-34
		`["bandwidth_limit","not_a_reason","video_codec_unsupported","bandwidth_limit"]`, // 35
		"hevc", "2160p", "eac3", int64(6), // 36-39
		int64(1), audio, // 40-41: track index 1 selects truehd/8
		"mkv", int64(41_000_000), true, "DOVIWithHDR10", int64(3), // 42-46: bitrate in bps, normalised
	}
}

func TestLocalHistoryMatchesAPIMapping(t *testing.T) {
	api, _ := apiItemsProvider(t)
	end1 := time.Date(2026, 12, 20, 22, 0, 0, 0, time.UTC)
	var calls [][]driver.NamedValue
	f := &fakePG{}
	f.handler = func(q string, a []driver.NamedValue) fakeReply {
		if r, ok := schemaReply(q, a, ""); ok {
			return r
		}
		calls = append(calls, a)
		return fakeReply{cols: make([]string, 46), rows: [][]driver.Value{histRow("s-1", end1)}}
	}
	p := localProvider(t, f, api)
	var got []providers.HistoricalPlay
	err := p.ImportHistory(context.Background(), providers.HistoryImportOptions{Since: end1.Add(-48 * time.Hour)}, func(h providers.HistoricalPlay) error {
		got = append(got, h)
		return nil
	})
	if err != nil || len(got) != 1 {
		t.Fatalf("err %v got %d", err, len(got))
	}
	// What the API would have returned for the same attempt.
	s, sn, en := "Show", 1, 2
	lib := "3"
	kids, ip := "Kids", "10.0.0.5"
	dev, plat, cn, cv := "dev-1", "Android", "Silo Android", "1.2"
	vd, ad, er := "transcode", "direct", "stopped"
	tvc, tres, tac, ocon, hw := "h264", "1080p", "aac", "fmp4", "none"
	svc, sres, sac, scon, srange := "hevc", "2160p", "truehd", "mkv", "DOVIWithHDR10"
	tach, sach := 2, 8
	tbr, sbr := int64(8000), int64(41_000)
	dur, played, paused, endpos := 3600.0, 2900.0, 60.0, 3000.0
	hdr, completed := true, true
	e := historyEntry{
		SessionID: "s-1", UserID: "7", Username: "bob", ProfileName: &kids, MediaItemID: "ep-1", MediaTitle: "Pilot", MediaType: "episode",
		SeriesTitle: &s, SeasonNumber: &sn, EpisodeNumber: &en, LibraryID: &lib,
		StartedAt: end1.Add(-time.Hour), EndedAt: &end1, Completed: &completed, EndPositionSeconds: &endpos, DurationSeconds: &dur,
		Measured: true, PlayedSeconds: &played, PausedSeconds: &paused, EndReason: &er,
		ClientName: &cn, ClientVersion: &cv, ClientIP: &ip, DeviceID: &dev, DevicePlatform: &plat, PlayMethod: "transcode",
		VideoDecision: &vd, AudioDecision: &ad, AdaptationReasons: []string{"video_codec_unsupported", "bandwidth_limit"},
		SourceVideoCodec: &svc, SourceResolution: &sres, SourceVideoRange: &srange, SourceContainer: &scon, SourceAudioCodec: &sac,
		SourceHDR: &hdr, SourceBitrateKbps: &sbr, SourceAudioCh: &sach,
		TargetVideoCodec: &tvc, TargetAudioCodec: &tac, TargetResolution: &tres, TargetAudioCh: &tach, TargetBitrateKbps: &tbr,
		TranscodeHWAccel: &hw, OutputContainer: &ocon,
	}
	// Reasons come back in Silo's vocabulary order, once each, known only.
	e.AdaptationReasons = []string{"video_codec_unsupported", "bandwidth_limit"}
	want, err := e.play()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got[0], want) {
		t.Fatalf("local:\n%+v\napi:\n%+v", got[0], want)
	}
	// since is bound, the first page is not keyed, and the limit is a bind.
	if calls[0][0].Value != int64(historyPageSize) || len(calls[0]) != 2 {
		t.Fatalf("args = %v", calls[0])
	}
	q := historyPageSQL(true, true)
	if !strings.Contains(q, "(h.ended_at, h.session_id) < ($3, $4)") || !strings.Contains(q, "h.started_at >= $2") ||
		!strings.Contains(q, "ORDER BY h.ended_at DESC, h.session_id DESC LIMIT $1") || strings.Contains(strings.ToUpper(q), "OFFSET") {
		t.Fatalf("history query: %s", q)
	}
	if strings.Contains(historyPageSQL(false, false), "WHERE") {
		t.Fatal("unfiltered history must have no WHERE")
	}
}

func TestLocalHistoryPagesByKeyAndThrottles(t *testing.T) {
	api, _ := apiItemsProvider(t)
	end := time.Date(2026, 12, 20, 22, 0, 0, 0, time.UTC)
	var pages int
	f := &fakePG{}
	f.handler = func(q string, a []driver.NamedValue) fakeReply {
		if r, ok := schemaReply(q, a, ""); ok {
			return r
		}
		pages++
		if pages == 1 {
			rows := make([][]driver.Value, historyPageSize)
			for i := range rows {
				rows[i] = histRow("s-"+string(rune('a'+i%26))+time.Duration(i).String(), end.Add(-time.Duration(i)*time.Minute))
			}
			return fakeReply{cols: make([]string, 46), rows: rows}
		}
		if len(a) != 3 || a[1].Value.(time.Time).IsZero() || a[2].Value == "" {
			t.Errorf("second page is not keyed: %v", a)
		}
		return fakeReply{cols: make([]string, 46), rows: [][]driver.Value{histRow("last", end.Add(-24*time.Hour))}}
	}
	p := localProvider(t, f, api)
	n := 0
	if err := p.ImportHistory(context.Background(), providers.HistoryImportOptions{}, func(providers.HistoricalPlay) error { n++; return nil }); err != nil {
		t.Fatal(err)
	}
	if n != historyPageSize+1 || pages != 2 {
		t.Fatalf("emitted %d in %d pages", n, pages)
	}
}

func TestLocalHistoryEmitErrorIsNotAFallback(t *testing.T) {
	api, srvf := apiItemsProvider(t)
	f := &fakePG{handler: func(q string, a []driver.NamedValue) fakeReply {
		if r, ok := schemaReply(q, a, ""); ok {
			return r
		}
		return fakeReply{cols: make([]string, 46), rows: [][]driver.Value{histRow("s-1", testNow)}}
	}}
	p := localProvider(t, f, api)
	stop := errors.New("stop")
	err := p.ImportHistory(context.Background(), providers.HistoryImportOptions{}, func(providers.HistoricalPlay) error { return stop })
	if !errors.Is(err, stop) {
		t.Fatalf("err = %v", err)
	}
	srvf.mu.Lock()
	for _, r := range srvf.requests {
		if r.URL.Path == "/api/v2/admin/playback-history" {
			t.Fatal("the API was called after the caller stopped the import")
		}
	}
	srvf.mu.Unlock()
	if f.opens != 1 || p.local.db == nil {
		t.Fatal("a stopped import must keep the database handle")
	}
}

func TestLocalHistoryFallsBackToAPI(t *testing.T) {
	api, srvf := apiItemsProvider(t)
	srvf.json("/api/v2/admin/playback-history", []byte(`{"items":[],"page":{"has_more":false}}`))
	f := &fakePG{handler: itemsHandler("admin_playback_history.measured", nil)}
	p := localProvider(t, f, api)
	if err := p.ImportHistory(context.Background(), providers.HistoryImportOptions{}, func(providers.HistoricalPlay) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if srvf.last("/api/v2/admin/playback-history") == nil {
		t.Fatal("API not used after a schema mismatch")
	}
}

func TestNormalizeReasons(t *testing.T) {
	got := normalizeReasons([]string{"subtitle_burn_in", "x", "buffering", "subtitle_burn_in"})
	if !slices.Equal(got, []string{"buffering", "subtitle_burn_in"}) {
		t.Fatalf("got %v", got)
	}
	if normalizeReasons(nil) != nil {
		t.Fatal("empty must stay nil")
	}
}

func TestDefaultAudioTrack(t *testing.T) {
	cases := []struct {
		tracks []audioTrack
		want   int
	}{
		{[]audioTrack{{Codec: "aac"}, {Codec: "ac3", Default: true}}, 1},
		{[]audioTrack{{Codec: "aac"}, {Codec: "ac3"}}, 0},
		{[]audioTrack{{Codec: "unknown", Default: true}, {Codec: "ac3"}}, 1},
		{[]audioTrack{{Codec: "", Default: true}, {Codec: "ac3"}}, 1},
		{[]audioTrack{{Default: false}, {Default: true}}, 1}, // none named: ordinary choice
		{[]audioTrack{{Codec: "unknown"}}, 0},
	}
	for i, c := range cases {
		if got := defaultAudioTrack(c.tracks); got != c.want {
			t.Errorf("case %d: got %d want %d", i, got, c.want)
		}
	}
}

func TestNoDSNInErrorsOrLogs(t *testing.T) {
	var buf strings.Builder
	l := newLocalState("postgres://user:hunter2@db.invalid:5432/silo")
	l.log = slog.New(slog.NewTextHandler(&buf, nil))
	l.open = func(string) (*sql.DB, error) { return nil, localdb.ErrUnavailable }
	_, err := localdb.Try(l.log, "silo-test",
		func() (int, error) {
			return 0, l.use(context.Background(), "items", itemsSchema, func(*sql.DB) error { return nil })
		},
		func() (int, error) { return 1, nil })
	if err != nil || strings.Contains(buf.String(), "hunter2") || strings.Contains(buf.String(), "db.invalid") {
		t.Fatalf("log leaked the URL: %s (err %v)", buf.String(), err)
	}
}

func TestLocalLibraryItemsChangedSince(t *testing.T) {
	ctx := context.Background()
	since := time.Date(2026, 12, 21, 10, 0, 0, 0, time.FixedZone("x", 3600))
	for _, lib := range []string{"", "3"} {
		api, _ := apiItemsProvider(t)
		var seen [][]driver.NamedValue
		var sqls []string
		f := &fakePG{}
		inner := itemsHandler("", func(args []driver.NamedValue) [][]driver.Value {
			seen = append(seen, args)
			return catalogRows()
		})
		f.handler = func(q string, a []driver.NamedValue) fakeReply {
			if strings.Contains(q, "UNION ALL") {
				sqls = append(sqls, q)
			}
			return inner(q, a)
		}
		p := localProvider(t, f, api)
		p.local.pause = 0
		if !p.SupportsChangedSince() {
			t.Fatal("SupportsChangedSince must be true with the local reader")
		}
		page, err := p.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: lib, Limit: 10, ChangedSince: since})
		if err != nil || len(page.Items) != 3 {
			t.Fatalf("lib %q: %+v %v", lib, page, err)
		}
		if len(seen) != 1 || len(sqls) != 1 {
			t.Fatalf("lib %q: %d page queries", lib, len(seen))
		}
		n := 3 // $1 after, $2 limit, then the library (when set), then the instant
		if lib != "" {
			n = 4
		}
		if len(seen[0]) != n {
			t.Fatalf("lib %q: %d args, want %d", lib, len(seen[0]), n)
		}
		got, ok := seen[0][n-1].Value.(time.Time)
		if !ok || !got.Equal(since) || got.Location() != time.UTC {
			t.Fatalf("lib %q: instant arg = %#v", lib, seen[0][n-1].Value)
		}
		// Changed-since starts with indexable candidate IDs, but keeps the
		// earliest enabled-library boundary in the final branch. That guards
		// against a later secondary-library membership widening this page.
		candidate := fmt.Sprintf("FROM media_items p WHERE p.updated_at >= $%d", n)
		if !strings.Contains(sqls[0], candidate) || !strings.Contains(sqls[0], "bool_or(item_changed)") ||
			strings.Count(sqls[0], fmt.Sprintf("m.added_at >= $%d", n)) != 2 || strings.Contains(sqls[0], fmt.Sprintf("$%d", n+1)) {
			t.Fatalf("lib %q: candidate/boundary filter missing from both branches:\n%s", lib, sqls[0])
		}
		if !strings.Contains(sqls[0], "SELECT mf.content_id AS changed_id") ||
			!strings.Contains(sqls[0], "mf.episode_id IS NULL") ||
			!strings.Contains(sqls[0], "SELECT mf.episode_id AS changed_id") {
			t.Fatalf("lib %q: file candidate ownership missing", lib)
		}
		if lib != "" && strings.Count(sqls[0], "l.media_folder_id = $3") < 4 {
			t.Fatalf("lib %q: library scope missing from candidates/final branches:\n%s", lib, sqls[0])
		}
	}
	// Without the filter nothing changes.
	if strings.Contains(catalogPageSQL(false, false), "updated_at") || strings.Contains(catalogPageSQL(true, false), "updated_at") {
		t.Fatal("unfiltered page query must not mention updated_at")
	}
}

// TestCatalogPageChangedSinceFixture runs the generated PostgreSQL against a
// self-contained fixture when an opt-in PostgreSQL DSN is available. The CTEs
// shadow Silo's tables, so this never reads or writes the connected database.
func TestCatalogPageChangedSinceFixture(t *testing.T) {
	dsn := os.Getenv("WAYWATCH_SILO_TEST_DSN")
	if dsn == "" {
		t.Skip("set WAYWATCH_SILO_TEST_DSN to run PostgreSQL changed-since fixture")
	}
	db, err := localdb.OpenPostgres(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	assertCatalogPageChangedSinceFixture(t, db)
}

func assertCatalogPageChangedSinceFixture(t *testing.T, db *sql.DB) {
	t.Helper()
	boundary := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	fixture := `WITH
		media_items(content_id, type, title, year, imdb_id, tmdb_id, tvdb_id, genres, updated_at) AS (VALUES
			('movie-parent', 'movie', 'Parent changed', 2026, NULL::text, NULL::text, NULL::text, ARRAY['Drama']::text[], TIMESTAMPTZ '2026-12-20 12:00:00+00'),
			('movie-file', 'movie', 'File changed', 2025, NULL::text, NULL::text, NULL::text, ARRAY[]::text[], TIMESTAMPTZ '2026-12-19 12:00:00+00'),
			('movie-secondary', 'movie', 'Secondary membership', 2024, NULL::text, NULL::text, NULL::text, ARRAY[]::text[], TIMESTAMPTZ '2026-12-19 12:00:00+00'),
			('movie-disabled', 'movie', 'Disabled library', 2024, NULL::text, NULL::text, NULL::text, ARRAY[]::text[], TIMESTAMPTZ '2026-12-19 12:00:00+00'),
			('series-fixture', 'series', 'Fixture series', 2026, NULL::text, NULL::text, NULL::text, ARRAY[]::text[], TIMESTAMPTZ '2026-12-19 12:00:00+00')
		),
		episodes(content_id, title, air_date, imdb_id, tmdb_id, tvdb_id, series_id, season_number, episode_number, updated_at) AS (VALUES
			('episode-parent', 'Episode parent changed', DATE '2026-01-01', NULL::text, NULL::text, NULL::text, 'series-fixture', 1, 1, TIMESTAMPTZ '2026-12-20 12:00:00+00'),
			('episode-file', 'Episode file changed', DATE '2026-01-02', NULL::text, NULL::text, NULL::text, 'series-fixture', 1, 2, TIMESTAMPTZ '2026-12-19 12:00:00+00'),
			('episode-unrelated-file', 'Wrong owner', DATE '2026-01-03', NULL::text, NULL::text, NULL::text, 'series-fixture', 1, 3, TIMESTAMPTZ '2026-12-19 12:00:00+00')
		),
		media_folders(id, enabled) AS (VALUES (1, TRUE), (2, TRUE), (3, FALSE)),
		media_item_libraries(content_id, media_folder_id, first_seen_at) AS (VALUES
			('movie-parent', 1, TIMESTAMPTZ '2026-12-19 12:00:00+00'), ('movie-file', 1, TIMESTAMPTZ '2026-12-19 12:00:00+00'),
			('movie-secondary', 1, TIMESTAMPTZ '2026-12-19 12:00:00+00'), ('movie-secondary', 2, TIMESTAMPTZ '2026-12-20 12:00:00+00'),
			('movie-disabled', 3, TIMESTAMPTZ '2026-12-20 12:00:00+00'), ('series-fixture', 1, TIMESTAMPTZ '2026-12-19 12:00:00+00')
		),
		episode_libraries(episode_id, media_folder_id, first_seen_at) AS (VALUES
			('episode-parent', 1, TIMESTAMPTZ '2026-12-19 12:00:00+00'), ('episode-file', 1, TIMESTAMPTZ '2026-12-19 12:00:00+00'), ('episode-unrelated-file', 1, TIMESTAMPTZ '2026-12-19 12:00:00+00')
		),
		media_files(content_id, episode_id, updated_at, missing_since, extra_id) AS (VALUES
			('movie-file', NULL::text, TIMESTAMPTZ '2026-12-20 12:00:00+00', NULL::timestamptz, NULL::text),
			('movie-secondary', 'episode-unrelated-file', TIMESTAMPTZ '2026-12-20 12:00:00+00', NULL::timestamptz, NULL::text),
			(NULL::text, 'episode-file', TIMESTAMPTZ '2026-12-20 12:00:00+00', NULL::timestamptz, NULL::text)
		)`
	rows, err := db.QueryContext(context.Background(), fixture+catalogPageSQL(false, true), "", 100, boundary)
	if err != nil {
		t.Fatal(err)
	}
	gotRows, err := scanCatRows(rows)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(gotRows))
	for i := range gotRows {
		got[i] = gotRows[i].ContentID
	}
	want := []string{"episode-file", "episode-parent", "episode-unrelated-file", "movie-file", "movie-parent"}
	if !slices.Equal(got, want) {
		t.Fatalf("changed IDs = %v, want %v", got, want)
	}

	rows, err = db.QueryContext(context.Background(), fixture+catalogPageSQL(true, true), "", 100, 1, boundary)
	if err != nil {
		t.Fatal(err)
	}
	gotRows, err = scanCatRows(rows)
	if err != nil {
		t.Fatal(err)
	}
	got = got[:0]
	for i := range gotRows {
		got = append(got, gotRows[i].ContentID)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("scoped changed IDs = %v, want %v", got, want)
	}
}

func TestChangedSinceSupportAndFallback(t *testing.T) {
	api, _ := apiItemsProvider(t)
	if api.SupportsChangedSince() {
		t.Fatal("the API path has no changed-since filter: SupportsChangedSince must be false without the local reader")
	}
	// A database without updated_at: the listing falls back to the API, which
	// returns everything (a superset of the changes).
	p := localProvider(t, &fakePG{handler: itemsHandler("media_items.updated_at", nil)}, api)
	page, err := p.LibraryItems(context.Background(), providers.LibraryItemsRequest{Limit: 50, ChangedSince: testNow})
	if err != nil || len(page.Items) != 3 || strings.Contains(page.Next, "src=pg") {
		t.Fatalf("%+v %v", page, err)
	}
}

func TestLocalDBDiagnosticsReportsPerFeatureReadiness(t *testing.T) {
	for _, tc := range []struct {
		name    string
		missing string
		want    string
	}{
		{"ready", "", "local"},
		{"sparse schema", "media_files.codec_video", "fallback"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakePG{handler: func(q string, args []driver.NamedValue) fakeReply {
				if r, ok := schemaReply(q, args, tc.missing); ok {
					return r
				}
				return fakeReply{err: errors.New("unexpected diagnostic statement")}
			}}
			db := sql.OpenDB(f.connector())
			defer db.Close()
			features := localDBDiagnostics(context.Background(), "", db)
			for _, feature := range features {
				if feature.Name == "library inventory" {
					if feature.State != tc.want {
						t.Fatalf("inventory = %+v", feature)
					}
					if feature.State == "fallback" && feature.Message != "Required local schema is unavailable; this feature will use the API." {
						t.Fatalf("unsafe fallback message: %q", feature.Message)
					}
					return
				}
			}
			t.Fatal("missing inventory diagnostic")
		})
	}
}
