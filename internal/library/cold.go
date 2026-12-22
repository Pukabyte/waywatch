package library

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// Cold content and per-library watch statistics. An item is joined to its
// plays by (server_id, remote_id), exactly as in analytics.go; a play whose
// item is not tracked (live TV, removed before tracking began, a server that
// cannot list items) cannot be attributed and is reported in Coverage.

// completionExpr averages, per play, how far the viewer got (furthest
// position over run time, capped at 100%). Plays without a known run time
// are left out; the result is NULL when no play has one.
const completionExpr = `AVG(CASE WHEN p.media_duration_ms>0 THEN MIN(1.0, p.max_position_ms*1.0/p.media_duration_ms) END)*100`

// ColdItem is a present item with no recent play.
type ColdItem struct {
	Item
	// Plays and WatchedMS cover the whole play history, not a range.
	Plays        int64  `json:"plays"`
	WatchedMS    int64  `json:"watched_ms"`
	LastPlayedAt *int64 `json:"last_played_at"`
	// Completion is the average percentage reached over plays with a known
	// run time; nil when there is none.
	Completion *float64 `json:"completion_pct"`
}

// ColdResult is the cold content list.
type ColdResult struct {
	Items []ColdItem `json:"items"`
	// Total, NeverWatched and the sizes describe every matching item, not
	// only the listed ones.
	Total        int64 `json:"total"`
	NeverWatched int64 `json:"never_watched"`
	// SizeBytes is the storage of the matching items that report a size;
	// WithoutSize is how many matching items report none (their storage is
	// unknown and not part of SizeBytes).
	SizeBytes   int64 `json:"size_bytes"`
	WithoutSize int64 `json:"without_size"`
	Days        int   `json:"days"`
	// HistoryStart is the start of the oldest play Waywatch has in scope.
	// Items "never watched" were not played since then.
	HistoryStart *int64 `json:"history_start"`
	// Coverage counts every finished play in scope, ever, and how many
	// belong to a tracked item. The rest cannot be attributed to an item.
	Coverage Coverage `json:"coverage"`
}

// ColdQuery selects cold content.
type ColdQuery struct {
	Days      int    // no play for this many days, and added at least this long ago
	Type      string // "" = every playable type; movie, episode, track, audiobook, video, other
	LibraryID string
	Sort      string // size (default, largest first), added or title, with an optional _asc or _desc
	Limit     int    // <= 0 lists every match
}

// Cold lists present items that were added at least Days days ago and have
// had no finished play in that time, largest first. The whole play history
// is used, not a range.
func (s *Service) Cold(ctx context.Context, f Filter, q ColdQuery) (*ColdResult, error) {
	if q.Days < 1 {
		q.Days = 90
	}
	typeCond := ""
	switch q.Type {
	case "":
	case "movie", "episode", "track", "audiobook", "video", "other":
		typeCond = " AND i.item_type='" + q.Type + "'"
	default:
		return nil, badRequest("unknown type")
	}
	order, err := neverOrder(q.Sort)
	if err != nil {
		return nil, err
	}
	w, args := f.where("i.server_id")
	w += " AND i.removed_at IS NULL AND i.item_type<>'series'" + typeCond
	if q.LibraryID != "" {
		w += " AND i.library_remote_id=?"
		args = append(args, q.LibraryID)
	}
	now := s.now()
	cutoff := now.Add(-time.Duration(q.Days) * 24 * time.Hour).UnixMilli()
	base, baseArgs := w, args
	w += " AND COALESCE(i.added_at, i.first_seen_at) < ?"
	args = append(append([]any{}, args...), cutoff)

	res := &ColdResult{Items: []ColdItem{}, Days: q.Days}
	cf := f
	cf.From, cf.To = time.UnixMilli(0), now.Add(time.Hour)
	if res.Coverage, err = s.coverage(ctx, cf); err != nil {
		return nil, err
	}
	lw, largs := f.where("p.server_id")
	if err := s.db.R.QueryRowContext(ctx, `SELECT MIN(p.started_at) FROM plays p WHERE p.state='ended' AND `+lw, largs...).
		Scan(&res.HistoryStart); err != nil {
		return nil, err
	}
	// Every item of that age, less those played since the cutoff; and, for the
	// never watched ones, less those played at all.
	var played, recent, recentSized, recentSize int64
	all, err := s.olderThan(ctx, base, baseArgs, cutoff)
	if err != nil {
		return nil, err
	}
	if err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(x.last>=?),0), COUNT(CASE WHEN x.last>=? THEN i.size_bytes END),
		COALESCE(SUM(CASE WHEN x.last>=? THEN i.size_bytes END),0) FROM `+lastPlays+` x
		CROSS JOIN library_items i ON i.server_id=x.server_id AND i.remote_id=x.item_remote_id WHERE `+w,
		append([]any{cutoff, cutoff, cutoff}, args...)...).Scan(&played, &recent, &recentSized, &recentSize); err != nil {
		return nil, err
	}
	res.Total, res.NeverWatched, res.SizeBytes = all.items-recent, all.items-played, all.size-recentSize
	res.WithoutSize = res.Total - (all.sized - recentSized)

	limit := q.Limit
	if limit <= 0 {
		limit = -1
	}
	// Each listed item's own plays are added up only once it is on the page.
	// SQLite would otherwise read all of a server's plays to find the last one.
	const own = ` FROM plays p INDEXED BY plays_item WHERE p.server_id=i.server_id AND p.item_remote_id=i.remote_id AND p.state='ended')`
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+itemCols+`, (SELECT COUNT(*)`+own+`, (SELECT COALESCE(SUM(p.watched_ms),0)`+own+`,
		(SELECT MAX(p.started_at)`+own+`, (SELECT `+completionExpr+own+pageOf(w+` AND NOT EXISTS (SELECT 1 FROM plays p INDEXED BY plays_item
			WHERE p.server_id=i.server_id AND p.item_remote_id=i.remote_id AND p.state='ended' AND p.started_at>=?)`, order, "LIMIT ?"),
		append(args, cutoff, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ci ColdItem
		var audio string
		it := &ci.Item
		if err := rows.Scan(&it.ID, &it.ServerID, &it.ServerName, &it.RemoteID, &it.LibraryID, &it.LibraryName, &it.Type, &it.Title, &it.ParentTitle,
			&it.SeasonNumber, &it.EpisodeNumber, &it.Year, &it.AddedAt, &it.RuntimeMS, &it.Container, &it.VideoCodec, &it.Resolution, &it.HDR,
			&audio, &it.Bitrate, &it.SizeBytes, &it.IMDbID, &it.TMDbID, &it.TVDbID, &it.FirstSeenAt, &it.LastSeenAt, &it.RemovedAt,
			&ci.Plays, &ci.WatchedMS, &ci.LastPlayedAt, &ci.Completion); err != nil {
			return nil, err
		}
		it.AudioCodecs = []string{}
		if audio != "" {
			it.AudioCodecs = strings.Split(audio, ",")
		}
		res.Items = append(res.Items, ci)
	}
	return res, rows.Err()
}

// lastPlays is every item with a finished play and when it was last started,
// read from the plays_ended_item index.
const lastPlays = `(SELECT server_id, item_remote_id, MAX(started_at) AS last FROM plays
	WHERE state='ended' AND item_remote_id<>'' GROUP BY server_id, item_remote_id)`

// LibraryStat is the watch picture of one library on one server.
type LibraryStat struct {
	ServerID    int64  `json:"server_id"`
	ServerName  string `json:"server_name"`
	LibraryID   string `json:"library_id"`
	LibraryName string `json:"library_name"`
	// Items are present playable items (series excluded).
	Items         int64 `json:"items"`
	SizeBytes     int64 `json:"size_bytes"`
	WithoutSize   int64 `json:"without_size"`
	Plays         int64 `json:"plays"`
	WatchedMS     int64 `json:"watched_ms"`
	WatchedItems  int64 `json:"watched_items"`
	NeverWatched  int64 `json:"never_watched"`
	ColdItems     int64 `json:"cold_items"`
	ColdSizeBytes int64 `json:"cold_size_bytes"`
	ColdNoSize    int64 `json:"cold_without_size"`
	// Completion is the average percentage reached by plays in the range
	// with a known run time.
	Completion *float64 `json:"completion_pct"`
	// Top is the most played item in the range (nil without plays).
	Top *TopItem `json:"top"`
}

// TopItem is a library's most watched item.
type TopItem struct {
	RemoteID string `json:"remote_id"`
	Title    string `json:"title"`
	Plays    int64  `json:"plays"`
}

// LibraryStatsResult lists the libraries with their statistics.
type LibraryStatsResult struct {
	Libraries []LibraryStat `json:"libraries"`
	Days      int           `json:"days"`
	Coverage  Coverage      `json:"coverage"`
	// HistoryStart is the start of the oldest play Waywatch has in scope.
	HistoryStart *int64 `json:"history_start"`
}

// LibraryStats returns, per library: item counts and storage, plays and
// watch time in the range, how many items were watched in it, how many were
// never watched, cold content (no play for Days days) with its reclaimable
// storage, the average completion and the most watched item.
func (s *Service) LibraryStats(ctx context.Context, f Filter, days int) (*LibraryStatsResult, error) {
	if days < 1 {
		days = 90
	}
	now := s.now()
	cutoff := now.Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
	from, to := f.playRange()
	res := &LibraryStatsResult{Libraries: []LibraryStat{}, Days: days}
	var err error
	if res.Coverage, err = s.coverage(ctx, f); err != nil {
		return nil, err
	}
	lw, largs := f.where("p.server_id")
	if err := s.db.R.QueryRowContext(ctx, `SELECT MIN(p.started_at) FROM plays p WHERE p.state='ended' AND `+lw, largs...).
		Scan(&res.HistoryStart); err != nil {
		return nil, err
	}
	type key struct {
		server int64
		lib    string
	}
	byKey := map[key]*LibraryStat{}
	each := func(q string, args []any, scan func(*sql.Rows) error) error {
		rows, err := s.db.R.QueryContext(ctx, q, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	// Every library's size, from the kept totals.
	tw, targs := f.where("t.server_id")
	if err := each(`SELECT t.server_id, sv.name, t.library_remote_id, COALESCE(l.name,''), SUM(t.items), SUM(t.size_bytes), SUM(t.items-t.items_with_size)
		FROM library_totals t JOIN servers sv ON sv.id=t.server_id
		LEFT JOIN libraries l ON l.server_id=t.server_id AND l.remote_id=t.library_remote_id
		WHERE `+tw+` AND t.item_type<>'series' GROUP BY t.server_id, t.library_remote_id ORDER BY sv.name, COALESCE(l.name,''), t.library_remote_id`,
		targs, func(r *sql.Rows) error {
			var ls LibraryStat
			if err := r.Scan(&ls.ServerID, &ls.ServerName, &ls.LibraryID, &ls.LibraryName, &ls.Items, &ls.SizeBytes, &ls.WithoutSize); err != nil {
				return err
			}
			ls.NeverWatched, ls.ColdItems, ls.ColdSizeBytes, ls.ColdNoSize = ls.Items, ls.Items, ls.SizeBytes, ls.WithoutSize
			res.Libraries = append(res.Libraries, ls)
			return nil
		}); err != nil {
		return nil, err
	}
	for i := range res.Libraries {
		ls := &res.Libraries[i]
		byKey[key{ls.ServerID, ls.LibraryID}] = ls
	}
	w, args := f.where("i.server_id")
	w += " AND i.removed_at IS NULL AND i.item_type<>'series'"
	// Cold items are all items, less the newer ones and those played since
	// the cutoff.
	if err := each(`SELECT i.server_id, i.library_remote_id, COUNT(*), COALESCE(SUM(i.size_bytes),0), SUM(i.size_bytes IS NULL) FROM library_items i
		WHERE `+w+` AND COALESCE(i.added_at, i.first_seen_at)>=? GROUP BY 1, 2`, append(append([]any{}, args...), cutoff), func(r *sql.Rows) error {
		var k key
		var n, size, unsized int64
		if err := r.Scan(&k.server, &k.lib, &n, &size, &unsized); err != nil {
			return err
		}
		if ls := byKey[k]; ls != nil {
			ls.ColdItems, ls.ColdSizeBytes, ls.ColdNoSize = ls.Items-n, ls.SizeBytes-size, ls.WithoutSize-unsized
		}
		return nil
	}); err != nil {
		return nil, err
	}
	const played = ` FROM ` + lastPlays + ` x CROSS JOIN library_items i ON i.server_id=x.server_id AND i.remote_id=x.item_remote_id WHERE `
	if err := each(`SELECT i.server_id, i.library_remote_id, COUNT(*), COALESCE(SUM(x.last>=? AND COALESCE(i.added_at, i.first_seen_at)<?),0),
		COALESCE(SUM(CASE WHEN x.last>=? AND COALESCE(i.added_at, i.first_seen_at)<? THEN i.size_bytes END),0),
		COALESCE(SUM(x.last>=? AND COALESCE(i.added_at, i.first_seen_at)<? AND i.size_bytes IS NULL),0)`+played+w+` GROUP BY 1, 2`,
		append([]any{cutoff, cutoff, cutoff, cutoff, cutoff, cutoff}, args...), func(r *sql.Rows) error {
			var k key
			var ever, warm, warmSize, warmUnsized int64
			if err := r.Scan(&k.server, &k.lib, &ever, &warm, &warmSize, &warmUnsized); err != nil {
				return err
			}
			if ls := byKey[k]; ls != nil {
				ls.NeverWatched -= ever
				ls.ColdItems -= warm
				ls.ColdSizeBytes -= warmSize
				ls.ColdNoSize -= warmUnsized
			}
			return nil
		}); err != nil {
		return nil, err
	}
	// Plays in the range.
	if err := each(`SELECT i.server_id, i.library_remote_id, SUM(x.n), COALESCE(SUM(x.ms),0), COUNT(*), CASE WHEN SUM(x.cn)>0 THEN SUM(x.csum)/SUM(x.cn) END
		FROM (SELECT p.server_id, p.item_remote_id, COUNT(*) AS n, SUM(p.watched_ms) AS ms, SUM(p.media_duration_ms>0) AS cn,
			SUM(CASE WHEN p.media_duration_ms>0 THEN MIN(1.0, p.max_position_ms*1.0/p.media_duration_ms) END) AS csum
			FROM plays p WHERE `+lw+` AND p.state='ended' AND p.item_remote_id<>'' AND p.started_at>=? AND p.started_at<? GROUP BY 1, 2) x
		CROSS JOIN library_items i ON i.server_id=x.server_id AND i.remote_id=x.item_remote_id WHERE `+w+` GROUP BY 1, 2`,
		append(append(append([]any{}, largs...), from, to), args...), func(r *sql.Rows) error {
			var k key
			var n, ms, items int64
			var completion sql.NullFloat64
			if err := r.Scan(&k.server, &k.lib, &n, &ms, &items, &completion); err != nil {
				return err
			}
			if ls := byKey[k]; ls != nil {
				ls.Plays, ls.WatchedMS, ls.WatchedItems = n, ms, items
				if completion.Valid {
					c := completion.Float64 * 100
					ls.Completion = &c
				}
			}
			return nil
		}); err != nil {
		return nil, err
	}

	// The most played item of each library in the range (ties: most watch
	// time, then title).
	top, err := s.db.R.QueryContext(ctx, `SELECT server_id, lib, remote_id, title, n FROM (
		SELECT i.server_id AS server_id, i.library_remote_id AS lib, i.remote_id AS remote_id, i.title AS title, COUNT(*) AS n,
			ROW_NUMBER() OVER (PARTITION BY i.server_id, i.library_remote_id ORDER BY COUNT(*) DESC, SUM(p.watched_ms) DESC, i.title, i.id) AS rn
		FROM library_items i JOIN plays p ON p.server_id=i.server_id AND p.item_remote_id=i.remote_id
		WHERE `+w+` AND p.state='ended' AND p.started_at>=? AND p.started_at<?
		GROUP BY i.id) WHERE rn=1`, append(args, from, to)...)
	if err != nil {
		return nil, err
	}
	defer top.Close()
	tops := map[key]*TopItem{}
	for top.Next() {
		var k key
		var t TopItem
		if err := top.Scan(&k.server, &k.lib, &t.RemoteID, &t.Title, &t.Plays); err != nil {
			return nil, err
		}
		tops[k] = &t
	}
	for i := range res.Libraries {
		res.Libraries[i].Top = tops[key{res.Libraries[i].ServerID, res.Libraries[i].LibraryID}]
	}
	return res, top.Err()
}
