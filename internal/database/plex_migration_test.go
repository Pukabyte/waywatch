package database

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

// openRaw opens a writer connection without running migrations.
func openRaw(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", dsn(filepath.Join(t.TempDir(), "m.db"), false, 0))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func TestMigration0019AllowsPlexOnPopulatedDatabase(t *testing.T) {
	ctx := context.Background()
	db := openRaw(t)
	if err := migrateTo(ctx, db, 18); err != nil {
		t.Fatal(err)
	}
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// Before 0019, plex is refused.
	if _, err := db.ExecContext(ctx, `INSERT INTO servers(name,provider,url,credential_enc,created_at,updated_at) VALUES('p','plex','http://p',x'00',1,1)`); err == nil {
		t.Fatal("plex accepted before migration 0019")
	}
	// A trigger and an index on servers must survive the rebuild.
	mustExec(`CREATE INDEX servers_name_test ON servers(name)`)
	mustExec(`CREATE TABLE servers_audit_test(server_id INTEGER, at INTEGER)`)
	mustExec(`CREATE TRIGGER servers_audit_trg AFTER UPDATE ON servers BEGIN INSERT INTO servers_audit_test VALUES(NEW.id, 1); END`)
	mustExec(`CREATE VIEW servers_view_test AS SELECT id, name FROM servers`)
	for i, prov := range []string{"emby", "jellyfin", "silo"} {
		mustExec(`INSERT INTO servers(id,name,provider,url,credential_enc,remote_id,capabilities,inventory_baseline_at,created_at,updated_at)
			VALUES(?,?,?,?,x'0102',?,'{"sessions":{"support":"native"}}',?,?,?)`, i+1, "S"+prov, prov, "http://"+prov, "rid-"+prov, 42+i, 100+i, 200+i)
		mustExec(`INSERT INTO server_checks(server_id,ts,ok) VALUES(?,1,1)`, i+1)
		mustExec(`INSERT INTO media_users(server_id,remote_id,name,first_seen_at,last_seen_at) VALUES(?,'u1','User',1,1)`, i+1)
	}
	var before string
	db.QueryRowContext(ctx, `SELECT group_concat(id||'|'||name||'|'||provider||'|'||url||'|'||hex(credential_enc)||'|'||remote_id||'|'||capabilities||'|'||inventory_baseline_at||'|'||created_at||'|'||updated_at, ';') FROM servers ORDER BY id`).Scan(&before)

	if err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	var after string
	db.QueryRowContext(ctx, `SELECT group_concat(id||'|'||name||'|'||provider||'|'||url||'|'||hex(credential_enc)||'|'||remote_id||'|'||capabilities||'|'||inventory_baseline_at||'|'||created_at||'|'||updated_at, ';') FROM servers ORDER BY id`).Scan(&after)
	if before == "" || before != after {
		t.Fatalf("rows changed:\n%s\n%s", before, after)
	}
	var n int
	db.QueryRowContext(ctx, `SELECT COUNT(*) FROM server_checks`).Scan(&n)
	if n != 3 {
		t.Fatalf("server_checks = %d (children lost)", n)
	}
	// plex is accepted, other values are still refused.
	mustExec(`INSERT INTO servers(id,name,provider,url,credential_enc,created_at,updated_at) VALUES(4,'p','plex','http://p',x'00',1,1)`)
	if _, err := db.ExecContext(ctx, `INSERT INTO servers(name,provider,url,credential_enc,created_at,updated_at) VALUES('b','bogus','http://b',x'00',1,1)`); err == nil {
		t.Fatal("bogus provider accepted")
	}
	// Index, trigger and view were recreated.
	for _, name := range []string{"servers_name_test", "servers_audit_trg", "servers_view_test"} {
		var c int
		db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_schema WHERE name=?`, name).Scan(&c)
		if c != 1 {
			t.Errorf("%s missing after rebuild", name)
		}
	}
	mustExec(`UPDATE servers SET name='renamed' WHERE id=1`)
	db.QueryRowContext(ctx, `SELECT COUNT(*) FROM servers_audit_test`).Scan(&n)
	if n != 1 {
		t.Errorf("trigger fired %d times", n)
	}
	// Foreign keys are enforced again and still cascade.
	var fk int
	db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk)
	if fk != 1 {
		t.Fatal("foreign keys left off")
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO server_checks(server_id,ts,ok) VALUES(99,1,1)`); err == nil {
		t.Fatal("dangling server_id accepted")
	}
	mustExec(`DELETE FROM servers WHERE id=2`)
	db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_users WHERE server_id=2`).Scan(&n)
	if n != 0 {
		t.Fatal("cascade no longer works")
	}
	// Child tables still reference servers by name.
	var childSQL string
	db.QueryRowContext(ctx, `SELECT sql FROM sqlite_schema WHERE name='server_checks'`).Scan(&childSQL)
	if !strings.Contains(childSQL, "REFERENCES servers(id)") {
		t.Fatalf("child definition changed: %s", childSQL)
	}
	var ic string
	db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&ic)
	if ic != "ok" {
		t.Fatalf("integrity_check = %s", ic)
	}
	// Running again is a no-op.
	if err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
}

func TestServersAllowPlexIdempotent(t *testing.T) {
	ctx := context.Background()
	db := openRaw(t)
	if err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := serversAllowPlex(ctx, tx); err != nil {
		t.Fatal(err)
	}
	var def string
	tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_schema WHERE name='servers'`).Scan(&def)
	if strings.Count(def, "'plex'") != 1 {
		t.Fatalf("definition = %s", def)
	}
}

func TestUnknownProcedureFails(t *testing.T) {
	if _, _, err := procedureOf(migration{name: "x.sql", sql: "-- waywatch:procedure nope\n"}); err == nil {
		t.Fatal("unknown procedure accepted")
	}
}
