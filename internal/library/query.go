package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sort"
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
			return "0", nil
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
		if err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(size_bytes) FROM library_items
			WHERE server_id=? AND removed_at IS NULL AND item_type<>'series'`, sv.ID).Scan(&ss.Items, &ss.ItemsWithSize); err != nil {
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
	w, args := f.where("i.server_id")
	present := w + " AND i.removed_at IS NULL"
	o := &Overview{Types: []TypeTotal{}, Libraries: []LibraryTotal{}}
	rows, err := s.db.R.QueryContext(ctx, `SELECT item_type, COUNT(*), COUNT(size_bytes), COALESCE(SUM(size_bytes),0), COALESCE(SUM(runtime_ms),0)
		FROM library_items i WHERE `+present+` GROUP BY item_type ORDER BY 2 DESC`, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var t TypeTotal
		if err := rows.Scan(&t.Type, &t.Items, &t.ItemsWithSize, &t.SizeBytes, &t.RuntimeMS); err != nil {
			rows.Close()
			return nil, err
		}
		if t.Type == string(providers.ItemSeries) {
			o.Series = t.Items
			continue
		}
		o.Types = append(o.Types, t)
		o.Items += t.Items
		o.ItemsWithSize += t.ItemsWithSize
		o.SizeBytes += t.SizeBytes
	}
	rows.Close()

	rows, err = s.db.R.QueryContext(ctx, `SELECT i.server_id, sv.name, i.library_remote_id, COALESCE(l.name, ''), COUNT(*), COUNT(i.size_bytes),
		COALESCE(SUM(i.size_bytes),0) FROM library_items i JOIN servers sv ON sv.id=i.server_id
		LEFT JOIN libraries l ON l.server_id=i.server_id AND l.remote_id=i.library_remote_id
		WHERE `+present+` AND i.item_type<>'series' GROUP BY i.server_id, i.library_remote_id ORDER BY 7 DESC, 5 DESC`, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var l LibraryTotal
		if err := rows.Scan(&l.ServerID, &l.ServerName, &l.LibraryID, &l.LibraryName, &l.Items, &l.ItemsWithSize, &l.SizeBytes); err != nil {
			rows.Close()
			return nil, err
		}
		o.Libraries = append(o.Libraries, l)
	}
	rows.Close()

	video := present + " AND i.item_type IN ('movie','episode','video')"
	for _, d := range []struct {
		col  string
		dest *[]Bucket
	}{{"resolution", &o.Resolution}, {"video_codec", &o.VideoCodec}, {"hdr", &o.HDR}, {"container", &o.Container}} {
		cond := video
		if d.col == "container" {
			cond = present + " AND i.item_type<>'series'"
		}
		b, err := s.buckets(ctx, `SELECT i.`+d.col+`, COUNT(*), COALESCE(SUM(i.size_bytes),0) FROM library_items i WHERE `+cond+
			` GROUP BY 1 ORDER BY 2 DESC LIMIT 25`, args)
		if err != nil {
			return nil, err
		}
		*d.dest = b
	}
	// Audio codecs are a list per item: an item counts once for each codec.
	raw, err := s.buckets(ctx, `SELECT i.audio_codecs, COUNT(*), COALESCE(SUM(i.size_bytes),0) FROM library_items i WHERE `+present+
		` AND i.item_type<>'series' GROUP BY 1`, args)
	if err != nil {
		return nil, err
	}
	o.AudioCodec = splitBuckets(raw)

	if o.Growth, err = s.growth(ctx, present, args, months); err != nil {
		return nil, err
	}
	lw, largs := f.where("l.server_id")
	rows, err = s.db.R.QueryContext(ctx, `SELECT ls.day, SUM(ls.item_count) FROM library_snapshots ls JOIN libraries l ON l.id=ls.library_id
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

func (s *Service) buckets(ctx context.Context, q string, args []any) ([]Bucket, error) {
	rows, err := s.db.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Bucket{}
	for rows.Next() {
		var b Bucket
		if err := rows.Scan(&b.Label, &b.Items, &b.SizeBytes); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func splitBuckets(in []Bucket) []Bucket {
	m := map[string]*Bucket{}
	for _, b := range in {
		labels := strings.Split(b.Label, ",")
		for _, l := range labels {
			x := m[l]
			if x == nil {
				x = &Bucket{Label: l}
				m[l] = x
			}
			x.Items += b.Items
			x.SizeBytes += b.SizeBytes
		}
	}
	out := make([]Bucket, 0, len(m))
	for _, b := range m {
		out = append(out, *b)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Items != out[j].Items {
			return out[i].Items > out[j].Items
		}
		return out[i].Label < out[j].Label
	})
	if len(out) > 25 {
		out = out[:25]
	}
	return out
}

// growth counts, for each of the last months, the tracked items present at
// the end of the month: added (by the server's date, else first seen) before
// it and not removed by then. Items removed before Waywatch started tracking
// are unknown, so the line is a lower bound for the past.
func (s *Service) growth(ctx context.Context, present string, args []any, months int) ([]GrowthPoint, error) {
	base := strings.Replace(present, " AND i.removed_at IS NULL", "", 1) + " AND i.item_type<>'series'"
	now := s.now().UTC()
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -(months - 1), 0)
	added := map[string]int64{}
	removed := map[string]int64{}
	var before int64
	rows, err := s.db.R.QueryContext(ctx, `SELECT strftime('%Y-%m', COALESCE(i.added_at, i.first_seen_at)/1000, 'unixepoch'),
		strftime('%Y-%m', i.removed_at/1000, 'unixepoch'), COUNT(*) FROM library_items i WHERE `+base+` GROUP BY 1, 2`, args...)
	if err != nil {
		return nil, err
	}
	startKey := start.Format("2006-01")
	for rows.Next() {
		var a string
		var r sql.NullString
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
		if r.Valid {
			if r.String < startKey {
				before -= n
			} else {
				removed[r.String] += n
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
	Sort      string // added (default), title, size
	Limit     int
	Offset    int
}

var itemTypes = []string{"movie", "episode", "track", "audiobook", "video", "other", "series"}

// Items lists tracked items and the total matching.
func (s *Service) Items(ctx context.Context, f Filter, q ItemQuery) ([]Item, int64, error) {
	w, args := f.where("i.server_id")
	if q.Removed {
		w += " AND i.removed_at IS NOT NULL"
	} else {
		w += " AND i.removed_at IS NULL"
	}
	switch {
	case q.Type == "":
		w += " AND i.item_type<>'series'"
	case slices.Contains(itemTypes, q.Type):
		w += " AND i.item_type=?"
		args = append(args, q.Type)
	default:
		return nil, 0, badRequest("unknown type")
	}
	if q.LibraryID != "" {
		w += " AND i.library_remote_id=?"
		args = append(args, q.LibraryID)
	}
	if v := strings.TrimSpace(q.Q); v != "" {
		w += ` AND (i.title LIKE ? ESCAPE '\' OR i.parent_title LIKE ? ESCAPE '\')`
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(v) + "%"
		args = append(args, like, like)
	}
	order := " ORDER BY COALESCE(i.added_at, i.first_seen_at) DESC, i.id DESC"
	switch q.Sort {
	case "", "added":
	case "title":
		order = " ORDER BY i.parent_title COLLATE NOCASE, i.season_number, i.episode_number, i.title COLLATE NOCASE, i.id"
	case "size":
		order = " ORDER BY i.size_bytes IS NULL, i.size_bytes DESC, i.id"
	case "removed":
		order = " ORDER BY i.removed_at DESC, i.id DESC"
	default:
		return nil, 0, badRequest("unknown sort")
	}
	if q.Limit <= 0 {
		q.Limit = 50
	}
	var total int64
	if err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM library_items i WHERE `+w, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+itemCols+itemJoins+` WHERE `+w+order+` LIMIT ? OFFSET ?`, append(args, q.Limit, q.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Item{}
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, it)
	}
	return out, total, rows.Err()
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
