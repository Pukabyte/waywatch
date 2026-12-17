package benchdata

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

// PlaysFromEnv returns WAYWATCH_BENCH_PLAYS, or def when it is unset. It
// sizes the synthetic dataset benchmarks run against.
func PlaysFromEnv(def int) int {
	if v := os.Getenv("WAYWATCH_BENCH_PLAYS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}

// CacheDir is where generated datasets are kept between runs:
// WAYWATCH_BENCH_CACHE, or waywatch-bench under the system temp directory.
// Large datasets take gigabytes; delete the directory when done.
func CacheDir() string {
	if d := os.Getenv("WAYWATCH_BENCH_CACHE"); d != "" {
		return d
	}
	return filepath.Join(os.TempDir(), "waywatch-bench")
}

// File returns the path of a cached database holding the dataset described
// by spec, generating it first if needed. Concurrent callers (for example
// test binaries of several packages) may generate it twice; the last one to
// finish wins and the result is the same.
func File(ctx context.Context, spec Spec) (string, error) {
	dir := CacheDir()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "synthetic-"+spec.Key()+".db")
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	tmpDir, err := os.MkdirTemp(dir, "gen-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)
	tmp := filepath.Join(tmpDir, "w.db")
	db, err := database.Open(ctx, tmp)
	if err != nil {
		return "", err
	}
	if spec.Now.IsZero() {
		spec.Now = time.Now().Truncate(time.Minute)
	}
	if _, err := Generate(ctx, db, spec); err != nil {
		db.Close()
		return "", err
	}
	if err := db.Close(); err != nil { // checkpoints the WAL into the file
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		if _, serr := os.Stat(path); serr == nil {
			return path, nil // another process finished first
		}
		return "", err
	}
	return path, nil
}

// Open opens a database with the dataset for a benchmark or test. With
// private false the cached file itself is opened, so the caller must not
// write to it; with private true the caller gets its own copy in a
// temporary directory and may modify it freely.
func Open(tb testing.TB, spec Spec, private bool) (*database.DB, *Result) {
	tb.Helper()
	ctx := context.Background()
	path, err := File(ctx, spec)
	if err != nil {
		tb.Fatalf("benchdata: %v", err)
	}
	if private {
		dst := filepath.Join(tb.TempDir(), "w.db")
		if err := copyFile(path, dst); err != nil {
			tb.Fatalf("benchdata: copy: %v", err)
		}
		path = dst
	}
	db, err := database.Open(ctx, path)
	if err != nil {
		tb.Fatalf("benchdata: open: %v", err)
	}
	tb.Cleanup(func() { db.Close() })
	res, err := Load(ctx, db)
	if err != nil || res == nil {
		tb.Fatalf("benchdata: %s is not a synthetic dataset (%v)", path, err)
	}
	return db, res
}

// CopyTo copies the cached dataset for spec to dst (a new database file).
func CopyTo(ctx context.Context, spec Spec, dst string) error {
	path, err := File(ctx, spec)
	if err != nil {
		return err
	}
	return copyFile(path, dst)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("close %s: %w", dst, err)
	}
	return nil
}
