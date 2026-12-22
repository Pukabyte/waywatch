package emby

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/localdb"
)

// Local database reads (providers.Config.LocalDB).
//
// Playback Reporting history uses the plugin's documented schema. Optional
// movie/TV inventory reads use the schema-checked native library.db reader in
// local_catalog.go. Library configuration, users, devices and recently-added
// data stay on the API. Catalog and plugin handles are separate so configuring
// either sibling file does not disable the other feature.
// See docs/research/emby-local-catalog.md for observed mappings and limits.

// localRetry is the shortest time between attempts to open a database that
// failed to open.
const localRetry = time.Minute

// prDBName is the Playback Reporting plugin's database file.
const prDBName = "playback_reporting.db"

// localSource lazily opens the plugin database once and shares the handle.
type localSource struct {
	mu       sync.Mutex
	db       *sql.DB
	lastFail time.Time
	failErr  error
}

// prDB returns the open Playback Reporting database, opening it on first use
// and retrying a failed open at most once a minute.
func (p *Provider) prDB() (*sql.DB, error) {
	path := strings.TrimSpace(p.cfg.LocalDB)
	if path == "" {
		return nil, fmt.Errorf("%w: no path configured", localdb.ErrUnavailable)
	}
	// LocalDB may name library.db (or any file) in Emby's data directory, or
	// the plugin database itself.
	if !strings.EqualFold(filepath.Base(path), prDBName) {
		path = filepath.Join(filepath.Dir(path), prDBName)
	}
	s := &p.local
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db != nil {
		return s.db, nil
	}
	if s.failErr != nil && p.now().Sub(s.lastFail) < localRetry {
		return nil, s.failErr
	}
	db, err := localdb.Open(path)
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err = localdb.RequireTables(ctx, db, "PlaybackActivity"); err == nil {
			err = localdb.RequireColumns(ctx, db, "PlaybackActivity",
				"DateCreated", "UserId", "ItemId", "ItemType", "ItemName", "PlaybackMethod", "ClientName", "DeviceName", "PlayDuration")
		}
		if err != nil {
			db.Close()
		}
	}
	if err != nil {
		s.lastFail, s.failErr = p.now(), err
		return nil, err
	}
	s.db, s.failErr = db, nil
	return db, nil
}

func localDBDiagnostics(ctx context.Context, path string, _ *sql.DB) []providers.LocalDBFeature {
	libraryPath := path
	if !strings.EqualFold(filepath.Base(libraryPath), embyLibraryDB) {
		libraryPath = filepath.Join(filepath.Dir(libraryPath), embyLibraryDB)
	}
	catalog := providers.LocalDBFeature{Name: "library inventory", State: "fallback", Message: "Emby catalog schema is unavailable; inventory will use the API."}
	if catalogDB, err := localdb.Open(libraryPath); err == nil {
		defer catalogDB.Close()
		if validateLocalCatalog(ctx, catalogDB) == nil {
			catalog.State = "local"
			catalog.Message = "Movie/TV inventory schema is ready; Emby version compatibility is checked when reading."
		}
	}
	history := providers.LocalDBFeature{Name: "history imports", State: "local", Message: "Playback Reporting history is ready for local reads."}
	if !strings.EqualFold(filepath.Base(path), prDBName) {
		path = filepath.Join(filepath.Dir(path), prDBName)
	}
	db, err := localdb.Open(path)
	if err != nil {
		history.State = "fallback"
		history.Message = "Playback Reporting schema is unavailable; history imports will use the API."
	} else {
		defer db.Close()
		if err := localdb.RequireTables(ctx, db, "PlaybackActivity"); err != nil {
			history.State = "fallback"
			history.Message = "Playback Reporting schema is unavailable; history imports will use the API."
		} else if err := localdb.RequireColumns(ctx, db, "PlaybackActivity", "DateCreated", "UserId", "ItemId", "ItemType", "ItemName", "PlaybackMethod", "ClientName", "DeviceName", "PlayDuration"); err != nil {
			history.State = "fallback"
			history.Message = "Playback Reporting schema is unavailable; history imports will use the API."
		}
	}
	return []providers.LocalDBFeature{
		history,
		catalog,
		{Name: "library configuration", State: "api", Message: "Collection types and locations are read from the API."},
		{Name: "users and devices", State: "api", Message: "Emby account and device stores stay on the API."},
		{Name: "recently added", State: "api", Message: "Recently added items stay on the API."},
		{Name: "live sessions", State: "api", Message: "Live sessions exist only in server memory."},
	}
}

// Close releases the local database handle and catalog HTTP idle connections.
func (p *Provider) Close() error {
	if p.catalogClient != nil && p.catalogClient.HTTP != nil {
		p.catalogClient.HTTP.CloseIdleConnections()
	}
	var first error
	for _, s := range []*localSource{&p.local, &p.catalog} {
		s.mu.Lock()
		if s.db != nil {
			if err := s.db.Close(); err != nil && first == nil {
				first = err
			}
			s.db = nil
		}
		s.mu.Unlock()
	}
	return first
}

func (p *Provider) logger() *slog.Logger { return slog.Default() }

// localPlaybackReportingQuery runs the fixed SELECT that
// providers.ReadPlaybackReporting builds against the local database and
// returns it in the plugin's response shape (all cells as text; failures as an
// "Error" message so the shared reader's retry and column fallback apply).
func (p *Provider) localPlaybackReportingQuery(db *sql.DB) providers.PlaybackReportingQuery {
	return func(ctx context.Context, q string) ([]string, [][]string, string, error) {
		if !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(q)), "SELECT ") {
			return nil, nil, "", fmt.Errorf("%w: refusing a non-SELECT statement", localdb.ErrUnavailable)
		}
		rows, err := db.QueryContext(ctx, q)
		if err != nil {
			return nil, nil, "Error Running Query</br>" + err.Error(), nil
		}
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			return nil, nil, "Error Running Query</br>" + err.Error(), nil
		}
		var out [][]string
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				return nil, nil, "Error Running Query</br>" + err.Error(), nil
			}
			cells := make([]string, len(cols))
			for i, v := range vals {
				cells[i] = sqlText(v)
			}
			out = append(out, cells)
		}
		if err := rows.Err(); err != nil {
			return nil, nil, "Error Running Query</br>" + err.Error(), nil
		}
		return cols, out, "", nil
	}
}

// sqlText renders a cell the way the plugin does: as text. The driver turns
// DATETIME-declared text into time.Time, which is written back in the
// plugin's own layout (wall clock, no offset).
func sqlText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case time.Time:
		return x.Format("2006-01-02 15:04:05.9999999")
	}
	return fmt.Sprint(v)
}

// importHistoryLocal reads the plugin database. Errors before the first row
// is emitted are reported as local failures (the caller falls back to the
// API); a failure after rows were emitted is returned through late so the API
// is not read on top of a partial import.
func (p *Provider) importHistoryLocal(ctx context.Context, opts providers.HistoryImportOptions, names map[string]string,
	emit func(providers.HistoricalPlay) error, late *error) error {
	db, err := p.prDB()
	if err != nil {
		return err
	}
	emitted := false
	err = providers.ReadPlaybackReporting(ctx, p.localPlaybackReportingQuery(db), providers.PREmby, prSource, opts, names,
		func(h providers.HistoricalPlay) error {
			emitted = true
			return emit(h)
		})
	if err != nil && emitted {
		*late = err
		return nil
	}
	return err
}
