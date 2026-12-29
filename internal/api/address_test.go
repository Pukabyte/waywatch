package api

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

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

func TestSharedAddresses(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	home, cabin := e.addServer(a, "Home"), e.addServer(a, "Cabin")
	ann, bob, eve := e.mediaUser(home, "ann", false, 0), e.mediaUser(home, "bob", false, 0), e.mediaUser(cabin, "eve", false, 0)
	now := time.Now().UnixMilli()
	for _, p := range []struct {
		server, user int64
		ip           string
		at           int64
	}{
		{home, ann, "203.0.113.5", now - 5000}, {home, bob, "203.0.113.5", now - 4000}, {cabin, eve, "203.0.113.5", now - 100*24*3600*1000},
		{home, ann, "2001:db8:1:2::a", now - 3000}, {cabin, eve, "2001:db8:1:2::b", now - 2000},
		{home, ann, "10.0.0.1", now}, {home, bob, "10.0.0.1", now},
	} {
		if _, err := e.db.W.Exec(`INSERT INTO plays(server_id,media_user_id,started_at,last_seen_at,state,ip_address) VALUES(?,?,?,?,'short',?)`,
			p.server, p.user, p.at, p.at, p.ip); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.db.W.Exec(`UPDATE media_users SET is_disabled=1 WHERE id=?`, eve); err != nil {
		t.Fatal(err)
	}
	type out struct {
		Available bool
		Total     int
		Items     []struct {
			ID        int64
			Address   string
			People    int
			Addresses int
			Accounts  []struct {
				Name       string
				IsDisabled bool `json:"is_disabled"`
			}
		}
	}
	const all = "/api/v1/users/shared-addresses"
	full := e.token(a, "users.view", "users.view_ip")
	var got out
	if code := full.do("GET", all, nil, &got); code != 200 || got.Total != 2 || got.Items[0].Address != "2001:db8:1:2::/64" || !got.Items[0].Accounts[0].IsDisabled ||
		got.Items[1].Address != "203.0.113.5" || got.Items[1].People != 2 {
		t.Fatalf("shared: %d %+v", code, got)
	}
	got = out{}
	if full.do("GET", all+"?days=365", nil, &got); got.Total != 2 || got.Items[0].Address != "203.0.113.5" || got.Items[0].People != 3 {
		t.Fatalf("a year: %+v", got)
	}
	got = out{}
	own := fmt.Sprintf("/api/v1/users/%d/shared-addresses", ann)
	if code := full.do("GET", own, nil, &got); code != 200 || got.Total != 2 || got.Items[0].ID != eve || got.Items[0].Addresses != 2 || got.Items[1].ID != bob {
		t.Fatalf("neighbours: %d %+v", code, got)
	}
	got = out{}
	if full.do("GET", all+"?days=365&limit=1&offset=1", nil, &got); got.Total != 2 || len(got.Items) != 1 || got.Items[0].Address != "2001:db8:1:2::/64" {
		t.Fatalf("second page: %+v", got)
	}
	// Accounts on servers outside the caller's scope stay unknown.
	scoped := e.account(a, "homeonly", "admin", []int64{home})
	got = out{}
	if scoped.do("GET", own, nil, &got); got.Total != 1 || got.Items[0].ID != bob {
		t.Fatalf("scoped: %+v", got)
	}
	got = out{}
	if scoped.do("GET", all+"?days=365", nil, &got); got.Total != 1 || got.Items[0].People != 2 {
		t.Fatalf("scoped list: %+v", got)
	}
	restricted := e.token(a, "users.view")
	for _, path := range []string{all, own} {
		if code, body := restricted.raw(path); code != 200 || !strings.Contains(body, `"available":false`) || strings.Contains(body, "bob") {
			t.Fatalf("hidden %s: %d %s", path, code, body)
		}
	}
	// Ranking of the top lists.
	if code := a.do("GET", "/api/v1/stats/top?kind=movie&sort=nonsense", nil, nil); code != 400 {
		t.Fatalf("bad sort: %d", code)
	}
}

// Long answers are compressed for callers that accept it, but never those that
// carry the CSRF token.
func TestAnswersAreCompressed(t *testing.T) {
	e := newEnv(t)
	tok := e.token(e.admin(), "notifications.view")
	for _, c := range []struct {
		path, accept, want string
	}{
		{"/api/v1/notifications/triggers", "gzip, br", "gzip"},
		{"/api/v1/notifications/triggers", "identity", ""},
		{"/api/v1/notifications/channels", "gzip", ""}, // too short to gain anything
		{"/api/v1/auth/me", "gzip", ""},
	} {
		req, _ := http.NewRequest("GET", e.srv.URL+c.path, nil)
		req.Header.Set("Authorization", "Bearer "+tok.tok)
		req.Header.Set("Accept-Encoding", c.accept)
		resp, err := tok.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var body io.Reader = resp.Body
		if resp.Header.Get("Content-Encoding") == "gzip" {
			if body, err = gzip.NewReader(resp.Body); err != nil {
				t.Fatal(err)
			}
		}
		var v any
		err = json.NewDecoder(body).Decode(&v)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 || resp.Header.Get("Content-Encoding") != c.want || resp.Header.Get("Vary") != "Accept-Encoding" {
			t.Errorf("%s with %q: %d %v %v", c.path, c.accept, resp.StatusCode, resp.Header, err)
		}
	}
}
