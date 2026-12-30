package api

import (
	"encoding/csv"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/imports"
	"github.com/TaakoOfficial/waywatch/internal/infra"
)

// The connection test may reuse a stored API key (server_id), and it sends
// that key to the URL in the request. A manager restricted to one server
// must not be able to borrow the key of a server outside its scope.
func TestServerTestCannotBorrowAnOutOfScopeKey(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	mine := e.addServer(a, "Mine")
	other := e.addServer(a, "Other")
	scoped := e.account(a, "scopedmgr", "admin", []int64{mine})

	body := func(id int64) map[string]any {
		return map[string]any{"provider": "jellyfin", "url": "http://192.168.1.99:8096", "server_id": id}
	}
	if code := scoped.do("POST", "/api/v1/servers/test", body(other), nil); code != 404 {
		t.Fatalf("test with another server's stored key: %d, want 404", code)
	}
	// A replacement primary key must not bypass authorization when the
	// omitted secondary credential could still be borrowed from server_id.
	replacement := body(other)
	replacement["api_key"] = "good-key"
	if code := scoped.do("POST", "/api/v1/servers/test", replacement, nil); code != 404 {
		t.Fatalf("test with replacement primary and out-of-scope secondary: %d", code)
	}
	var res TestResult
	if code := scoped.do("POST", "/api/v1/servers/test", body(mine), &res); code != 200 || !res.OK {
		t.Fatalf("test with own server's stored key: %d %+v", code, res)
	}
	if code := a.do("POST", "/api/v1/servers/test", body(other), &res); code != 200 || !res.OK {
		t.Fatalf("unscoped administrator: %d %+v", code, res)
	}
}

// The form tests the connection before it saves. A new API key must pass that
// test even when the stored credential can no longer be decrypted.
func TestServerTestWithANewKeyIgnoresAnUnreadableCredential(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	id := e.addServer(a, "Home")
	if _, err := e.db.W.Exec(`UPDATE servers SET credential_enc=x'00' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"provider": "jellyfin", "url": "http://192.168.1.99:8096", "server_id": id, "api_key": "good-key"}
	var res TestResult
	if code := a.do("POST", "/api/v1/servers/test", body, &res); code != 200 || !res.OK {
		t.Fatalf("test with a new key: %d %+v", code, res)
	}
}

// /metrics covers every server, so a scoped account's session or token is
// refused even with metrics.view.
func TestMetricsRefuseScopedAccounts(t *testing.T) {
	e := newEnv(t)
	e.withIntegrations()
	a := e.admin()
	mine := e.addServer(a, "Mine")
	if code := a.do("PATCH", "/api/v1/settings/metrics", map[string]any{"enabled": true}, nil); code != 200 {
		t.Fatalf("enable metrics: %d", code)
	}
	scoped := e.account(a, "scopedop", "operator", []int64{mine})
	if code, _, _ := scoped.rawReq("GET", "/metrics"); code != 403 {
		t.Fatalf("scoped operator scraped metrics: %d, want 403", code)
	}
	if code, _, body := a.rawReq("GET", "/metrics"); code != 200 || !strings.Contains(body, "waywatch_server_info") {
		t.Fatalf("administrator scrape: %d", code)
	}
}

// Backups are a copy of the whole database; a scoped administrator may not
// list, create, download or delete them.
func TestBackupsNeedAnUnscopedAccount(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	mine := e.addServer(a, "Mine")
	scoped := e.account(a, "scopedadmin", "admin", []int64{mine})
	var info struct{ Name string }
	if code := a.do("POST", "/api/v1/backups", map[string]any{}, &info); code != 201 {
		t.Fatalf("create backup: %d", code)
	}
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/backups"}, {"POST", "/api/v1/backups"},
		{"GET", "/api/v1/backups/" + info.Name}, {"DELETE", "/api/v1/backups/" + info.Name},
		{"GET", "/api/v1/audit"}, {"GET", "/api/v1/accounts"}, {"PATCH", "/api/v1/retention"},
	} {
		if code := scoped.do(c.method, c.path, map[string]any{}, nil); code != 403 {
			t.Errorf("scoped administrator %s %s: %d, want 403", c.method, c.path, code)
		}
	}
	// A scoped administrator cannot escape its scope by creating an account.
	if code := scoped.do("POST", "/api/v1/accounts", map[string]any{"username": "escape", "password": "escape-password-1", "role_id": roleID(a, "admin")}, nil); code != 403 {
		t.Fatalf("scoped administrator created an account: %d", code)
	}
}

// Imports from other accounts are invisible to accounts restricted to
// specific servers: they could come from, or be mapped to, any server.
func TestImportsAreHiddenFromOtherScopedAccounts(t *testing.T) {
	e := newImportEnv(t)
	a := e.admin()
	mine := e.addServer(a, "Mine")
	scoped := e.account(a, "scopedimp", "admin", []int64{mine})

	var adminImp, ownImp imports.Import
	if code := a.sendRaw("POST", "/api/v1/imports/upload?kind=jellystat&name=admin.json", "[]", &adminImp); code != 201 {
		t.Fatalf("admin upload: %d", code)
	}
	if code := scoped.sendRaw("POST", "/api/v1/imports/upload?kind=jellystat&name=mine.json", "[]", &ownImp); code != 201 {
		t.Fatalf("scoped upload: %d", code)
	}
	var list struct{ Items []imports.Import }
	scoped.do("GET", "/api/v1/imports", nil, &list)
	if len(list.Items) != 1 || list.Items[0].ID != ownImp.ID {
		t.Fatalf("scoped list: %+v", list.Items)
	}
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/imports/" + itoa(adminImp.ID)},
		{"GET", "/api/v1/imports/" + itoa(adminImp.ID) + "/preview"},
		{"GET", "/api/v1/imports/" + itoa(adminImp.ID) + "/duplicates"},
		{"POST", "/api/v1/imports/" + itoa(adminImp.ID) + "/cancel"},
		{"DELETE", "/api/v1/imports/" + itoa(adminImp.ID)},
	} {
		if code := scoped.do(c.method, c.path, nil, nil); code != 404 {
			t.Errorf("scoped %s %s: %d, want 404", c.method, c.path, code)
		}
	}
	if code := scoped.do("GET", "/api/v1/imports/"+itoa(ownImp.ID), nil, nil); code != 200 {
		t.Fatalf("scoped account reading its own import: %d", code)
	}
	a.do("GET", "/api/v1/imports", nil, &list)
	if len(list.Items) != 2 {
		t.Fatalf("administrator sees %d imports, want 2", len(list.Items))
	}
}

// Probe checks tied to a server outside the caller's scope are not listed
// and cannot be read.
func TestProbeReadsRespectServerScope(t *testing.T) {
	e, _ := newInfraEnv(t)
	a := e.admin()
	mine := e.addServer(a, "Mine")
	other := e.addServer(a, "Other")
	var global, theirs infra.ProbeCheck
	if code := a.do("POST", "/api/v1/probes", map[string]any{"name": "Global", "kind": "tcp", "target": "media.example.com:443"}, &global); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if code := a.do("POST", "/api/v1/probes", map[string]any{"name": "Theirs", "kind": "tcp", "target": "other.example.com:443", "server_id": other}, &theirs); code != 201 {
		t.Fatalf("create: %d", code)
	}
	scoped := e.account(a, "scopedinfra", "admin", []int64{mine})
	var list struct{ Checks []infra.ProbeCheck }
	scoped.do("GET", "/api/v1/probes", nil, &list)
	if len(list.Checks) != 1 || list.Checks[0].ID != global.ID {
		t.Fatalf("scoped probe list: %+v", list.Checks)
	}
	for _, p := range []string{"/api/v1/probes/" + itoa(theirs.ID), "/api/v1/probes/" + itoa(theirs.ID) + "/results"} {
		if code := scoped.do("GET", p, nil, nil); code != 404 {
			t.Errorf("scoped GET %s: %d, want 404", p, code)
		}
	}
	if code := scoped.do("GET", "/api/v1/probes/"+itoa(global.ID), nil, nil); code != 200 {
		t.Fatalf("scoped GET global probe: %d", code)
	}
}

// Every text column of the CSV export is guarded against spreadsheet
// formulas, not only names and titles: codecs, decisions and reasons come
// from the media server or from an imported file.
func TestHistoryCSVGuardsEveryTextColumn(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	sid := e.addServer(a, "Home")
	ts := time.Now().Add(-time.Hour).UnixMilli()
	if _, err := e.db.W.Exec(`INSERT INTO plays(server_id,started_at,last_seen_at,stopped_at,state,title,user_name,item_type,client,device_name,
		play_method,video_decision,audio_decision,source_video_codec,stream_video_codec,end_reason,outcome,ip_address)
		VALUES(?,?,?,?,'ended','=t','=u','=HYPERLINK("http://x")','+c','-d','@m','=v','=a','=sc','=oc','=r','=o','=1+1')`,
		sid, ts, ts, ts+1000); err != nil {
		t.Fatal(err)
	}
	_, body := a.raw("/api/v1/history/export?format=csv")
	recs, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil || len(recs) != 2 {
		t.Fatalf("csv: %v (%d records)", err, len(recs))
	}
	for i, v := range recs[1] {
		if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
			t.Errorf("column %s starts with a formula character: %q", recs[0][i], v)
		}
	}
}
