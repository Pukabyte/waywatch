package database

import (
	"context"
	"testing"
)

// TestMigration0032KeepsImportedProfiles checks that Silo plays imported
// before the column existed get the profile from their import details.
func TestMigration0032KeepsImportedProfiles(t *testing.T) {
	ctx := context.Background()
	db := openRaw(t)
	if err := migrateTo(ctx, db, 31); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO servers(id,name,provider,url,credential_enc,created_at,updated_at)
		VALUES(1,'s','silo','http://s',x'00',1,1),(2,'j','jellyfin','http://j',x'00',1,1)`); err != nil {
		t.Fatal(err)
	}
	plays := []struct {
		server           int
		provenance, want string
	}{
		{1, `{"extra":{"end_reason":"stopped","profile":"Kids"}}`, "Kids"},
		{1, `{"extra":{"profile":"00000000-0000-4000-8000-000000000201"}}`, ""},
		{1, `{"extra":{"end_reason":"stopped"}}`, ""},
		{1, `not json "profile": here`, ""},
		{2, `{"extra":{"profile":"Other"}}`, ""},
	}
	for i, p := range plays {
		if _, err := db.ExecContext(ctx, `INSERT INTO plays(id,server_id,user_name,started_at,last_seen_at,state,provenance) VALUES(?,?,'u',1,1,'ended',?)`,
			i+1, p.server, p.provenance); err != nil {
			t.Fatal(err)
		}
	}
	if err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	for i, p := range plays {
		var got string
		if err := db.QueryRowContext(ctx, `SELECT profile_name FROM plays WHERE id=?`, i+1).Scan(&got); err != nil || got != p.want {
			t.Errorf("%s: %q %v, want %q", p.provenance, got, err, p.want)
		}
	}
}
