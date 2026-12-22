package plex

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"modernc.org/sqlite"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/localdb"
)

// Local reads from Plex's own database (com.plexapp.plugins.library.db).
//
// When providers.Config.LocalDB is set, library, recently added, user and
// device reads come from the SQLite file instead of the API, and fall back to
// the API on any failure (missing or locked file, unknown schema, query
// error). The database is only ever opened read-only (localdb.Open). Tables and
// columns are listed in docs/research/plex-api.md ("Reading Plex's own
// database").
//
// Plex's schema defines text columns with an ICU collation ("icu_root") and
// its full-text tables use an ICU tokenizer, neither of which exists in this
// SQLite build. Queries therefore never compare, sort or group by a text
// column: they filter on integers and order by integer or datetime columns,
// and use ORDER BY id for stable paging. A binary collation is registered
// under the name icu_root so that SQLite can still open indexes whose keys
// declare it; it is never used to order results. The FTS tables are never
// read.

// localRetry is the shortest time between attempts to open the database after
// a failure.
const localRetry = time.Minute

// localItemsPatience is how long a listing that began in the local database
// waits for it before it starts over through the API. Reading a large library
// from the API takes thousands of requests, so short outages are waited out.
const localItemsPatience = time.Hour

// localReadTimeout bounds one local read.
const localReadTimeout = 30 * time.Second

func init() {
	// Idempotent on failure: an already registered name only returns an error.
	_ = sqlite.RegisterCollationUtf8("icu_root", func(a, b string) int { return strings.Compare(a, b) })
}

// localState is the lazily opened database of one Provider.
type localState struct {
	mu       sync.Mutex
	db       *sql.DB
	failedAt time.Time
	checked  map[string]bool // schema checks passed on the current connection
	// itemsFailing is when resuming a local item listing began to fail; zero
	// while it works.
	itemsFailing time.Time
}

// handle returns the open database, opening it if needed. After a failure it
// refuses to retry for localRetry.
func (p *Provider) localHandle() (*sql.DB, error) {
	l := &p.local
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.db != nil {
		return l.db, nil
	}
	if !l.failedAt.IsZero() && p.now().Sub(l.failedAt) < localRetry {
		return nil, fmt.Errorf("%w: waiting before retrying after an earlier failure", localdb.ErrUnavailable)
	}
	db, err := localdb.Open(p.cfg.LocalDB)
	if err != nil {
		l.failedAt = p.now()
		return nil, err
	}
	l.db, l.checked = db, map[string]bool{}
	return db, nil
}

// localFailed closes the connection after a failed read so the next attempt
// (at most once a minute) starts from a fresh open and schema check.
func (p *Provider) localFailed(db *sql.DB) {
	l := &p.local
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.db == db && db != nil {
		l.db = nil
		l.failedAt = p.now()
		_ = db.Close()
	}
}

// Close releases the local database, if one was opened.
func (p *Provider) Close() error {
	l := &p.local
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.db == nil {
		return nil
	}
	err := l.db.Close()
	l.db = nil
	return err
}

// localCheck runs validate once per connection and remembers success.
func (p *Provider) localCheck(ctx context.Context, db *sql.DB, name string, validate func(context.Context, *sql.DB) error) error {
	l := &p.local
	l.mu.Lock()
	ok := l.checked[name]
	l.mu.Unlock()
	if ok {
		return nil
	}
	if err := validate(ctx, db); err != nil {
		return err
	}
	l.mu.Lock()
	if l.checked != nil {
		l.checked[name] = true
	}
	l.mu.Unlock()
	return nil
}

// readLocal runs read against the local database through localdb.Try, with api
// as the fallback. With no LocalDB configured it is just api.
func readLocal[T any](p *Provider, ctx context.Context, name string, validate func(context.Context, *sql.DB) error, read func(context.Context, *sql.DB) (T, error), api func() (T, error)) (T, error) {
	if strings.TrimSpace(p.cfg.LocalDB) == "" {
		return api()
	}
	return localdb.Try(slog.Default(), "plex "+name, func() (result T, readErr error) {
		started := time.Now()
		defer func() {
			providers.ObserveResult(p.cfg.Observer, localReadOperation(name), providers.OperationSourceLocalDB, started, readErr)
		}()
		var zero T
		db, err := p.localHandle()
		if err != nil {
			return zero, err
		}
		rctx, cancel := context.WithTimeout(ctx, localReadTimeout)
		defer cancel()
		if err := p.localCheck(rctx, db, name, validate); err != nil {
			p.localFailed(db)
			return zero, err
		}
		v, err := read(rctx, db)
		if err != nil {
			if ctx.Err() == nil {
				p.localFailed(db)
			}
			return zero, err
		}
		return v, nil
	}, api)
}

// readLocalPinned is used after localLibraryItems has emitted a v2l cursor.
// That cursor is ordered by the Plex SQLite database, so falling back to the
// API's offset ordering could skip or duplicate inventory.  Return the local
// failure to retain the checkpoint for a later retry instead.
func readLocalPinned[T any](p *Provider, ctx context.Context, name string, validate func(context.Context, *sql.DB) error, read func(context.Context, *sql.DB) (T, error)) (result T, readErr error) {
	started := time.Now()
	defer func() {
		providers.ObserveResult(p.cfg.Observer, localReadOperation(name), providers.OperationSourceLocalDB, started, readErr)
	}()
	var zero T
	if strings.TrimSpace(p.cfg.LocalDB) == "" {
		return zero, fmt.Errorf("%w: local cursor requires a configured local database", localdb.ErrUnavailable)
	}
	db, err := p.localHandle()
	if err != nil {
		return zero, err
	}
	rctx, cancel := context.WithTimeout(ctx, localReadTimeout)
	defer cancel()
	if err := p.localCheck(rctx, db, name, validate); err != nil {
		p.localFailed(db)
		return zero, err
	}
	v, err := read(rctx, db)
	if err != nil {
		if ctx.Err() == nil {
			p.localFailed(db)
		}
		return zero, err
	}
	return v, nil
}

// localItemsRead notes that a page of items was read locally.
func (p *Provider) localItemsRead() {
	p.local.mu.Lock()
	defer p.local.mu.Unlock()
	p.local.itemsFailing = time.Time{}
}

// localItemsGiveWay reports, after a resumed local listing failed, whether to
// start it over through the API. Without this, turning the local database off
// or losing it for good would leave the saved cursor failing on every sync.
func (p *Provider) localItemsGiveWay() bool {
	if strings.TrimSpace(p.cfg.LocalDB) == "" {
		return true
	}
	l := &p.local
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.itemsFailing.IsZero() {
		l.itemsFailing = p.now()
	}
	return p.now().Sub(l.itemsFailing) >= localItemsPatience
}

// localReadOperation uses a closed vocabulary; no paths, library IDs or names
// reach metric labels.
func localReadOperation(name string) string {
	switch name {
	case "library items", "library items since":
		return "library_items"
	case "libraries":
		return "libraries"
	case "recently added":
		return "recently_added"
	case "users":
		return "users"
	case "devices":
		return "devices"
	default:
		return "other"
	}
}

// ---------------------------------------------------------------- schema

// Plex metadata_type numbers, equal to the API's type numbers.
const (
	mtMovie   = 1
	mtShow    = 2
	mtEpisode = 4
	mtTrack   = 10
	mtPhoto   = 13
)

// Plex tag_type numbers on the tags table.
const (
	tagGenre = 1
	tagRole  = 6
	tagGuid  = 314
)

func hasColumn(ctx context.Context, db *sql.DB, table, col string) bool {
	return localdb.RequireColumns(ctx, db, table, col) == nil
}

func validateSections(ctx context.Context, db *sql.DB) error {
	if err := localdb.RequireTables(ctx, db, "library_sections", "metadata_items"); err != nil {
		return err
	}
	if err := localdb.RequireColumns(ctx, db, "library_sections", "id", "name", "section_type"); err != nil {
		return err
	}
	return localdb.RequireColumns(ctx, db, "metadata_items", "id", "library_section_id", "metadata_type")
}

func validateItems(ctx context.Context, db *sql.DB) error {
	if err := validateSections(ctx, db); err != nil {
		return err
	}
	if err := localdb.RequireTables(ctx, db, "media_items", "media_parts", "media_streams", "tags", "taggings"); err != nil {
		return err
	}
	if err := localdb.RequireColumns(ctx, db, "metadata_items", "parent_id", "title", "year", "added_at", "duration", "index"); err != nil {
		return err
	}
	if err := localdb.RequireColumns(ctx, db, "media_items", "id", "metadata_item_id", "container", "video_codec", "audio_codec", "width", "height"); err != nil {
		return err
	}
	if err := localdb.RequireColumns(ctx, db, "media_parts", "media_item_id", "size"); err != nil {
		return err
	}
	if err := localdb.RequireColumns(ctx, db, "media_streams", "id", "media_item_id", "stream_type_id", "codec"); err != nil {
		return err
	}
	if err := localdb.RequireColumns(ctx, db, "tags", "id", "tag", "tag_type"); err != nil {
		return err
	}
	return localdb.RequireColumns(ctx, db, "taggings", "id", "metadata_item_id", "tag_id", "index")
}

// validateItemsSince is validateItems plus the column an incremental listing
// filters on.
func validateItemsSince(ctx context.Context, db *sql.DB) error {
	if err := validateItems(ctx, db); err != nil {
		return err
	}
	return localdb.RequireColumns(ctx, db, "metadata_items", "updated_at")
}

// updatedSinceClause keeps rows changed at or after the bound (unix seconds).
// updated_at is unix seconds in current servers and "YYYY-MM-DD HH:MM:SS" text
// in others; both are read. A row with no usable updated_at is kept: its change
// time is unknown, so it must not be skipped.
const updatedSinceClause = ` AND (mi.updated_at IS NULL OR ` + updatedSecs + ` IS NULL OR ` + updatedSecs + ` >= ?)`

const updatedSecs = `(CASE WHEN typeof(mi.updated_at) IN ('integer', 'real') THEN CAST(mi.updated_at AS INTEGER)
	ELSE CAST(strftime('%s', mi.updated_at) AS INTEGER) END)`

func validateRecent(ctx context.Context, db *sql.DB) error {
	if err := validateSections(ctx, db); err != nil {
		return err
	}
	return localdb.RequireColumns(ctx, db, "metadata_items", "parent_id", "title", "year", "added_at", "duration", "index", "user_thumb_url", "user_art_url")
}

// deletedFilter is " AND <alias>.deleted_at IS NULL" when the table has the
// column (Plex soft-deletes metadata, media and parts).
func deletedFilter(ctx context.Context, db *sql.DB, table, alias string) string {
	if hasColumn(ctx, db, table, "deleted_at") {
		return " AND " + alias + ".deleted_at IS NULL"
	}
	return ""
}

// ---------------------------------------------------------------- values

// parseDBTime reads a datetime column: Plex stores either unix seconds or
// "YYYY-MM-DD HH:MM:SS" text (UTC); the driver may also return a time.Time.
func parseDBTime(v any) time.Time {
	switch t := v.(type) {
	case nil:
		return time.Time{}
	case time.Time:
		if t.Unix() <= 0 {
			return time.Time{}
		}
		return t.UTC()
	case int64:
		if t <= 0 {
			return time.Time{}
		}
		return time.Unix(t, 0).UTC()
	case float64:
		if t <= 0 {
			return time.Time{}
		}
		return time.Unix(int64(t), 0).UTC()
	case []byte:
		return parseDBTime(string(t))
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return time.Time{}
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return parseDBTime(n)
		}
		for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339, "2006-01-02 15:04:05Z07:00", "2006-01-02"} {
			if tm, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
				return tm.UTC()
			}
		}
	}
	return time.Time{}
}

func inList(ids []int64) (string, []any) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return "(" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")", args
}

func nullIdx(n sql.NullInt64) *flexInt {
	if !n.Valid {
		return nil
	}
	v := flexInt(n.Int64)
	return &v
}

func idStr(n sql.NullInt64) flexString {
	if !n.Valid {
		return ""
	}
	return flexString(strconv.FormatInt(n.Int64, 10))
}

// itemRow is one metadata_items row with its parent and grandparent, shaped
// like the API's metadata so the API mappers can be reused.
type itemRow struct {
	id                int64
	typ               int
	dto               metadataDTO
	parentID, grandID sql.NullInt64
	parentTitle       sql.NullString
	grandTitle        sql.NullString
	parentIdx, ownIdx sql.NullInt64
	year              sql.NullInt64
	title             sql.NullString
	addedAt           any
	librarySection    sql.NullInt64
	thumb, art        sql.NullString
	durationOrMedia   sql.NullInt64
}

const itemColumns = `mi.id, mi.metadata_type, mi.title, mi.year, mi.added_at,
	COALESCE(NULLIF(mi.duration, 0), (SELECT m.duration FROM media_items m WHERE m.metadata_item_id = mi.id ORDER BY m.id LIMIT 1)),
	mi."index", mi.library_section_id,
	p.id, p.title, p."index", g.id, g.title`

const itemJoins = ` FROM metadata_items mi
	LEFT JOIN metadata_items p ON p.id = mi.parent_id
	LEFT JOIN metadata_items g ON g.id = p.parent_id`

func scanItemRow(rows *sql.Rows, withThumb bool) (itemRow, error) {
	var r itemRow
	dest := []any{&r.id, &r.typ, &r.title, &r.year, &r.addedAt, &r.durationOrMedia, &r.ownIdx, &r.librarySection,
		&r.parentID, &r.parentTitle, &r.parentIdx, &r.grandID, &r.grandTitle}
	if withThumb {
		dest = append(dest, &r.thumb, &r.art)
	}
	if err := rows.Scan(dest...); err != nil {
		return r, err
	}
	d := &r.dto
	d.RatingKey = flexString(strconv.FormatInt(r.id, 10))
	d.Title = r.title.String
	if r.year.Valid {
		v := flexInt(r.year.Int64)
		d.Year = &v
	}
	if t := parseDBTime(r.addedAt); !t.IsZero() {
		d.AddedAt = flexInt(t.Unix())
	}
	if r.durationOrMedia.Valid && r.durationOrMedia.Int64 > 0 {
		d.Duration = flexInt(r.durationOrMedia.Int64)
	}
	d.LibrarySectionID = idStr(r.librarySection)
	switch r.typ {
	case mtMovie:
		d.Type = "movie"
	case mtShow:
		d.Type = "show"
	case mtEpisode:
		d.Type = "episode"
		d.Index = nullIdx(r.ownIdx)
		d.ParentIndex = nullIdx(r.parentIdx)
		d.GrandparentRatingKey = idStr(r.grandID)
		d.GrandparentTitle = r.grandTitle.String
	case mtTrack:
		d.Type = "track"
		d.ParentRatingKey = idStr(r.parentID) // the album
		d.ParentTitle = r.parentTitle.String
		d.GrandparentRatingKey = idStr(r.grandID) // the artist
		d.GrandparentTitle = r.grandTitle.String
	}
	if withThumb && (r.thumb.String != "" || r.art.String != "") {
		d.Thumb = "/library/metadata/" + string(d.RatingKey) + "/thumb" // presence only
	}
	return r, nil
}

// ---------------------------------------------------------------- libraries

func sectionKind(t int) (kind, apiType string, leaf int, ok bool) {
	switch t {
	case 1:
		return "movies", "movie", mtMovie, true
	case 2:
		return "tvshows", "show", mtEpisode, true
	case 8:
		return "music", "artist", mtTrack, true
	case 13:
		return "other", "photo", mtPhoto, true
	}
	return "", "", 0, false
}

// Libraries lists library sections, from the local database when configured.
func (p *Provider) Libraries(ctx context.Context) ([]providers.Library, error) {
	return readLocal(p, ctx, "libraries", validateSections, p.localLibraries, func() ([]providers.Library, error) { return p.apiLibraries(ctx) })
}

// localLibraries lists library_sections (section key = library_sections.id)
// with the number of leaf items per section. Sections of an unknown
// section_type fail the read so the API decides.
func (p *Provider) localLibraries(ctx context.Context, db *sql.DB) ([]providers.Library, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, name, section_type FROM library_sections ORDER BY id`)
	if err != nil {
		return nil, err
	}
	type sec struct {
		id   int64
		name string
		typ  int
	}
	var secs []sec
	for rows.Next() {
		var s sec
		var name sql.NullString
		if err := rows.Scan(&s.id, &name, &s.typ); err != nil {
			rows.Close()
			return nil, err
		}
		s.name = name.String
		secs = append(secs, s)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	del := deletedFilter(ctx, db, "metadata_items", "metadata_items")
	out := make([]providers.Library, 0, len(secs))
	for _, s := range secs {
		kind, _, leaf, ok := sectionKind(s.typ)
		if !ok {
			return nil, fmt.Errorf("%w: library section %d has unknown section_type %d", localdb.ErrUnavailable, s.id, s.typ)
		}
		lib := providers.Library{ID: strconv.FormatInt(s.id, 10), Name: s.name, Kind: kind}
		var n int64
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM metadata_items WHERE library_section_id = ? AND metadata_type = ?`+del, s.id, leaf).Scan(&n); err != nil {
			return nil, err
		}
		lib.ItemCount = &n
		out = append(out, lib)
	}
	return out, nil
}

// ---------------------------------------------------------------- items

// LibraryItems returns one page of a library section from the local database
// when configured. New local cursors are source-pinned id cursors; old API
// offset cursors remain compatible until their current phase is exhausted.
func (p *Provider) LibraryItems(ctx context.Context, req providers.LibraryItemsRequest) (providers.LibraryItemsPage, error) {
	api := func() (providers.LibraryItemsPage, error) { return p.apiLibraryItems(ctx, req) }
	if req.LibraryID == "" {
		return api()
	}
	name, validate := "library items", validateItems
	if !req.ChangedSince.IsZero() {
		name, validate = "library items since", validateItemsSince
	}
	local := func(ctx context.Context, db *sql.DB) (providers.LibraryItemsPage, error) {
		page, err := p.localLibraryItems(ctx, db, req)
		if err == nil {
			p.localItemsRead()
		}
		return page, err
	}
	if isLocalLibCursor(req.Cursor) {
		if _, err := decodeLocalLibCursor(req.Cursor, req.LibraryID, req.ChangedSince); err != nil {
			return providers.LibraryItemsPage{}, &providers.Error{Kind: providers.ErrProtocol, Op: "local library items", Err: err}
		}
		page, err := readLocalPinned(p, ctx, name, validate, local)
		if err == nil || errors.Is(ctx.Err(), context.Canceled) || !p.localItemsGiveWay() {
			return page, err
		}
		slog.Default().Warn("local database unavailable; starting the library over through the Plex API", "err", err)
		// From the first item: a complete listing keeps removal detection
		// correct, whatever part of it had been read locally.
		req.Cursor = ""
		return p.apiLibraryItems(ctx, req)
	}
	return readLocal(p, ctx, name, validate, local, api)
}

func (p *Provider) localLibraryItems(ctx context.Context, db *sql.DB, req providers.LibraryItemsRequest) (providers.LibraryItemsPage, error) {
	secID, err := strconv.ParseInt(req.LibraryID, 10, 64)
	if err != nil {
		return providers.LibraryItemsPage{}, errors.New("library id is not a numeric section id")
	}
	limit := req.Limit
	if limit <= 0 {
		limit = libItemsDefaultPage
	}
	if limit > libItemsMaxPage {
		limit = libItemsMaxPage
	}
	del := deletedFilter(ctx, db, "metadata_items", "mi")
	var sinceArgs []any
	if !req.ChangedSince.IsZero() {
		del += updatedSinceClause
		sinceArgs = []any{req.ChangedSince.Unix()}
	}
	first := req.Cursor == ""
	legacy := false
	var cur localLibCursor
	var legacyCur libCursor
	if first {
		var st int
		if err := db.QueryRowContext(ctx, `SELECT section_type FROM library_sections WHERE id = ?`, secID).Scan(&st); err != nil {
			return providers.LibraryItemsPage{}, err // includes sql.ErrNoRows: the API reports not found
		}
		_, apiType, _, ok := sectionKind(st)
		if !ok {
			return providers.LibraryItemsPage{}, fmt.Errorf("unknown section_type %d", st)
		}
		phases, ok := sectionPhases[apiType]
		if !ok {
			return providers.LibraryItemsPage{Items: []providers.LibraryItem{}}, nil
		}
		cur = localLibCursor{libraryID: req.LibraryID, types: phases}
		if !req.ChangedSince.IsZero() {
			cur.filtered = true
			cur.since = req.ChangedSince.Unix()
		}
	} else if isLocalLibCursor(req.Cursor) {
		c, err := decodeLocalLibCursor(req.Cursor, req.LibraryID, req.ChangedSince)
		if err != nil {
			return providers.LibraryItemsPage{}, &providers.Error{Kind: providers.ErrProtocol, Op: "local library items", Err: err}
		}
		cur = c
	} else {
		c, err := decodeLibCursor(req.Cursor)
		if err != nil {
			return providers.LibraryItemsPage{}, err
		}
		legacy, legacyCur = true, c
		cur = localLibCursor{libraryID: req.LibraryID, types: c.types, phase: c.phase}
		if !req.ChangedSince.IsZero() {
			cur.filtered = true
			cur.since = req.ChangedSince.Unix()
		}
	}
	typ := cur.types[cur.phase]
	mt, _ := strconv.Atoi(typ)

	// Fetch one extra raw row, rather than COUNTing every later page.  Keep the
	// raw id even if mapping omits the item: the cursor must always move past
	// the database row that was read.
	where := ` WHERE mi.library_section_id = ? AND mi.metadata_type = ?` + del
	args := append([]any{secID, mt}, sinceArgs...)
	if legacy {
		where += ` ORDER BY mi.id LIMIT ? OFFSET ?`
		args = append(args, limit+1, legacyCur.offset)
	} else {
		where += ` AND mi.id > ? ORDER BY mi.id LIMIT ?`
		args = append(args, cur.lastID, limit+1)
	}
	rows, err := db.QueryContext(ctx, `SELECT `+itemColumns+itemJoins+
		where, args...)
	if err != nil {
		return providers.LibraryItemsPage{}, err
	}
	var items []itemRow
	for rows.Next() {
		r, err := scanItemRow(rows, false)
		if err != nil {
			rows.Close()
			return providers.LibraryItemsPage{}, err
		}
		items = append(items, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return providers.LibraryItemsPage{}, err
	}
	rows.Close()
	more := len(items) > limit
	if more {
		items = items[:limit]
	}

	if err := p.attachMedia(ctx, db, items); err != nil {
		return providers.LibraryItemsPage{}, err
	}

	page := providers.LibraryItemsPage{Items: make([]providers.LibraryItem, 0, len(items))}
	for i := range items {
		if it, ok := mapLibraryItem(&items[i].dto, typ, req.LibraryID); ok {
			page.Items = append(page.Items, it)
		}
	}

	count := func(t int) (int64, error) {
		var n int64
		err := db.QueryRowContext(ctx, `SELECT count(*) FROM metadata_items mi WHERE mi.library_section_id = ? AND mi.metadata_type = ?`+del,
			append([]any{secID, t}, sinceArgs...)...).Scan(&n)
		return n, err
	}
	if first {
		var total int64
		for _, t := range cur.types {
			n, err := count(atoiType(t))
			if err != nil {
				return providers.LibraryItemsPage{}, err
			}
			total += n
		}
		page.Total = &total
	}
	switch {
	case more && legacy:
		page.Next = libCursor{types: cur.types, phase: cur.phase, offset: legacyCur.offset + len(items)}.encode()
	case more:
		page.Next = localLibCursor{libraryID: req.LibraryID, types: cur.types, phase: cur.phase, lastID: items[len(items)-1].id, filtered: cur.filtered, since: cur.since}.encode()
	case cur.phase+1 < len(cur.types):
		// A legacy API cursor keeps its old offset only for the active phase.
		// The next phase has no ordering debt, so safely switch to keyset paging.
		page.Next = localLibCursor{libraryID: req.LibraryID, types: cur.types, phase: cur.phase + 1, filtered: cur.filtered, since: cur.since}.encode()
	}
	return page, nil
}

func atoiType(s string) int { n, _ := strconv.Atoi(s); return n }

// attachMedia fills Media, Genre, Role and Guid of each row from media_items,
// media_parts, media_streams, tags and taggings.
func (p *Provider) attachMedia(ctx context.Context, db *sql.DB, items []itemRow) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]int64, len(items))
	byID := make(map[int64]*itemRow, len(items))
	for i := range items {
		ids[i] = items[i].id
		byID[items[i].id] = &items[i]
	}
	in, args := inList(ids)

	// Media versions in id order; the first one supplies the format fields.
	miDel := deletedFilter(ctx, db, "media_items", "media_items")
	rows, err := db.QueryContext(ctx, `SELECT id, metadata_item_id, container, video_codec, audio_codec, width, height FROM media_items WHERE metadata_item_id IN `+in+miDel+` ORDER BY metadata_item_id, id`, args...)
	if err != nil {
		return err
	}
	owner := map[int64]int64{} // media_items.id -> metadata id
	var firstIDs []int64
	for rows.Next() {
		var id, own int64
		var container, vc, ac sql.NullString
		var w, h sql.NullInt64
		if err := rows.Scan(&id, &own, &container, &vc, &ac, &w, &h); err != nil {
			rows.Close()
			return err
		}
		r := byID[own]
		if r == nil {
			continue
		}
		if len(r.dto.Media) == 0 {
			firstIDs = append(firstIDs, id)
		}
		owner[id] = own
		r.dto.Media = append(r.dto.Media, mediaDTO{
			ID: flexString(strconv.FormatInt(id, 10)), Container: container.String, VideoCodec: vc.String, AudioCodec: ac.String,
			Width: flexInt(w.Int64), Height: flexInt(h.Int64),
		})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	if len(owner) > 0 {
		// Part sizes of every version, one Part per media_parts row.
		mpDel := deletedFilter(ctx, db, "media_parts", "mp")
		rows, err = db.QueryContext(ctx, `SELECT mp.media_item_id, mp.size FROM media_parts mp JOIN media_items m ON m.id = mp.media_item_id WHERE m.metadata_item_id IN `+in+mpDel+` ORDER BY mp.media_item_id, mp.id`, args...)
		if err != nil {
			return err
		}
		sizes := map[int64][]int64{}
		for rows.Next() {
			var mid int64
			var size sql.NullInt64
			if err := rows.Scan(&mid, &size); err != nil {
				rows.Close()
				return err
			}
			sizes[mid] = append(sizes[mid], size.Int64)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()

		// Streams of each item's first version: they supply the audio codecs
		// (and the video codec when the media row has none).
		streams := map[int64][]streamDTO{}
		if len(firstIDs) > 0 {
			sin, sargs := inList(firstIDs)
			rows, err = db.QueryContext(ctx, `SELECT media_item_id, stream_type_id, codec FROM media_streams WHERE media_item_id IN `+sin+` ORDER BY media_item_id, id`, sargs...)
			if err != nil {
				return err
			}
			for rows.Next() {
				var mid int64
				var st sql.NullInt64
				var codec sql.NullString
				if err := rows.Scan(&mid, &st, &codec); err != nil {
					rows.Close()
					return err
				}
				streams[mid] = append(streams[mid], streamDTO{StreamType: flexInt(st.Int64), Codec: codec.String})
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return err
			}
			rows.Close()
		}

		for i := range items {
			r := &items[i]
			for mi := range r.dto.Media {
				m := &r.dto.Media[mi]
				mid := atoiType(string(m.ID))
				for _, sz := range sizes[int64(mid)] {
					m.Part = append(m.Part, partDTO{Size: flexInt(sz)})
				}
			}
			if len(r.dto.Media) > 0 {
				m := &r.dto.Media[0]
				if len(m.Part) == 0 {
					m.Part = []partDTO{{}}
				}
				m.Part[0].Stream = streams[int64(atoiType(string(m.ID)))]
			}
		}
	}

	// Tags.
	rows, err = db.QueryContext(ctx, `SELECT tg.metadata_item_id, t.tag_type, t.tag FROM taggings tg JOIN tags t ON t.id = tg.tag_id
		WHERE tg.metadata_item_id IN `+in+` AND t.tag_type IN (?, ?, ?) ORDER BY tg.metadata_item_id, tg."index", tg.id`,
		append(append([]any{}, args...), tagGenre, tagRole, tagGuid)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var mid int64
		var tt int
		var tag sql.NullString
		if err := rows.Scan(&mid, &tt, &tag); err != nil {
			return err
		}
		r := byID[mid]
		if r == nil {
			continue
		}
		switch tt {
		case tagGenre:
			r.dto.Genre = append(r.dto.Genre, tagDTO{Tag: tag.String})
		case tagRole:
			r.dto.Role = append(r.dto.Role, tagDTO{Tag: tag.String})
		case tagGuid:
			r.dto.Guid = append(r.dto.Guid, tagDTO{ID: flexString(tag.String)})
		}
	}
	return rows.Err()
}

// ---------------------------------------------------------------- recently added

// RecentlyAdded returns the newest movies, episodes and tracks, from the local
// database when configured.
func (p *Provider) RecentlyAdded(ctx context.Context, limit int) ([]providers.MediaItem, error) {
	return readLocal(p, ctx, "recently added", validateRecent, func(ctx context.Context, db *sql.DB) ([]providers.MediaItem, error) {
		return p.localRecentlyAdded(ctx, db, limit)
	}, func() ([]providers.MediaItem, error) { return p.apiRecentlyAdded(ctx, limit) })
}

func (p *Provider) localRecentlyAdded(ctx context.Context, db *sql.DB, limit int) ([]providers.MediaItem, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	del := deletedFilter(ctx, db, "metadata_items", "mi")
	var all []providers.MediaItem
	for _, mt := range []int{mtMovie, mtEpisode, mtTrack} {
		rows, err := db.QueryContext(ctx, `SELECT `+itemColumns+`, mi.user_thumb_url, mi.user_art_url`+itemJoins+
			` WHERE mi.metadata_type = ? AND mi.library_section_id IS NOT NULL`+del+` ORDER BY mi.added_at DESC, mi.id DESC LIMIT ?`, mt, limit)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			r, err := scanItemRow(rows, true)
			if err != nil {
				rows.Close()
				return nil, err
			}
			if it := mapItem(&r.dto); it.ID != "" {
				all = append(all, it)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].AddedAt.After(all[j].AddedAt) })
	if len(all) > limit {
		all = all[:limit]
	}
	return all, nil
}

// ---------------------------------------------------------------- users and devices

// Users lists the server's accounts. The Plex API has no account list, so this
// is local-only: without a usable database it reports unsupported.
func (p *Provider) Users(ctx context.Context) ([]providers.User, error) {
	return readLocal(p, ctx, "users", validateUsers, p.localUsers, func() ([]providers.User, error) {
		return nil, providers.Unsupported("list users")
	})
}

func validateUsers(ctx context.Context, db *sql.DB) error {
	if err := localdb.RequireTables(ctx, db, "accounts"); err != nil {
		return err
	}
	return localdb.RequireColumns(ctx, db, "accounts", "id", "name")
}

// localUsers reads accounts (id 0, the system account, and unnamed rows are
// skipped). IsAdmin is true for account 1, the server owner. Last activity is
// the newest viewed_at of the account when metadata_item_views is readable.
func (p *Provider) localUsers(ctx context.Context, db *sql.DB) ([]providers.User, error) {
	last := map[int64]time.Time{}
	if localdb.RequireTables(ctx, db, "metadata_item_views") == nil && localdb.RequireColumns(ctx, db, "metadata_item_views", "account_id", "viewed_at") == nil {
		rows, err := db.QueryContext(ctx, `SELECT account_id, max(viewed_at) FROM metadata_item_views GROUP BY account_id`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id sql.NullInt64
			var v any
			if err := rows.Scan(&id, &v); err != nil {
				rows.Close()
				return nil, err
			}
			if id.Valid {
				last[id.Int64] = parseDBTime(v)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	rows, err := db.QueryContext(ctx, `SELECT id, name FROM accounts WHERE id > 0 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []providers.User{}
	for rows.Next() {
		var id int64
		var name sql.NullString
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		if strings.TrimSpace(name.String) == "" {
			continue
		}
		out = append(out, providers.User{ID: strconv.FormatInt(id, 10), Name: name.String, IsAdmin: id == 1, LastActivity: last[id]})
	}
	return out, rows.Err()
}

// Devices lists client devices known to the server. Local-only, like Users.
func (p *Provider) Devices(ctx context.Context) ([]providers.Device, error) {
	return readLocal(p, ctx, "devices", validateDevices, p.localDevices, func() ([]providers.Device, error) {
		return nil, providers.Unsupported("list devices")
	})
}

func validateDevices(ctx context.Context, db *sql.DB) error {
	if err := localdb.RequireTables(ctx, db, "devices"); err != nil {
		return err
	}
	return localdb.RequireColumns(ctx, db, "devices", "id", "identifier", "name", "product")
}

// localDBDiagnostics reports the feature-level schema checks used by local
// reads. The API calls this only for an explicitly requested connection test;
// normal reads still validate lazily and fall back independently.
func localDBDiagnostics(ctx context.Context, _ string, db *sql.DB) []providers.LocalDBFeature {
	check := func(name string, validate func(context.Context, *sql.DB) error) providers.LocalDBFeature {
		if err := validate(ctx, db); err != nil {
			return providers.LocalDBFeature{Name: name, State: "fallback", Message: "Required local schema is unavailable; this feature will use the API."}
		}
		return providers.LocalDBFeature{Name: name, State: "local", Message: "Schema is ready for local reads."}
	}
	return []providers.LocalDBFeature{
		check("libraries", validateSections),
		check("library inventory", validateItems),
		check("recently added", validateRecent),
		check("users", validateUsers),
		check("devices", validateDevices),
		{Name: "history", State: "api", Message: "Plex history is read from the API."},
		{Name: "live sessions", State: "api", Message: "Live sessions exist only in server memory."},
	}
}

func (p *Provider) localDevices(ctx context.Context, db *sql.DB) ([]providers.Device, error) {
	ver, upd := "NULL", "NULL"
	switch {
	case hasColumn(ctx, db, "devices", "version"):
		ver = "version"
	case hasColumn(ctx, db, "devices", "product_version"):
		ver = "product_version"
	}
	if hasColumn(ctx, db, "devices", "updated_at") {
		upd = "updated_at"
	}
	rows, err := db.QueryContext(ctx, `SELECT identifier, name, product, `+ver+`, `+upd+` FROM devices ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []providers.Device{}
	for rows.Next() {
		var ident, name, product, version sql.NullString
		var updated any
		if err := rows.Scan(&ident, &name, &product, &version, &updated); err != nil {
			return nil, err
		}
		if ident.String == "" {
			continue
		}
		out = append(out, providers.Device{ID: ident.String, Name: name.String, Client: product.String, AppVersion: version.String, LastActivity: parseDBTime(updated)})
	}
	return out, rows.Err()
}

// localCapabilities upgrades the users and devices capabilities when the local
// database is configured and has the tables they need.
func (p *Provider) localCapabilities(ctx context.Context, caps providers.Capabilities) {
	if strings.TrimSpace(p.cfg.LocalDB) == "" {
		return
	}
	db, err := p.localHandle()
	if err != nil {
		return
	}
	if p.localCheck(ctx, db, "users", validateUsers) == nil {
		caps[providers.CapUsers] = providers.CapabilityStatus{Support: providers.SupportNative, Note: "Read from Plex's own database (account ids are the server's local account ids)."}
	}
	if p.localCheck(ctx, db, "devices", validateDevices) == nil {
		caps[providers.CapDevices] = providers.CapabilityStatus{Support: providers.SupportNative, Note: "Read from Plex's own database."}
	}
}
