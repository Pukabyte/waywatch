package jellyfin

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers/localdb"
)

// Local database reads (providers.Config.LocalDB).
//
// When LocalDB points at Jellyfin's own SQLite file (data/jellyfin.db, 10.11
// and newer), a few reads come from the file instead of the API. Every local
// read is wrapped in localdb.Try, so any failure (missing file, lock, schema
// mismatch, unexpected value) falls back to the existing API path. The file is
// opened read-only by localdb.Open and nothing here ever writes.
//
// Only the EF Core schema of 10.11+ is read. Older library.db files
// (TypedBaseItems, mediastreams) fail the table check and use the API.
// See docs/research/jellyfin-api.md, "Local database reads".

// reopenAfterFailure is the minimum wait before reopening a database that
// failed to open or failed a read.
const reopenAfterFailure = time.Minute

// dbSlot is one lazily opened database. It is opened on first use, shared by
// all reads, and reopened at most once per reopenAfterFailure after a failure.
type dbSlot struct {
	path string
	open func(string) (*sql.DB, error)
	now  func() time.Time

	mu       sync.Mutex
	db       *sql.DB
	failedAt time.Time
	lastErr  error
	checked  map[string]error // feature -> schema validation result for the open handle
	codec    guidCodec
}

func newDBSlot(path string) *dbSlot {
	return &dbSlot{path: path, open: localdb.Open, now: time.Now}
}

// get returns the open handle, running validate once per feature per handle.
// validate must use localdb.RequireTables/RequireColumns for exactly what the
// feature queries.
func (s *dbSlot) get(ctx context.Context, feature string, validate func(context.Context, *sql.DB) error) (*sql.DB, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		if !s.failedAt.IsZero() && s.now().Sub(s.failedAt) < reopenAfterFailure {
			return nil, s.lastErr
		}
		db, err := s.open(s.path)
		if err != nil {
			s.failedAt, s.lastErr = s.now(), err
			return nil, err
		}
		s.db, s.checked, s.codec = db, map[string]error{}, guidCodec{}
	}
	if err, done := s.checked[feature]; done {
		if err != nil {
			return nil, err
		}
		return s.db, nil
	}
	err := validate(ctx, s.db)
	if err != nil && !errors.Is(err, localdb.ErrUnavailable) {
		err = fmt.Errorf("%w: %v", localdb.ErrUnavailable, err)
	}
	s.checked[feature] = err
	if err != nil {
		return nil, err
	}
	return s.db, nil
}

// fail closes db after a failed read so the next read reopens it (after the
// back-off). A handle that was already replaced is left alone.
func (s *dbSlot) fail(db *sql.DB, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db != db || db == nil {
		return
	}
	_ = db.Close()
	s.db, s.failedAt, s.lastErr = nil, s.now(), err
}

// use runs fn against the validated handle and drops the handle on error.
func (s *dbSlot) use(ctx context.Context, feature string, validate func(context.Context, *sql.DB) error, fn func(*sql.DB) error) error {
	db, err := s.get(ctx, feature, validate)
	if err != nil {
		return err
	}
	if err := fn(db); err != nil {
		var ref *localRefusal
		if ctx.Err() == nil && !errors.As(err, &ref) { // neither a cancelled caller nor a refused library says anything about the file
			s.fail(db, err)
		}
		return err
	}
	return nil
}

// localState is the Provider's local database access; nil when LocalDB is unset.
type localState struct {
	log  *slog.Logger
	main *dbSlot // jellyfin.db
	pr   *dbSlot // playback_reporting.db next to it
}

func newLocalState(path string) *localState {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	return &localState{log: slog.Default(), main: newDBSlot(path), pr: newDBSlot(siblingPath(path, "playback_reporting.db"))}
}

// close releases both handles. The Provider has no lifecycle hook, so this is
// for tests; idle handles are otherwise bounded by the driver's connection
// lifetime.
func (l *localState) close() {
	for _, s := range []*dbSlot{l.main, l.pr} {
		s.mu.Lock()
		if s.db != nil {
			_ = s.db.Close()
			s.db = nil
		}
		s.mu.Unlock()
	}
}

func siblingPath(path, name string) string {
	i := strings.LastIndexAny(path, `/\`)
	return path[:i+1] + name
}

// ---------------------------------------------------------------- guids

// guidCodec converts between Jellyfin's API id form (32 lowercase hex, no
// dashes) and how the database stores a Guid. EF Core's SQLite provider writes
// TEXT, upper-case with dashes; older Jellyfin databases wrote a 16-byte BLOB
// in .NET byte order. The form is read from an existing row, not assumed.
type guidCodec struct {
	blob   bool
	dashed bool
	upper  bool
}

func probeGuidCodec(ctx context.Context, db *sql.DB) (guidCodec, error) {
	var v any
	err := db.QueryRowContext(ctx, `SELECT Id FROM BaseItems LIMIT 1`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return guidCodec{dashed: true, upper: true}, nil // empty library: EF Core default
	}
	if err != nil {
		return guidCodec{}, err
	}
	switch x := v.(type) {
	case []byte:
		if len(x) == 16 {
			return guidCodec{blob: true}, nil
		}
		return guidCodec{}, errors.New("unrecognized id form")
	case string:
		if _, err := normGuid(x); err != nil {
			return guidCodec{}, err
		}
		return guidCodec{dashed: strings.Contains(x, "-"), upper: x != strings.ToLower(x)}, nil
	}
	return guidCodec{}, errors.New("unrecognized id form")
}

// normGuid turns a stored text guid into the API form.
func normGuid(s string) (string, error) {
	s = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), "-", ""))
	if len(s) != 32 {
		return "", errors.New("malformed guid")
	}
	if _, err := hex.DecodeString(s); err != nil {
		return "", errors.New("malformed guid")
	}
	return s, nil
}

// fromDB converts a stored guid value (TEXT or BLOB) to the API form.
func fromDB(v any) (string, error) {
	switch x := v.(type) {
	case string:
		return normGuid(x)
	case []byte:
		if len(x) == 16 {
			b := []byte{x[3], x[2], x[1], x[0], x[5], x[4], x[7], x[6], x[8], x[9], x[10], x[11], x[12], x[13], x[14], x[15]}
			return hex.EncodeToString(b), nil
		}
		return normGuid(string(x))
	case nil:
		return "", nil
	}
	return "", errors.New("unrecognized guid value")
}

// toDB converts an API-form id to the stored form for use as a query argument.
func (c guidCodec) toDB(n string) (any, error) {
	n, err := normGuid(n)
	if err != nil {
		return nil, err
	}
	if c.blob {
		b, _ := hex.DecodeString(n)
		return []byte{b[3], b[2], b[1], b[0], b[5], b[4], b[7], b[6], b[8], b[9], b[10], b[11], b[12], b[13], b[14], b[15]}, nil
	}
	s := n
	if c.dashed {
		s = n[0:8] + "-" + n[8:12] + "-" + n[12:16] + "-" + n[16:20] + "-" + n[20:]
	}
	if c.upper {
		s = strings.ToUpper(s)
	}
	return s, nil
}

// ---------------------------------------------------------------- values

// parseDBTime reads a .NET DateTime stored by EF Core ("2006-01-02 15:04:05.FFFFFFF",
// UTC) or returned by the driver as time.Time. Unset and DateTime.MinValue
// give the zero time, like the API's jfTime.
func parseDBTime(v any) time.Time {
	var t time.Time
	switch x := v.(type) {
	case time.Time:
		t = x
	case string:
		s := strings.TrimSpace(x)
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.9999999", "2006-01-02T15:04:05.9999999", "2006-01-02 15:04:05"} {
			if p, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
				t = p
				break
			}
		}
	}
	if t.Year() <= 1 {
		return time.Time{}
	}
	return t.UTC()
}

func asInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case float64:
		return int64(x), true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

func asString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	}
	return ""
}

func optInt(v any) *int {
	if n, ok := asInt64(v); ok {
		i := int(n)
		return &i
	}
	return nil
}

func optInt64(v any) *int64 {
	if n, ok := asInt64(v); ok {
		return &n
	}
	return nil
}

func optFloat(v any) *float64 {
	if f, ok := v.(float64); ok {
		return &f
	}
	if n, ok := v.(int64); ok {
		f := float64(n)
		return &f
	}
	return nil
}

// inList builds "?,?,?" for n values.
func inList(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}
