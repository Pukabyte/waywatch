package database

import (
	"context"
	"testing"
)

// TestMigration0030QueuesExistingItems checks the upgrade of a database with
// library items: the migration only queues them (indexing a large library
// would hold up the start), and version numbers may skip.
func TestMigration0030QueuesExistingItems(t *testing.T) {
	ctx := context.Background()
	db := openRaw(t)
	if err := migrateTo(ctx, db, 28); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO servers(id,name,provider,url,credential_enc,created_at,updated_at) VALUES(1,'s','plex','http://s',x'00',1,1)`,
		`INSERT INTO library_items(id,server_id,remote_id,item_type,title,first_seen_at,last_seen_at)
			VALUES(3,1,'a','movie','Alpha',1,1),(7,1,'b','movie','Beta',1,1)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	var applied, queued, ids, indexed int
	if err := db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM schema_migrations WHERE version=30), COUNT(*), SUM(id), COUNT(indexed)
		FROM library_search_queue`).Scan(&applied, &queued, &ids, &indexed); err != nil {
		t.Fatal(err)
	}
	if applied != 1 || queued != 2 || ids != 10 || indexed != 0 {
		t.Fatalf("applied %d, queued %d (id sum %d), %d marked as indexed", applied, queued, ids, indexed)
	}
}

func TestTrigramMatch(t *testing.T) {
	for in, want := range map[string]string{
		"":         "",
		"ab":       "",
		"日本":       "",
		"abc":      `"abc"`,
		"abab ab":  `"aba" AND "bab" AND "ab " AND "b a" AND " ab"`,
		`a"b`:      `"a""b"`,
		"日本語":      `"日本語"`,
		"ab\x00cd": "",
		"abc\xff":  "",
	} {
		if got := TrigramMatch(in); got != want {
			t.Errorf("%q = %s, want %s", in, got, want)
		}
	}
}
