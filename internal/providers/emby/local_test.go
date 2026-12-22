package emby

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func makePRDB(t *testing.T, dir, schema string, inserts ...string) string {
	t.Helper()
	path := filepath.Join(dir, prDBName)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range append([]string{schema}, inserts...) {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestLocalDBDiagnosticsUsesPlaybackReportingSibling(t *testing.T) {
	dir := t.TempDir()
	makePRDB(t, dir, prSchema)
	main, err := sql.Open("sqlite", filepath.Join(dir, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer main.Close()
	features := localDBDiagnostics(context.Background(), filepath.Join(dir, "library.db"), main)
	if features[0].Name != "history imports" || features[0].State != "local" {
		t.Fatalf("history diagnostic = %+v", features[0])
	}
	if features[1].State != "fallback" || features[len(features)-1].State != "api" {
		t.Fatalf("unexpected diagnostics: %+v", features)
	}

	if err := os.Remove(filepath.Join(dir, prDBName)); err != nil {
		t.Fatal(err)
	}
	features = localDBDiagnostics(context.Background(), filepath.Join(dir, "library.db"), main)
	if features[0].State != "fallback" || features[0].Message != "Playback Reporting schema is unavailable; history imports will use the API." {
		t.Fatalf("missing plugin diagnostic = %+v", features[0])
	}
}

func TestLocalDBDiagnosticsReportsValidatedCatalog(t *testing.T) {
	dir := t.TempDir()
	makePRDB(t, dir, prSchema)
	library, err := sql.Open("sqlite", filepath.Join(dir, embyLibraryDB))
	if err != nil {
		t.Fatal(err)
	}
	defer library.Close()
	if _, err := library.Exec(localCatalogSchema); err != nil {
		t.Fatal(err)
	}

	features := localDBDiagnostics(context.Background(), filepath.Join(dir, embyLibraryDB), library)
	if features[1].Name != "library inventory" || features[1].State != "local" || features[1].Message != "Movie/TV inventory schema is ready; Emby version compatibility is checked when reading." {
		t.Fatalf("catalog diagnostic = %+v", features[1])
	}
	if features[2].Name != "library configuration" || features[2].State != "api" {
		t.Fatalf("configuration diagnostic = %+v", features[2])
	}
}

const prSchema = `CREATE TABLE PlaybackActivity (DateCreated DATETIME NOT NULL, UserId TEXT, ItemId TEXT, ItemType TEXT, ItemName TEXT,
 PlaybackMethod TEXT, ClientName TEXT, DeviceName TEXT, PlayDuration INT, PauseDuration INT, RemoteAddress TEXT, TranscodeReasons TEXT)`

var prRows = []string{
	`INSERT INTO PlaybackActivity VALUES ('2025-01-02 20:15:01.1234567','u1','101','Movie','Example Movie','Transcode (v:h264 a:direct)','Web','Chrome',6120,420,'198.51.100.42','ContainerNotSupported AudioCodecNotSupported')`,
	`INSERT INTO PlaybackActivity VALUES ('2025-01-03 21:00:00','u1','202','Episode','Example Show - s01e10 - Pilot','DirectPlay','TV','Living Room',1500,0,'10.0.0.5','')`,
}

func collect(t *testing.T, p *Provider) []providers.HistoricalPlay {
	t.Helper()
	var got []providers.HistoricalPlay
	opts := providers.HistoryImportOptions{Location: time.UTC}
	if err := p.ImportHistory(context.Background(), opts, func(h providers.HistoricalPlay) error { got = append(got, h); return nil }); err != nil {
		t.Fatal(err)
	}
	return got
}

// The local read must equal what the shared reader makes of the same rows
// served through the API.
func TestImportHistoryLocalMatchesAPI(t *testing.T) {
	dir := t.TempDir()
	makePRDB(t, dir, prSchema, prRows...)
	f := newFake(t)
	f.json("GET", "/Users/Query", fixture(t, "users_query.synthesized.json"))
	f.json("POST", "/user_usage_stats/submit_custom_query", []byte(`{"colums":["rowid","DateCreated","UserId","ItemId","ItemType","ItemName","PlaybackMethod","ClientName","DeviceName","PlayDuration","PauseDuration","RemoteAddress","TranscodeReasons"],"results":[
["1","2025-01-02 20:15:01.1234567","u1","101","Movie","Example Movie","Transcode (v:h264 a:direct)","Web","Chrome","6120","420","198.51.100.42","ContainerNotSupported AudioCodecNotSupported"],
["2","2025-01-03 21:00:00","u1","202","Episode","Example Show - s01e10 - Pilot","DirectPlay","TV","Living Room","1500","0","10.0.0.5",""]],"message":""}`))
	api := collect(t, f.provider(t, testKey))
	if len(api) != 2 {
		t.Fatalf("api plays = %d", len(api))
	}
	reqs := len(f.reqs)

	p := f.provider(t, testKey)
	p.cfg.LocalDB = filepath.Join(dir, "library.db") // sibling file: the plugin db is found next to it
	t.Cleanup(func() { p.Close() })
	local := collect(t, p)
	if !reflect.DeepEqual(api, local) {
		t.Fatalf("local != api\nlocal %+v\napi   %+v", local, api)
	}
	for _, r := range f.reqs[reqs:] {
		if strings.Contains(r.URL.Path, "submit_custom_query") {
			t.Fatal("local read still called the plugin API")
		}
	}
}

func TestImportHistoryLocalFallsBackOnBadSchemaAndMissingFile(t *testing.T) {
	f := newFake(t)
	f.json("GET", "/Users/Query", fixture(t, "users_query.synthesized.json"))
	f.json("POST", "/user_usage_stats/submit_custom_query", []byte(`{"colums":["rowid","DateCreated","UserId","ItemId","ItemType","ItemName","PlaybackMethod","ClientName","DeviceName","PlayDuration"],"results":[
["1","2025-01-03 21:00:00","u1","202","Episode","Show - s01e10 - Pilot","DirectPlay","TV","Room","1500"]],"message":""}`))

	bad := t.TempDir()
	makePRDB(t, bad, `CREATE TABLE PlaybackActivity (DateCreated DATETIME, UserId TEXT)`)
	for name, path := range map[string]string{
		"schema":  filepath.Join(bad, prDBName),
		"missing": filepath.Join(t.TempDir(), prDBName),
	} {
		p := f.provider(t, testKey)
		p.cfg.LocalDB = path
		if got := collect(t, p); len(got) != 1 || got[0].Item.ID != "202" {
			t.Errorf("%s: fallback plays = %+v", name, got)
		}
		// A failed open is not retried within a minute.
		if _, err := p.prDB(); err == nil {
			t.Errorf("%s: expected cached failure", name)
		}
	}
}

func TestLocalDBOpensReadOnly(t *testing.T) {
	dir := t.TempDir()
	makePRDB(t, dir, prSchema, prRows...)
	p := (&fakeEmby{}).provider2(t, filepath.Join(dir, prDBName))
	db, err := p.prDB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	if _, err := db.Exec(`DELETE FROM PlaybackActivity`); err == nil {
		t.Fatal("local database accepted a write")
	}
}

func (f *fakeEmby) provider2(t *testing.T, localDB string) *Provider {
	t.Helper()
	pr, err := New(providers.Config{BaseURL: "http://127.0.0.1:1", HTTP: &http.Client{}, LocalDB: localDB})
	if err != nil {
		t.Fatal(err)
	}
	return pr.(*Provider)
}
