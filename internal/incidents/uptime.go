package incidents

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"time"
)

const dayLayout = "2006-01-02"

// Availability accounting (also documented in docs/incidents.md):
//
//   - Each of Waywatch's polls (a server_checks row) stands for the time
//     until the next poll, up to MaxCheckGap. Longer gaps (Waywatch was not
//     running, or the server was disabled) count as "no data".
//   - Time covered by a successful poll is up; by a failed poll, down.
//   - Time inside a maintenance window for that server is counted apart and
//     excluded from the uptime percentage.
//   - Uptime % = up / (up + down). It is unknown when there is no data.
//
// This is reachability from the Waywatch host, not what viewers experience.

type check struct {
	ts int64
	ok bool
}

type interval struct{ from, to int64 }

// Span is availability over a time range.
type Span struct {
	UpMS          int64    `json:"up_ms"`
	DownMS        int64    `json:"down_ms"`
	MaintenanceMS int64    `json:"maintenance_ms"`
	NoDataMS      int64    `json:"no_data_ms"`
	Checks        int      `json:"checks"`
	Failed        int      `json:"failed"`
	UptimePct     *float64 `json:"uptime_pct"`
}

func (s *Span) finish(total int64) {
	s.NoDataMS = max(0, total-s.UpMS-s.DownMS-s.MaintenanceMS)
	if s.UpMS+s.DownMS > 0 {
		v := float64(s.UpMS) / float64(s.UpMS+s.DownMS) * 100
		s.UptimePct = &v
	} else {
		s.UptimePct = nil
	}
}

func (s *Span) add(o Span) {
	s.UpMS += o.UpMS
	s.DownMS += o.DownMS
	s.MaintenanceMS += o.MaintenanceMS
	s.Checks += o.Checks
	s.Failed += o.Failed
}

// overlap returns how much of [a, b) lies inside the (sorted, merged) set.
func overlap(a, b int64, set []interval) int64 {
	var n int64
	for _, iv := range set {
		if iv.to <= a {
			continue
		}
		if iv.from >= b {
			break
		}
		n += min(b, iv.to) - max(a, iv.from)
	}
	return n
}

// merge sorts and unions intervals.
func merge(in []interval) []interval {
	if len(in) == 0 {
		return nil
	}
	sort.Slice(in, func(i, j int) bool { return in[i].from < in[j].from })
	out := []interval{in[0]}
	for _, iv := range in[1:] {
		last := &out[len(out)-1]
		if iv.from <= last.to {
			last.to = max(last.to, iv.to)
			continue
		}
		out = append(out, iv)
	}
	return out
}

// computeSpan attributes [from, to) using checks sorted by ts. prev is the
// last check before from, if any. maint must be merged.
func computeSpan(prev *check, checks []check, from, to, maxGap int64, maint []interval) Span {
	var s Span
	all := checks
	if prev != nil {
		all = append([]check{*prev}, checks...)
	}
	for i, c := range all {
		if c.ts >= from && c.ts < to {
			s.Checks++
			if !c.ok {
				s.Failed++
			}
		}
		end := c.ts + maxGap
		if i+1 < len(all) && all[i+1].ts < end {
			end = all[i+1].ts
		}
		a, b := max(c.ts, from), min(end, to)
		if b <= a {
			continue
		}
		m := overlap(a, b, maint)
		s.MaintenanceMS += m
		if c.ok {
			s.UpMS += b - a - m
		} else {
			s.DownMS += b - a - m
		}
	}
	return s
}

// maintenanceFor returns the merged maintenance intervals of serverID
// within [from, to).
func (s *Service) maintenanceFor(ctx context.Context, serverID, from, to int64) ([]interval, error) {
	ws, err := s.Store.WindowsBetween(ctx, from, to, from)
	if err != nil {
		return nil, err
	}
	var out []interval
	for _, w := range ws {
		if w.AppliesTo(serverID) {
			out = append(out, interval{max(w.StartsAt, from), min(w.EndsAt, to)})
		}
	}
	return merge(out), nil
}

// rangeSpan computes availability for [from, to) from raw checks.
func (s *Service) rangeSpan(ctx context.Context, serverID, from, to int64) (Span, error) {
	maxGap := s.opts.MaxCheckGap.Milliseconds()
	var prev *check
	var p check
	err := s.db.R.QueryRowContext(ctx, `SELECT ts, ok FROM server_checks WHERE server_id=? AND ts<? AND ts>=? ORDER BY ts DESC LIMIT 1`,
		serverID, from, from-maxGap).Scan(&p.ts, &p.ok)
	switch {
	case err == nil:
		prev = &p
	case !errors.Is(err, sql.ErrNoRows):
		return Span{}, err
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT ts, ok FROM server_checks WHERE server_id=? AND ts>=? AND ts<? ORDER BY ts`, serverID, from, to)
	if err != nil {
		return Span{}, err
	}
	var checks []check
	for rows.Next() {
		var c check
		if err := rows.Scan(&c.ts, &c.ok); err != nil {
			rows.Close()
			return Span{}, err
		}
		checks = append(checks, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Span{}, err
	}
	maint, err := s.maintenanceFor(ctx, serverID, from, to)
	if err != nil {
		return Span{}, err
	}
	sp := computeSpan(prev, checks, from, to, maxGap, maint)
	// Count maintenance time that had no polls too, so it is never shown as
	// missing data.
	var total int64
	for _, iv := range maint {
		total += iv.to - iv.from
	}
	sp.MaintenanceMS = max(sp.MaintenanceMS, total)
	sp.finish(to - from)
	return sp, nil
}

func dayBounds(day time.Time) (int64, int64) {
	d := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
	return d.UnixMilli(), d.AddDate(0, 0, 1).UnixMilli()
}

// rollupDay recomputes one UTC day for one server. Today is computed up to
// now.
func (s *Service) rollupDay(ctx context.Context, serverID int64, day time.Time, now time.Time) error {
	from, to := dayBounds(day)
	if from > now.UnixMilli() {
		return nil
	}
	to = min(to, now.UnixMilli())
	sp, err := s.rangeSpan(ctx, serverID, from, to)
	if err != nil {
		return err
	}
	if sp.Checks == 0 && sp.UpMS == 0 && sp.DownMS == 0 && sp.MaintenanceMS == 0 {
		_, err := s.db.W.ExecContext(ctx, `DELETE FROM uptime_daily WHERE server_id=? AND day=?`, serverID, day.UTC().Format(dayLayout))
		return err
	}
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO uptime_daily(server_id,day,up_ms,down_ms,maintenance_ms,checks,failed,updated_at) VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(server_id,day) DO UPDATE SET up_ms=excluded.up_ms, down_ms=excluded.down_ms, maintenance_ms=excluded.maintenance_ms,
		checks=excluded.checks, failed=excluded.failed, updated_at=excluded.updated_at`,
		serverID, day.UTC().Format(dayLayout), sp.UpMS, sp.DownMS, sp.MaintenanceMS, sp.Checks, sp.Failed, now.UnixMilli())
	return err
}

// Day is one daily uptime bar.
type Day struct {
	Day           string   `json:"day"`
	UptimePct     *float64 `json:"uptime_pct"`
	UpMS          int64    `json:"up_ms"`
	DownMS        int64    `json:"down_ms"`
	MaintenanceMS int64    `json:"maintenance_ms"`
	Checks        int      `json:"checks"`
}

// Uptime is a server's availability summary.
type Uptime struct {
	ServerID int64           `json:"server_id"`
	Windows  map[string]Span `json:"windows"` // 24h, 7d, 30d, 90d
	Days     []Day           `json:"days"`    // oldest first, one per UTC day
}

// UptimeWindows are the reported windows.
var UptimeWindows = []struct {
	Key  string
	Days int
}{{"24h", 1}, {"7d", 7}, {"30d", 30}, {"90d", 90}}

// ServerUptime returns 24h availability from raw checks and 7/30/90-day
// availability and daily bars from the rollups (UTC days, today included).
func (s *Service) ServerUptime(ctx context.Context, serverID int64, days int) (*Uptime, error) {
	now := s.now()
	if days <= 0 || days > 90 {
		days = 90
	}
	u := &Uptime{ServerID: serverID, Windows: map[string]Span{}}
	nowMS := now.UnixMilli()
	sp, err := s.rangeSpan(ctx, serverID, nowMS-24*time.Hour.Milliseconds(), nowMS)
	if err != nil {
		return nil, err
	}
	u.Windows["24h"] = sp

	today := now.UTC()
	first := today.AddDate(0, 0, -89).Format(dayLayout)
	rows, err := s.db.R.QueryContext(ctx, `SELECT day, up_ms, down_ms, maintenance_ms, checks, failed FROM uptime_daily WHERE server_id=? AND day>=? ORDER BY day`, serverID, first)
	if err != nil {
		return nil, err
	}
	byDay := map[string]Span{}
	for rows.Next() {
		var d string
		var x Span
		if err := rows.Scan(&d, &x.UpMS, &x.DownMS, &x.MaintenanceMS, &x.Checks, &x.Failed); err != nil {
			rows.Close()
			return nil, err
		}
		byDay[d] = x
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, w := range UptimeWindows[1:] {
		var agg Span
		var total int64
		for i := 0; i < w.Days; i++ {
			d := today.AddDate(0, 0, -i)
			from, to := dayBounds(d)
			total += min(to, nowMS) - from
			agg.add(byDay[d.Format(dayLayout)])
		}
		agg.finish(total)
		u.Windows[w.Key] = agg
	}
	u.Days = make([]Day, 0, days)
	for i := days - 1; i >= 0; i-- {
		d := today.AddDate(0, 0, -i).Format(dayLayout)
		x := byDay[d]
		day := Day{Day: d, UpMS: x.UpMS, DownMS: x.DownMS, MaintenanceMS: x.MaintenanceMS, Checks: x.Checks}
		if x.UpMS+x.DownMS > 0 {
			v := float64(x.UpMS) / float64(x.UpMS+x.DownMS) * 100
			day.UptimePct = &v
		}
		u.Days = append(u.Days, day)
	}
	return u, nil
}

// rollupAll brings every server's daily rollups up to date. On the first
// run it fills days that have checks but no rollup (at most 90 days back);
// afterwards it refreshes today, yesterday and any days marked dirty.
func (s *Service) rollupAll(ctx context.Context, first bool) {
	now := s.now()
	list, err := s.servers.List(ctx)
	if err != nil {
		return
	}
	s.mu.Lock()
	dirty := s.dirtyDays
	s.dirtyDays = map[int64]map[string]bool{}
	s.mu.Unlock()
	for _, sv := range list {
		if ctx.Err() != nil {
			return
		}
		days := map[string]bool{}
		today := now.UTC()
		days[today.Format(dayLayout)] = true
		days[today.AddDate(0, 0, -1).Format(dayLayout)] = true
		for d := range dirty[sv.ID] {
			days[d] = true
		}
		for d := range dirty[0] {
			days[d] = true
		}
		if first {
			s.missingDays(ctx, sv.ID, today, days)
		}
		for d := range days {
			t, err := time.Parse(dayLayout, d)
			if err != nil || t.Before(today.AddDate(0, 0, -90)) {
				continue
			}
			if err := s.rollupDay(ctx, sv.ID, t, now); err != nil && ctx.Err() == nil {
				s.log.Warn("uptime rollup failed", "server_id", sv.ID, "day", d, "err", err)
			}
		}
	}
}

// missingDays adds days in the last 90 that have checks but no rollup.
func (s *Service) missingDays(ctx context.Context, serverID int64, today time.Time, into map[string]bool) {
	have := map[string]bool{}
	rows, err := s.db.R.QueryContext(ctx, `SELECT day FROM uptime_daily WHERE server_id=?`, serverID)
	if err != nil {
		return
	}
	for rows.Next() {
		var d string
		if rows.Scan(&d) == nil {
			have[d] = true
		}
	}
	rows.Close()
	start := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -89)
	for d := start; !d.After(today); d = d.AddDate(0, 0, 1) {
		key := d.Format(dayLayout)
		if have[key] {
			continue
		}
		from, to := dayBounds(d)
		var n int
		if err := s.db.R.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM server_checks WHERE server_id=? AND ts>=? AND ts<?)`, serverID, from, to).Scan(&n); err == nil && n > 0 {
			into[key] = true
		}
	}
}

// markDirty schedules recomputation of the days [from, to) touches for a
// server (0 = every server), e.g. after a maintenance window changes.
func (s *Service) markDirty(serverIDs []int64, from, to int64) {
	now := s.now()
	lo := max(from, now.AddDate(0, 0, -90).UnixMilli())
	hi := min(to, now.UnixMilli())
	if hi <= lo {
		return
	}
	if serverIDs == nil {
		serverIDs = []int64{0}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for d := time.UnixMilli(lo).UTC(); d.UnixMilli() < hi; d = d.AddDate(0, 0, 1) {
		key := d.Format(dayLayout)
		for _, id := range serverIDs {
			if s.dirtyDays[id] == nil {
				s.dirtyDays[id] = map[string]bool{}
			}
			s.dirtyDays[id][key] = true
		}
	}
	// Make sure the last day is included even when hi falls early in it.
	last := time.UnixMilli(hi - 1).UTC().Format(dayLayout)
	for _, id := range serverIDs {
		s.dirtyDays[id][last] = true
	}
}
