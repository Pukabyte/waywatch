package database

import (
	"context"
	"testing"
)

// The migration must be quick and keep the old rows, which are moved after
// the start (internal/itemtags).
func TestMigration0029KeepsLibraryTags(t *testing.T) {
	ctx := context.Background()
	db := openRaw(t)
	if err := migrateTo(ctx, db, 28); err != nil {
		t.Fatal(err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	count := func(q string, want int) {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, q).Scan(&n); err != nil || n != want {
			t.Fatalf("%s = %d, %v; want %d", q, n, err, want)
		}
	}
	exec(`INSERT INTO servers(id,name,provider,url,credential_enc,created_at,updated_at) VALUES(1,'s','emby','http://s',x'00',1,1)`)
	exec(`INSERT INTO library_items(id,server_id,remote_id,item_type,first_seen_at,last_seen_at) VALUES(1,1,'a','movie',1,1),(2,1,'b','movie',1,1)`)
	exec(`INSERT INTO library_item_tags VALUES(1,'genre','Drama'),(1,'actor','Ann'),(2,'genre','Drama')`)
	if err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	count(`SELECT COUNT(*) FROM library_item_tags`, 3)
	count(`SELECT COUNT(*) FROM library_item_names`, 0)
	count(`SELECT COUNT(*) FROM sqlite_schema WHERE name IN ('library_items_added','library_items_present','library_item_tags_name')`, 0)
	exec(`INSERT INTO library_names(id,kind,name) VALUES(1,1,'Drama')`)
	exec(`INSERT INTO library_item_names VALUES(2,1,1)`)
	// Both tables follow their item.
	exec(`DELETE FROM library_items WHERE id=1`)
	count(`SELECT COUNT(*) FROM library_item_tags`, 1)
	exec(`DELETE FROM servers`)
	count(`SELECT COUNT(*) FROM library_item_tags`, 0)
	count(`SELECT COUNT(*) FROM library_item_names`, 0)
}
