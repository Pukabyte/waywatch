package library

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/itemtags"
)

// Library analytics that combine tracked items with playback history. A
// play belongs to a tracked item when (plays.server_id, plays.item_remote_id)
// = (library_items.server_id, library_items.remote_id). Only finished plays
// (state = ended) count, as everywhere else in Waywatch. Definitions are in
// docs/metrics.md.

// Coverage tells how much of the playback history an answer could use.
type Coverage struct {
	// Plays is the number of finished plays in the range and scope.
	Plays int64 `json:"plays"`
	// Matched is how many of them belong to a tracked item. Plays of items
	// removed before tracking began, of live TV, or of servers that cannot
	// list items are never matched.
	Matched int64 `json:"matched"`
}

func (s *Service) coverage(ctx context.Context, f Filter) (Coverage, error) {
	w, args := f.where("p.server_id")
	from, to := f.playRange()
	var c Coverage
	// The by-item index answers this alone, but in full whatever the range is;
	// the default by-time one reads each play's row. That pays only for short ranges.
	index := ""
	if to-from > (120 * 24 * time.Hour).Milliseconds() {
		index = " INDEXED BY plays_ended_item"
	}
	// Grouped first, so each played item is looked up once, not once per play;
	// by type too, which is the index's order and saves sorting the plays.
	err := s.db.R.QueryRowContext(ctx, `SELECT COALESCE(SUM(x.n),0), COALESCE(SUM(CASE WHEN i.id IS NOT NULL THEN x.n END),0) FROM
		(SELECT p.server_id, p.item_remote_id, COUNT(*) AS n FROM plays p`+index+` WHERE p.state='ended' AND p.started_at>=? AND p.started_at<? AND `+w+`
			GROUP BY p.server_id, p.item_type, p.item_remote_id) x
		LEFT JOIN library_items i ON i.server_id=x.server_id AND i.remote_id=x.item_remote_id`, append([]any{from, to}, args...)...).
		Scan(&c.Plays, &c.Matched)
	return c, err
}

// itemPlays is a derived table of the finished plays in the range and scope
// per item: n plays, ms watched, the last start, tc transcoded and unk unknown
// methods, and csum over cn as the completion. Adding up before items are
// joined reads every play once and every played item once.
func itemPlays(f Filter) (string, []any) {
	w, args := f.where("p.server_id")
	from, to := f.playRange()
	return `(SELECT p.server_id, p.item_remote_id, COUNT(*) AS n, SUM(p.watched_ms) AS ms, MAX(p.started_at) AS last,
		SUM(p.play_method='transcode') AS tc, SUM(p.play_method='unknown') AS unk, COALESCE(SUM(p.media_duration_ms>0),0) AS cn,
		COALESCE(SUM(CASE WHEN p.media_duration_ms>0 THEN MIN(1.0, p.max_position_ms*1.0/p.media_duration_ms) END),0) AS csum
		FROM plays p WHERE p.state='ended' AND p.item_remote_id<>'' AND p.started_at>=? AND p.started_at<? AND ` + w + ` GROUP BY 1, 2)`,
		append([]any{from, to}, args...)
}

// playedItemJoins is itemJoins for the items i of an itemPlays table x.
var playedItemJoins = strings.Replace(itemJoins, " FROM library_items i",
	" CROSS JOIN library_items i ON i.server_id=x.server_id AND i.remote_id=x.item_remote_id", 1)

// ---------------------------------------------------------------- watch

// WatchItem is a tracked item with its plays.
type WatchItem struct {
	Item
	Plays        int64  `json:"plays"`
	WatchedMS    int64  `json:"watched_ms"`
	LastPlayedAt *int64 `json:"last_played_at"`
	// Completion is the average percentage reached over the plays in the
	// range that have a known run time (nil when none has one, and for
	// never watched items).
	Completion *float64 `json:"completion_pct"`
}

// WatchResult is a most, least or never watched list.
type WatchResult struct {
	Kind  string      `json:"kind"`
	Items []WatchItem `json:"items"`
	// Total and SizeBytes describe every matching item, not only the listed
	// ones (never watched only).
	Total     int64 `json:"total"`
	SizeBytes int64 `json:"size_bytes"`
	// HistoryStart is the start of the oldest play Waywatch has in scope:
	// "never watched" means "not watched since then".
	HistoryStart *int64   `json:"history_start"`
	MinAgeDays   int      `json:"min_age_days"`
	Coverage     Coverage `json:"coverage"`
}

// WatchQuery selects a watch list.
type WatchQuery struct {
	Kind       string // most, least, never
	Type       string // "" = movies, episodes and other playable items; "series" groups episodes
	MinAgeDays int    // never: only items added at least this long ago
	// Sort is, for most and least: plays, watched, last_played, completion or
	// title; for never: size, added or title. An _asc or _desc suffix sets the
	// direction. Empty keeps the list's own order.
	Sort  string
	Limit int
}

// watchOrder returns the ORDER BY columns of a most or least watched list.
func watchOrder(q WatchQuery) (string, error) {
	name, dir, hasDir := strings.Cut(strings.Replace(q.Sort, "last_played", "last", 1), "_")
	if name == "" {
		name, dir, hasDir = "plays", "desc", true
		if q.Kind == "least" {
			dir = "asc"
		}
	}
	col, ok := map[string]string{"plays": "SUM(x.n)", "watched": "SUM(x.ms)", "last": "MAX(x.last)", "completion": "SUM(x.csum)/NULLIF(SUM(x.cn),0)",
		"title": "CASE WHEN i.parent_title<>'' THEN i.parent_title ELSE i.title END COLLATE NOCASE"}[name]
	if !hasDir {
		dir = "desc"
		if name == "title" {
			dir = "asc"
		}
	}
	if !ok || (dir != "asc" && dir != "desc") {
		return "", badRequest("unknown sort")
	}
	d := strings.ToUpper(dir)
	switch name {
	case "plays":
		return col + " " + d + ", SUM(x.ms) " + d, nil
	case "title":
		return col + " " + d + ", i.season_number " + d + ", i.episode_number " + d, nil
	}
	return col + " " + d + " NULLS LAST, SUM(x.n) DESC", nil
}

// Watch lists the most watched (most plays in the range), least watched
// (fewest plays in the range, at least one) or never watched (present, no
// finished play ever recorded, added at least MinAgeDays ago) items.
func (s *Service) Watch(ctx context.Context, f Filter, q WatchQuery) (*WatchResult, error) {
	if q.Limit <= 0 {
		q.Limit = 25
	}
	if q.MinAgeDays < 0 {
		q.MinAgeDays = 0
	}
	typeCond := ""
	switch q.Type {
	case "":
	case "series", "movie", "episode", "track", "audiobook", "video", "other":
		typeCond = " AND i.item_type='" + q.Type + "'"
	default:
		return nil, badRequest("unknown type")
	}
	series := q.Type == "series"
	w, args := f.where("i.server_id")
	if !series {
		// Also with another type: it is what makes the partial indexes usable.
		w += " AND i.item_type<>'series'"
	}
	w += " AND i.removed_at IS NULL" + typeCond
	res := &WatchResult{Kind: q.Kind, Items: []WatchItem{}, MinAgeDays: q.MinAgeDays}
	var err error
	if res.Coverage, err = s.coverage(ctx, f); err != nil {
		return nil, err
	}
	var rows *sql.Rows
	switch q.Kind {
	case "most", "least":
		order, oerr := watchOrder(q)
		if oerr != nil {
			return nil, oerr
		}
		plays, pargs := itemPlays(f)
		joins := playedItemJoins
		if series {
			// The plays of a series are those of its episodes.
			joins = strings.Replace(itemJoins, " FROM library_items i", ` CROSS JOIN library_items e ON e.server_id=x.server_id AND e.remote_id=x.item_remote_id
				AND e.item_type='episode' CROSS JOIN library_items i ON i.server_id=e.server_id AND i.remote_id=e.parent_remote_id`, 1)
		}
		rows, err = s.db.R.QueryContext(ctx, `SELECT `+itemCols+`, SUM(x.n), SUM(x.ms), MAX(x.last), SUM(x.csum)*100/NULLIF(SUM(x.cn),0)
			FROM `+plays+` x`+joins+` WHERE `+w+` GROUP BY i.id ORDER BY `+order+`, i.id LIMIT ?`, append(append(pargs, args...), q.Limit)...)
	case "never":
		lw, largs := f.where("p.server_id")
		if err := s.db.R.QueryRowContext(ctx, `SELECT MIN(p.started_at) FROM plays p WHERE p.state='ended' AND `+lw, largs...).
			Scan(&res.HistoryStart); err != nil {
			return nil, err
		}
		cutoff := s.now().Add(-time.Duration(q.MinAgeDays) * 24 * time.Hour).UnixMilli()
		order, oerr := neverOrder(q.Sort)
		if oerr != nil {
			return nil, oerr
		}
		base, baseArgs := w, args
		w += ` AND COALESCE(i.added_at, i.first_seen_at) < ?`
		args = append(append([]any{}, args...), cutoff)
		if series {
			never := w + neverSeries
			// A series row has no file; its size is that of its present episodes.
			if err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM((SELECT SUM(e.size_bytes) FROM library_items e
				WHERE e.server_id=i.server_id AND e.parent_remote_id=i.remote_id AND e.item_type='episode' AND e.removed_at IS NULL)),0)
				`+presentSeries+` WHERE `+never, args...).Scan(&res.Total, &res.SizeBytes); err != nil {
				return nil, err
			}
			rows, err = s.db.R.QueryContext(ctx, `SELECT `+itemCols+`, 0, 0, NULL, NULL`+strings.Replace(itemJoins, " FROM library_items i", presentSeries, 1)+
				` WHERE `+never+order+` LIMIT ?`, append(args, q.Limit)...)
			break
		}
		// Every item of that age, less the played ones, so only the played
		// items are read.
		var played, playedSize int64
		all, err := s.olderThan(ctx, base, baseArgs, cutoff)
		if err != nil {
			return nil, err
		}
		res.Total, res.SizeBytes = all.items, all.size
		if err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(i.size_bytes),0) FROM `+playedItems+` x
			CROSS JOIN library_items i ON i.server_id=x.server_id AND i.remote_id=x.item_remote_id WHERE `+w, args...).
			Scan(&played, &playedSize); err != nil {
			return nil, err
		}
		res.Total -= played
		res.SizeBytes -= playedSize
		rows, err = s.db.R.QueryContext(ctx, `SELECT `+itemCols+`, 0, 0, NULL, NULL`+pageOf(w+` AND NOT EXISTS (SELECT 1 FROM plays p INDEXED BY plays_item
			WHERE p.server_id=i.server_id AND p.item_remote_id=i.remote_id AND p.state='ended')`, order, "LIMIT ?"), append(args, q.Limit)...)
	default:
		return nil, badRequest("kind must be most, least or never")
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		wi, err := scanWatch(rows)
		if err != nil {
			return nil, err
		}
		res.Items = append(res.Items, wi)
	}
	return res, rows.Err()
}

// presentSeries reads the present series from an index that holds only movies
// and series; SQLite would otherwise read every item of a server.
const presentSeries = ` FROM library_items i INDEXED BY library_items_requestable`

// neverSeries selects the series without a played episode. The IN repeats the
// index's own condition, which is how SQLite knows that it applies.
const neverSeries = ` AND i.item_type IN ('movie','series') AND (i.server_id, i.remote_id) NOT IN (SELECT e.server_id, e.parent_remote_id FROM ` + playedItems + ` x
	JOIN library_items e ON e.server_id=x.server_id AND e.remote_id=x.item_remote_id AND e.item_type='episode')`

// playedItems is every item with a finished play, once, read from the
// plays_ended_item index.
const playedItems = `(SELECT DISTINCT server_id, item_remote_id FROM plays WHERE state='ended' AND item_remote_id<>'')`

// itemSum is a number of items and their storage; sized is how many of them
// report a size.
type itemSum struct{ items, sized, size int64 }

// olderThan adds up the present playable items matching where that were added
// before cutoff: the kept totals (library_totals) less the newer items, which
// are few in a large library.
func (s *Service) olderThan(ctx context.Context, where string, args []any, cutoff int64) (itemSum, error) {
	var all, newer itemSum
	kept := strings.Replace(where, " AND i.removed_at IS NULL", "", 1)
	if err := s.db.R.QueryRowContext(ctx, `SELECT COALESCE(SUM(i.items),0), COALESCE(SUM(i.items_with_size),0), COALESCE(SUM(i.size_bytes),0)
		FROM library_totals i WHERE `+kept, args...).Scan(&all.items, &all.sized, &all.size); err != nil {
		return all, err
	}
	err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(i.size_bytes), COALESCE(SUM(i.size_bytes),0) FROM library_items i WHERE `+where+
		` AND COALESCE(i.added_at, i.first_seen_at)>=?`, append(append([]any{}, args...), cutoff)...).Scan(&newer.items, &newer.sized, &newer.size)
	return itemSum{all.items - newer.items, all.sized - newer.sized, all.size - newer.size}, err
}

// neverOrder is orderBy limited to the columns of lists of unplayed items.
func neverOrder(sort string) (string, error) {
	switch name, _, _ := strings.Cut(sort, "_"); name {
	case "":
		return orderBy("size")
	case "size", "added", "title":
		return orderBy(sort)
	}
	return "", badRequest("unknown sort")
}

func scanWatch(rows *sql.Rows) (WatchItem, error) {
	var wi WatchItem
	var audio string
	it := &wi.Item
	err := rows.Scan(&it.ID, &it.ServerID, &it.ServerName, &it.RemoteID, &it.LibraryID, &it.LibraryName, &it.Type, &it.Title, &it.ParentTitle,
		&it.SeasonNumber, &it.EpisodeNumber, &it.Year, &it.AddedAt, &it.RuntimeMS, &it.Container, &it.VideoCodec, &it.Resolution, &it.HDR,
		&audio, &it.Bitrate, &it.SizeBytes, &it.IMDbID, &it.TMDbID, &it.TVDbID, &it.FirstSeenAt, &it.LastSeenAt, &it.RemovedAt,
		&wi.Plays, &wi.WatchedMS, &wi.LastPlayedAt, &wi.Completion)
	it.AudioCodecs = []string{}
	if audio != "" {
		it.AudioCodecs = strings.Split(audio, ",")
	}
	return wi, err
}

// ---------------------------------------------------------------- popular

// Tag is a genre or actor with its plays.
type Tag struct {
	Name      string `json:"name"`
	Plays     int64  `json:"plays"`
	WatchedMS int64  `json:"watched_ms"`
	Items     int64  `json:"items"` // distinct tracked items (or series) played
}

// PopularResult is the most played genres or actors.
type PopularResult struct {
	Kind     string   `json:"kind"`
	Tags     []Tag    `json:"tags"`
	Coverage Coverage `json:"coverage"`
	// Tagged is how many matched plays had an item (or series) with at least
	// one tag of this kind.
	Tagged int64 `json:"tagged"`
}

// Popular ranks genres or actors by finished plays in the range. A play of
// an episode uses the episode's own tags, or its series' tags when the
// episode has none (servers usually tag the series, not each episode).
func (s *Service) Popular(ctx context.Context, f Filter, kind string, limit int) (*PopularResult, error) {
	k := itemtags.Genre
	switch kind {
	case "genre":
	case "actor":
		k = itemtags.Actor
	default:
		return nil, badRequest("kind must be genre or actor")
	}
	if limit <= 0 {
		limit = 20
	}
	res := &PopularResult{Kind: kind, Tags: []Tag{}}
	var err error
	if res.Coverage, err = s.coverage(ctx, f); err != nil {
		return nil, err
	}
	src, args := popularSource(f, k)
	if err := s.db.R.QueryRowContext(ctx, src+` SELECT COUNT(*) FROM src WHERE `+itemtags.Has("src.tag_item", k), args...).Scan(&res.Tagged); err != nil {
		return nil, err
	}
	rows, err := s.db.R.QueryContext(ctx, src+popularRanking(k), append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t Tag
		if err := rows.Scan(&t.Name, &t.Plays, &t.WatchedMS, &t.Items); err != nil {
			return nil, err
		}
		res.Tags = append(res.Tags, t)
	}
	return res, rows.Err()
}

// popularSource defines src: the finished plays in the range of tracked
// items, with the item whose names of this kind count.
func popularSource(f Filter, kind int) (string, []any) {
	w, args := f.where("p.server_id")
	from, to := f.playRange()
	return `WITH pl AS (SELECT i.id AS item_id, i.server_id, i.parent_remote_id, p.watched_ms FROM plays p
			JOIN library_items i ON i.server_id=p.server_id AND i.remote_id=p.item_remote_id
			WHERE p.state='ended' AND p.started_at>=? AND p.started_at<? AND ` + w + `),
		src AS (SELECT pl.watched_ms, CASE WHEN ` + itemtags.Has("pl.item_id", kind) + `
			THEN pl.item_id ELSE (SELECT s.id FROM library_items s WHERE s.server_id=pl.server_id AND s.remote_id=pl.parent_remote_id
			AND pl.parent_remote_id<>'') END AS tag_item FROM pl)`, append([]any{from, to}, args...)
}

// popularRanking ranks the names of src by plays, then watch time.
func popularRanking(kind int) string {
	return ` ` + itemtags.Ranked("src", "tag_item", kind, "COUNT(*)", "COALESCE(SUM(s.watched_ms),0)", "COUNT(DISTINCT s.tag_item)") +
		` ORDER BY 2 DESC, 3 DESC, name LIMIT ?`
}

// ---------------------------------------------------------------- transcoding

// FormatStat is how often one format of the library is transcoded.
type FormatStat struct {
	Label      string `json:"label"` // "" = not reported
	Plays      int64  `json:"plays"`
	Transcodes int64  `json:"transcodes"`
	Unknown    int64  `json:"unknown"` // plays whose method was not reported
}

// ItemTranscode is how often one item is transcoded.
type ItemTranscode struct {
	Item
	Plays      int64 `json:"plays"`
	Transcodes int64 `json:"transcodes"`
}

// TranscodeResult is transcoding frequency per item and per format of the
// tracked items played in the range.
type TranscodeResult struct {
	Items      []ItemTranscode `json:"items"`
	Resolution []FormatStat    `json:"resolution"`
	VideoCodec []FormatStat    `json:"video_codec"`
	HDR        []FormatStat    `json:"hdr"`
	Container  []FormatStat    `json:"container"`
	Coverage   Coverage        `json:"coverage"`
}

// Transcoding counts, per item and per stored format, the finished plays in
// the range and how many of them were transcoded.
func (s *Service) Transcoding(ctx context.Context, f Filter, limit int) (*TranscodeResult, error) {
	if limit <= 0 {
		limit = 25
	}
	res := &TranscodeResult{Items: []ItemTranscode{}}
	var err error
	if res.Coverage, err = s.coverage(ctx, f); err != nil {
		return nil, err
	}
	plays, args := itemPlays(f)
	rows, err := s.db.R.QueryContext(ctx, `SELECT i.id, i.resolution, i.video_codec, i.hdr, i.container, x.n, x.tc, x.unk FROM `+plays+` x
		CROSS JOIN library_items i ON i.server_id=x.server_id AND i.remote_id=x.item_remote_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type counted struct{ id, plays, transcodes int64 }
	top := []counted{}
	dims := [4]map[string]*FormatStat{{}, {}, {}, {}}
	for rows.Next() {
		var keys [4]string
		var c counted
		var unk int64
		if err := rows.Scan(&c.id, &keys[0], &keys[1], &keys[2], &keys[3], &c.plays, &c.transcodes, &unk); err != nil {
			return nil, err
		}
		for d, k := range keys {
			fs := dims[d][k]
			if fs == nil {
				fs = &FormatStat{Label: k}
				dims[d][k] = fs
			}
			fs.Plays += c.plays
			fs.Transcodes += c.transcodes
			fs.Unknown += unk
		}
		if c.transcodes > 0 {
			top = append(top, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	res.Resolution, res.VideoCodec, res.HDR, res.Container = sortFormats(dims[0]), sortFormats(dims[1]), sortFormats(dims[2]), sortFormats(dims[3])

	slices.SortFunc(top, func(a, b counted) int {
		return cmp.Or(cmp.Compare(b.transcodes, a.transcodes), cmp.Compare(b.plays, a.plays), cmp.Compare(a.id, b.id))
	})
	top = top[:min(len(top), limit)]
	if len(top) == 0 {
		return res, nil
	}
	ids := make([]any, len(top))
	for i, c := range top {
		ids[i] = c.id
	}
	items, err := s.readItems(ctx, itemJoins+` WHERE i.id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)`, ids)
	if err != nil {
		return nil, err
	}
	byID := map[int64]Item{}
	for _, it := range items {
		byID[it.ID] = it
	}
	for _, c := range top {
		if it, ok := byID[c.id]; ok {
			res.Items = append(res.Items, ItemTranscode{Item: it, Plays: c.plays, Transcodes: c.transcodes})
		}
	}
	return res, nil
}

func sortFormats(m map[string]*FormatStat) []FormatStat {
	out := make([]FormatStat, 0, len(m))
	for _, f := range m {
		out = append(out, *f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Plays != out[j].Plays {
			return out[i].Plays > out[j].Plays
		}
		return out[i].Label < out[j].Label
	})
	return out
}

// ---------------------------------------------------------------- recommendations

// Recommendation suggests a format change for an item that is usually
// transcoded. It is advice only: Waywatch never changes media.
type Recommendation struct {
	Item
	Plays      int64 `json:"plays"`
	Transcodes int64 `json:"transcodes"`
	// Reason is the most reported cause: video_codec, audio_codec,
	// container, bitrate, subtitles, hdr, resolution, other or unreported.
	Reason string `json:"reason"`
	// Reasons are the raw reasons the server reported, with counts.
	Reasons []ReasonCount `json:"reasons"`
	Advice  string        `json:"advice"`
}

// ReasonCount is one reported transcode reason.
type ReasonCount struct {
	Reason string `json:"reason"`
	Plays  int64  `json:"plays"`
}

// RecommendationResult lists format recommendations.
type RecommendationResult struct {
	Items     []Recommendation `json:"items"`
	MinPlays  int              `json:"min_plays"`
	MinShare  float64          `json:"min_share"`
	Coverage  Coverage         `json:"coverage"`
	Generated int64            `json:"generated_at"`
}

// RecommendMinShare is the transcoded share of plays from which an item gets
// a recommendation.
const RecommendMinShare = 0.5

// Recommendations lists items with at least minPlays finished plays in the
// range of which at least half were transcoded, with the dominant reason
// and what would usually let clients play the file directly.
func (s *Service) Recommendations(ctx context.Context, f Filter, minPlays, limit int) (*RecommendationResult, error) {
	if minPlays <= 0 {
		minPlays = 3
	}
	if limit <= 0 {
		limit = 25
	}
	res := &RecommendationResult{Items: []Recommendation{}, MinPlays: minPlays, MinShare: RecommendMinShare, Generated: s.now().UnixMilli()}
	var err error
	if res.Coverage, err = s.coverage(ctx, f); err != nil {
		return nil, err
	}
	w, args := f.where("i.server_id")
	from, to := f.playRange()
	plays, qargs := itemPlays(f)
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+itemCols+`, x.n, x.tc, 0, NULL FROM `+plays+` x`+playedItemJoins+
		` WHERE `+w+` AND i.removed_at IS NULL AND x.n>=? AND x.tc*1.0/x.n>=? ORDER BY x.tc DESC, i.id LIMIT ?`,
		append(append(qargs, args...), minPlays, RecommendMinShare, limit)...)
	if err != nil {
		return nil, err
	}
	index := map[int64]int{}
	for rows.Next() {
		wi, err := scanWatch(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		index[wi.ID] = len(res.Items)
		res.Items = append(res.Items, Recommendation{Item: wi.Item, Plays: wi.Plays, Transcodes: wi.WatchedMS, Reasons: []ReasonCount{}})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(res.Items) > 0 {
		ids := make([]string, 0, len(res.Items))
		for _, r := range res.Items {
			ids = append(ids, strconv.FormatInt(r.ID, 10))
		}
		rows, err := s.db.R.QueryContext(ctx, `SELECT i.id, j.value, COUNT(*) FROM library_items i
			JOIN plays p ON p.server_id=i.server_id AND p.item_remote_id=i.remote_id, json_each(CASE WHEN json_valid(p.transcode_reasons)
			THEN p.transcode_reasons ELSE '[]' END) j
			WHERE i.id IN (`+strings.Join(ids, ",")+`) AND p.state='ended' AND p.play_method='transcode' AND p.started_at>=? AND p.started_at<?
			GROUP BY 1, 2 ORDER BY 3 DESC, 2`, from, to)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var rc ReasonCount
			if err := rows.Scan(&id, &rc.Reason, &rc.Plays); err != nil {
				rows.Close()
				return nil, err
			}
			r := &res.Items[index[id]]
			if len(r.Reasons) < 10 {
				r.Reasons = append(r.Reasons, rc)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	for i := range res.Items {
		r := &res.Items[i]
		r.Reason, r.Advice = advise(r)
	}
	return res, nil
}

// ReasonCategory classifies a reported transcode reason (Jellyfin and Emby
// TranscodeReason names, such as VideoCodecNotSupported).
func ReasonCategory(reason string) string {
	r := strings.ToLower(reason)
	switch {
	case strings.Contains(r, "subtitle"):
		return "subtitles"
	case strings.Contains(r, "audio"):
		return "audio_codec"
	case strings.Contains(r, "range"):
		return "hdr"
	case strings.Contains(r, "resolution"):
		return "resolution"
	case strings.Contains(r, "bitrate"):
		return "bitrate"
	case strings.Contains(r, "container"):
		return "container"
	case strings.Contains(r, "video"), strings.Contains(r, "refframes"), strings.Contains(r, "anamorphic"), strings.Contains(r, "interlaced"):
		return "video_codec"
	}
	return "other"
}

func advise(r *Recommendation) (string, string) {
	score := map[string]int64{}
	for _, rc := range r.Reasons {
		score[ReasonCategory(rc.Reason)] += rc.Plays
	}
	best, bestN := "unreported", int64(0)
	for _, c := range []string{"video_codec", "hdr", "resolution", "bitrate", "audio_codec", "container", "subtitles", "other"} {
		if score[c] > bestN {
			best, bestN = c, score[c]
		}
	}
	fmtName := func(v, unknown string) string {
		if v == "" {
			return unknown
		}
		return v
	}
	switch best {
	case "video_codec":
		return best, fmt.Sprintf("Clients could not play the %s video. A version in a codec your clients decode (usually H.264) would let them play it directly.",
			fmtName(r.VideoCodec, "stored"))
	case "hdr":
		return best, fmt.Sprintf("Clients could not display the %s video. An SDR version, or clients that support it, would avoid tone mapping.", fmtName(r.HDR, "HDR"))
	case "resolution":
		return best, fmt.Sprintf("Clients could not play the %s resolution. A lower resolution version (such as 1080p) would let them play it directly.",
			fmtName(r.Resolution, "stored"))
	case "bitrate":
		return best, "The bitrate is above what clients or their connection allow. A lower bitrate version, or raising the clients' streaming limit, would avoid transcoding."
	case "audio_codec":
		return best, fmt.Sprintf("Clients could not play the %s audio. Adding a compatible audio track (such as AAC or AC3) would usually avoid transcoding.",
			fmtName(strings.Join(r.AudioCodecs, ", "), "stored"))
	case "container":
		return best, fmt.Sprintf("Clients could not read the %s container. Remuxing to a container they support (such as MP4 or MKV) keeps the streams unchanged.",
			fmtName(r.Container, "stored"))
	case "subtitles":
		return best, "Subtitles had to be converted or burned in. Text subtitles (such as SRT) usually avoid transcoding."
	case "other":
		return best, "The server reported reasons Waywatch does not classify. See the reported reasons."
	}
	return best, "The server did not report why it transcoded this item."
}

// ---------------------------------------------------------------- duplicates

// DuplicateGroup is a set of present items on one server that look like
// the same title.
type DuplicateGroup struct {
	ServerID int64 `json:"server_id"`
	// Match is how they matched: imdb, tmdb, tvdb, title_year or episode.
	Match     string `json:"match"`
	Key       string `json:"key"`
	Items     []Item `json:"items"`
	SizeBytes int64  `json:"size_bytes"`
}

// DuplicateResult lists duplicate candidates.
type DuplicateResult struct {
	Groups    []DuplicateGroup `json:"groups"`
	Truncated bool             `json:"truncated"`
}

const maxDuplicateGroups = 200

// Duplicates finds candidate duplicates within each server: movies sharing
// an IMDb, TMDb or TVDb id, movies with the same title and year, and
// episodes with the same series, season and episode number. Versions a
// server already groups into one item are one item, not duplicates. They are
// candidates only: an extended cut and a theatrical cut match too.
func (s *Service) Duplicates(ctx context.Context, f Filter, limit int) (*DuplicateResult, error) {
	if limit <= 0 || limit > maxDuplicateGroups {
		limit = 100
	}
	w, args := f.where("server_id")
	w += " AND removed_at IS NULL"
	// Each is read from one index (migration 0026); episodes are grouped by
	// its columns, in its order, so a million of them are never sorted.
	const movies, episodes = "library_items_movies", "library_items_parent"
	queries := []struct{ match, index, key, group, cond string }{
		{"imdb", movies, "imdb_id", "2", "item_type='movie' AND imdb_id<>''"},
		{"tmdb", movies, "tmdb_id", "2", "item_type='movie' AND tmdb_id<>''"},
		{"tvdb", movies, "tvdb_id", "2", "item_type='movie' AND tvdb_id<>''"},
		{"title_year", movies, "lower(trim(title))||' ('||year||')'", "2", "item_type='movie' AND year IS NOT NULL AND title<>''"},
		{"episode", episodes, "''", "parent_remote_id, season_number, episode_number",
			"item_type='episode' AND parent_remote_id<>'' AND season_number IS NOT NULL AND episode_number IS NOT NULL"},
	}
	res := &DuplicateResult{Groups: []DuplicateGroup{}}
	seen := map[string]bool{}
	for _, q := range queries {
		rows, err := s.db.R.QueryContext(ctx, `SELECT server_id, `+q.key+`, group_concat(id) FROM library_items INDEXED BY `+q.index+
			` WHERE `+w+` AND `+q.cond+` GROUP BY server_id, `+q.group+` HAVING COUNT(*)>1 ORDER BY server_id, `+q.group+` LIMIT ?`, append(args, limit+1)...)
		if err != nil {
			return nil, err
		}
		type grp struct {
			server int64
			key    string
			ids    []int64
		}
		var groups []grp
		for rows.Next() {
			var g grp
			var ids string
			if err := rows.Scan(&g.server, &g.key, &ids); err != nil {
				rows.Close()
				return nil, err
			}
			for _, p := range strings.Split(ids, ",") {
				if id, err := strconv.ParseInt(p, 10, 64); err == nil {
					g.ids = append(g.ids, id)
				}
			}
			sort.Slice(g.ids, func(i, j int) bool { return g.ids[i] < g.ids[j] })
			if len(g.ids) > 20 {
				g.ids = g.ids[:20]
			}
			groups = append(groups, g)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		for _, g := range groups {
			sig := fmt.Sprint(g.ids)
			if seen[sig] {
				continue
			}
			seen[sig] = true
			if len(res.Groups) >= limit {
				res.Truncated = true
				return res, nil
			}
			dg := DuplicateGroup{ServerID: g.server, Match: q.match, Key: g.key, Items: []Item{}}
			for _, id := range g.ids {
				it, err := scanItem(s.db.R.QueryRowContext(ctx, `SELECT `+itemCols+itemJoins+` WHERE i.id=?`, id))
				if err != nil {
					return nil, err
				}
				if dg.Key == "" {
					dg.Key = fmt.Sprintf("%s S%02dE%02d", it.ParentTitle, deref(it.SeasonNumber), deref(it.EpisodeNumber))
				}
				if it.SizeBytes != nil {
					dg.SizeBytes += *it.SizeBytes
				}
				dg.Items = append(dg.Items, it)
			}
			res.Groups = append(res.Groups, dg)
		}
	}
	return res, nil
}

func deref(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}
