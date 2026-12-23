// Package database opens the SQLite database and applies schema migrations.
//
// SQLite allows one writer at a time. Waywatch therefore keeps two pools: a
// single-connection writer and a small reader pool, both in WAL mode, so
// dashboard reads never queue behind history writes.
package database

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver (no cgo, cross-compiles everywhere)

	"github.com/TaakoOfficial/waywatch/migrations"
)

// DB bundles the writer and reader pools.
type DB struct {
	W *sql.DB // single connection; use for every write
	R *sql.DB // read-only pool
}

// Option changes how Open sets up the database.
type Option func(*options)

type options struct{ cacheMB int }

// WithCache sets the memory, in MiB, that the page caches of all connections
// may use together. Without it every connection keeps SQLite's small default,
// which is enough for tools and tests.
func WithCache(totalMB int) Option { return func(o *options) { o.cacheMB = totalMB } }

// cachePageBytes is the process memory one cached 4 KiB page really takes.
// With its header a page is just over 4 KiB, which the SQLite driver's
// allocator rounds up to 8 KiB, seven to a 64 KiB block. SQLite's own
// accounting (a negative cache_size) leaves that out and would use more than
// twice the memory asked for.
const cachePageBytes = 64 << 10 / 7

// cachePages is each connection's cache_size in pages: an equal share of the
// total for the writer and every reader. 0 keeps SQLite's default.
func (o options) cachePages() int {
	return o.cacheMB << 20 / (1 + ReadConns()) / cachePageBytes
}

func dsn(path string, readonly bool, cachePages int) string {
	q := url.Values{}
	if cachePages > 0 {
		q.Add("_pragma", fmt.Sprintf("cache_size(%d)", cachePages))
	}
	for _, p := range []string{
		"journal_mode(WAL)",
		"busy_timeout(10000)",
		"foreign_keys(1)",
		"synchronous(NORMAL)",
		"temp_store(MEMORY)",
	} {
		q.Add("_pragma", p)
	}
	if readonly {
		q.Add("_pragma", "query_only(1)")
	} else {
		q.Set("_txlock", "immediate")
	}
	return "file:" + filepath.ToSlash(path) + "?" + q.Encode()
}

// Open opens (creating if necessary) the database at path and migrates it.
func Open(ctx context.Context, path string, opts ...Option) (*DB, error) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	w, err := sql.Open("sqlite", dsn(path, false, o.cachePages()))
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	w.SetMaxIdleConns(1)
	w.SetConnMaxLifetime(0)
	if err := w.PingContext(ctx); err != nil {
		w.Close()
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := Migrate(ctx, w); err != nil {
		w.Close()
		return nil, err
	}
	r, err := sql.Open("sqlite", dsn(path, true, o.cachePages()))
	if err != nil {
		w.Close()
		return nil, err
	}
	n := ReadConns()
	r.SetMaxOpenConns(n)
	r.SetMaxIdleConns(n)
	r.SetConnMaxIdleTime(5 * time.Minute)
	return &DB{W: w, R: r}, nil
}

// ReadConns is the size of the read pool: the number of CPUs, between 2
// and 4. Queries that split their work into parts run at most this many at
// once.
func ReadConns() int {
	return min(max(runtime.NumCPU(), 2), 4)
}

// Close closes both pools, checkpointing the WAL first.
func (d *DB) Close() error {
	_, _ = d.W.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	err1 := d.R.Close()
	err2 := d.W.Close()
	if err1 != nil {
		return err1
	}
	return err2
}

// Tx runs fn in a write transaction.
func (d *DB) Tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

var migrationName = regexp.MustCompile(`^(\d{4})_[a-z0-9_]+\.sql$`)

type migration struct {
	version int
	name    string
	sql     string
}

func loadMigrations() ([]migration, error) {
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		return nil, err
	}
	var out []migration
	for _, e := range entries {
		m := migrationName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		v, _ := strconv.Atoi(m[1])
		b, err := fs.ReadFile(migrations.FS, e.Name())
		if err != nil {
			return nil, err
		}
		out = append(out, migration{version: v, name: e.Name(), sql: string(b)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	for i := 1; i < len(out); i++ {
		if out[i].version == out[i-1].version {
			return nil, fmt.Errorf("duplicate migration version %d", out[i].version)
		}
	}
	return out, nil
}

// Migrate applies every pending migration, each in its own transaction.
func Migrate(ctx context.Context, db *sql.DB) error { return migrateTo(ctx, db, 0) }

// migrateTo applies pending migrations up to and including version max (0
// means all).
func migrateTo(ctx context.Context, db *sql.DB, max int) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at INTEGER NOT NULL)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	ms, err := loadMigrations()
	if err != nil {
		return err
	}
	var current int
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&current); err != nil {
		return err
	}
	if len(ms) > 0 && current > ms[len(ms)-1].version {
		return fmt.Errorf("database schema version %d is newer than this Waywatch build supports (%d); upgrade Waywatch or restore a backup", current, ms[len(ms)-1].version)
	}
	for _, m := range ms {
		if m.version <= current {
			continue
		}
		if max > 0 && m.version > max {
			break
		}
		if err := apply(ctx, db, m); err != nil {
			return err
		}
	}
	return nil
}

// apply runs one migration in a transaction on a dedicated connection. A
// migration that names a procedure (see procedures.go) runs that Go code
// with foreign key enforcement switched off for the duration, as SQLite's
// table rebuild procedure requires; foreign keys are checked before commit
// and switched back on afterwards.
func apply(ctx context.Context, db *sql.DB, m migration) (err error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	proc, hasProc, err := procedureOf(m)
	if err != nil {
		return err
	}
	if hasProc {
		if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys=OFF`); err != nil {
			return err
		}
		defer func() {
			if _, ferr := conn.ExecContext(context.WithoutCancel(ctx), `PRAGMA foreign_keys=ON`); ferr != nil && err == nil {
				err = ferr
			}
		}()
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if hasProc {
		err = proc(ctx, tx)
		if err == nil {
			err = foreignKeyCheck(ctx, tx)
		}
	} else {
		_, err = tx.ExecContext(ctx, m.sql)
	}
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("migration %s: %w", m.name, err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version,name,applied_at) VALUES(?,?,?)`,
		m.version, m.name, time.Now().UnixMilli()); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migration %s: %w", m.name, err)
	}
	return nil
}

// SchemaVersion returns the latest applied migration version.
func (d *DB) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	err := d.R.QueryRowContext(ctx, `SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&v)
	return v, err
}

// NowMS is the current time in Unix milliseconds.
func NowMS() int64 { return time.Now().UnixMilli() }

// NullInt converts a *int64 to a value suitable for a nullable column.
func NullInt(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}
