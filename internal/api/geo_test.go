package api

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/geo/geotest"
)

type geoReport struct {
	Available bool  `json:"available"`
	Cities    bool  `json:"cities"`
	Plays     int64 `json:"plays"`
	Located   int64 `json:"located"`
	Countries []struct {
		CountryCode string `json:"country_code"`
		Label       string `json:"label"`
		Plays       int64  `json:"plays"`
		Users       int64  `json:"users"`
	} `json:"countries"`
	CityRows []struct {
		Label string `json:"label"`
	} `json:"cities_list"`
}

func TestGeolocationAPI(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	id := e.addServer(a, "Home")
	e.db.W.Exec(`INSERT INTO media_users(id,server_id,remote_id,name,first_seen_at,last_seen_at) VALUES(1,?,'u1','ann',0,0)`, id)
	now := time.Now().UnixMilli()
	for _, ip := range []string{"203.0.113.5", "203.0.113.6", "192.168.1.4", "8.8.8.8"} {
		if _, err := e.db.W.Exec(`INSERT INTO plays(server_id,media_user_id,started_at,stopped_at,last_seen_at,state,outcome,title,item_type,ip_address)
			VALUES(?,1,?,?,?,'ended','completed','x','movie',?)`, id, now-60000, now-1000, now-1000, ip); err != nil {
			t.Fatal(err)
		}
	}
	full := e.token(a, "stats.view", "users.view", "users.view_ip")
	restricted := e.token(a, "stats.view", "users.view")

	// Off by default: no locations anywhere.
	var rep geoReport
	if code := full.do("GET", "/api/v1/stats/locations", nil, &rep); code != 200 || rep.Available {
		t.Fatalf("default: %d %+v", code, rep)
	}
	var st struct{ Available bool }
	if full.do("GET", "/api/v1/geo/status", nil, &st); st.Available {
		t.Fatal("available by default")
	}
	// Changing the setting needs settings.manage.
	if code := full.do("PATCH", "/api/v1/geo/settings", map[string]string{"database_path": "/x.mmdb"}, nil); code != 403 {
		t.Fatalf("patch without settings.manage: %d", code)
	}
	// A bad path is a 400 with a reason and changes nothing.
	if code := a.do("PATCH", "/api/v1/geo/settings", map[string]string{"database_path": filepath.Join(t.TempDir(), "missing.mmdb")}, nil); code != 400 {
		t.Fatalf("missing file: %d", code)
	}

	path := geotest.WriteDB(t, "GeoLite2-City", map[string]geotest.Rec{
		"203.0.113.0/24": {Country: "France", ISO: "FR", City: "Paris", Lat: 48.85, Lon: 2.35},
	})
	var set struct {
		Settings struct {
			DatabasePath string `json:"database_path"`
		}
		Status struct {
			Enabled      bool
			DatabaseType string `json:"database_type"`
		}
	}
	if code := a.do("PATCH", "/api/v1/geo/settings", map[string]string{"database_path": path}, &set); code != 200 || !set.Status.Enabled || set.Status.DatabaseType != "GeoLite2-City" {
		t.Fatalf("patch: %d %+v", code, set)
	}

	rep = geoReport{}
	if code := full.do("GET", "/api/v1/stats/locations", nil, &rep); code != 200 || !rep.Available || !rep.Cities {
		t.Fatalf("report: %d %+v", code, rep)
	}
	if rep.Plays != 4 || rep.Located != 3 || len(rep.Countries) != 2 || rep.Countries[0].CountryCode != "FR" || rep.Countries[0].Plays != 2 || rep.Countries[1].Label != "Local network" {
		t.Fatalf("report %+v", rep)
	}
	var places struct {
		Available bool
		Places    []struct {
			Label string
			Plays int64
		}
	}
	if code := full.do("GET", "/api/v1/users/1/locations", nil, &places); code != 200 || !places.Available || len(places.Places) != 2 || places.Places[0].Label != "Paris, France" {
		t.Fatalf("user places: %d %+v", code, places)
	}
	if code := full.do("GET", "/api/v1/users/99/locations", nil, nil); code != 404 {
		t.Fatalf("unknown user: %d", code)
	}

	// Without users.view_ip, hidden masking (the default) turns locations off ...
	rep = geoReport{}
	restricted.do("GET", "/api/v1/stats/locations", nil, &rep)
	if rep.Available {
		t.Fatalf("restricted caller got locations: %+v", rep)
	}
	code, body := restricted.raw("/api/v1/users/1/locations")
	if code != 200 || strings.Contains(body, "Paris") || !strings.Contains(body, `"available":false`) {
		t.Fatalf("restricted user places: %d %s", code, body)
	}
	// ... and network masking keeps the country only.
	if code := a.do("PATCH", "/api/v1/privacy/settings", map[string]string{"ip_storage": "full", "ip_masking": "network"}, nil); code != 200 {
		t.Fatal(code)
	}
	rep = geoReport{}
	restricted.do("GET", "/api/v1/stats/locations", nil, &rep)
	if !rep.Available || rep.Cities || len(rep.CityRows) != 0 || rep.Countries[0].Label != "France" {
		t.Fatalf("network masking: %+v", rep)
	}
	_, body = restricted.raw("/api/v1/users/1/locations")
	if strings.Contains(body, "Paris") || !strings.Contains(body, "France") {
		t.Fatalf("network masking places: %s", body)
	}

	// Clearing the path turns it off again.
	if code := a.do("PATCH", "/api/v1/geo/settings", map[string]string{"database_path": ""}, &set); code != 200 || set.Status.Enabled {
		t.Fatalf("clear: %d %+v", code, set)
	}
}
