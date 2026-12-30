package silo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/localdb"
)

// Local database reads (providers.Config.LocalDB).
//
// Silo keeps its data in PostgreSQL. When LocalDB is a postgres:// URL, the
// library listing, libraries (with item counts), recently added, users and
// finished-play history are read from that database instead of the API. Every
// local read goes through localdb.Try, so any failure (cannot connect, schema
// differs, unexpected value) falls back to the API. The connection is opened
// read-only by localdb.OpenPostgres and nothing here writes. A LocalDB value
// that is not a PostgreSQL URL (for example a SQLite path) does not apply to
// Silo and is ignored.
//
// Not read locally: devices (Silo builds them from per-account stores, not one
// table), live sessions and anything that only exists in server memory.
// See docs/research/silo-api.md section 9 for the schema evidence.

const (
	// reopenAfterFailure is the minimum wait before reopening a database that
	// failed to open or failed a read.
	reopenAfterFailure = time.Minute
	// pagePause is the pause between two local queries of one scan, so a long
	// scan does not compete with playback for the database.
	pagePause = 25 * time.Millisecond
	// localMaxLimit caps the rows of one local library page.
	localMaxLimit = 500
	// schemaName is the schema Silo's migrations create its tables in.
	schemaName = "public"
)

// pgTable is one table and the columns a feature reads from it.
type pgTable struct {
	name string
	cols []string
}

// Schemas per feature: exactly the tables and columns the queries use.
var (
	itemsSchema = []pgTable{
		{"media_items", []string{"content_id", "type", "title", "year", "genres", "imdb_id", "tmdb_id", "tvdb_id"}},
		{"episodes", []string{"content_id", "series_id", "title", "season_number", "episode_number", "air_date", "imdb_id", "tmdb_id", "tvdb_id"}},
		{"media_item_libraries", []string{"content_id", "media_folder_id", "first_seen_at"}},
		{"episode_libraries", []string{"episode_id", "media_folder_id", "first_seen_at"}},
		{"media_folders", []string{"id", "enabled"}},
		{"media_files", []string{"id", "content_id", "episode_id", "media_folder_id", "resolution", "codec_video", "codec_audio",
			"hdr", "container", "bitrate", "file_size", "video_tracks", "audio_tracks", "missing_since", "extra_id"}},
		{"item_people", []string{"id", "content_id", "person_id", "kind", "sort_order"}},
		{"people", []string{"id", "name"}},
	}
	// itemsSinceSchema is the item listing plus the change-time columns the
	// incremental listing filters on.
	itemsSinceSchema = []pgTable{
		{"media_items", []string{"content_id", "type", "title", "year", "genres", "imdb_id", "tmdb_id", "tvdb_id", "updated_at"}},
		{"episodes", []string{"content_id", "series_id", "title", "season_number", "episode_number", "air_date", "imdb_id", "tmdb_id", "tvdb_id", "updated_at"}},
		itemsSchema[2], itemsSchema[3], itemsSchema[4],
		{"media_files", []string{"id", "content_id", "episode_id", "media_folder_id", "resolution", "codec_video", "codec_audio",
			"hdr", "container", "bitrate", "file_size", "video_tracks", "audio_tracks", "missing_since", "extra_id", "updated_at"}},
		itemsSchema[6], itemsSchema[7],
	}
	// recentSchema is the item listing without file and credit tables.
	recentSchema = itemsSchema[:5]
	// libraryListSchema is what the library list and its counts read.
	libraryListSchema = []pgTable{
		{"media_folders", []string{"id", "name", "type", "enabled", "sort_order"}},
		itemsSchema[2], itemsSchema[3], itemsSchema[0],
		{"episodes", []string{"content_id", "series_id"}},
	}
	usersSchema = []pgTable{
		{"users", []string{"id", "username", "role", "enabled"}},
		{"user_last_activity", []string{"user_id", "last_active_at"}},
	}
	historySchema = []pgTable{
		{"admin_playback_history", []string{"session_id", "user_id", "profile_id", "profile_name", "media_item_id", "media_file_id",
			"effective_media_file_id", "play_method", "started_at", "ended_at", "watched_seconds", "duration_seconds", "completed",
			"played_seconds", "measured", "paused_seconds", "client_ip", "device_id", "device_platform", "client_name",
			"client_version", "video_decision", "audio_decision", "end_reason", "target_video_codec", "target_resolution",
			"target_audio_codec", "target_audio_channels", "output_container", "target_bitrate_kbps", "transcode_hw_accel",
			"adaptation_reasons", "audio_track_index"}},
		{"users", []string{"id", "username"}},
		{"media_items", []string{"content_id", "type", "title"}},
		{"episodes", []string{"content_id", "series_id", "title", "season_number", "episode_number"}},
		{"media_files", []string{"id", "media_folder_id", "resolution", "codec_video", "codec_audio", "audio_channels",
			"container", "bitrate", "hdr", "video_tracks", "audio_tracks"}},
		{"media_folders", []string{"id"}},
	}
)

func validateSchema(schema []pgTable) func(context.Context, *sql.DB) error {
	return func(ctx context.Context, db *sql.DB) error {
		for _, t := range schema {
			if err := localdb.RequireTablesPG(ctx, db, schemaName, t.name); err != nil {
				return err
			}
			if err := localdb.RequireColumnsPG(ctx, db, schemaName, t.name, t.cols...); err != nil {
				return err
			}
		}
		return nil
	}
}

func localDBDiagnostics(ctx context.Context, _ string, db *sql.DB) []providers.LocalDBFeature {
	check := func(name string, schema []pgTable) providers.LocalDBFeature {
		if err := validateSchema(schema)(ctx, db); err != nil {
			return providers.LocalDBFeature{Name: name, State: "fallback", Message: "Required local schema is unavailable; this feature will use the API."}
		}
		return providers.LocalDBFeature{Name: name, State: "local", Message: "Schema is ready for local reads."}
	}
	return []providers.LocalDBFeature{
		check("libraries", libraryListSchema),
		check("library inventory", itemsSchema),
		check("incremental inventory", itemsSinceSchema),
		check("recently added", recentSchema),
		check("users", usersSchema),
		check("history imports", historySchema),
		{Name: "devices", State: "api", Message: "Silo devices are stored per account and are read from the API."},
		{Name: "live sessions", State: "api", Message: "Live sessions exist only in server memory."},
	}
}

// localState is the Provider's local database access; nil when LocalDB is not
// a PostgreSQL URL.
type localState struct {
	log  *slog.Logger
	dsn  string
	open func(string) (*sql.DB, error)
	now  func() time.Time
	// pause is the delay between local queries; tests set it to zero.
	pause time.Duration

	mu       sync.Mutex
	db       *sql.DB
	closed   bool
	failedAt time.Time
	lastErr  error
	checked  map[string]bool // features whose schema passed on the open handle
	lastUse  time.Time
}

// newLocalState returns nil unless value is a PostgreSQL URL. The URL is
// never logged.
func newLocalState(value string) *localState {
	if !localdb.IsPostgres(value) {
		return nil
	}
	return &localState{log: slog.Default(), dsn: value, open: localdb.OpenPostgres, now: time.Now, pause: pagePause}
}

// get returns the open handle, running validate once per feature per handle.
func (s *localState) get(ctx context.Context, feature string, validate func(context.Context, *sql.DB) error) (*sql.DB, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, fmt.Errorf("%w: provider is closed", localdb.ErrUnavailable)
	}
	if s.db == nil {
		if !s.failedAt.IsZero() && s.now().Sub(s.failedAt) < reopenAfterFailure {
			return nil, s.lastErr
		}
		db, err := s.open(s.dsn)
		if err != nil {
			s.failedAt, s.lastErr = s.now(), err
			return nil, err
		}
		s.db, s.checked = db, map[string]bool{}
	}
	if s.checked[feature] {
		return s.db, nil
	}
	err := validate(ctx, s.db)
	if err != nil {
		if !errors.Is(err, localdb.ErrUnavailable) {
			err = fmt.Errorf("%w: %v", localdb.ErrUnavailable, err)
		}
		// Drop the handle so the schema is checked again after the back-off
		// (a server upgrade or a transient error must not stick).
		_ = s.db.Close()
		s.db, s.failedAt, s.lastErr = nil, s.now(), err
		return nil, err
	}
	s.checked[feature] = true
	return s.db, nil
}

// fail closes db after a failed read so the next read reopens it (after the
// back-off). A handle that was already replaced is left alone.
func (s *localState) fail(db *sql.DB, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db != db || db == nil {
		return
	}
	_ = db.Close()
	s.db, s.failedAt, s.lastErr = nil, s.now(), err
}

// wait pauses until pause has passed since the previous local query ended.
func (s *localState) wait(ctx context.Context) error {
	if s.pause <= 0 {
		return ctx.Err()
	}
	s.mu.Lock()
	d := s.pause - s.now().Sub(s.lastUse)
	s.mu.Unlock()
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (s *localState) touch() {
	s.mu.Lock()
	s.lastUse = s.now()
	s.mu.Unlock()
}

// use runs fn against the validated handle for feature and drops the handle on
// error (a cancelled caller says nothing about the database).
func (s *localState) use(ctx context.Context, feature string, schema []pgTable, fn func(*sql.DB) error) error {
	db, err := s.get(ctx, feature, validateSchema(schema))
	if err != nil {
		return err
	}
	if err := s.wait(ctx); err != nil {
		return err
	}
	defer s.touch()
	if err := fn(db); err != nil {
		if ctx.Err() == nil {
			s.fail(db, err)
		}
		return err
	}
	return nil
}

// Close releases the local PostgreSQL pool when a provider is retired.
func (p *Provider) Close() error {
	if p.local == nil {
		return nil
	}
	return p.local.close()
}

func (s *localState) close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.db != nil {
		err := s.db.Close()
		s.db = nil
		return err
	}
	return nil
}
