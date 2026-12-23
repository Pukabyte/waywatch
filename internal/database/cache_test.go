package database

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func cacheSize(t *testing.T, db *sql.DB) (n int) {
	t.Helper()
	if err := db.QueryRow(`PRAGMA cache_size`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCacheIsSharedByAllConnections(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "c.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if w, r := cacheSize(t, db.W), cacheSize(t, db.R); w != -2000 || r != -2000 {
		t.Fatalf("cache_size without the option = %d and %d, want SQLite's default", w, r)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	const total = 64
	if db, err = Open(ctx, path, WithCache(total)); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, r := cacheSize(t, db.W), cacheSize(t, db.R)
	if w != r {
		t.Fatalf("writer has %d pages, readers %d", w, r)
	}
	used := (w + r*db.R.Stats().MaxOpenConnections) * cachePageBytes
	if used > total<<20 || used < total<<20*99/100 {
		t.Fatalf("all connections may use %d bytes, want just under %d MiB", used, total)
	}
	// The per-page cost was measured for this page size.
	var page int
	if err := db.R.QueryRow(`PRAGMA page_size`).Scan(&page); err != nil || page != 4096 {
		t.Fatalf("page_size = %d (%v), want 4096", page, err)
	}
}

// Idle readers close, which frees their caches.
func TestIdleReadersClose(t *testing.T) {
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "c.db"), WithCache(16))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.R.SetConnMaxIdleTime(10 * time.Millisecond) // 5 minutes in Open
	cacheSize(t, db.R)
	for deadline := time.Now().Add(10 * time.Second); db.R.Stats().OpenConnections > 0; {
		if time.Now().After(deadline) {
			t.Fatal("an idle reader stayed open")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if db.R.Stats().MaxIdleTimeClosed == 0 {
		t.Fatal("the reader was not closed for being idle")
	}
}
