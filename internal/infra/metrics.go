package infra

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
)

// Rollup aggregates complete raw buckets into 5-minute rows and complete
// 5-minute buckets into hourly rows. It is idempotent: buckets are recomputed
// from their source rows. full widens the window to the whole raw retention
// (used once at startup so a restart never leaves gaps).
func (s *Service) Rollup(ctx context.Context, full bool) error {
	now := s.nowMS()
	fiveWindow, hourWindow := 2*time.Hour, 6*time.Hour
	if full {
		fiveWindow, hourWindow = RawRetention, FiveMinRetention
	}
	if err := s.rollupStep(ctx, 0, 300, now-fiveWindow.Milliseconds(), now); err != nil {
		return err
	}
	return s.rollupStep(ctx, 300, 3600, now-hourWindow.Milliseconds(), now)
}

func (s *Service) rollupStep(ctx context.Context, src, dst int, from, now int64) error {
	bucket := int64(dst) * 1000
	from = from / bucket * bucket
	to := now / bucket * bucket // only complete buckets
	if to <= from {
		return nil
	}
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO infra_metrics(agent_id,res,metric,label,ts,avg,min,max,n)
		SELECT agent_id, ?, metric, label, (ts / ?) * ?, SUM(avg * n) / SUM(n), MIN(min), MAX(max), SUM(n)
		FROM infra_metrics WHERE res = ? AND ts >= ? AND ts < ?
		GROUP BY agent_id, metric, label, ts / ?
		ON CONFLICT(agent_id,res,metric,label,ts) DO UPDATE SET avg=excluded.avg, min=excluded.min, max=excluded.max, n=excluded.n`,
		dst, bucket, bucket, src, from, to, bucket)
	return err
}

// Prune applies retention to metrics, probe results and old enrollment tokens.
func (s *Service) Prune(ctx context.Context) error {
	for _, q := range []struct {
		sql string
		arg int64
	}{
		{`DELETE FROM infra_metrics WHERE res = 0 AND ts < ?`, s.ago(RawRetention)},
		{`DELETE FROM infra_metrics WHERE res = 300 AND ts < ?`, s.ago(FiveMinRetention)},
		{`DELETE FROM infra_metrics WHERE res = 3600 AND ts < ?`, s.ago(HourlyRetention)},
		{`DELETE FROM infra_probe_results WHERE ts < ?`, s.ago(ResultRetention)},
		{`DELETE FROM infra_enrollments WHERE expires_at < ?`, s.ago(7 * 24 * time.Hour)},
	} {
		if _, err := s.db.W.ExecContext(ctx, q.sql, q.arg); err != nil {
			return err
		}
	}
	return nil
}

// Point is [ts, avg, min, max].
type Point [4]float64

// Series is one metric for one label.
type Series struct {
	Metric string  `json:"metric"`
	Label  string  `json:"label"`
	Points []Point `json:"points"`
}

// SeriesResult is the reply for a metrics query.
type SeriesResult struct {
	From       int64    `json:"from"`
	To         int64    `json:"to"`
	Resolution int      `json:"resolution"` // seconds; 0 = raw samples
	Series     []Series `json:"series"`
}

// chooseResolution picks the finest resolution that still holds data for the
// whole range and keeps the point count reasonable.
func chooseResolution(from, to, now int64) int {
	span := to - from
	switch {
	case span <= 6*3600_000 && from >= now-RawRetention.Milliseconds()+60_000:
		return 0
	case span <= 4*24*3600_000 && from >= now-FiveMinRetention.Milliseconds()+300_000:
		return 300
	default:
		return 3600
	}
}

// QuerySeries returns the requested metrics for an agent between from and to
// (Unix ms). Empty metrics means every metric.
func (s *Service) QuerySeries(ctx context.Context, agentID int64, metrics []string, from, to int64) (SeriesResult, error) {
	now := s.nowMS()
	if to <= 0 || to > now {
		to = now
	}
	if from <= 0 {
		from = to - 3600_000
	}
	if from >= to {
		return SeriesResult{}, invalid("from must be before to")
	}
	if to-from > HourlyRetention.Milliseconds() {
		from = to - HourlyRetention.Milliseconds()
	}
	if _, err := s.GetAgent(ctx, agentID); err != nil {
		return SeriesResult{}, err
	}
	res := chooseResolution(from, to, now)
	q := `SELECT metric, label, ts, avg, min, max FROM infra_metrics WHERE agent_id = ? AND res = ? AND ts >= ? AND ts <= ?`
	args := []any{agentID, res, from, to}
	var names []string
	for _, m := range metrics {
		if agentproto.KnownMetric(m) {
			names = append(names, m)
		}
	}
	if len(metrics) > 0 && len(names) == 0 {
		return SeriesResult{}, invalid("unknown metric")
	}
	if len(names) > 0 {
		q += ` AND metric IN (?` + strings.Repeat(",?", len(names)-1) + `)`
		for _, n := range names {
			args = append(args, n)
		}
	}
	q += ` ORDER BY metric, label, ts`
	rows, err := s.db.R.QueryContext(ctx, q, args...)
	if err != nil {
		return SeriesResult{}, err
	}
	defer rows.Close()
	out := SeriesResult{From: from, To: to, Resolution: res, Series: []Series{}}
	var cur *Series
	for rows.Next() {
		var (
			metric, label   string
			ts              int64
			avg, minV, maxV float64
		)
		if err := rows.Scan(&metric, &label, &ts, &avg, &minV, &maxV); err != nil {
			return out, err
		}
		if cur == nil || cur.Metric != metric || cur.Label != label {
			out.Series = append(out.Series, Series{Metric: metric, Label: label})
			cur = &out.Series[len(out.Series)-1]
		}
		cur.Points = append(cur.Points, Point{float64(ts), avg, minV, maxV})
	}
	return out, rows.Err()
}

// LatestValue is the most recent raw sample value.
type LatestValue struct {
	Metric string  `json:"metric"`
	Label  string  `json:"label"`
	Value  float64 `json:"value"`
}

// Latest returns the agent's most recent sample.
func (s *Service) Latest(ctx context.Context, agentID int64) (int64, []LatestValue, error) {
	var last sql.NullInt64
	err := s.db.R.QueryRowContext(ctx, `SELECT last_sample_at FROM infra_agents WHERE id=?`, agentID).Scan(&last)
	if err == sql.ErrNoRows {
		return 0, nil, ErrNotFound
	}
	if err != nil {
		return 0, nil, err
	}
	out := []LatestValue{}
	if !last.Valid || last.Int64 == 0 || last.Int64 < s.ago(RawRetention) {
		return 0, out, nil
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT metric, label, avg FROM infra_metrics WHERE agent_id=? AND res=0 AND ts=? ORDER BY metric, label`, agentID, last.Int64)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var v LatestValue
		if err := rows.Scan(&v.Metric, &v.Label, &v.Value); err != nil {
			return 0, nil, err
		}
		out = append(out, v)
	}
	return last.Int64, out, rows.Err()
}
