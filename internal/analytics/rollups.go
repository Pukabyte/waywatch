package analytics

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/rollups"
)

// How statistics use play rollups (internal/rollups):
//
// A range is planned into whole UTC months and days whose rollups are up
// to date, and the rest (the partial days at either end and any day
// changed since its rollups were computed), which is read from the plays
// with the same queries as without rollups. The parts are added up.
// Counts and sums add up exactly; labels keep the largest value, as MAX()
// does; distinct users are collected as sets (Summary) or counted from the
// plays for the few items listed (Top).
//
// Time zones: rollups are in UTC. Ranges are split on UTC day boundaries,
// which is exact for any time zone because a range is only a pair of
// instants. Time buckets and hour/weekday breakdowns use the hourly rows;
// an hour that falls into two local buckets (zones whose offset is not a
// whole number of hours) is read from the plays instead. Everything runs
// in one read transaction, so the plan and the rows it relies on are one
// snapshot.

// read runs fn in a read transaction (one consistent snapshot).
func (s *Service) read(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.R.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // read only
	return fn(tx)
}

func (s *Service) plan(ctx context.Context, q *sql.Tx, f Filter) (rollups.Plan, error) {
	from, to := f.From.UnixMilli(), f.To.UnixMilli()
	if s.direct || (f.ServerScope != nil && len(f.ServerScope) == 0) {
		return rollups.DirectPlan(from, to), nil
	}
	return rollups.MakePlan(ctx, q, from, to)
}

// span is f restricted to [sp.From, sp.To).
func (f Filter) span(sp rollups.Span) Filter {
	f.From, f.To = time.UnixMilli(sp.From), time.UnixMilli(sp.To)
	return f
}

// serverCond restricts a rollup table's server column like where() does.
func (f Filter) serverCond(col string) (string, []any) {
	var b strings.Builder
	var args []any
	if f.ServerID > 0 {
		b.WriteString(" AND " + col + "=?")
		args = append(args, f.ServerID)
	}
	if f.ServerScope != nil {
		if len(f.ServerScope) == 0 {
			b.WriteString(" AND 0")
		} else {
			b.WriteString(" AND " + col + " IN (" + strings.TrimSuffix(strings.Repeat("?,", len(f.ServerScope)), ",") + ")")
			for _, id := range f.ServerScope {
				args = append(args, id)
			}
		}
	}
	return b.String(), args
}

// rollupRows calls fn for every day and month row of dim in the plan.
func (s *Service) rollupRows(ctx context.Context, q *sql.Tx, f Filter, p rollups.Plan, dim string,
	fn func(server int64, key, label, extra string, plays, watched int64)) error {
	sc, sargs := f.serverCond("server_id")
	for _, part := range []struct {
		grain int
		spans []rollups.Span
	}{{rollups.GrainMonth, p.Months}, {rollups.GrainDay, p.Days}} {
		for _, sp := range part.spans {
			rows, err := q.QueryContext(ctx, `SELECT server_id, key, label, extra, plays, watched_ms FROM play_rollups
				WHERE dim=? AND grain=? AND start>=? AND start<?`+sc, append([]any{dim, part.grain, sp.From, sp.To}, sargs...)...)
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
				fn(server, key, label, extra, plays, watched)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
		}
	}
	return nil
}

// hourRow is one UTC hour of play_rollup_hours, summed over servers.
type hourRow struct {
	plays, watched, directPlay, directStream, transcode int64
}

// hourRows calls fn for every hour with plays in the covered part of the
// plan whose hour fits a single bucket (whole(hour) is true). It returns
// the spans to read from the plays: the plan's direct spans plus the
// hours that do not fit.
func (s *Service) hourRows(ctx context.Context, q *sql.Tx, f Filter, p rollups.Plan, whole func(hour int64) bool,
	fn func(hour int64, r hourRow)) ([]rollups.Span, error) {
	direct := append([]rollups.Span{}, p.Direct...)
	sc, sargs := f.serverCond("server_id")
	for _, sp := range p.Covered() {
		rows, err := q.QueryContext(ctx, `SELECT hour, SUM(plays), SUM(watched_ms), SUM(direct_play), SUM(direct_stream), SUM(transcode)
			FROM play_rollup_hours WHERE hour>=? AND hour<?`+sc+` GROUP BY hour`, append([]any{sp.From, sp.To}, sargs...)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var h int64
			var r hourRow
			if err := rows.Scan(&h, &r.plays, &r.watched, &r.directPlay, &r.directStream, &r.transcode); err != nil {
				rows.Close()
				return nil, err
			}
			if whole(h) {
				fn(h, r)
			} else {
				direct = append(direct, rollups.Span{From: h, To: h + rollups.Hour})
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return rollups.MergeSpans(direct), nil
}

func scanInts(ctx context.Context, q *sql.Tx, query string, args []any, fn func(int64)) error {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return err
		}
		fn(v)
	}
	return rows.Err()
}
