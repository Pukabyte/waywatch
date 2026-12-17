// Package analytics computes statistics from playback history.
//
// Metric definitions (see docs/metrics.md):
//   - plays: finished plays (state = ended) that started in the range.
//   - watched_ms: content time that advanced at a plausible rate; excludes
//     paused time and skipped (seeked-over) content.
//   - est_bytes: estimated data delivered = delivered bitrate × watched time.
//     Always an estimate; never presented as measured.
//   - peak concurrency: the maximum number of plays active at the same
//     instant within each bucket, from play start/stop times.
//
// Time bucketing is done in Go in the caller's IANA time zone, because
// SQLite has no time zone support.
package analytics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

// Filter selects plays.
type Filter struct {
	From, To    time.Time // [From, To)
	ServerID    int64     // 0 = all
	ServerScope []int64   // nil = unrestricted; empty = nothing
	Loc         *time.Location
}

// ErrBadRequest marks invalid parameters.
var ErrBadRequest = errors.New("bad request")

func (f Filter) where(alias string) (string, []any) {
	w := []string{alias + ".state='ended'", alias + ".started_at>=?", alias + ".started_at<?"}
	args := []any{f.From.UnixMilli(), f.To.UnixMilli()}
	if f.ServerID > 0 {
		w = append(w, alias+".server_id=?")
		args = append(args, f.ServerID)
	}
	if f.ServerScope != nil {
		if len(f.ServerScope) == 0 {
			w = append(w, "0")
		} else {
			w = append(w, alias+".server_id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(f.ServerScope)), ",")+")")
			for _, id := range f.ServerScope {
				args = append(args, id)
			}
		}
	}
	return strings.Join(w, " AND "), args
}

// Service runs analytics queries on the read pool.
type Service struct{ db *database.DB }

// New creates the service.
func New(db *database.DB) *Service { return &Service{db: db} }

// Summary is the headline numbers for a range.
type Summary struct {
	Plays         int64 `json:"plays"`
	WatchedMS     int64 `json:"watched_ms"`
	PausedMS      int64 `json:"paused_ms"`
	UniqueUsers   int64 `json:"unique_users"`
	DirectPlay    int64 `json:"direct_play"`
	DirectStream  int64 `json:"direct_stream"`
	Transcode     int64 `json:"transcode"`
	UnknownMethod int64 `json:"unknown_method"`
	EstBytes      int64 `json:"est_bytes"`
	Completed     int64 `json:"completed"`
	Abandoned     int64 `json:"abandoned"`
	From          int64 `json:"from"`
	To            int64 `json:"to"`
}

// Summary computes headline totals.
func (s *Service) Summary(ctx context.Context, f Filter) (*Summary, error) {
	w, args := f.where("p")
	var out Summary
	err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(watched_ms),0), COALESCE(SUM(paused_ms),0),
		COUNT(DISTINCT media_user_id),
		COALESCE(SUM(play_method='direct_play'),0), COALESCE(SUM(play_method='direct_stream'),0),
		COALESCE(SUM(play_method='transcode'),0), COALESCE(SUM(play_method='unknown'),0),
		COALESCE(SUM(est_bytes),0), COALESCE(SUM(outcome='completed'),0), COALESCE(SUM(outcome='abandoned'),0)
		FROM plays p WHERE `+w, args...).Scan(&out.Plays, &out.WatchedMS, &out.PausedMS, &out.UniqueUsers, &out.DirectPlay,
		&out.DirectStream, &out.Transcode, &out.UnknownMethod, &out.EstBytes, &out.Completed, &out.Abandoned)
	out.From, out.To = f.From.UnixMilli(), f.To.UnixMilli()
	return &out, err
}

// Point is one time-series bucket.
type Point struct {
	T            int64 `json:"t"` // bucket start, Unix ms
	Plays        int64 `json:"plays"`
	WatchedMS    int64 `json:"watched_ms"`
	DirectPlay   int64 `json:"direct_play"`
	DirectStream int64 `json:"direct_stream"`
	Transcode    int64 `json:"transcode"`
}

// BucketStart truncates t to the start of its bucket in loc.
func BucketStart(t time.Time, bucket string, loc *time.Location) (time.Time, error) {
	t = t.In(loc)
	switch bucket {
	case "hour":
		return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, loc), nil
	case "day":
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc), nil
	case "week": // ISO weeks start on Monday
		d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
		wd := (int(d.Weekday()) + 6) % 7
		return d.AddDate(0, 0, -wd), nil
	case "month":
		return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, loc), nil
	}
	return time.Time{}, fmt.Errorf("%w: bucket must be hour, day, week or month", ErrBadRequest)
}

func nextBucket(t time.Time, bucket string) time.Time {
	switch bucket {
	case "hour":
		return t.Add(time.Hour)
	case "day":
		return t.AddDate(0, 0, 1)
	case "week":
		return t.AddDate(0, 0, 7)
	default:
		return t.AddDate(0, 1, 0)
	}
}

// maxBuckets bounds response size.
const maxBuckets = 2000

// Timeseries buckets plays by start time. Empty buckets are included so
// charts show true zeros (no plays) rather than interpolating.
func (s *Service) Timeseries(ctx context.Context, f Filter, bucket string) ([]Point, error) {
	first, err := BucketStart(f.From, bucket, f.Loc)
	if err != nil {
		return nil, err
	}
	points := []Point{}
	index := map[int64]int{}
	for t := first; t.Before(f.To); t = nextBucket(t, bucket) {
		if len(points) >= maxBuckets {
			return nil, fmt.Errorf("%w: range too large for bucket %q", ErrBadRequest, bucket)
		}
		index[t.UnixMilli()] = len(points)
		points = append(points, Point{T: t.UnixMilli()})
	}
	w, args := f.where("p")
	rows, err := s.db.R.QueryContext(ctx, `SELECT started_at, watched_ms, play_method FROM plays p WHERE `+w, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var started, watched int64
		var method string
		if err := rows.Scan(&started, &watched, &method); err != nil {
			return nil, err
		}
		b, _ := BucketStart(time.UnixMilli(started), bucket, f.Loc)
		i, ok := index[b.UnixMilli()]
		if !ok {
			continue
		}
		p := &points[i]
		p.Plays++
		p.WatchedMS += watched
		switch method {
		case "direct_play":
			p.DirectPlay++
		case "direct_stream":
			p.DirectStream++
		case "transcode":
			p.Transcode++
		}
	}
	return points, rows.Err()
}

// Item is one row of a breakdown.
type Item struct {
	Key       string `json:"key"`
	Label     string `json:"label"`
	Plays     int64  `json:"plays"`
	WatchedMS int64  `json:"watched_ms"`
}

var sqlDimensions = map[string]struct{ key, label string }{
	"user":        {"COALESCE(p.media_user_id,0)", "CASE WHEN p.user_name<>'' THEN p.user_name ELSE 'Unknown user' END"},
	"server":      {"p.server_id", "s.name"},
	"provider":    {"s.provider", "s.provider"},
	"client":      {"p.client", "CASE WHEN p.client<>'' THEN p.client ELSE 'Unknown' END"},
	"device":      {"COALESCE(p.device_id,0)", "CASE WHEN p.device_name<>'' THEN p.device_name ELSE 'Unknown' END"},
	"method":      {"p.play_method", "p.play_method"},
	"item_type":   {"p.item_type", "p.item_type"},
	"video_codec": {"p.source_video_codec", "CASE WHEN p.source_video_codec<>'' THEN p.source_video_codec ELSE 'Unknown' END"},
	"outcome":     {"COALESCE(p.outcome,'')", "COALESCE(p.outcome,'unknown')"},
}

// Breakdown groups plays by a dimension.
func (s *Service) Breakdown(ctx context.Context, f Filter, dim string, limit int) ([]Item, error) {
	w, args := f.where("p")
	if d, ok := sqlDimensions[dim]; ok {
		rows, err := s.db.R.QueryContext(ctx, `SELECT `+d.key+`, MAX(`+d.label+`), COUNT(*), COALESCE(SUM(p.watched_ms),0)
			FROM plays p JOIN servers s ON s.id=p.server_id WHERE `+w+` GROUP BY 1 ORDER BY 3 DESC, 4 DESC LIMIT ?`, append(args, limit)...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []Item{}
		for rows.Next() {
			var it Item
			var key any
			if err := rows.Scan(&key, &it.Label, &it.Plays, &it.WatchedMS); err != nil {
				return nil, err
			}
			it.Key = fmt.Sprint(key)
			if b, ok := key.([]byte); ok {
				it.Key = string(b)
			}
			out = append(out, it)
		}
		return out, rows.Err()
	}
	switch dim {
	case "hour_of_day", "day_of_week", "source_resolution", "stream_resolution", "transcode_reason":
	default:
		return nil, fmt.Errorf("%w: unknown dimension %q", ErrBadRequest, dim)
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT p.started_at, p.watched_ms, p.source_width, p.source_height, p.stream_width, p.stream_height,
		p.transcode_reasons, p.play_method FROM plays p WHERE `+w, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	agg := map[string]*Item{}
	add := func(key, label string, watched int64) {
		it, ok := agg[key]
		if !ok {
			it = &Item{Key: key, Label: label}
			agg[key] = it
		}
		it.Plays++
		it.WatchedMS += watched
	}
	for rows.Next() {
		var started, watched int64
		var sw, sh, ow, oh sql.NullInt64
		var reasons, method string
		if err := rows.Scan(&started, &watched, &sw, &sh, &ow, &oh, &reasons, &method); err != nil {
			return nil, err
		}
		t := time.UnixMilli(started).In(f.Loc)
		switch dim {
		case "hour_of_day":
			add(fmt.Sprintf("%02d", t.Hour()), fmt.Sprintf("%02d:00", t.Hour()), watched)
		case "day_of_week":
			wd := (int(t.Weekday()) + 6) % 7 // Monday = 0
			add(fmt.Sprint(wd), t.Weekday().String(), watched)
		case "source_resolution", "stream_resolution":
			w, h := sw, sh
			if dim == "stream_resolution" {
				if method != "transcode" {
					w, h = sw, sh // not transcoded: delivered as stored
				} else {
					w, h = ow, oh
				}
			}
			r := ResolutionLabel(w, h)
			if r == "" {
				r = "Unknown"
			}
			add(r, r, watched)
		case "transcode_reason":
			if method != "transcode" {
				continue
			}
			var rs []string
			_ = json.Unmarshal([]byte(reasons), &rs)
			if len(rs) == 0 {
				add("unreported", "Not reported", watched)
			}
			for _, r := range rs {
				add(r, r, watched)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Item, 0, len(agg))
	for _, it := range agg {
		out = append(out, *it)
	}
	switch dim {
	case "hour_of_day", "day_of_week":
		// Fill every slot so charts show real zeros, ordered naturally.
		n := 24
		if dim == "day_of_week" {
			n = 7
		}
		full := make([]Item, n)
		for i := 0; i < n; i++ {
			key := fmt.Sprintf("%02d", i)
			label := fmt.Sprintf("%02d:00", i)
			if dim == "day_of_week" {
				key = fmt.Sprint(i)
				label = time.Weekday((i + 1) % 7).String()
			}
			full[i] = Item{Key: key, Label: label}
			if it, ok := agg[key]; ok {
				full[i].Plays, full[i].WatchedMS = it.Plays, it.WatchedMS
			}
		}
		return full, nil
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Plays != out[j].Plays {
			return out[i].Plays > out[j].Plays
		}
		return out[i].Key < out[j].Key
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// ResolutionLabel names a frame size by its common label.
func ResolutionLabel(w, h sql.NullInt64) string {
	if !h.Valid || h.Int64 <= 0 {
		return ""
	}
	width, height := w.Int64, h.Int64
	switch {
	case width >= 3800 || height >= 2000:
		return "4K"
	case width >= 1900 || height >= 1000:
		return "1080p"
	case width >= 1260 || height >= 700:
		return "720p"
	case height >= 560:
		return "576p"
	case height >= 470:
		return "480p"
	default:
		return "SD"
	}
}

// TopItem is one entry of a top-media list.
type TopItem struct {
	ServerID    int64  `json:"server_id"`
	ItemID      string `json:"item_id"`
	ImageItemID string `json:"image_item_id"`
	Title       string `json:"title"`
	SeriesTitle string `json:"series_title"`
	Plays       int64  `json:"plays"`
	WatchedMS   int64  `json:"watched_ms"`
	Users       int64  `json:"users"`
}

// Top returns the most played items. kind "show" groups episodes by series.
func (s *Service) Top(ctx context.Context, f Filter, kind string, limit int) ([]TopItem, error) {
	w, args := f.where("p")
	var q string
	switch kind {
	case "movie", "episode", "track":
		q = `SELECT p.server_id, p.item_remote_id, MAX(p.title), MAX(p.series_title), COUNT(*), COALESCE(SUM(p.watched_ms),0), COUNT(DISTINCT p.media_user_id)
			FROM plays p WHERE ` + w + ` AND p.item_type=? GROUP BY p.server_id, p.item_remote_id ORDER BY 5 DESC, 6 DESC LIMIT ?`
		args = append(args, kind, limit)
	case "show":
		// Series have no item id in history rows; image id comes from a representative episode.
		q = `SELECT p.server_id, MAX(p.item_remote_id), p.series_title, p.series_title, COUNT(*), COALESCE(SUM(p.watched_ms),0), COUNT(DISTINCT p.media_user_id)
			FROM plays p WHERE ` + w + ` AND p.item_type='episode' AND p.series_title<>'' GROUP BY p.server_id, p.series_title ORDER BY 5 DESC, 6 DESC LIMIT ?`
		args = append(args, limit)
	default:
		return nil, fmt.Errorf("%w: kind must be movie, show, episode or track", ErrBadRequest)
	}
	rows, err := s.db.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TopItem{}
	for rows.Next() {
		var t TopItem
		if err := rows.Scan(&t.ServerID, &t.ItemID, &t.Title, &t.SeriesTitle, &t.Plays, &t.WatchedMS, &t.Users); err != nil {
			return nil, err
		}
		t.ImageItemID = t.ItemID
		if kind == "show" {
			t.ItemID = ""
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ConcurrencyPoint is the peak number of simultaneous plays in a bucket.
type ConcurrencyPoint struct {
	T    int64 `json:"t"`
	Peak int   `json:"peak"`
}

// Concurrency computes peak simultaneous plays per bucket with a sweep over
// start/stop edges. Active plays count until now.
func (s *Service) Concurrency(ctx context.Context, f Filter, bucket string) ([]ConcurrencyPoint, error) {
	if bucket != "hour" && bucket != "day" {
		return nil, fmt.Errorf("%w: bucket must be hour or day", ErrBadRequest)
	}
	first, err := BucketStart(f.From, bucket, f.Loc)
	if err != nil {
		return nil, err
	}
	var points []ConcurrencyPoint
	for t := first; t.Before(f.To); t = nextBucket(t, bucket) {
		if len(points) >= maxBuckets {
			return nil, fmt.Errorf("%w: range too large for bucket %q", ErrBadRequest, bucket)
		}
		points = append(points, ConcurrencyPoint{T: t.UnixMilli()})
	}
	// Plays overlapping the range, including ones still active. The search
	// runs on the plays_end index (when each play ended); the unary + keeps
	// SQLite from choosing the started_at or server indexes instead, whose
	// "started before the end of the range" side covers the whole history.
	w := []string{"+p.started_at<?", "COALESCE(p.stopped_at, p.last_seen_at)>=?"}
	args := []any{f.To.UnixMilli(), first.UnixMilli()}
	if f.ServerID > 0 {
		w = append(w, "+p.server_id=?")
		args = append(args, f.ServerID)
	}
	if f.ServerScope != nil {
		if len(f.ServerScope) == 0 {
			return points, nil
		}
		w = append(w, "+p.server_id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(f.ServerScope)), ",")+")")
		for _, id := range f.ServerScope {
			args = append(args, id)
		}
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT p.started_at, COALESCE(p.stopped_at, p.last_seen_at) FROM plays p WHERE `+strings.Join(w, " AND "), args...)
	if err != nil {
		return nil, err
	}
	type edge struct {
		t int64
		d int
	}
	var edges []edge
	for rows.Next() {
		var a, b int64
		if err := rows.Scan(&a, &b); err != nil {
			rows.Close()
			return nil, err
		}
		if b < a {
			b = a
		}
		edges = append(edges, edge{a, +1}, edge{b, -1})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Stops sort before starts at the same instant (back-to-back plays are not concurrent).
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].t != edges[j].t {
			return edges[i].t < edges[j].t
		}
		return edges[i].d < edges[j].d
	})
	if len(points) == 0 {
		return points, nil
	}
	bucketOf := func(ms int64) int {
		// Binary search: last point with T <= ms.
		i := sort.Search(len(points), func(i int) bool { return points[i].T > ms }) - 1
		return i
	}
	cur := 0
	lastIdx := -1 // last bucket whose running level has been applied
	for _, e := range edges {
		idx := bucketOf(e.t) // -1 when before the first bucket
		if idx >= len(points) {
			idx = len(points) - 1
		}
		// Buckets reached since the previous edge start at the running level.
		for k := lastIdx + 1; k <= idx; k++ {
			if cur > points[k].Peak {
				points[k].Peak = cur
			}
		}
		if idx > lastIdx {
			lastIdx = idx
		}
		cur += e.d
		if idx >= 0 && cur > points[idx].Peak {
			points[idx].Peak = cur
		}
	}
	for k := lastIdx + 1; k < len(points); k++ {
		if cur > points[k].Peak {
			points[k].Peak = cur
		}
	}
	return points, nil
}
