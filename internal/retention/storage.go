package retention

import (
	"context"
	"os"
	"sort"
	"strings"
	"time"
)

// TableRows is the row count of one table.
type TableRows struct {
	Name string `json:"name"`
	Rows int64  `json:"rows"`
}

// Storage describes the database file.
type Storage struct {
	// DatabaseBytes is the size of the database (page count x page size),
	// including changes not yet checkpointed from the write-ahead log.
	DatabaseBytes int64 `json:"database_bytes"`
	// WALBytes is the size of the write-ahead log (folded back into the
	// database at checkpoints).
	WALBytes int64 `json:"wal_bytes"`
	// FreeBytes is space inside the file that pruning freed. SQLite reuses
	// it for new rows; Compact returns it to the file system.
	FreeBytes int64 `json:"free_bytes"`
	// AutoVacuum is SQLite's auto_vacuum mode: none, full or incremental.
	AutoVacuum string      `json:"auto_vacuum"`
	Tables     []TableRows `json:"tables"`
	ElapsedMS  int64       `json:"elapsed_ms"`
}

// Storage measures the database and counts the rows of every table.
func (m *Manager) Storage(ctx context.Context) (*Storage, error) {
	start := time.Now()
	st := &Storage{Tables: []TableRows{}}
	var pageSize, pages, free, mode int64
	for _, q := range []struct {
		sql string
		dst *int64
	}{
		{`PRAGMA page_size`, &pageSize}, {`PRAGMA page_count`, &pages}, {`PRAGMA freelist_count`, &free}, {`PRAGMA auto_vacuum`, &mode},
	} {
		if err := m.db.R.QueryRowContext(ctx, q.sql).Scan(q.dst); err != nil {
			return nil, err
		}
	}
	st.DatabaseBytes = pageSize * pages
	st.FreeBytes = pageSize * free
	st.AutoVacuum = map[int64]string{0: "none", 1: "full", 2: "incremental"}[mode]
	// DatabaseBytes is the logical size (pages), which includes changes still
	// in the write-ahead log; the file on disk catches up at checkpoints.
	if path := m.dbPath(ctx); path != "" {
		if fi, err := os.Stat(path + "-wal"); err == nil {
			st.WALBytes = fi.Size()
		}
	}
	// Ordinary tables only: the search index is a virtual table that cannot
	// be counted, and its shadow tables hold index pages, not rows.
	rows, err := m.db.R.QueryContext(ctx, `SELECT name FROM pragma_table_list WHERE schema='main' AND type='table' AND name NOT LIKE 'sqlite\_%' ESCAPE '\' ORDER BY name`)
	if err != nil {
		return nil, err
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return nil, err
		}
		names = append(names, n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, n := range names {
		var c int64
		// Table names come from the schema; quote them as identifiers.
		if err := m.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM "`+strings.ReplaceAll(n, `"`, `""`)+`"`).Scan(&c); err != nil {
			return nil, err
		}
		st.Tables = append(st.Tables, TableRows{Name: n, Rows: c})
	}
	sort.SliceStable(st.Tables, func(i, j int) bool { return st.Tables[i].Rows > st.Tables[j].Rows })
	st.ElapsedMS = time.Since(start).Milliseconds()
	return st, nil
}

// dbPath returns the main database file path, or "" for in-memory databases.
func (m *Manager) dbPath(ctx context.Context) string {
	rows, err := m.db.R.QueryContext(ctx, `PRAGMA database_list`)
	if err != nil {
		return ""
	}
	defer rows.Close()
	for rows.Next() {
		var seq int
		var name, file string
		if rows.Scan(&seq, &name, &file) == nil && name == "main" {
			return file
		}
	}
	return ""
}

// Compact rewrites the database without its free space (VACUUM) and switches
// it to incremental auto-vacuum, so later pruning runs give freed space back
// to the file system on their own. Writes wait while it runs, and it needs
// temporary disk space up to the size of the database.
func (m *Manager) Compact(ctx context.Context) (before, after *Storage, err error) {
	if !m.busy.TryLock() {
		return nil, nil, ErrRunning
	}
	defer m.busy.Unlock()
	if before, err = m.Storage(ctx); err != nil {
		return nil, nil, err
	}
	for _, q := range []string{`PRAGMA auto_vacuum = INCREMENTAL`, `VACUUM`, `PRAGMA wal_checkpoint(TRUNCATE)`} {
		if _, err := m.db.W.ExecContext(ctx, q); err != nil {
			return before, nil, err
		}
	}
	after, err = m.Storage(ctx)
	return before, after, err
}
