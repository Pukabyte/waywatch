package api

import (
	"fmt"
	"strings"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/geo/geotest"
)

type addressesOut struct {
	Available bool
	Total     int
	Items     []struct {
		Address   string
		Place     string
		Plays     int64
		FirstSeen int64 `json:"first_seen"`
		LastSeen  int64 `json:"last_seen"`
		Device    string
		Devices   int
	}
}

func TestAddressHistory(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	home, cabin := e.addServer(a, "Home"), e.addServer(a, "Cabin")
	ann, ann2, bob := e.mediaUser(home, "ann", false, 1), e.mediaUser(cabin, "ann-cabin", false, 0), e.mediaUser(home, "bob", false, 0)
	play := func(server, user int64, ip, device string, started int64) {
		t.Helper()
		if _, err := e.db.W.Exec(`INSERT INTO plays(server_id,media_user_id,started_at,last_seen_at,state,ip_address,device_name,client) VALUES(?,?,?,?,'ended',?,?,'App')`,
			server, user, started, started, ip, device); err != nil {
			t.Fatal(err)
		}
	}
	play(home, ann, "203.0.113.5", "TV", 1000)
	play(home, ann, "203.0.113.5", "Phone", 3000)
	play(home, ann, "203.0.113.5", "TV", 2000)
	play(home, ann, "203.0.113.9", "", 5000)
	play(cabin, ann2, "198.51.100.7", "Laptop", 4000)
	play(home, bob, "192.0.2.44", "Bob TV", 9000)

	user := fmt.Sprintf("/api/v1/users/%d/addresses", ann)
	full := e.token(a, "users.view", "users.view_ip")
	restricted := e.token(a, "users.view")

	// Most recent first; a play without an address and other users are left out.
	var got addressesOut
	if code := full.do("GET", user, nil, &got); code != 200 || !got.Available || got.Total != 2 || len(got.Items) != 2 {
		t.Fatalf("user: %d %+v", code, got)
	}
	if x := got.Items[0]; x.Address != "203.0.113.9" || x.Device != "App" || x.Devices != 1 || x.Place != "" {
		t.Fatalf("latest: %+v", x)
	}
	if x := got.Items[1]; x.Address != "203.0.113.5" || x.Plays != 3 || x.FirstSeen != 1000 || x.LastSeen != 3000 || x.Device != "Phone" || x.Devices != 2 {
		t.Fatalf("grouped: %+v", x)
	}
	if code := full.do("GET", "/api/v1/users/9999/addresses", nil, nil); code != 404 {
		t.Fatalf("unknown user: %d", code)
	}
	if code := e.token(a, "stats.view").do("GET", user, nil, nil); code != 403 {
		t.Fatalf("without users.view: %d", code)
	}

	// A person combines the linked accounts, within the caller's servers.
	var person struct{ ID int64 }
	if code := a.do("POST", "/api/v1/people", map[string]any{"name": "Ann", "user_ids": []int64{ann, ann2}}, &person); code >= 300 || person.ID == 0 {
		t.Fatalf("create person: %d %+v", code, person)
	}
	path := fmt.Sprintf("/api/v1/people/%d/addresses", person.ID)
	got = addressesOut{}
	if code := full.do("GET", path, nil, &got); code != 200 || got.Total != 3 || got.Items[1].Address != "198.51.100.7" {
		t.Fatalf("person: %d %+v", code, got)
	}
	scoped := e.account(a, "cabinonly", "admin", []int64{cabin})
	got = addressesOut{}
	if code := scoped.do("GET", path, nil, &got); code != 200 || got.Total != 1 || got.Items[0].Address != "198.51.100.7" {
		t.Fatalf("scoped person: %d %+v", code, got)
	}
	if code := scoped.do("GET", user, nil, nil); code != 404 {
		t.Fatalf("scoped user on another server: %d", code)
	}

	// Hidden (the default) gives nothing away; network merges to one row.
	if code, body := restricted.raw(user); code != 200 || !strings.Contains(body, `"available":false`) || strings.Contains(body, "203.0.113") {
		t.Fatalf("hidden: %d %s", code, body)
	}
	geoDB := geotest.WriteDB(t, "GeoLite2-City", map[string]geotest.Rec{
		"203.0.113.0/24": {Country: "France", ISO: "FR", City: "Paris", Lat: 48.85, Lon: 2.35},
	})
	if code := a.do("PATCH", "/api/v1/geo/settings", map[string]string{"database_path": geoDB}, nil); code != 200 {
		t.Fatal(code)
	}
	t.Cleanup(func() { a.do("PATCH", "/api/v1/geo/settings", map[string]string{"database_path": ""}, nil) })
	if code := a.do("PATCH", "/api/v1/privacy/settings", map[string]string{"ip_storage": "full", "ip_masking": "network"}, nil); code != 200 {
		t.Fatal(code)
	}
	got = addressesOut{}
	restricted.do("GET", user, nil, &got)
	if got.Total != 1 || got.Items[0].Address != "203.0.113.0/24" || got.Items[0].Plays != 4 || got.Items[0].Place != "France" {
		t.Fatalf("network: %+v", got)
	}
	got = addressesOut{}
	full.do("GET", user, nil, &got)
	if got.Total != 2 || got.Items[0].Place != "Paris, France" {
		t.Fatalf("with places: %+v", got)
	}
}
