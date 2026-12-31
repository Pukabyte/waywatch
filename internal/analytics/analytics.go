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
//
// Summary, time series, breakdowns and top lists combine play rollups
// (internal/rollups) for whole UTC days and months with the plays
// themselves for the rest of the range; see rollups.go in this package.
package analytics

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/rollups"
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
type Service struct {
	db *database.DB
	// direct disables rollups: every statistic is computed from the plays.
	// The equivalence tests compare both ways.
	direct bool
	// parts overrides how many parts Concurrency reads in parallel (0: the
	// read pool size); the equivalence tests vary it.
	parts int
}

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

func (a *Summary) add(b Summary) {
	a.Plays += b.Plays
	a.WatchedMS += b.WatchedMS
	a.PausedMS += b.PausedMS
	a.DirectPlay += b.DirectPlay
	a.DirectStream += b.DirectStream
	a.Transcode += b.Transcode
	a.UnknownMethod += b.UnknownMethod
	a.EstBytes += b.EstBytes
	a.Completed += b.Completed
	a.Abandoned += b.Abandoned
}

const summarySQL = `SELECT COUNT(*), COALESCE(SUM(watched_ms),0), COALESCE(SUM(paused_ms),0),
	COUNT(DISTINCT media_user_id),
	COALESCE(SUM(play_method='direct_play'),0), COALESCE(SUM(play_method='direct_stream'),0),
	COALESCE(SUM(play_method='transcode'),0), COALESCE(SUM(play_method='unknown'),0),
	COALESCE(SUM(est_bytes),0), COALESCE(SUM(outcome='completed'),0), COALESCE(SUM(outcome='abandoned'),0)
	FROM plays p WHERE `

// Summary computes headline totals.
func (s *Service) Summary(ctx context.Context, f Filter) (*Summary, error) {
	out := Summary{From: f.From.UnixMilli(), To: f.To.UnixMilli()}
	err := s.read(ctx, func(q *sql.Tx) error {
		p, err := s.plan(ctx, q, f)
		if err != nil {
			return err
		}
		cov := p.Covered()
		if len(cov) == 0 && len(p.Direct) == 1 {
			// Entirely from the plays: one query, as before rollups.
			w, args := f.span(p.Direct[0]).where("p")
			return q.QueryRowContext(ctx, summarySQL+w, args...).Scan(&out.Plays, &out.WatchedMS, &out.PausedMS, &out.UniqueUsers, &out.DirectPlay,
				&out.DirectStream, &out.Transcode, &out.UnknownMethod, &out.EstBytes, &out.Completed, &out.Abandoned)
		}
		users := map[int64]bool{}
		for _, sp := range p.Direct {
			w, args := f.span(sp).where("p")
			var part Summary
			if err := q.QueryRowContext(ctx, summarySQL+w, args...).Scan(&part.Plays, &part.WatchedMS, &part.PausedMS, &part.UniqueUsers, &part.DirectPlay,
				&part.DirectStream, &part.Transcode, &part.UnknownMethod, &part.EstBytes, &part.Completed, &part.Abandoned); err != nil {
				return err
			}
			out.add(part)
		}
		sc, sargs := f.serverCond("server_id")
		for _, sp := range cov {
			var part Summary
			if err := q.QueryRowContext(ctx, `SELECT COALESCE(SUM(plays),0), COALESCE(SUM(watched_ms),0), COALESCE(SUM(paused_ms),0),
				COALESCE(SUM(direct_play),0), COALESCE(SUM(direct_stream),0), COALESCE(SUM(transcode),0), COALESCE(SUM(unknown_method),0),
				COALESCE(SUM(est_bytes),0), COALESCE(SUM(completed),0), COALESCE(SUM(abandoned),0)
				FROM play_rollup_hours WHERE hour>=? AND hour<?`+sc, append([]any{sp.From, sp.To}, sargs...)...).Scan(&part.Plays, &part.WatchedMS,
				&part.PausedMS, &part.DirectPlay, &part.DirectStream, &part.Transcode, &part.UnknownMethod, &part.EstBytes, &part.Completed, &part.Abandoned); err != nil {
				return err
			}
			out.add(part)
		}
		// Unique users: the union of users seen in each part. Key 0 is
		// plays without a user, which COUNT(DISTINCT) does not count. User
		// rollups are per month, so days are read from the plays too.
		up := p.ForDim(rollups.DimUser)
		for _, sp := range up.Direct {
			w, args := f.span(sp).where("p")
			if err := scanInts(ctx, q, `SELECT DISTINCT media_user_id FROM plays p WHERE `+w+` AND p.media_user_id IS NOT NULL`, args, func(id int64) {
				users[id] = true
			}); err != nil {
				return err
			}
		}
		err = s.rollupRows(ctx, q, f, up, rollups.DimUser, func(_ int64, key, _, _ string, _, _ int64) {
			if id, err := strconv.ParseInt(key, 10, 64); err == nil && id != 0 {
				users[id] = true
			}
		})
		out.UniqueUsers = int64(len(users))
		return err
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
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
	err = s.read(ctx, func(q *sql.Tx) error {
		p, err := s.plan(ctx, q, f)
		if err != nil {
			return err
		}
		bucketOf := func(ms int64) int64 {
			b, _ := BucketStart(time.UnixMilli(ms), bucket, f.Loc)
			return b.UnixMilli()
		}
		direct, err := s.hourRows(ctx, q, f, p, func(h int64) bool { return bucketOf(h) == bucketOf(h+rollups.Hour-1) },
			func(h int64, r hourRow) {
				if i, ok := index[bucketOf(h)]; ok {
					pt := &points[i]
					pt.Plays += r.plays
					pt.WatchedMS += r.watched
					pt.DirectPlay += r.directPlay
					pt.DirectStream += r.directStream
					pt.Transcode += r.transcode
				}
			})
		if err != nil {
			return err
		}
		for _, sp := range direct {
			w, args := f.span(sp).where("p")
			rows, err := q.QueryContext(ctx, `SELECT started_at, watched_ms, play_method FROM plays p WHERE `+w, args...)
			if err != nil {
				return err
			}
			for rows.Next() {
				var started, watched int64
				var method string
				if err := rows.Scan(&started, &watched, &method); err != nil {
					rows.Close()
					return err
				}
				i, ok := index[bucketOf(started)]
				if !ok {
					continue
				}
				pt := &points[i]
				pt.Plays++
				pt.WatchedMS += watched
				switch method {
				case "direct_play":
					pt.DirectPlay++
				case "direct_stream":
					pt.DirectStream++
				case "transcode":
					pt.Transcode++
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return points, nil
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

// items accumulates breakdown rows by key; labels keep the largest seen,
// like MAX() in SQL.
type items map[string]*Item

func (m items) add(key, label string, plays, watched int64) {
	it, ok := m[key]
	if !ok {
		it = &Item{Key: key, Label: label}
		m[key] = it
	}
	it.Label = max(it.Label, label)
	it.Plays += plays
	it.WatchedMS += watched
}

// Breakdown groups plays by a dimension.
func (s *Service) Breakdown(ctx context.Context, f Filter, dim string, limit int) ([]Item, error) {
	if _, ok := sqlDimensions[dim]; !ok {
		switch dim {
		case "hour_of_day", "day_of_week", "day_hour", "source_resolution", "stream_resolution", "transcode_reason":
		default:
			return nil, fmt.Errorf("%w: unknown dimension %q", ErrBadRequest, dim)
		}
	}
	agg := items{}
	err := s.read(ctx, func(q *sql.Tx) error {
		p, err := s.plan(ctx, q, f)
		if err != nil {
			return err
		}
		p = p.ForDim(dim)
		if d, ok := sqlDimensions[dim]; ok {
			return s.breakdownSQL(ctx, q, f, p, dim, d.key, d.label, agg)
		}
		return s.breakdownGo(ctx, q, f, p, dim, agg)
	})
	if err != nil {
		return nil, err
	}
	switch dim {
	case "hour_of_day", "day_of_week", "day_hour":
		// Fill every slot so charts show real zeros, ordered naturally.
		n := map[string]int{"hour_of_day": 24, "day_of_week": 7, "day_hour": 7 * 24}[dim]
		full := make([]Item, n)
		for i := 0; i < n; i++ {
			day, hour := i/24, i%24
			if dim == "day_of_week" {
				day = i
			}
			key, label := timeSlot(dim, day, hour)
			full[i] = Item{Key: key, Label: label}
			if it, ok := agg[key]; ok {
				full[i].Plays, full[i].WatchedMS = it.Plays, it.WatchedMS
			}
		}
		return full, nil
	}
	out := make([]Item, 0, len(agg))
	for _, it := range agg {
		out = append(out, *it)
	}
	_, byWatched := sqlDimensions[dim]
	sort.Slice(out, func(i, j int) bool {
		if out[i].Plays != out[j].Plays {
			return out[i].Plays > out[j].Plays
		}
		if byWatched && out[i].WatchedMS != out[j].WatchedMS {
			return out[i].WatchedMS > out[j].WatchedMS
		}
		return out[i].Key < out[j].Key
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// breakdownSQL handles the dimensions grouped in SQL: ties in plays and
// watched time are ordered by key.
func (s *Service) breakdownSQL(ctx context.Context, q *sql.Tx, f Filter, p rollups.Plan, dim, keyExpr, labelExpr string, agg items) error {
	for _, sp := range p.Direct {
		w, args := f.span(sp).where("p")
		rows, err := q.QueryContext(ctx, `SELECT `+keyExpr+`, MAX(`+labelExpr+`), COUNT(*), COALESCE(SUM(p.watched_ms),0)
			FROM plays p JOIN servers s ON s.id=p.server_id WHERE `+w+` GROUP BY 1`, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var key any
			var label string
			var plays, watched int64
			if err := rows.Scan(&key, &label, &plays, &watched); err != nil {
				rows.Close()
				return err
			}
			k := fmt.Sprint(key)
			if b, ok := key.([]byte); ok {
				k = string(b)
			}
			agg.add(k, label, plays, watched)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	switch dim {
	case "server", "provider":
		col := "h.server_id"
		if dim == "provider" {
			col = "s.provider"
		}
		label := "s.name"
		if dim == "provider" {
			label = "s.provider"
		}
		sc, sargs := f.serverCond("h.server_id")
		for _, sp := range p.Covered() {
			rows, err := q.QueryContext(ctx, `SELECT `+col+`, MAX(`+label+`), SUM(h.plays), SUM(h.watched_ms)
				FROM play_rollup_hours h JOIN servers s ON s.id=h.server_id WHERE h.hour>=? AND h.hour<?`+sc+` GROUP BY 1`,
				append([]any{sp.From, sp.To}, sargs...)...)
			if err != nil {
				return err
			}
			for rows.Next() {
				var key any
				var label string
				var plays, watched int64
				if err := rows.Scan(&key, &label, &plays, &watched); err != nil {
					rows.Close()
					return err
				}
				agg.add(fmt.Sprint(key), label, plays, watched)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
		}
		return nil
	}
	return s.rollupRows(ctx, q, f, p, dim, func(_ int64, key, label, _ string, plays, watched int64) {
		agg.add(key, label, plays, watched)
	})
}

// breakdownGo handles the dimensions computed in Go from each play.
func (s *Service) breakdownGo(ctx context.Context, q *sql.Tx, f Filter, p rollups.Plan, dim string, agg items) error {
	direct := p.Direct
	switch dim {
	case "hour_of_day", "day_of_week", "day_hour":
		slot := func(ms int64) (string, string) {
			t := time.UnixMilli(ms).In(f.Loc)
			return timeSlot(dim, mondayFirst(t), t.Hour())
		}
		var err error
		direct, err = s.hourRows(ctx, q, f, p, func(h int64) bool {
			a, _ := slot(h)
			b, _ := slot(h + rollups.Hour - 1)
			return a == b
		}, func(h int64, r hourRow) {
			k, l := slot(h)
			agg.add(k, l, r.plays, r.watched)
		})
		if err != nil {
			return err
		}
	default:
		if err := s.rollupRows(ctx, q, f, p, dim, func(_ int64, key, label, _ string, plays, watched int64) {
			agg.add(key, label, plays, watched)
		}); err != nil {
			return err
		}
	}
	for _, sp := range direct {
		w, args := f.span(sp).where("p")
		rows, err := q.QueryContext(ctx, `SELECT p.started_at, p.watched_ms, p.source_width, p.source_height, p.stream_width, p.stream_height,
			p.transcode_reasons, p.play_method FROM plays p WHERE `+w, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var started, watched int64
			var sw, sh, ow, oh sql.NullInt64
			var reasons, method string
			if err := rows.Scan(&started, &watched, &sw, &sh, &ow, &oh, &reasons, &method); err != nil {
				rows.Close()
				return err
			}
			t := time.UnixMilli(started).In(f.Loc)
			switch dim {
			case "hour_of_day", "day_of_week", "day_hour":
				key, label := timeSlot(dim, mondayFirst(t), t.Hour())
				agg.add(key, label, 1, watched)
			case "source_resolution", "stream_resolution":
				r := ResolutionLabel(sw, sh)
				if dim == "stream_resolution" {
					r = rollups.StreamResolution(method, sw, sh, ow, oh)
				}
				if r == "" {
					r = "Unknown"
				}
				agg.add(r, r, 1, watched)
			case "transcode_reason":
				if method != "transcode" {
					continue
				}
				rs := rollups.TranscodeReasons(reasons)
				if len(rs) == 0 {
					agg.add("unreported", "Not reported", 1, watched)
				}
				for _, r := range rs {
					agg.add(r, r, 1, watched)
				}
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	return nil
}

// mondayFirst numbers the weekday of t from Monday = 0.
func mondayFirst(t time.Time) int { return (int(t.Weekday()) + 6) % 7 }

// timeSlot is the key and label of a weekday (Monday = 0) and hour in the
// dimensions hour_of_day, day_of_week and day_hour. A day_hour key counts the
// hours since Monday 00:00.
func timeSlot(dim string, day, hour int) (key, label string) {
	name := time.Weekday((day + 1) % 7).String()
	switch dim {
	case "hour_of_day":
		return fmt.Sprintf("%02d", hour), fmt.Sprintf("%02d:00", hour)
	case "day_of_week":
		return fmt.Sprint(day), name
	}
	return fmt.Sprint(day*24 + hour), fmt.Sprintf("%s %02d:00", name, hour)
}

// ResolutionLabel names a frame size by its common label.
func ResolutionLabel(w, h sql.NullInt64) string { return rollups.ResolutionLabel(w, h) }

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

// Orders of a top-media list.
const (
	TopByPlays     = "plays"
	TopByWatchTime = "watch_time"
	TopByViewers   = "viewers"
)

// Top returns the top items by plays, watched time or viewers. kind "show"
// groups episodes by series. Ties are ordered by plays, watched time, server
// and item.
func (s *Service) Top(ctx context.Context, f Filter, kind, by string, limit int) ([]TopItem, error) {
	switch by {
	case TopByPlays, TopByWatchTime, TopByViewers:
	default:
		return nil, fmt.Errorf("%w: sort must be plays, watch_time or viewers", ErrBadRequest)
	}
	var dim, directQ, usersQ, viewersQ string
	switch kind {
	case "movie", "episode", "track":
		dim = rollups.DimItemPrefix + kind
		directQ = `SELECT p.server_id, p.item_remote_id, MAX(p.title), MAX(p.series_title), COUNT(*), COALESCE(SUM(p.watched_ms),0)
			FROM plays p WHERE %s AND p.item_type=? GROUP BY p.server_id, p.item_remote_id`
		viewersQ = `SELECT p.server_id, p.item_remote_id, COUNT(DISTINCT p.media_user_id) FROM plays p WHERE %s AND p.item_type=? GROUP BY 1, 2`
		usersQ = `SELECT COUNT(DISTINCT p.media_user_id) FROM plays p WHERE %s AND p.item_type=? AND p.server_id=? AND p.item_remote_id=?`
	case "show":
		// Series have no item id in history rows; image id comes from a representative episode.
		dim = rollups.DimShow
		directQ = `SELECT p.server_id, p.series_title, MAX(p.item_remote_id), '', COUNT(*), COALESCE(SUM(p.watched_ms),0)
			FROM plays p WHERE %s AND p.item_type=? AND p.series_title<>'' GROUP BY p.server_id, p.series_title`
		viewersQ = `SELECT p.server_id, p.series_title, COUNT(DISTINCT p.media_user_id) FROM plays p WHERE %s AND p.item_type=? AND p.series_title<>'' GROUP BY 1, 2`
		usersQ = `SELECT COUNT(DISTINCT p.media_user_id) FROM plays p WHERE %s AND p.item_type='episode' AND p.series_title<>'' AND p.server_id=? AND p.series_title=?`
	default:
		return nil, fmt.Errorf("%w: kind must be movie, show, episode or track", ErrBadRequest)
	}
	itemType := kind
	if kind == "show" {
		itemType = "episode"
	}
	type topKey struct {
		server int64
		key    string
	}
	agg := map[topKey]*TopItem{}
	add := func(server int64, key, label, extra string, plays, watched int64) {
		k := topKey{server, key}
		t := agg[k]
		if t == nil {
			t = &TopItem{ServerID: server, Title: label, SeriesTitle: extra}
			agg[k] = t
		}
		t.Title, t.SeriesTitle = max(t.Title, label), max(t.SeriesTitle, extra)
		t.Plays += plays
		t.WatchedMS += watched
	}
	out := []TopItem{}
	err := s.read(ctx, func(q *sql.Tx) error {
		p, err := s.plan(ctx, q, f)
		if err != nil {
			return err
		}
		p = p.ForDim(dim)
		for _, sp := range p.Direct {
			w, args := f.span(sp).where("p")
			rows, err := q.QueryContext(ctx, fmt.Sprintf(directQ, w), append(args, itemType)...)
			if err != nil {
				return err
			}
			for rows.Next() {
				var server, plays, watched int64
				var key, label, extra string
				if err := rows.Scan(&server, &key, &label, &extra, &plays, &watched); err != nil {
					rows.Close()
					return err
				}
				add(server, key, label, extra, plays, watched)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
		}
		if err := s.rollupRows(ctx, q, f, p, dim, func(server int64, key, label, extra string, plays, watched int64) {
			add(server, key, label, extra, plays, watched)
		}); err != nil {
			return err
		}
		if by == TopByViewers { // the summaries do not hold distinct users
			w, args := f.where("p")
			rows, err := q.QueryContext(ctx, fmt.Sprintf(viewersQ, w), append(args, itemType)...)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var k topKey
				var n int64
				if err := rows.Scan(&k.server, &k.key, &n); err != nil {
					return err
				}
				if t := agg[k]; t != nil {
					t.Users = n
				}
			}
			if err := rows.Err(); err != nil {
				return err
			}
		}
		keys := make([]topKey, 0, len(agg))
		for k := range agg {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			a, b := agg[keys[i]], agg[keys[j]]
			if by == TopByViewers && a.Users != b.Users {
				return a.Users > b.Users
			}
			if by == TopByWatchTime && a.WatchedMS != b.WatchedMS {
				return a.WatchedMS > b.WatchedMS
			}
			if a.Plays != b.Plays {
				return a.Plays > b.Plays
			}
			if a.WatchedMS != b.WatchedMS {
				return a.WatchedMS > b.WatchedMS
			}
			if keys[i].server != keys[j].server {
				return keys[i].server < keys[j].server
			}
			return keys[i].key < keys[j].key
		})
		if len(keys) > limit {
			keys = keys[:limit]
		}
		// Distinct users cannot be added up across periods: count them
		// for the chosen items only, over the whole range.
		w, args := f.where("p")
		if kind != "show" {
			args = append(args, itemType)
		}
		for _, k := range keys {
			t := agg[k]
			if err := q.QueryRowContext(ctx, fmt.Sprintf(usersQ, w), append(slices.Clip(args), k.server, k.key)...).Scan(&t.Users); err != nil {
				return err
			}
			if kind == "show" {
				t.ImageItemID, t.ItemID = t.Title, ""
				t.Title, t.SeriesTitle = k.key, k.key
			} else {
				t.ItemID = k.key
				t.ImageItemID = k.key
			}
			out = append(out, *t)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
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
	if len(points) == 0 || (f.ServerScope != nil && len(f.ServerScope) == 0) {
		return points, nil
	}
	// Plays overlapping the range, including ones still active. The search
	// runs on the plays_end_cover index (when each play ended, with its
	// start, server and state, so the table is not read); the unary + keeps
	// SQLite from choosing the started_at or server indexes instead, whose
	// "started before the end of the range" side covers the whole history.
	w := []string{"+p.started_at<?", "p.state<>'short'"}
	args := []any{f.To.UnixMilli()}
	if f.ServerID > 0 {
		w = append(w, "+p.server_id=?")
		args = append(args, f.ServerID)
	}
	if f.ServerScope != nil {
		w = append(w, "+p.server_id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(f.ServerScope)), ",")+")")
		for _, id := range f.ServerScope {
			args = append(args, id)
		}
	}
	// Reading the plays is most of the cost, so the range of end times is
	// split into parts read in parallel on the read pool. Each play ends in
	// exactly one part, so every play is read once.
	lo, hi := first.UnixMilli(), f.To.UnixMilli()
	n := database.ReadConns()
	if s.parts > 0 {
		n = s.parts
	}
	if hi-lo < int64(n) {
		n = 1
	}
	ts := make([]int64, len(points))
	for i, p := range points {
		ts[i] = p.T
	}
	parts := make([]concurrencyPart, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		from, to := lo+(hi-lo)*int64(i)/int64(n), lo+(hi-lo)*int64(i+1)/int64(n)
		last := i == n-1 // the last part has no upper bound
		wg.Go(func() { parts[i], errs[i] = s.concurrencyEdges(ctx, w, args, from, to, last, ts, hi) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	// Sweep the edges bucket by bucket, in time order. Edges are packed into
	// one integer, time*2 plus 1 for a start, so a plain integer sort orders
	// them by time with stops before starts at the same instant
	// (back-to-back plays are not concurrent). A bucket's peak is the
	// highest level reached in it, starting from the level carried in.
	level := 0
	for _, p := range parts {
		level += p.before
	}
	var edges []int64
	for k := range points {
		edges = edges[:0]
		for _, p := range parts {
			edges = append(edges, p.buckets[k]...)
		}
		slices.Sort(edges)
		peak := level
		for _, e := range edges {
			if e&1 == 1 {
				level++
				peak = max(peak, level)
			} else {
				level--
			}
		}
		points[k].Peak = peak
	}
	return points, nil
}

// concurrencyPart holds the edges of the plays that ended in one part of
// the range: per bucket, and the number of plays that started before the
// first bucket.
type concurrencyPart struct {
	buckets [][]int64
	before  int
}

// concurrencyEdges reads the plays matching w that ended at or after from
// and before to (or later, when last is set). ts are the bucket starts and end
// the end of the range. Stops at or after end are left out: every start is
// before end, so they come after every start of the last bucket and cannot
// raise its peak.
func (s *Service) concurrencyEdges(ctx context.Context, w []string, args []any, from, to int64, last bool, ts []int64, end int64) (concurrencyPart, error) {
	part := concurrencyPart{buckets: make([][]int64, len(ts))}
	w = append(slices.Clip(w), "COALESCE(p.stopped_at, p.last_seen_at)>=?")
	args = append(slices.Clip(args), from)
	if !last {
		w = append(w, "COALESCE(p.stopped_at, p.last_seen_at)<?")
		args = append(args, to)
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT p.started_at, COALESCE(p.stopped_at, p.last_seen_at) FROM plays p WHERE `+strings.Join(w, " AND "), args...)
	if err != nil {
		return part, err
	}
	defer rows.Close()
	// bucketOf is the last bucket starting at or before ms, -1 before the first.
	bucketOf := func(ms int64) int {
		i, found := slices.BinarySearch(ts, ms)
		if !found {
			i--
		}
		return i
	}
	for rows.Next() {
		var a, b int64
		if err := rows.Scan(&a, &b); err != nil {
			return part, err
		}
		if b < a {
			b = a
		}
		if i := bucketOf(a); i < 0 {
			part.before++
		} else {
			part.buckets[i] = append(part.buckets[i], a*2+1)
		}
		if b < end {
			// b >= from >= ts[0], so the stop is in a bucket.
			i := bucketOf(b)
			part.buckets[i] = append(part.buckets[i], b*2)
		}
	}
	return part, rows.Err()
}
