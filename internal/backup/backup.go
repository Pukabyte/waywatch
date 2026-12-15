// Package backup creates, verifies, lists and restores database backups.
//
// Backups use SQLite's VACUUM INTO, which writes a transactionally consistent
// copy while the application keeps running. Each backup is opened afterwards
// and checked with PRAGMA integrity_check before it is reported as good.
//
// The credential encryption key (secret.key) is deliberately NOT inside the
// backup file: keep it separately. Without it, restored media server API keys
// cannot be decrypted (everything else still works).
package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

// Info describes one backup file.
type Info struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
	CreatedAt int64  `json:"created_at"`
}

// Manager handles backups in one directory.
type Manager struct {
	db  *database.DB
	dir string
	// Keep is how many automatic backups to retain.
	Keep int
}

// New creates a manager.
func New(db *database.DB, dir string) *Manager { return &Manager{db: db, dir: dir, Keep: 7} }

var validName = regexp.MustCompile(`^waywatch-\d{8}-\d{6}(-manual|-auto)\.db$`)

// ValidName reports whether name is a backup file name this package creates.
// It prevents path traversal when names come from API requests.
func ValidName(name string) bool { return validName.MatchString(name) }

// Create writes a new backup and verifies it. kind is "manual" or "auto".
func (m *Manager) Create(ctx context.Context, kind string) (*Info, error) {
	if kind != "manual" && kind != "auto" {
		return nil, errors.New("kind must be manual or auto")
	}
	if err := os.MkdirAll(m.dir, 0o750); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	name := fmt.Sprintf("waywatch-%s-%s.db", now.Format("20060102-150405"), kind)
	final := filepath.Join(m.dir, name)
	tmp := final + ".partial"
	_ = os.Remove(tmp)
	// VACUUM INTO takes a path literal; the name is generated above, never user input.
	if _, err := m.db.W.ExecContext(ctx, `VACUUM INTO '`+strings.ReplaceAll(filepath.ToSlash(tmp), "'", "''")+`'`); err != nil {
		_ = os.Remove(tmp)
		return nil, fmt.Errorf("write backup: %w", err)
	}
	if err := Verify(ctx, tmp); err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	st, err := os.Stat(final)
	if err != nil {
		return nil, err
	}
	if kind == "auto" {
		m.prune()
	}
	return &Info{Name: name, SizeBytes: st.Size(), CreatedAt: now.UnixMilli()}, nil
}

// Verify opens a database file read-only and runs integrity and schema checks.
func Verify(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=query_only(1)")
	if err != nil {
		return err
	}
	defer db.Close()
	var res string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&res); err != nil {
		return fmt.Errorf("integrity check: %w", err)
	}
	if res != "ok" {
		return fmt.Errorf("integrity check failed: %s", res)
	}
	var v int
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&v); err != nil || v < 1 {
		return errors.New("file is not a Waywatch database")
	}
	return nil
}

// List returns backups, newest first.
func (m *Manager) List() ([]Info, error) {
	entries, err := os.ReadDir(m.dir)
	if errors.Is(err, os.ErrNotExist) {
		return []Info{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Info{}
	for _, e := range entries {
		if e.IsDir() || !ValidName(e.Name()) {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, Info{Name: e.Name(), SizeBytes: fi.Size(), CreatedAt: fi.ModTime().UnixMilli()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// Open returns a reader for a backup file by name.
func (m *Manager) Open(name string) (*os.File, error) {
	if !ValidName(name) {
		return nil, os.ErrNotExist
	}
	return os.Open(filepath.Join(m.dir, name))
}

// Delete removes a backup by name.
func (m *Manager) Delete(name string) error {
	if !ValidName(name) {
		return os.ErrNotExist
	}
	return os.Remove(filepath.Join(m.dir, name))
}

func (m *Manager) prune() {
	list, err := m.List()
	if err != nil {
		return
	}
	kept := 0
	for _, b := range list {
		if !strings.HasSuffix(b.Name, "-auto.db") {
			continue
		}
		kept++
		if kept > m.Keep {
			_ = os.Remove(filepath.Join(m.dir, b.Name))
		}
	}
}

// Schedule creates an automatic backup every interval until ctx ends.
func (m *Manager) Schedule(ctx context.Context, every time.Duration, onErr func(error)) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if _, err := m.Create(ctx, "auto"); err != nil && onErr != nil {
				onErr(err)
			}
		}
	}
}

// Restore replaces the database at dbPath with the backup at src. Waywatch
// must NOT be running. The current database is kept as <db>.pre-restore-<time>.
func Restore(ctx context.Context, src, dbPath string) (string, error) {
	if err := Verify(ctx, src); err != nil {
		return "", fmt.Errorf("refusing to restore: %w", err)
	}
	keep := ""
	if _, err := os.Stat(dbPath); err == nil {
		keep = dbPath + ".pre-restore-" + time.Now().UTC().Format("20060102-150405")
		if err := os.Rename(dbPath, keep); err != nil {
			return "", fmt.Errorf("move current database aside: %w", err)
		}
		for _, suffix := range []string{"-wal", "-shm"} {
			if _, err := os.Stat(dbPath + suffix); err == nil {
				_ = os.Rename(dbPath+suffix, keep+suffix)
			}
		}
	}
	in, err := os.Open(src)
	if err != nil {
		return keep, err
	}
	defer in.Close()
	tmp := dbPath + ".restoring"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return keep, err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return keep, err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return keep, err
	}
	out.Close()
	if err := os.Rename(tmp, dbPath); err != nil {
		return keep, err
	}
	return keep, nil
}
