package geo

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/analytics"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/geo/geotest"
	"github.com/TaakoOfficial/waywatch/internal/privacy"
)

var testRecs = map[string]geotest.Rec{
	"203.0.113.0/24":  {Country: "France", ISO: "FR", City: "Paris", Region: "Ile-de-France", Lat: 48.8566, Lon: 2.3522},
	"198.51.100.0/24": {Country: "France", ISO: "FR", City: "Lyon", Lat: 45.76, Lon: 4.84},
	"192.0.2.0/24":    {Country: "Japan", ISO: "JP", City: "Tokyo", Lat: 35.68, Lon: 139.69},
}

func setup(t *testing.T) (*Service, *privacy.Service, *database.DB) {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "g.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.W.Exec(`INSERT INTO servers(id,name,provider,url,credential_enc,created_at,updated_at) VALUES(1,'A','jellyfin','http://a',x'00',0,0),(2,'B','jellyfin','http://b',x'00',0,0)`)
	db.W.Exec(`INSERT INTO media_users(id,server_id,remote_id,name,first_seen_at,last_seen_at) VALUES(1,1,'u1','ann',0,0),(2,1,'u2','bob',0,0),(3,2,'u3','ann',0,0)`)
	pr := privacy.New(db)
	s := New(db, pr)
	t.Cleanup(func() { s.Close() })
	return s, pr, db
}

func addPlay(t *testing.T, db *database.DB, server, user int64, ip string, at time.Time) {
	t.Helper()
	ms := at.UnixMilli()
	if _, err := db.W.Exec(`INSERT INTO plays(server_id,media_user_id,started_at,stopped_at,last_seen_at,state,outcome,title,item_type,ip_address)
		VALUES(?,?,?,?,?,'ended','completed','x','movie',?)`, server, user, ms, ms+1000, ms+1000, ip); err != nil {
		t.Fatal(err)
	}
}

func TestOffByDefault(t *testing.T) {
	s, _, _ := setup(t)
	ctx := context.Background()
	if s.Enabled(ctx) || s.Status(ctx).Configured {
		t.Fatal("geolocation must be off without a database")
	}
	if _, ok := s.Lookup("203.0.113.5"); ok {
		t.Fatal("lookup must find nothing when off")
	}
	if _, ok := s.Lookup("192.168.1.2"); ok {
		t.Fatal("even local addresses are not labelled when off")
	}
	if got := s.Describe(ctx, "203.0.113.5", true); got != "" {
		t.Fatalf("describe = %q", got)
	}
	if _, ok, err := s.Locations(ctx, analytics.Filter{From: time.Unix(0, 0), To: time.Now()}, true); ok || err != nil {
		t.Fatalf("locations ok=%v err=%v", ok, err)
	}
}

func TestUpdateValidatesAndLooksUp(t *testing.T) {
	s, _, _ := setup(t)
	ctx := context.Background()
	if err := s.Update(ctx, Settings{DatabasePath: "relative.mmdb"}); err == nil {
		t.Fatal("relative path accepted")
	}
	bad := filepath.Join(t.TempDir(), "bad.mmdb")
	if err := s.Update(ctx, Settings{DatabasePath: bad}); err == nil {
		t.Fatal("missing file accepted")
	}
	path := geotest.WriteDB(t, "GeoLite2-City", testRecs)
	if err := s.Update(ctx, Settings{DatabasePath: path}); err != nil {
		t.Fatal(err)
	}
	st := s.Status(ctx)
	if !st.Enabled || !st.HasCities || st.DatabaseType != "GeoLite2-City" || st.SizeBytes == 0 || st.BuildTime != 1700000000000 {
		t.Fatalf("status %+v", st)
	}
	for addr, want := range map[string]string{
		"203.0.113.77":      "Paris, France",
		"203.0.113.0/24":    "Paris, France", // truncated storage
		"203.0.113.77:8096": "Paris, France",
		"::ffff:192.0.2.1":  "Tokyo, Japan",
		"192.168.1.20":      LocalLabel,
		"127.0.0.1":         LocalLabel,
		"100.64.1.1":        LocalLabel,
		"8.8.8.8":           "",
		"garbage":           "",
	} {
		if got := s.Describe(ctx, addr, true); got != want {
			t.Errorf("Describe(%q) = %q, want %q", addr, got, want)
		}
	}
	loc, _ := s.Lookup("203.0.113.1")
	if loc.Region != "Ile-de-France" || !loc.HasCoords || loc.CountryCode != "FR" {
		t.Fatalf("location %+v", loc)
	}
	// A rejected change keeps the loaded database.
	if err := s.Update(ctx, Settings{DatabasePath: bad}); err == nil || !s.Enabled(ctx) {
		t.Fatal("a bad path unloaded the good database")
	}
	// Settings persist across service instances.
	s2 := New(s.db, nil)
	defer s2.Close()
	if !s2.Enabled(ctx) || s2.Settings(ctx).DatabasePath != path {
		t.Fatal("settings not persisted")
	}
	// Clearing the path turns it off.
	if err := s.Update(ctx, Settings{}); err != nil || s.Enabled(ctx) {
		t.Fatalf("clear: %v", err)
	}
}

func TestPrivacyGating(t *testing.T) {
	s, pr, _ := setup(t)
	ctx := context.Background()
	if err := s.Update(ctx, Settings{DatabasePath: geotest.WriteDB(t, "GeoLite2-City", testRecs)}); err != nil {
		t.Fatal(err)
	}
	// Default masking is "hidden": callers without users.view_ip get nothing.
	if got := s.Describe(ctx, "203.0.113.5", false); got != "" {
		t.Fatalf("hidden masking leaked %q", got)
	}
	if ok, _ := s.Available(ctx, false); ok {
		t.Fatal("available despite hidden masking")
	}
	st := privacy.Defaults()
	st.IPMasking = privacy.MaskNetwork
	if err := pr.Update(ctx, st); err != nil {
		t.Fatal(err)
	}
	if got := s.Describe(ctx, "203.0.113.5", false); got != "France" {
		t.Fatalf("network masking should give the country only, got %q", got)
	}
	if got := s.Describe(ctx, "203.0.113.5", true); got != "Paris, France" {
		t.Fatalf("got %q", got)
	}
}

func TestLocationsReport(t *testing.T) {
	s, _, db := setup(t)
	ctx := context.Background()
	if err := s.Update(ctx, Settings{DatabasePath: geotest.WriteDB(t, "GeoLite2-City", testRecs)}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	addPlay(t, db, 1, 1, "203.0.113.5", now.Add(-time.Hour))
	addPlay(t, db, 1, 1, "203.0.113.5", now.Add(-2*time.Hour))
	addPlay(t, db, 1, 2, "203.0.113.9", now.Add(-time.Hour))
	addPlay(t, db, 1, 2, "198.51.100.1", now.Add(-time.Hour))
	addPlay(t, db, 1, 1, "192.0.2.4", now.Add(-time.Hour))
	addPlay(t, db, 1, 1, "10.0.0.5", now.Add(-time.Hour))
	addPlay(t, db, 1, 1, "8.8.8.8", now.Add(-time.Hour)) // unknown to the database
	addPlay(t, db, 1, 1, "", now.Add(-time.Hour))        // no address kept
	addPlay(t, db, 2, 3, "192.0.2.50", now.Add(-time.Hour))
	addPlay(t, db, 1, 1, "203.0.113.5", now.Add(-400*24*time.Hour)) // out of range

	f := analytics.Filter{From: now.Add(-24 * time.Hour), To: now, Loc: time.UTC}
	rep, ok, err := s.Locations(ctx, f, true)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if rep.Plays != 9 || rep.Located != 7 || rep.Unlocated != 2 || !rep.Cities {
		t.Fatalf("report %+v", rep)
	}
	if len(rep.Countries) != 3 || rep.Countries[0].CountryCode != "FR" || rep.Countries[0].Plays != 4 || rep.Countries[0].Users != 2 {
		t.Fatalf("countries %+v", rep.Countries)
	}
	if rep.Countries[1].CountryCode != "JP" || rep.Countries[1].Plays != 2 || rep.Countries[1].Users != 2 {
		t.Fatalf("countries %+v", rep.Countries)
	}
	if !rep.Countries[2].Local || rep.Countries[2].Label != LocalLabel {
		t.Fatalf("local row %+v", rep.Countries[2])
	}
	if len(rep.CityRows) != 3 || rep.CityRows[0].City != "Paris" || rep.CityRows[0].Plays != 3 || rep.CityRows[0].Latitude == nil || *rep.CityRows[0].Latitude != 48.86 {
		t.Fatalf("cities %+v", rep.CityRows)
	}

	// Server scope is honoured: only server 2 (Japan).
	f.ServerScope = []int64{2}
	rep, _, _ = s.Locations(ctx, f, true)
	if rep.Plays != 1 || len(rep.Countries) != 1 || rep.Countries[0].CountryCode != "JP" {
		t.Fatalf("scoped %+v", rep)
	}
	f.ServerScope = []int64{}
	rep, _, _ = s.Locations(ctx, f, true)
	if rep.Plays != 0 || len(rep.Countries) != 0 {
		t.Fatalf("empty scope %+v", rep)
	}
	// No view_ip with hidden masking: unavailable.
	f.ServerScope = nil
	if _, ok, _ := s.Locations(ctx, f, false); ok {
		t.Fatal("report served despite hidden masking")
	}
}

func TestCountryDatabaseHasNoCities(t *testing.T) {
	s, _, db := setup(t)
	ctx := context.Background()
	recs := map[string]geotest.Rec{"203.0.113.0/24": {Country: "France", ISO: "FR"}}
	if err := s.Update(ctx, Settings{DatabasePath: geotest.WriteDB(t, "GeoLite2-Country", recs)}); err != nil {
		t.Fatal(err)
	}
	addPlay(t, db, 1, 1, "203.0.113.5", time.Now().Add(-time.Hour))
	rep, _, err := s.Locations(ctx, analytics.Filter{From: time.Now().Add(-time.Hour * 24), To: time.Now(), Loc: time.UTC}, true)
	if err != nil || rep.Cities || len(rep.CityRows) != 0 || len(rep.Countries) != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
	if got := s.Describe(ctx, "203.0.113.5", true); got != "France" {
		t.Fatalf("got %q", got)
	}
}

func TestPlacesForUsers(t *testing.T) {
	s, _, db := setup(t)
	ctx := context.Background()
	if err := s.Update(ctx, Settings{DatabasePath: geotest.WriteDB(t, "GeoLite2-City", testRecs)}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	addPlay(t, db, 1, 1, "203.0.113.5", now.Add(-time.Hour))
	addPlay(t, db, 1, 1, "203.0.113.6", now.Add(-2*time.Hour))
	addPlay(t, db, 1, 1, "192.168.0.4", now.Add(-3*time.Hour))
	addPlay(t, db, 2, 3, "192.0.2.4", now.Add(-time.Hour))
	addPlay(t, db, 1, 2, "198.51.100.4", now.Add(-time.Hour)) // another person

	got, ok, err := s.PlacesForUsers(ctx, []int64{1, 3}, nil, true)
	if err != nil || !ok || len(got) != 3 {
		t.Fatalf("%v %v %+v", ok, err, got)
	}
	if got[0].Label != "Paris, France" || got[0].Plays != 2 {
		t.Fatalf("%+v", got)
	}
	// Scoped to server 1: no Tokyo.
	got, _, _ = s.PlacesForUsers(ctx, []int64{1, 3}, []int64{1}, true)
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	if _, ok, _ := s.PlacesForUsers(ctx, []int64{1}, nil, false); ok {
		t.Fatal("served without view_ip under hidden masking")
	}
}
