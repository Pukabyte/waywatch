package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"

	_ "modernc.org/sqlite"
)

func TestServerLocalDBPath(t *testing.T) {
	e := newEnv(t)
	c := e.admin()
	body := func(extra map[string]any) map[string]any {
		m := map[string]any{"name": "ldb", "provider": "jellyfin", "url": "http://192.168.1.5:8096", "api_key": "good-key"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	if code := c.do("POST", "/api/v1/servers", body(map[string]any{"local_db_path": "relative/library.db"}), nil); code != 400 {
		t.Fatalf("relative path: %d", code)
	}
	var sv struct {
		ID          int64  `json:"id"`
		LocalDBPath string `json:"local_db_path"`
	}
	// The file need not exist at save time.
	if code := c.do("POST", "/api/v1/servers", body(map[string]any{"local_db_path": "/media-db/library.db"}), &sv); code != 201 || sv.LocalDBPath != "/media-db/library.db" {
		t.Fatalf("create: %d %+v", code, sv)
	}
	id := itoa(sv.ID)

	var res struct {
		OK      bool   `json:"ok"`
		Message string `json:"message"`
		Tables  int    `json:"tables_found"`
	}
	if code := c.do("POST", "/api/v1/servers/"+id+"/local-db/test", nil, &res); code != 200 || res.OK {
		t.Fatalf("missing file: %d %+v", code, res)
	}
	if res.Message == "" {
		t.Fatal("expected a message")
	}

	// Update with the path omitted keeps it; a real file then tests OK.
	p := filepath.Join(t.TempDir(), "library.db")
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE items(id INTEGER)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if code := c.do("PATCH", "/api/v1/servers/"+id, map[string]any{"name": "ldb2", "url": "http://192.168.1.5:8096"}, &sv); code != 200 || sv.LocalDBPath != "/media-db/library.db" {
		t.Fatalf("patch keep: %d %+v", code, sv)
	}
	if code := c.do("PATCH", "/api/v1/servers/"+id, map[string]any{"name": "ldb2", "url": "http://192.168.1.5:8096", "local_db_path": p}, &sv); code != 200 || sv.LocalDBPath != p {
		t.Fatalf("patch set: %d %+v", code, sv)
	}
	if code := c.do("POST", "/api/v1/servers/"+id+"/local-db/test", nil, &res); code != 200 || !res.OK || res.Tables != 1 {
		t.Fatalf("real file: %d %+v", code, res)
	}
	if code := c.do("PATCH", "/api/v1/servers/"+id, map[string]any{"name": "ldb2", "url": "http://192.168.1.5:8096", "local_db_path": ""}, &sv); code != 200 || sv.LocalDBPath != "" {
		t.Fatalf("patch clear: %d %+v", code, sv)
	}
	if code := c.do("POST", "/api/v1/servers/"+id+"/local-db/test", nil, &res); code != 200 || res.OK {
		t.Fatalf("cleared: %d %+v", code, res)
	}
	if code := e.client().do("POST", "/api/v1/servers/"+id+"/local-db/test", nil, nil); code != 401 {
		t.Fatalf("anon: %d", code)
	}
}

func TestServerLocalDBPostgresIsSecret(t *testing.T) {
	e := newEnv(t)
	c := e.admin()
	const dsn = "postgres://waywatch:s3cretpw@127.0.0.1:1/silo"
	body := func(v string) map[string]any {
		return map[string]any{"name": "pg", "provider": "jellyfin", "url": "http://192.168.1.5:8096", "api_key": "good-key", "local_db_path": v}
	}
	if code := c.do("POST", "/api/v1/servers", body("postgres://host"), nil); code != 400 {
		t.Fatalf("no database name: %d", code)
	}
	var sv struct {
		ID       int64  `json:"id"`
		Path     string `json:"local_db_path"`
		Secret   bool   `json:"local_db_secret"`
		Redacted string `json:"local_db_redacted"`
	}
	if code := c.do("POST", "/api/v1/servers", body(dsn), &sv); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if sv.Path != "" || !sv.Secret || sv.Redacted != "postgres://waywatch@127.0.0.1:1/silo" {
		t.Fatalf("%+v", sv)
	}
	id := itoa(sv.ID)
	raw := func(method, path string, in any) string {
		var m json.RawMessage
		c.do(method, path, in, &m)
		return string(m)
	}
	for _, out := range []string{raw("GET", "/api/v1/servers", nil), raw("GET", "/api/v1/servers/"+id, nil)} {
		if strings.Contains(out, "s3cretpw") {
			t.Fatalf("password leaked: %s", out)
		}
	}
	// Stored encrypted; the plaintext column holds nothing; the config gets the secret.
	var plain string
	var enc []byte
	if err := e.db.R.QueryRow(`SELECT local_db_path, local_db_enc FROM servers WHERE id=?`, sv.ID).Scan(&plain, &enc); err != nil {
		t.Fatal(err)
	}
	if plain != "" || len(enc) == 0 || strings.Contains(string(enc), "s3cretpw") {
		t.Fatalf("storage: %q %d", plain, len(enc))
	}
	box, _ := security.NewSecretBox(make([]byte, 32))
	_, cfg, err := servers.NewStore(e.db, box).ProviderConfig(context.Background(), sv.ID)
	if err != nil || cfg.LocalDB != dsn {
		t.Fatalf("config: %v %q", err, cfg.LocalDB)
	}
	// PostgreSQL is valid storage but the Jellyfin adapter requires a SQLite
	// file. The feature diagnostic must reject the wrong engine without
	// echoing the encrypted URL or its password.
	var res struct {
		OK      bool   `json:"ok"`
		Message string `json:"message"`
	}
	if code := c.do("POST", "/api/v1/servers/"+id+"/local-db/test", nil, &res); code != 200 || res.OK || res.Message != "This provider's local reads require a SQLite database file." || strings.Contains(res.Message, "s3cretpw") {
		t.Fatalf("test: %d %+v", code, res)
	}
	// Omitted keeps the secret; a path replaces it; empty clears.
	patch := func(extra map[string]any) int {
		m := map[string]any{"name": "pg", "url": "http://192.168.1.5:8096"}
		for k, v := range extra {
			m[k] = v
		}
		return c.do("PATCH", "/api/v1/servers/"+id, m, &sv)
	}
	if code := patch(nil); code != 200 || !sv.Secret {
		t.Fatalf("keep: %d %+v", code, sv)
	}
	if code := patch(map[string]any{"local_db_path": "/media-db/x.db"}); code != 200 || sv.Secret || sv.Redacted != "" || sv.Path != "/media-db/x.db" {
		t.Fatalf("switch to path: %d %+v", code, sv)
	}
	if code := patch(map[string]any{"local_db_path": dsn}); code != 200 || !sv.Secret || sv.Path != "" {
		t.Fatalf("switch to pg: %d %+v", code, sv)
	}
	if code := patch(map[string]any{"local_db_path": ""}); code != 200 || sv.Secret || sv.Redacted != "" {
		t.Fatalf("clear: %d %+v", code, sv)
	}
	_, cfg, _ = servers.NewStore(e.db, box).ProviderConfig(context.Background(), sv.ID)
	if cfg.LocalDB != "" {
		t.Fatalf("cleared config: %q", cfg.LocalDB)
	}
}
