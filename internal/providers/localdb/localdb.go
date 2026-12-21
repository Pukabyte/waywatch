// Package localdb is the shared plumbing for adapters that can read a media
// server's own SQLite database instead of calling its API.
//
// The owner points a server at the database file (mounted read-only into the
// Waywatch container). Adapters read library, user and history data from it,
// which is much faster than paging an API, and fall back to the API whenever
// the file is missing, locked or does not look like the schema they expect.
// Live sessions are never read this way: they only exist in the server's
// memory, so they always come from the API or WebSocket.
package localdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// ErrUnavailable means the database cannot be used right now (missing, locked,
// unreadable or an unrecognised schema). Callers fall back to the API.
var ErrUnavailable = errors.New("local database unavailable")

// Open opens the SQLite file at path read-only. The connection can never
// write: the URI is mode=ro and query_only is set on every connection.
func Open(path string) (*sql.DB, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("%w: no path configured", ErrUnavailable)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	st, err := os.Stat(abs)
	if err != nil || st.IsDir() {
		return nil, fmt.Errorf("%w: %s is not a readable file", ErrUnavailable, filepath.Base(abs))
	}
	q := url.Values{}
	q.Set("mode", "ro")
	q.Add("_pragma", "busy_timeout(3000)")
	q.Add("_pragma", "query_only(1)")
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs), RawQuery: q.Encode()}
	if len(abs) > 1 && abs[1] == ':' { // Windows drive letter
		u.Path = "/" + u.Path
	}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	db.SetMaxOpenConns(2)
	db.SetConnMaxLifetime(5 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return db, nil
}

// RequireTables returns an ErrUnavailable error naming the first table that is
// missing, so an adapter can refuse a database from a schema it does not know.
func RequireTables(ctx context.Context, db *sql.DB, tables ...string) error {
	for _, t := range tables {
		var n int
		err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type IN ('table','view') AND name = ? COLLATE NOCASE`, t).Scan(&n)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		if n == 0 {
			return fmt.Errorf("%w: table %q not found (unsupported server version?)", ErrUnavailable, t)
		}
	}
	return nil
}

// RequireColumns checks that table has every named column.
func RequireColumns(ctx context.Context, db *sql.DB, table string, cols ...string) error {
	rows, err := db.QueryContext(ctx, `SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer rows.Close()
	have := map[string]bool{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		have[strings.ToLower(n)] = true
	}
	for _, c := range cols {
		if !have[strings.ToLower(c)] {
			return fmt.Errorf("%w: column %s.%s not found (unsupported server version?)", ErrUnavailable, table, c)
		}
	}
	return rows.Err()
}

var (
	warnMu   sync.Mutex
	warnedAt = map[string]time.Time{}
)

// Try runs the local read; if it fails with anything, it logs one warning per
// minute per name and runs the API read instead. local may be nil (feature off).
func Try[T any](log *slog.Logger, name string, local func() (T, error), api func() (T, error)) (T, error) {
	if local == nil {
		return api()
	}
	v, err := local()
	if err == nil {
		return v, nil
	}
	warnMu.Lock()
	if time.Since(warnedAt[name]) > time.Minute {
		warnedAt[name] = time.Now()
		if log != nil {
			log.Warn("local database read failed; using the API", "read", name, "err", err)
		}
	}
	warnMu.Unlock()
	return api()
}
