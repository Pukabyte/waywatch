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
	Limit     int // <= 0 lists every match
}

// Cold lists present items that were added at least Days days ago and have
// had no finished play in that time, largest first. The whole play history
// is used, not a range.
func (s *Service) Cold(ctx context.Context, f Filter, q ColdQuery) (*ColdResult, error) {
	if q.Days < 1 {
		q.Days = 90
	}
	typeCond := " AND i.item_type<>'series'"
	switch q.Type {
	case "":
	case "movie", "episode", "track", "audiobook", "video", "other":
		typeCond = " AND i.item_type='" + q.Type + "'"
	default:
		return nil, badRequest("unknown type")
	}
	w, args := f.where("i.server_id")
	w += " AND i.removed_at IS NULL" + typeCond
	if q.LibraryID != "" {
		w += " AND i.library_remote_id=?"
		args = append(args, q.LibraryID)
	}
	now := s.now()
	cutoff := now.Add(-time.Duration(q.Days) * 24 * time.Hour).UnixMilli()
	args = append(args, cutoff, cutoff)
	body := ` FROM library_items i JOIN servers sv ON sv.id=i.server_id
		LEFT JOIN libraries l ON l.server_id=i.server_id AND l.remote_id=i.library_remote_id
		LEFT JOIN plays p ON p.server_id=i.server_id AND p.item_remote_id=i.remote_id AND p.state='ended'
		WHERE ` + w + ` AND COALESCE(i.added_at, i.first_seen_at) < ?
		GROUP BY i.id HAVING MAX(p.started_at) IS NULL OR MAX(p.started_at) < ?`

	res := &ColdResult{Items: []ColdItem{}, Days: q.Days}
	cf := f
	cf.From, cf.To = time.UnixMilli(0), now.Add(time.Hour)
	var err error
	if res.Coverage, err = s.coverage(ctx, cf); err != nil {
		return nil, err
	}
	lw, largs := f.where("p.server_id")
	if err := s.db.R.QueryRowContext(ctx, `SELECT MIN(p.started_at) FROM plays p WHERE p.state='ended' AND `+lw, largs...).
		Scan(&res.HistoryStart); err != nil {
		return nil, err
	}
	if err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(never),0), COALESCE(SUM(size),0), COALESCE(SUM(size IS NULL),0) FROM
		(SELECT i.size_bytes AS size, MAX(p.started_at) IS NULL AS never`+body+`)`, args...).
		Scan(&res.Total, &res.NeverWatched, &res.SizeBytes, &res.WithoutSize); err != nil {
		return nil, err
	}
	sqlq := `SELECT ` + itemCols + `, COUNT(p.id), COALESCE(SUM(p.watched_ms),0), MAX(p.started_at), ` + completionExpr + body +
		` ORDER BY i.size_bytes IS NULL, i.size_bytes DESC, COALESCE(i.added_at, i.first_seen_at), i.id`
	qargs := args
	if q.Limit > 0 {
		sqlq += ` LIMIT ?`
		qargs = append(append([]any{}, args...), q.Limit)
	}
	rows, err := s.db.R.QueryContext(ctx, sqlq, qargs...)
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
	w, args := f.where("i.server_id")
	// One row per item with its all-time last play, and its plays in range.
	rows, err := s.db.R.QueryContext(ctx, `SELECT x.server_id, sv.name, x.lib, COALESCE(l.name,''),
		COUNT(*), COALESCE(SUM(x.size),0), COALESCE(SUM(x.size IS NULL),0),
		COALESCE(SUM(x.rplays),0), COALESCE(SUM(x.rms),0), COALESCE(SUM(x.rplays>0),0),
		COALESCE(SUM(x.last IS NULL),0),
		COALESCE(SUM(x.cold),0), COALESCE(SUM(CASE WHEN x.cold=1 THEN COALESCE(x.size,0) END),0), COALESCE(SUM(x.cold=1 AND x.size IS NULL),0),
		CASE WHEN SUM(x.cn)>0 THEN SUM(x.csum)/SUM(x.cn) END
		FROM (SELECT i.server_id, i.library_remote_id AS lib, i.size_bytes AS size,
			MAX(p.started_at) AS last,
			COALESCE(SUM(p.started_at>=? AND p.started_at<?),0) AS rplays,
			COALESCE(SUM(CASE WHEN p.started_at>=? AND p.started_at<? THEN p.watched_ms END),0) AS rms,
			(MAX(p.started_at) IS NULL OR MAX(p.started_at)<?) AND COALESCE(i.added_at,i.first_seen_at)<? AS cold,
			COALESCE(SUM(CASE WHEN p.started_at>=? AND p.started_at<? AND p.media_duration_ms>0
				THEN MIN(1.0, p.max_position_ms*1.0/p.media_duration_ms) END),0) AS csum,
			COALESCE(SUM(p.started_at>=? AND p.started_at<? AND p.media_duration_ms>0),0) AS cn
			FROM library_items i
			LEFT JOIN plays p ON p.server_id=i.server_id AND p.item_remote_id=i.remote_id AND p.state='ended'
			WHERE `+w+` AND i.removed_at IS NULL AND i.item_type<>'series' GROUP BY i.id) x
		JOIN servers sv ON sv.id=x.server_id
		LEFT JOIN libraries l ON l.server_id=x.server_id AND l.remote_id=x.lib
		GROUP BY x.server_id, x.lib ORDER BY sv.name, COALESCE(l.name,''), x.lib`,
		append([]any{from, to, from, to, cutoff, cutoff, from, to, from, to}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ls LibraryStat
		var completion sql.NullFloat64
		if err := rows.Scan(&ls.ServerID, &ls.ServerName, &ls.LibraryID, &ls.LibraryName, &ls.Items, &ls.SizeBytes, &ls.WithoutSize,
			&ls.Plays, &ls.WatchedMS, &ls.WatchedItems, &ls.NeverWatched, &ls.ColdItems, &ls.ColdSizeBytes, &ls.ColdNoSize, &completion); err != nil {
			return nil, err
		}
		if completion.Valid {
			c := completion.Float64 * 100
			ls.Completion = &c
		}
		res.Libraries = append(res.Libraries, ls)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	// The most played item of each library in the range (ties: most watch
	// time, then title).
	top, err := s.db.R.QueryContext(ctx, `SELECT server_id, lib, remote_id, title, n FROM (
		SELECT i.server_id AS server_id, i.library_remote_id AS lib, i.remote_id AS remote_id, i.title AS title, COUNT(*) AS n,
			ROW_NUMBER() OVER (PARTITION BY i.server_id, i.library_remote_id ORDER BY COUNT(*) DESC, SUM(p.watched_ms) DESC, i.title, i.id) AS rn
		FROM library_items i JOIN plays p ON p.server_id=i.server_id AND p.item_remote_id=i.remote_id
		WHERE `+w+` AND i.removed_at IS NULL AND i.item_type<>'series' AND p.state='ended' AND p.started_at>=? AND p.started_at<?
		GROUP BY i.id) WHERE rn=1`, append(args, from, to)...)
	if err != nil {
		return nil, err
	}
	defer top.Close()
	type key struct {
		server int64
		lib    string
	}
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
