package analytics

import (
	"context"
	"database/sql"
	"strings"
)

// Availability is the reachability of one server from Waywatch's own polls
// (server_checks) in a range. It measures whether Waywatch could reach the
// server, not whether viewers could.
type Availability struct {
	ServerID     int64    `json:"server_id"`
	ServerName   string   `json:"server_name"`
	Checks       int64    `json:"checks"`
	Successful   int64    `json:"successful"`
	Failed       int64    `json:"failed"`
	UptimePct    *float64 `json:"uptime_pct"`     // nil without checks
	AvgLatencyMS *float64 `json:"avg_latency_ms"` // successful checks only; nil when unknown
	MaxLatencyMS *int64   `json:"max_latency_ms"`
}

// Availability summarizes server_checks in [From, To) per server. Servers
// in the filter without any check in the range are included with zero
// checks. ServerScope and ServerID restrict the servers as in other queries.
func (s *Service) Availability(ctx context.Context, f Filter) ([]Availability, error) {
	w := []string{"1=1"}
	var args []any
	if f.ServerID > 0 {
		w = append(w, "s.id=?")
		args = append(args, f.ServerID)
	}
	if f.ServerScope != nil {
		if len(f.ServerScope) == 0 {
			return []Availability{}, nil
		}
		w = append(w, "s.id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(f.ServerScope)), ",")+")")
		for _, id := range f.ServerScope {
			args = append(args, id)
		}
	}
	q := `SELECT s.id, s.name, COUNT(c.id), COALESCE(SUM(c.ok),0), AVG(CASE WHEN c.ok=1 THEN c.latency_ms END), MAX(CASE WHEN c.ok=1 THEN c.latency_ms END)
		FROM servers s LEFT JOIN server_checks c ON c.server_id=s.id AND c.ts>=? AND c.ts<?
		WHERE ` + strings.Join(w, " AND ") + ` GROUP BY s.id, s.name ORDER BY s.name COLLATE NOCASE, s.id`
	rows, err := s.db.R.QueryContext(ctx, q, append([]any{f.From.UnixMilli(), f.To.UnixMilli()}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Availability{}
	for rows.Next() {
		var a Availability
		var avg sql.NullFloat64
		var maxLat sql.NullInt64
		if err := rows.Scan(&a.ServerID, &a.ServerName, &a.Checks, &a.Successful, &avg, &maxLat); err != nil {
			return nil, err
		}
		a.Failed = a.Checks - a.Successful
		if a.Checks > 0 {
			v := float64(a.Successful) / float64(a.Checks) * 100
			a.UptimePct = &v
		}
		if avg.Valid {
			v := avg.Float64
			a.AvgLatencyMS = &v
		}
		if maxLat.Valid {
			v := maxLat.Int64
			a.MaxLatencyMS = &v
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
