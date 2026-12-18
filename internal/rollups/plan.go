package rollups

import (
	"context"
	"database/sql"
	"sort"
)

// Span is a time range [From, To) in Unix ms.
type Span struct{ From, To int64 }

// Querier runs read queries (a *sql.DB or a *sql.Tx).
type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Plan splits a range into parts answered by month rows, day rows and the
// plays themselves. The parts do not overlap and together cover the range.
type Plan struct {
	Direct []Span // read from the plays table
	Days   []Span // whole UTC days with up-to-date day rows
	Months []Span // whole UTC months with up-to-date month rows
}

// DirectPlan reads the whole range from the plays.
func DirectPlan(from, to int64) Plan {
	if from >= to {
		return Plan{}
	}
	return Plan{Direct: []Span{{from, to}}}
}

// Covered is the part of the range answered by rollups (days and months),
// as sorted, merged spans. Hour rows are up to date for exactly these.
func (p Plan) Covered() []Span {
	all := append(append([]Span{}, p.Days...), p.Months...)
	return merge(all)
}

// ForDim adapts the plan to dim: dimensions kept per month only have no
// day rows, so their days are read from the plays.
func (p Plan) ForDim(dim string) Plan {
	if !MonthOnly(dim) {
		return p
	}
	return Plan{Direct: merge(append(append([]Span{}, p.Direct...), p.Days...)), Months: p.Months}
}

// MakePlan plans [from, to): whole UTC days and months not marked for
// recomputation come from rollups, everything else from the plays. Run it in
// the same read transaction as the queries that follow, so the marks and
// the rows they describe are one snapshot.
func MakePlan(ctx context.Context, q Querier, from, to int64) (Plan, error) {
	d0 := max(ceilDay(from), 0)
	d1 := to - ((to%Day)+Day)%Day // floor to a day
	if d0 >= d1 {
		return DirectPlan(from, to), nil
	}
	dirtyDay := map[int64]bool{}
	dirtyMonth := map[int64]bool{}
	rows, err := q.QueryContext(ctx, `SELECT grain, start FROM play_rollup_dirty WHERE start>=? AND start<?`, MonthStart(d0), d1)
	if err != nil {
		return Plan{}, err
	}
	for rows.Next() {
		var g, s int64
		if err := rows.Scan(&g, &s); err != nil {
			rows.Close()
			return Plan{}, err
		}
		if g == GrainDay {
			dirtyDay[s] = true
		} else {
			dirtyMonth[s] = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Plan{}, err
	}
	var p Plan
	if from < d0 {
		p.Direct = append(p.Direct, Span{from, d0})
	}
	for cur := d0; cur < d1; {
		m := MonthStart(cur)
		end := NextMonth(m)
		if cur == m && end <= d1 && !dirtyMonth[m] && !anyIn(dirtyDay, m, end) {
			p.Months = append(p.Months, Span{m, end})
			cur = end
			continue
		}
		for ; cur < min(end, d1); cur += Day {
			if dirtyDay[cur] {
				p.Direct = append(p.Direct, Span{cur, cur + Day})
			} else {
				p.Days = append(p.Days, Span{cur, cur + Day})
			}
		}
	}
	if d1 < to {
		p.Direct = append(p.Direct, Span{d1, to})
	}
	p.Direct, p.Days, p.Months = merge(p.Direct), merge(p.Days), merge(p.Months)
	return p, nil
}

func anyIn(set map[int64]bool, from, to int64) bool {
	for d := range set {
		if d >= from && d < to {
			return true
		}
	}
	return false
}

func ceilDay(ms int64) int64 {
	r := ((ms % Day) + Day) % Day
	if r == 0 {
		return ms
	}
	return ms - r + Day
}

// merge sorts spans and joins adjacent or overlapping ones.
func merge(s []Span) []Span {
	if len(s) == 0 {
		return nil
	}
	s = append([]Span{}, s...)
	sort.Slice(s, func(i, j int) bool { return s[i].From < s[j].From })
	out := []Span{s[0]}
	for _, x := range s[1:] {
		last := &out[len(out)-1]
		if x.From <= last.To {
			last.To = max(last.To, x.To)
			continue
		}
		out = append(out, x)
	}
	return out
}

// MergeSpans sorts spans and joins adjacent or overlapping ones.
func MergeSpans(s []Span) []Span { return merge(s) }
