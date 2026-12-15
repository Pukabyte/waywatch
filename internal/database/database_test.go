package database

import (
	"context"
	"path/filepath"
	"testing"
)

func TestOpenMigratesAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "t.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	v, err := db.SchemaVersion(ctx)
	if err != nil || v < 1 {
		t.Fatalf("version=%d err=%v", v, err)
	}
	var mode string
	if err := db.W.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode=%q err=%v", mode, err)
	}
	var fk int
	if err := db.R.QueryRow("PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys=%d err=%v", fk, err)
	}
	// Reader pool must refuse writes.
	if _, err := db.R.Exec("INSERT INTO settings(key,value,updated_at) VALUES('x','1',0)"); err == nil {
		t.Fatal("reader pool accepted a write")
	}
	db.Close()

	db, err = Open(ctx, path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer db.Close()
	var roles int
	db.R.QueryRow("SELECT COUNT(*) FROM roles").Scan(&roles)
	if roles != 3 {
		t.Fatalf("roles=%d, want 3 (migration re-applied?)", roles)
	}
}
