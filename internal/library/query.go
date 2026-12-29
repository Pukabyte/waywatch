package library

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// ErrBadRequest marks invalid query parameters.
var ErrBadRequest = errors.New("bad request")

func badRequest(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrBadRequest, fmt.Sprintf(format, a...))
}

// Filter restricts a query. Scope nil means every server; an empty Scope
// means none. ServerID, when set, narrows further.
type Filter struct {
	Scope    []int64
	ServerID int64
	From, To time.Time // play range for play-based analytics
}

// where returns a condition on col for the filter's servers.
func (f Filter) where(col string) (string, []any) {
	var parts []string
	var args []any
	if f.Scope != nil {
		if len(f.Scope) == 0 {
			return col + "=0", nil // no server; a plain 0 would leave INDEXED BY without a plan
		}
		parts = append(parts, col+" IN ("+strings.TrimSuffix(strings.Repeat("?,", len(f.Scope)), ",")+")")
		for _, id := range f.Scope {
			args = append(args, id)
		}
	}
	if f.ServerID > 0 {
		parts = append(parts, col+"=?")
		args = append(args, f.ServerID)
	}
	if len(parts) == 0 {
		return "1=1", nil
	}
	return strings.Join(parts, " AND "), args
}

func (f Filter) playRange() (int64, int64) { return f.From.UnixMilli(), f.To.UnixMilli() }

// ---------------------------------------------------------------- status

// LibraryProgress is one library's progress in the current pass.
type LibraryProgress struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Done       bool   `json:"done"`
	ItemsSeen  int64  `json:"items_seen"`
	ItemsTotal *int64 `json:"items_total"`
}

// ServerStatus is the library tracking state of one server.
type ServerStatus struct {
	ServerID   int64  `json:"server_id"`
	ServerName string `json:"server_name"`
	Provider   string `json:"provider"`
	// Supported is false when the server (or its API key) cannot list
	// library items; Reason says why.
	Supported bool      `json:"supported"`
	Reason    string    `json:"reason,omitempty"`
	Sync      SyncState `json:"sync"`
	// Syncing is true while the job is reading this server right now.
	Syncing   bool              `json:"syncing"`
	Libraries []LibraryProgress `json:"libraries"`
	// Items is the number of present items tracked (series excluded).
	Items int64 `json:"items"`
	// ItemsWithSize is how many of them have a reported file size.
	ItemsWithSize int64 `json:"items_with_size"`
	// Complete is true once a complete pass has finished (the data covers
	// the whole library as of LastCompleteAt).
	Complete bool `json:"complete"`
}

// Status returns the library tracking state of every server in scope.
func (s *Service) Status(ctx context.Context, f Filter) ([]ServerStatus, error) {
	list, err := s.servers.List(ctx)
	if err != nil {
		return nil, err
	}
	running := s.Running()
	out := []ServerStatus{}
	for _, sv := range list {
		if f.Scope != nil && !slices.Contains(f.Scope, sv.ID) {
			continue
		}
		if f.ServerID > 0 && f.ServerID != sv.ID {
			continue
		}
		st, err := s.state(ctx, sv.ID)
		if err != nil {
			return nil, err
		}
		ss := ServerStatus{ServerID: sv.ID, ServerName: sv.Name, Provider: string(sv.Provider), Sync: *st, Syncing: running == sv.ID,
			Libraries: []LibraryProgress{}, Complete: st.LastCompleteAt != nil}
		ss.Sync.Incremental = s.incrementalCapable(sv.ID)
		cs, ok := sv.Capabilities[providers.CapLibraryItems]
		ss.Supported = ok && cs.Support.Available()
		switch {
		case !sv.Enabled:
			ss.Reason = "The server is disabled in Waywatch."
		case !ok || cs.Support == providers.SupportUnknown:
			ss.Reason = "Not detected yet. Refresh the server to detect whether it can list library items."
		case !ss.Supported:
			ss.Reason = cs.Note
			if ss.Reason == "" {
				ss.Reason = "This server cannot list library items."
			}
		}
		rows, err := s.db.R.QueryContext(ctx, `SELECT library_remote_id,name,done,items_seen,items_total FROM library_sync_libraries
			WHERE server_id=? AND generation=? ORDER BY position`, sv.ID, st.Generation)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var lp LibraryProgress
			if err := rows.Scan(&lp.ID, &lp.Name, &lp.Done, &lp.ItemsSeen, &lp.ItemsTotal); err != nil {
				rows.Close()
				return nil, err
			}
			ss.Libraries = append(ss.Libraries, lp)
		}
		rows.Close()
		if err := s.db.R.QueryRowContext(ctx, `SELECT COALESCE(SUM(items),0), COALESCE(SUM(items_with_size),0) FROM library_totals
			WHERE server_id=? AND item_type<>'series'`, sv.ID).Scan(&ss.Items, &ss.ItemsWithSize); err != nil {
			return nil, err
		}
		out = append(out, ss)
	}
	return out, nil
}

// ---------------------------------------------------------------- overview

// Bucket is one value of a distribution.
type Bucket struct {
	Label     string `json:"label"` // "" = not reported
	Items     int64  `json:"items"`
	SizeBytes int64  `json:"size_bytes"` // of the items with a reported size
}

// TypeTotal is the total of one item type.
type TypeTotal struct {
	Type          string `json:"type"`
	Items         int64  `json:"items"`
	ItemsWithSize int64  `json:"items_with_size"`
	SizeBytes     int64  `json:"size_bytes"`
	RuntimeMS     int64  `json:"runtime_ms"`
}

// LibraryTotal is one library's size.
type LibraryTotal struct {
	ServerID      int64  `json:"server_id"`
	ServerName    string `json:"server_name"`
	LibraryID     string `json:"library_id"`
	LibraryName   string `json:"library_name"`
	Items         int64  `json:"items"`
	ItemsWithSize int64  `json:"items_with_size"`
	SizeBytes     int64  `json:"size_bytes"`
}

// GrowthPoint is the number of tracked items present at the end of a month.
type GrowthPoint struct {
	Month string `json:"month"` // YYYY-MM (UTC)
	Items int64  `json:"items"`
	Added int64  `json:"added"`
}

// CountPoint is one day of the stored library counts.
type CountPoint struct {
	Day   string `json:"day"`
	Items int64  `json:"items"`
}

// Overview is the library summary.
type Overview struct {
	Types         []TypeTotal    `json:"types"`
	Series        int64          `json:"series"`
	Libraries     []LibraryTotal `json:"libraries"`
	Items         int64          `json:"items"`
	ItemsWithSize int64          `json:"items_with_size"`
	SizeBytes     int64          `json:"size_bytes"`
	Resolution    []Bucket       `json:"resolution"`
	VideoCodec    []Bucket       `json:"video_codec"`
	HDR           []Bucket       `json:"hdr"`
	Container     []Bucket       `json:"container"`
	AudioCodec    []Bucket       `json:"audio_codec"`
	// Growth is derived from tracked items and their added dates; Counts
	// are the item counts recorded every 6 hours by the inventory sync.
	Growth []GrowthPoint `json:"growth"`
	Counts []CountPoint  `json:"counts"`
	Recent []Item        `json:"recently_added"`
}

// Overview returns totals, storage, distributions, growth and the newest items.
func (s *Service) Overview(ctx context.Context, f Filter, months int) (*Overview, error) {
	if months <= 0 || months > 120 {
		months = 24
	}
	o := &Overview{Types: []TypeTotal{}, Libraries: []LibraryTotal{}}
	if err := s.totals(ctx, f, o); err != nil {
		return nil, err
	}
	var err error
	if o.Growth, err = s.growth(ctx, f, months); err != nil {
		return nil, err
	}
	lw, largs := f.where("l.server_id")
	rows, err := s.db.R.QueryContext(ctx, `SELECT ls.day, SUM(ls.item_count) FROM library_snapshots ls JOIN libraries l ON l.id=ls.library_id
		WHERE `+lw+` AND ls.day >= ? GROUP BY ls.day ORDER BY ls.day`, append(largs, s.now().UTC().AddDate(0, -months, 0).Format("2006-01-02"))...)
	if err != nil {
		return nil, err
	}
	o.Counts = []CountPoint{}
	for rows.Next() {
		var c CountPoint
		if err := rows.Scan(&c.Day, &c.Items); err != nil {
			rows.Close()
			return nil, err
		}
		o.Counts = append(o.Counts, c)
	}
	rows.Close()
	o.Recent, _, err = s.Items(ctx, f, ItemQuery{Sort: "added", Limit: 12})
	if err != nil {
		return nil, err
	}
	return o, nil
}

// totals fills the counts, storage and format distributions of o from
// library_totals, which triggers keep exact (migration 0026), so it does not
// read the items.
func (s *Service) totals(ctx context.Context, f Filter, o *Overview) error {
	w, args := f.where("t.server_id")
	rows, err := s.db.R.QueryContext(ctx, `SELECT t.server_id, sv.name, t.library_remote_id, COALESCE(l.name,''), t.item_type, t.resolution,
		t.video_codec, t.hdr, t.container, t.audio_codecs, t.items, t.items_with_size, t.size_bytes, t.runtime_ms
		FROM library_totals t JOIN servers sv ON sv.id=t.server_id
		LEFT JOIN libraries l ON l.server_id=t.server_id AND l.remote_id=t.library_remote_id WHERE `+w, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	type libKey struct {
		server int64
		id     string
	}
	types, libs := map[string]*TypeTotal{}, map[libKey]*LibraryTotal{}
	resolution, codec, hdr, container, audio := map[string]*Bucket{}, map[string]*Bucket{}, map[string]*Bucket{}, map[string]*Bucket{}, map[string]*Bucket{}
	for rows.Next() {
		var l LibraryTotal
		var t TypeTotal
		var vRes, vCodec, vHDR, vContainer, vAudio string
		if err := rows.Scan(&l.ServerID, &l.ServerName, &l.LibraryID, &l.LibraryName, &t.Type, &vRes, &vCodec, &vHDR, &vContainer, &vAudio,
			&t.Items, &t.ItemsWithSize, &t.SizeBytes, &t.RuntimeMS); err != nil {
			return err
		}
		if t.Type == string(providers.ItemSeries) {
			o.Series += t.Items
			continue
		}
		o.Items += t.Items
		o.ItemsWithSize += t.ItemsWithSize
		o.SizeBytes += t.SizeBytes
		tt := types[t.Type]
		if tt == nil {
			tt = &TypeTotal{Type: t.Type}
			types[t.Type] = tt
		}
		tt.Items += t.Items
		tt.ItemsWithSize += t.ItemsWithSize
		tt.SizeBytes += t.SizeBytes
		tt.RuntimeMS += t.RuntimeMS
		k := libKey{l.ServerID, l.LibraryID}
		lt := libs[k]
		if lt == nil {
			lt = &l
			libs[k] = lt
		}
		lt.Items += t.Items
		lt.ItemsWithSize += t.ItemsWithSize
		lt.SizeBytes += t.SizeBytes
		if t.Type == "movie" || t.Type == "episode" || t.Type == "video" {
			addBucket(resolution, vRes, t.Items, t.SizeBytes)
			addBucket(codec, vCodec, t.Items, t.SizeBytes)
			addBucket(hdr, vHDR, t.Items, t.SizeBytes)
		}
		addBucket(container, vContainer, t.Items, t.SizeBytes)
		// Audio codecs are a list per item: an item counts once for each codec.
		for _, c := range strings.Split(vAudio, ",") {
			addBucket(audio, c, t.Items, t.SizeBytes)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, t := range types {
		o.Types = append(o.Types, *t)
	}
	slices.SortFunc(o.Types, func(a, b TypeTotal) int {
		return cmp.Or(cmp.Compare(b.Items, a.Items), cmp.Compare(a.Type, b.Type))
	})
	for _, l := range libs {
		o.Libraries = append(o.Libraries, *l)
	}
	slices.SortFunc(o.Libraries, func(a, b LibraryTotal) int {
		return cmp.Or(cmp.Compare(b.SizeBytes, a.SizeBytes), cmp.Compare(b.Items, a.Items),
			cmp.Compare(a.ServerID, b.ServerID), cmp.Compare(a.LibraryID, b.LibraryID))
	})
	o.Resolution, o.VideoCodec, o.HDR = topBuckets(resolution), topBuckets(codec), topBuckets(hdr)
	o.Container, o.AudioCodec = topBuckets(container), topBuckets(audio)
	return nil
}

func addBucket(m map[string]*Bucket, label string, items, size int64) {
	b := m[label]
	if b == nil {
		b = &Bucket{Label: label}
		m[label] = b
	}
	b.Items += items
	b.SizeBytes += size
}

// topBuckets returns the 25 largest buckets, most items first.
func topBuckets(m map[string]*Bucket) []Bucket {
	out := make([]Bucket, 0, len(m))
	for _, b := range m {
		out = append(out, *b)
	}
	slices.SortFunc(out, func(a, b Bucket) int {
		return cmp.Or(cmp.Compare(b.Items, a.Items), cmp.Compare(a.Label, b.Label))
	})
	return out[:min(len(out), 25)]
}

// growth counts, for each of the last months, the tracked items present at
// the end of the month: added (by the server's date, else first seen) before
// it and not removed by then. Items removed before Waywatch started tracking
// are unknown, so the line is a lower bound for the past.
func (s *Service) growth(ctx context.Context, f Filter, months int) ([]GrowthPoint, error) {
	w, args := f.where("server_id")
	now := s.now().UTC()
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -(months - 1), 0)
	added := map[string]int64{}
	removed := map[string]int64{}
	var before int64
	rows, err := s.db.R.QueryContext(ctx, `SELECT added, removed, SUM(items) FROM library_months WHERE `+w+` GROUP BY 1, 2`, args...)
	if err != nil {
		return nil, err
	}
	startKey := start.Format("2006-01")
	for rows.Next() {
		var a, r string
		var n int64
		if err := rows.Scan(&a, &r, &n); err != nil {
			rows.Close()
			return nil, err
		}
		if a < startKey {
			before += n
		} else {
			added[a] += n
		}
		if r != "" {
			if r < startKey {
				before -= n
			} else {
				removed[r] += n
			}
		}
	}
	rows.Close()
	out := make([]GrowthPoint, 0, months)
	cur := before
	for m := start; !m.After(now); m = m.AddDate(0, 1, 0) {
		k := m.Format("2006-01")
		cur += added[k] - removed[k]
		out = append(out, GrowthPoint{Month: k, Items: cur, Added: added[k]})
	}
	return out, nil
}

// ---------------------------------------------------------------- items

// Item is one tracked item.
type Item struct {
	ID            int64    `json:"id"`
	ServerID      int64    `json:"server_id"`
	ServerName    string   `json:"server_name"`
	RemoteID      string   `json:"remote_id"`
	LibraryID     string   `json:"library_id"`
	LibraryName   string   `json:"library_name"`
	Type          string   `json:"type"`
	Title         string   `json:"title"`
	ParentTitle   string   `json:"parent_title"`
	SeasonNumber  *int64   `json:"season_number"`
	EpisodeNumber *int64   `json:"episode_number"`
	Year          *int64   `json:"year"`
	AddedAt       *int64   `json:"added_at"`
	RuntimeMS     *int64   `json:"runtime_ms"`
	Container     string   `json:"container"`
	VideoCodec    string   `json:"video_codec"`
	Resolution    string   `json:"resolution"`
	HDR           string   `json:"hdr"`
	AudioCodecs   []string `json:"audio_codecs"`
	Bitrate       *int64   `json:"bitrate"`
	SizeBytes     *int64   `json:"size_bytes"`
	IMDbID        string   `json:"imdb_id"`
	TMDbID        string   `json:"tmdb_id"`
	TVDbID        string   `json:"tvdb_id"`
	FirstSeenAt   int64    `json:"first_seen_at"`
	LastSeenAt    int64    `json:"last_seen_at"`
	RemovedAt     *int64   `json:"removed_at"`
}

const itemCols = `i.id,i.server_id,sv.name,i.remote_id,i.library_remote_id,COALESCE(l.name,''),i.item_type,i.title,i.parent_title,
	i.season_number,i.episode_number,i.year,i.added_at,i.runtime_ms,i.container,i.video_codec,i.resolution,i.hdr,i.audio_codecs,i.bitrate,
	i.size_bytes,i.imdb_id,i.tmdb_id,i.tvdb_id,i.first_seen_at,i.last_seen_at,i.removed_at`

const itemJoins = ` FROM library_items i JOIN servers sv ON sv.id=i.server_id
	LEFT JOIN libraries l ON l.server_id=i.server_id AND l.remote_id=i.library_remote_id`

func scanItem(r interface{ Scan(...any) error }) (Item, error) {
	var it Item
	var audio string
	err := r.Scan(&it.ID, &it.ServerID, &it.ServerName, &it.RemoteID, &it.LibraryID, &it.LibraryName, &it.Type, &it.Title, &it.ParentTitle,
		&it.SeasonNumber, &it.EpisodeNumber, &it.Year, &it.AddedAt, &it.RuntimeMS, &it.Container, &it.VideoCodec, &it.Resolution, &it.HDR,
		&audio, &it.Bitrate, &it.SizeBytes, &it.IMDbID, &it.TMDbID, &it.TVDbID, &it.FirstSeenAt, &it.LastSeenAt, &it.RemovedAt)
	it.AudioCodecs = []string{}
	if audio != "" {
		it.AudioCodecs = strings.Split(audio, ",")
	}
	return it, err
}

// ItemQuery filters the item list.
type ItemQuery struct {
	LibraryID string
	Type      string // item type; "" = every type except series
	Q         string // title search
	Removed   bool   // list removed items instead of present ones
	// Sort is added (default), title, size, runtime or removed, optionally
	// with _asc or _desc. Alone, title is ascending and the others descending.
	Sort   string
	Limit  int
	Offset int
}

var itemTypes = []string{"movie", "episode", "track", "audiobook", "video", "other", "series"}

// itemOrders are the sortable columns. Each matches an index of migration
// 0026 in both directions, so a page is read in order instead of sorting the
// library. Unknown sizes and run times come last either way.
var itemOrders = map[string]struct {
	cols []string
	asc  bool // direction without a suffix
}{
	"added":   {cols: []string{"COALESCE(i.added_at, i.first_seen_at)", "i.id"}},
	"size":    {cols: []string{"i.size_bytes", "i.id"}},
	"runtime": {cols: []string{"i.runtime_ms", "i.id"}},
	"removed": {cols: []string{"i.removed_at", "i.id"}},
	"title":   {cols: []string{"i.parent_title COLLATE NOCASE", "i.season_number", "i.episode_number", "i.title COLLATE NOCASE", "i.id"}, asc: true},
}

// orderBy returns the ORDER BY clause of a sort name.
func orderBy(sort string) (string, error) {
	name, dir, hasDir := strings.Cut(sort, "_")
	if name == "" {
		name = "added"
	}
	o, ok := itemOrders[name]
	if !ok || (hasDir && dir != "asc" && dir != "desc") {
		return "", badRequest("unknown sort")
	}
	asc := o.asc
	if hasDir {
		asc = dir == "asc"
	}
	parts := make([]string, len(o.cols))
	for i, c := range o.cols {
		parts[i] = c + " DESC"
		if asc {
			parts[i] = c + " ASC"
			if i == 0 && (name == "size" || name == "runtime") {
				parts[i] += " NULLS LAST"
			}
		}
	}
	return " ORDER BY " + strings.Join(parts, ", "), nil
}

// pageOf returns the FROM clause (and order) of one page of items matching
// where. The page's ids are chosen first, walking the index of the sorted
// column and stopping when the page is full; only those items are then read
// and joined with their names. The unary + keeps SQLite from choosing the
// server or added index instead, which would mean sorting every match (it
// does not change the value).
func pageOf(where, order, limit string) string {
	return pageFrom("library_items i", where, order, limit)
}

// pageFrom is pageOf choosing the ids from another FROM clause.
func pageFrom(from, where, order, limit string) string {
	where = strings.NewReplacer("i.server_id=", "+i.server_id=", "i.server_id IN", "+i.server_id IN", "COALESCE(", "+COALESCE(").Replace(where)
	return ` FROM (SELECT i.id AS page_id FROM ` + from + ` WHERE ` + where + order + ` ` + limit + `) x
		CROSS JOIN library_items i ON i.id=x.page_id JOIN servers sv ON sv.id=i.server_id
		LEFT JOIN libraries l ON l.server_id=i.server_id AND l.remote_id=i.library_remote_id` + order
}

// Items lists tracked items and the total matching.
func (s *Service) Items(ctx context.Context, f Filter, q ItemQuery) ([]Item, int64, error) {
	order, err := orderBy(q.Sort)
	if err != nil {
		return nil, 0, err
	}
	if q.Type != "" && !slices.Contains(itemTypes, q.Type) {
		return nil, 0, badRequest("unknown type")
	}
	if f.Scope != nil && len(f.Scope) == 0 {
		return []Item{}, 0, nil // SQLite refuses the forced index of a search that can match nothing
	}
	if q.Limit <= 0 {
		q.Limit = 50
	}
	w, args := f.where("i.server_id")
	if q.Type != string(providers.ItemSeries) {
		// Also with another type: it is what makes the partial indexes usable.
		w += " AND i.item_type<>'series'"
	}
	if q.Type != "" {
		w += " AND i.item_type=?"
		args = append(args, q.Type)
	}
	if q.LibraryID != "" {
		w += " AND i.library_remote_id=?"
		args = append(args, q.LibraryID)
	}
	v := strings.TrimSpace(q.Q)
	var total int64
	if !q.Removed && v == "" {
		if err := s.db.R.QueryRowContext(ctx, `SELECT COALESCE(SUM(i.items),0) FROM library_totals i WHERE `+w, args...).Scan(&total); err != nil {
			return nil, 0, err
		}
	}
	if q.Removed {
		w += " AND i.removed_at IS NOT NULL"
	} else {
		w += " AND i.removed_at IS NULL"
	}
	if v != "" {
		like, escape := "%"+v+"%", ""
		if strings.ContainsAny(v, `\%_`) {
			// Only when needed: it slows a scan of a large library by about 4%.
			like, escape = "%"+strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(v)+"%", ` ESCAPE '\'`
		}
		w += ` AND (i.title LIKE ?` + escape + ` OR i.parent_title LIKE ?` + escape + `)`
		args = append(args, like, like)
		if !q.Removed && q.Type != string(providers.ItemSeries) {
			ids, ok, err := s.searchIDs(ctx, v, like, w, args)
			if err != nil {
				return nil, 0, err
			}
			if ok {
				total = int64(len(ids))
				if int64(q.Offset) >= total {
					return []Item{}, total, nil
				}
				items, err := s.readItems(ctx, pageFrom(idList, "1", order, "LIMIT ? OFFSET ?"), []any{jsonIDs(ids), q.Limit, q.Offset})
				return items, total, err
			}
		}
	}
	if q.Removed || v != "" {
		count := " FROM library_items i"
		if !q.Removed && q.Type != string(providers.ItemSeries) {
			// Holds both titles, so the search does not read the items themselves.
			count += " INDEXED BY library_items_by_title"
		}
		if err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*)`+count+` WHERE `+w, args...).Scan(&total); err != nil {
			return nil, 0, err
		}
	}
	if total == 0 || int64(q.Offset) >= total {
		return []Item{}, total, nil
	}
	items, err := s.readItems(ctx, pageOf(w, order, "LIMIT ? OFFSET ?"), append(args, q.Limit, q.Offset))
	return items, total, err
}

// readItems reads the items of a FROM clause built by pageOf or pageFrom.
func (s *Service) readItems(ctx context.Context, from string, args []any) ([]Item, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+itemCols+from, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Item{}
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- changes

// Change is one addition, removal or restoration.
type Change struct {
	ID            int64  `json:"id"`
	ServerID      int64  `json:"server_id"`
	ServerName    string `json:"server_name"`
	ItemID        *int64 `json:"item_id"`
	At            int64  `json:"at"`
	Kind          string `json:"kind"`
	LibraryID     string `json:"library_id"`
	LibraryName   string `json:"library_name"`
	Type          string `json:"type"`
	Title         string `json:"title"`
	ParentTitle   string `json:"parent_title"`
	SeasonNumber  *int64 `json:"season_number"`
	EpisodeNumber *int64 `json:"episode_number"`
	Year          *int64 `json:"year"`
}

// Changes lists additions and removals, newest first. before is an id
// cursor (0 = newest).
func (s *Service) Changes(ctx context.Context, f Filter, kind string, before int64, limit int) ([]Change, error) {
	w, args := f.where("e.server_id")
	switch kind {
	case "":
	case "added", "removed", "restored":
		w += " AND e.kind=?"
		args = append(args, kind)
	default:
		return nil, badRequest("unknown kind")
	}
	if before > 0 {
		w += " AND e.id<?"
		args = append(args, before)
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT e.id,e.server_id,sv.name,e.item_id,e.ts,e.kind,e.library_remote_id,COALESCE(l.name,''),e.item_type,
		e.title,e.parent_title,e.season_number,e.episode_number,e.year FROM library_item_events e JOIN servers sv ON sv.id=e.server_id
		LEFT JOIN libraries l ON l.server_id=e.server_id AND l.remote_id=e.library_remote_id
		WHERE `+w+` ORDER BY e.id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Change{}
	for rows.Next() {
		var c Change
		if err := rows.Scan(&c.ID, &c.ServerID, &c.ServerName, &c.ItemID, &c.At, &c.Kind, &c.LibraryID, &c.LibraryName, &c.Type,
			&c.Title, &c.ParentTitle, &c.SeasonNumber, &c.EpisodeNumber, &c.Year); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
