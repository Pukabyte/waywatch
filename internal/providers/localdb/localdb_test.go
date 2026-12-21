package localdb

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func makeDB(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "media.db")
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE items (id INTEGER PRIMARY KEY, title TEXT); INSERT INTO items(title) VALUES ('a')`); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestOpenIsReadOnly(t *testing.T) {
	db, err := Open(makeDB(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM items`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("read: n=%d err=%v", n, err)
	}
	if _, err := db.Exec(`INSERT INTO items(title) VALUES ('b')`); err == nil {
		t.Fatal("write must fail on a read-only connection")
	}
	if _, err := db.Exec(`DROP TABLE items`); err == nil {
		t.Fatal("drop must fail on a read-only connection")
	}
}

func TestOpenMissingOrEmptyPath(t *testing.T) {
	for _, p := range []string{"", "  ", filepath.Join(t.TempDir(), "nope.db"), t.TempDir()} {
		if _, err := Open(p); !errors.Is(err, ErrUnavailable) {
			t.Errorf("Open(%q) err = %v, want ErrUnavailable", p, err)
		}
	}
}

func TestRequireTablesAndColumns(t *testing.T) {
	db, err := Open(makeDB(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := RequireTables(ctx, db, "ITEMS"); err != nil {
		t.Errorf("case-insensitive table match failed: %v", err)
	}
	if err := RequireTables(ctx, db, "items", "ghost"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("missing table err = %v", err)
	}
	if err := RequireColumns(ctx, db, "items", "id", "Title"); err != nil {
		t.Errorf("columns: %v", err)
	}
	if err := RequireColumns(ctx, db, "items", "nope"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("missing column err = %v", err)
	}
}

func TestTryFallsBackToAPI(t *testing.T) {
	api := func() (string, error) { return "api", nil }
	if v, _ := Try(nil, "t-nil", nil, api); v != "api" {
		t.Errorf("nil local = %q", v)
	}
	if v, _ := Try(nil, "t-ok", func() (string, error) { return "local", nil }, api); v != "local" {
		t.Errorf("ok local = %q", v)
	}
	if v, _ := Try(nil, "t-fail", func() (string, error) { return "", ErrUnavailable }, api); v != "api" {
		t.Errorf("failed local = %q", v)
	}
}
