package api

import (
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/badges"
)

func TestBadgeSettings(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	var m struct {
		Rev   string
		Items []badgeOut
	}
	if code := a.do("GET", "/api/v1/badges?resolution=4K", nil, &m); code != 200 || m.Rev != "" || m.Items == nil {
		t.Fatalf("no pack: %d %+v", code, m)
	}
	for _, u := range []string{"http://example.test/p.json", "https://127.0.0.1:1/p.json"} {
		if code := a.do("PUT", "/api/v1/badges/settings", map[string]any{"url": u}, nil); code != 400 {
			t.Errorf("%s: %d", u, code)
		}
	}
	viewer := e.account(a, "badgeviewer", "viewer", nil)
	if code := viewer.do("GET", "/api/v1/badges/settings", nil, nil); code != 403 {
		t.Errorf("viewer reads settings: %d", code)
	}
	if code := viewer.do("GET", "/api/v1/badges", nil, nil); code != 200 {
		t.Errorf("viewer: %d", code)
	}
	if code := viewer.do("GET", "/api/v1/badges/images/x/0", nil, nil); code != 404 {
		t.Errorf("image: %d", code)
	}
	if code := a.do("PUT", "/api/v1/badges/settings", map[string]any{"url": ""}, nil); code != 200 {
		t.Errorf("remove: %d", code)
	}
}

func TestBadgeLookup(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	if _, err := e.db.W.Exec(`INSERT INTO settings(key,value,updated_at) VALUES(?,?,0)`, badges.SettingPack,
		`{"url":"https://example.test/p.json","loaded_at":1,"badges":[{"name":"4K","pattern":"2160p","image":"https://example.test/4k.png"}]}`); err != nil {
		t.Fatal(err)
	}
	var m struct {
		Rev   string
		Items []badgeOut
	}
	viewer := e.account(a, "badgeviewer", "viewer", nil)
	viewer.do("GET", "/api/v1/badges?resolution=4K&video=hevc", nil, &m)
	if len(m.Items) != 1 || m.Items[0].Name != "4K" || m.Items[0].Image != "/api/v1/badges/images/"+m.Rev+"/0" {
		t.Fatalf("lookup: %+v", m)
	}
	viewer.do("GET", "/api/v1/badges?resolution=1080p", nil, &m)
	if len(m.Items) != 0 {
		t.Fatalf("1080p: %+v", m)
	}
}
