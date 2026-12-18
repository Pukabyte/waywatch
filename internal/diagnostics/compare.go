package diagnostics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/infra"
)

// A comparison runs the bounded endpoint test (endpoint.go) against every
// member of a group, one endpoint after another and never in parallel, so
// the tests do not compete for the same origin or for the Waywatch host's
// bandwidth. Each endpoint keeps its own byte, time, parallelism and
// bandwidth limits; only the configured test file is downloaded.
//
// Optionally, the latest results of remote probe checks linked to the same
// server are attached, one row per probe location. They describe the
// probe's network, not a viewer's.

// Comparison sources.
const (
	SourceManual    = "manual"
	SourceScheduled = "scheduled"
)

const comparisonNote = "Each endpoint was tested from the Waywatch host, one after another, with its own limits. The numbers describe the path from the Waywatch host to each endpoint at that moment. They are not what viewers experience: their networks, locations and paths differ."

const regionalNote = "Latest results of remote probe checks, run by monitoring agents at their locations. They measure the probe's network, not a viewer's, and were not taken at the same moment as the comparison."

// Point is one endpoint's numbers in a comparison. Nil means not measured.
type Point struct {
	OK             bool     `json:"ok"`
	DNSMS          *float64 `json:"dns_ms"`
	ConnectMS      *float64 `json:"connect_ms"`
	TLSMS          *float64 `json:"tls_ms"`
	TTFBMS         *float64 `json:"ttfb_ms"`
	RangeMS        *float64 `json:"range_ms"`
	RangeSupported *bool    `json:"range_supported"`
	SingleMbps     *float64 `json:"single_mbps"`
	ParallelMbps   *float64 `json:"parallel_mbps"`
	Capped         bool     `json:"capped"`
	Requests       int      `json:"requests"`
	FailedRequests int      `json:"failed_requests"`
	ErrorRate      *float64 `json:"error_rate"` // failed / requests, 0-1
	CacheFirst     string   `json:"cache_first"`
	CacheSecond    string   `json:"cache_second"`
	Error          string   `json:"error,omitempty"`
}

// ComparisonEndpoint is one tested endpoint.
type ComparisonEndpoint struct {
	EndpointID   int64    `json:"endpoint_id"`
	Label        string   `json:"label"`
	Kind         string   `json:"kind"`
	URL          string   `json:"url"`
	TestPath     string   `json:"test_path"`
	Point        Point    `json:"point"`
	CDN          *CDNInfo `json:"cdn"`
	CacheVerdict string   `json:"cache_verdict"`
	Result       *Result  `json:"result"`
}

// RegionalRow is the latest result of one probe check at one agent.
type RegionalRow struct {
	CheckID        int64    `json:"check_id"`
	CheckName      string   `json:"check_name"`
	Kind           string   `json:"kind"`
	Target         string   `json:"target"`
	Location       string   `json:"location"`
	AgentID        int64    `json:"agent_id"`
	AgentName      string   `json:"agent_name"`
	Status         string   `json:"status"` // ok, down, unknown (no fresh result)
	TS             *int64   `json:"ts"`
	LatencyMS      *float64 `json:"latency_ms"`
	TTFBMS         *float64 `json:"ttfb_ms"`
	ThroughputMbps *float64 `json:"throughput_mbps"`
	StatusCode     int      `json:"status_code,omitempty"`
	Error          string   `json:"error,omitempty"`
}

// Comparison is one stored comparison run.
type Comparison struct {
	ID           int64                `json:"id"`
	GroupID      int64                `json:"group_id"`
	GroupName    string               `json:"group_name"`
	ServerID     int64                `json:"server_id"`
	TS           int64                `json:"ts"`
	Source       string               `json:"source"`
	DurationMS   int64                `json:"duration_ms"`
	ObservedFrom string               `json:"observed_from"`
	Note         string               `json:"note"`
	Sequential   bool                 `json:"sequential"`
	BytesTotal   int64                `json:"bytes_total"`
	Endpoints    []ComparisonEndpoint `json:"endpoints"`
	Findings     []Finding            `json:"findings"`
	Regional     []RegionalRow        `json:"regional"`
	RegionalNote string               `json:"regional_note,omitempty"`
	// RegionalHidden is set by the API when the caller may not see probe
	// results (infrastructure.manage) and Regional was removed.
	RegionalHidden bool `json:"regional_hidden,omitempty"`
}

// ProbeSource gives access to remote probe checks (infra.Service).
type ProbeSource interface {
	GetCheck(ctx context.Context, id int64) (infra.ProbeCheck, error)
	CheckStatuses(ctx context.Context, checks []infra.ProbeCheck) (map[int64]infra.CheckStatus, error)
}

// UseProbes connects remote probe results. Call it before Start.
func (s *Service) UseProbes(p ProbeSource) { s.probes = p }

func fp(v float64) *float64 { return &v }

// pointOf converts a run result. Values that were not measured stay nil.
func pointFrom(res *Result) Point {
	p := Point{OK: res.OK, Requests: res.Requests, FailedRequests: res.FailedRequests}
	// In a comparison the test file is the point of the test: an endpoint
	// that answers the first request but fails the test file has failed.
	if res.Range != nil && (res.Range.Error != "" || res.Range.Status >= 400) {
		p.OK = false
	}
	if res.DNS != nil && res.DNS.MS != nil && res.DNS.Error == "" {
		p.DNSMS = fp(*res.DNS.MS)
	}
	if res.Connect != nil && res.Connect.Address != "" {
		p.ConnectMS = fp(res.Connect.MS)
	}
	if res.TLS != nil && res.TLS.Verified {
		p.TLSMS = fp(res.TLS.MS)
	}
	if res.HTTP != nil && res.HTTP.Error == "" && res.HTTP.Status > 0 {
		p.TTFBMS = fp(res.HTTP.TTFBMS)
	}
	if res.Range != nil && res.Range.Error == "" && res.Range.Status > 0 && res.Range.Status < 400 {
		p.RangeMS = fp(res.Range.TTFBMS)
		sup := res.Range.Supported
		p.RangeSupported = &sup
	}
	if tp := res.Throughput; tp != nil {
		if t := tp.Single; t != nil && t.StoppedBy != "error" && t.Bytes > 0 {
			p.SingleMbps = fp(t.Mbps)
			p.Capped = p.Capped || t.CappedByLimit
		}
		if t := tp.Parallel; t != nil && t.StoppedBy != "error" && t.Bytes > 0 {
			p.ParallelMbps = fp(t.Mbps)
			p.Capped = p.Capped || t.CappedByLimit
		}
	}
	if res.Requests > 0 {
		p.ErrorRate = fp(float64(res.FailedRequests) / float64(res.Requests))
	}
	if res.Cache != nil {
		if res.Cache.First != nil {
			p.CacheFirst = res.Cache.First.CacheClass
		}
		if res.Cache.Second != nil {
			p.CacheSecond = res.Cache.Second.CacheClass
		}
	}
	if len(res.Errors) > 0 {
		p.Error = truncateStr(res.Errors[0], 300)
	}
	return p
}

// lockGroup reserves a group, its endpoints and one test slot.
func (s *Service) lockGroup(g *Group, source string) (func(), error) {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	if s.groupRunning[g.ID] {
		return nil, ErrBusy
	}
	if source == SourceManual {
		if last, ok := s.lastCompare[g.ID]; ok && s.now().Sub(last) < s.opts.CompareCooldown {
			return nil, ErrTooSoon
		}
	}
	for _, id := range g.EndpointIDs {
		if s.running[id] {
			return nil, ErrBusy
		}
	}
	select {
	case s.runSem <- struct{}{}:
	default:
		return nil, ErrBusy
	}
	s.groupRunning[g.ID] = true
	s.lastCompare[g.ID] = s.now()
	for _, id := range g.EndpointIDs {
		s.running[id] = true
		s.lastRun[id] = s.now()
	}
	return func() {
		<-s.runSem
		s.runMu.Lock()
		delete(s.groupRunning, g.ID)
		for _, id := range g.EndpointIDs {
			delete(s.running, id)
		}
		s.runMu.Unlock()
	}, nil
}

// RunComparison tests every endpoint of a group, one after another, stores
// the comparison and publishes it.
func (s *Service) RunComparison(ctx context.Context, groupID int64, source string) (*Comparison, error) {
	g, err := s.Group(ctx, groupID)
	if err != nil {
		return nil, err
	}
	if len(g.EndpointIDs) == 0 {
		return nil, invalid("this group has no endpoints left; edit it to add some")
	}
	unlock, err := s.lockGroup(g, source)
	if err != nil {
		return nil, err
	}
	defer unlock()

	start := s.now()
	cmp := &Comparison{GroupID: g.ID, GroupName: g.Name, ServerID: g.ServerID, TS: start.UnixMilli(), Source: source,
		ObservedFrom: ObservedFrom, Note: comparisonNote, Sequential: true, Endpoints: []ComparisonEndpoint{}, Regional: []RegionalRow{}}
	var ca string
	_ = s.db.R.QueryRowContext(ctx, `SELECT ca_cert_pem FROM servers WHERE id=?`, g.ServerID).Scan(&ca)
	for _, id := range g.EndpointIDs {
		e, err := s.Endpoint(ctx, id)
		if err != nil {
			continue // deleted meanwhile
		}
		ce := ComparisonEndpoint{EndpointID: e.ID, Label: e.Label, Kind: e.Kind, URL: e.URL, TestPath: e.TestPath}
		if ctx.Err() != nil {
			ce.Result = &Result{StartedAt: s.now().UnixMilli(), ObservedFrom: ObservedFrom, Note: resultNote, Limits: e.Limits, Errors: []string{"not tested: the comparison was cancelled"}}
		} else {
			ce.Result = s.runner.Run(ctx, Target{URL: e.URL, TestPath: e.TestPath, AllowPrivate: e.AllowPrivate, ExtraCAPEM: ca, Limits: e.Limits})
		}
		ce.Point = pointFrom(ce.Result)
		if ce.Result.HTTP != nil {
			ce.CDN = ce.Result.HTTP.CDN
		}
		ce.CacheVerdict = VerdictNoHeaders
		if ce.Result.Cache != nil {
			ce.CacheVerdict = ce.Result.Cache.Verdict
		} else if ce.Result.Range == nil {
			ce.CacheVerdict = "" // no test file: no repeat request
		}
		cmp.BytesTotal += ce.Result.BytesTotal
		cmp.Endpoints = append(cmp.Endpoints, ce)
	}
	if len(g.ProbeCheckIDs) > 0 {
		cmp.Regional = s.regional(ctx, g)
		cmp.RegionalNote = regionalNote
	}
	cmp.Findings = CompareFindings(cmp.Endpoints)
	cmp.DurationMS = time.Since(start).Milliseconds()

	// Store with a fresh context so a client that disconnects mid-run still
	// leaves a record of it.
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.storeComparison(sctx, cmp); err != nil {
		return nil, err
	}
	s.publishComparison(sctx, g, cmp)
	return cmp, nil
}

func nullF(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func (s *Service) storeComparison(ctx context.Context, cmp *Comparison) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO diag_comparisons(group_id,ts,source,duration_ms,result) VALUES(?,?,?,?,'{}')`,
			cmp.GroupID, cmp.TS, cmp.Source, cmp.DurationMS)
		if err != nil {
			return err
		}
		cmp.ID, _ = res.LastInsertId()
		body, err := json.Marshal(cmp)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE diag_comparisons SET result=? WHERE id=?`, string(body), cmp.ID); err != nil {
			return err
		}
		for _, e := range cmp.Endpoints {
			p := e.Point
			if _, err := tx.ExecContext(ctx, `INSERT INTO diag_comparison_points(comparison_id,endpoint_id,ts,ok,dns_ms,connect_ms,tls_ms,ttfb_ms,range_ms,single_mbps,parallel_mbps,capped,requests,failed_requests,cache_first,cache_second)
				SELECT ?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,? WHERE EXISTS (SELECT 1 FROM diag_endpoints WHERE id=?)`,
				cmp.ID, e.EndpointID, e.Result.StartedAt, p.OK, nullF(p.DNSMS), nullF(p.ConnectMS), nullF(p.TLSMS), nullF(p.TTFBMS), nullF(p.RangeMS),
				nullF(p.SingleMbps), nullF(p.ParallelMbps), p.Capped, p.Requests, p.FailedRequests, p.CacheFirst, p.CacheSecond, e.EndpointID); err != nil {
				return err
			}
		}
		// Keep the newest comparisons per group, whatever the retention period.
		_, err = tx.ExecContext(ctx, `DELETE FROM diag_comparisons WHERE group_id=? AND id NOT IN (SELECT id FROM diag_comparisons WHERE group_id=? ORDER BY ts DESC, id DESC LIMIT ?)`,
			cmp.GroupID, cmp.GroupID, s.opts.ComparisonsPerGroup)
		return err
	})
}

// regional collects the latest per-location results of the group's probe
// checks. Checks that no longer exist or moved to another server are
// skipped.
func (s *Service) regional(ctx context.Context, g *Group) []RegionalRow {
	out := []RegionalRow{}
	if s.probes == nil {
		return out
	}
	var checks []infra.ProbeCheck
	for _, id := range g.ProbeCheckIDs {
		c, err := s.probes.GetCheck(ctx, id)
		if err != nil || c.ServerID == nil || *c.ServerID != g.ServerID {
			continue
		}
		checks = append(checks, c)
	}
	if len(checks) == 0 {
		return out
	}
	st, err := s.probes.CheckStatuses(ctx, checks)
	if err != nil {
		s.log.Warn("comparison: probe statuses", "group_id", g.ID, "err", err)
		return out
	}
	for _, c := range checks {
		for _, reg := range st[c.ID].Regions {
			for _, a := range reg.Agents {
				row := RegionalRow{CheckID: c.ID, CheckName: c.Name, Kind: c.Kind, Target: c.Target, Location: reg.Location,
					AgentID: a.AgentID, AgentName: a.AgentName, Status: a.Status, TS: a.TS, LatencyMS: a.LatencyMS, Error: truncateStr(a.Error, 300)}
				if d := a.Detail; d != nil {
					row.TTFBMS, row.StatusCode = d.TTFBMS, d.StatusCode
					if d.ThroughputBPS != nil {
						row.ThroughputMbps = fp(*d.ThroughputBPS / 1e6)
					}
				}
				if len(out) < 200 {
					out = append(out, row)
				}
			}
		}
	}
	return out
}

// ---------------------------------------------------------------- reading

// GetComparison returns one stored comparison.
func (s *Service) GetComparison(ctx context.Context, id int64) (*Comparison, error) {
	var body string
	err := s.db.R.QueryRowContext(ctx, `SELECT result FROM diag_comparisons WHERE id=?`, id).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var c Comparison
	if err := json.Unmarshal([]byte(body), &c); err != nil {
		return nil, err
	}
	c.ID = id
	return &c, nil
}

// ComparisonListItem is a stored comparison with its headline numbers.
type ComparisonListItem struct {
	ComparisonRef
	Points []ListPoint `json:"points"`
}

// ListPoint is one endpoint's headline numbers in a list.
type ListPoint struct {
	EndpointID int64    `json:"endpoint_id"`
	OK         bool     `json:"ok"`
	TTFBMS     *float64 `json:"ttfb_ms"`
	SingleMbps *float64 `json:"single_mbps"`
}

// Comparisons lists a group's stored comparisons, newest first.
func (s *Service) Comparisons(ctx context.Context, groupID int64, limit int, before int64) ([]ComparisonListItem, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	q := `SELECT id, ts, source, duration_ms FROM diag_comparisons WHERE group_id=?`
	args := []any{groupID}
	if before > 0 {
		q += ` AND id<?`
		args = append(args, before)
	}
	rows, err := s.db.R.QueryContext(ctx, q+` ORDER BY ts DESC, id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	out := []ComparisonListItem{}
	for rows.Next() {
		var it ComparisonListItem
		if err := rows.Scan(&it.ID, &it.TS, &it.Source, &it.DurationMS); err != nil {
			rows.Close()
			return nil, err
		}
		it.Points = []ListPoint{}
		out = append(out, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		prow, err := s.db.R.QueryContext(ctx, `SELECT endpoint_id, ok, ttfb_ms, single_mbps FROM diag_comparison_points WHERE comparison_id=? ORDER BY endpoint_id`, out[i].ID)
		if err != nil {
			return nil, err
		}
		for prow.Next() {
			var p ListPoint
			var ttfb, single sql.NullFloat64
			if err := prow.Scan(&p.EndpointID, &p.OK, &ttfb, &single); err != nil {
				prow.Close()
				return nil, err
			}
			p.TTFBMS, p.SingleMbps = nullable(ttfb), nullable(single)
			out[i].Points = append(out[i].Points, p)
		}
		prow.Close()
	}
	return out, nil
}

func nullable(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	return &v.Float64
}

// TrendPoint is one endpoint's numbers at one comparison.
type TrendPoint struct {
	TS           int64    `json:"ts"`
	ComparisonID int64    `json:"comparison_id"`
	OK           bool     `json:"ok"`
	DNSMS        *float64 `json:"dns_ms"`
	ConnectMS    *float64 `json:"connect_ms"`
	TLSMS        *float64 `json:"tls_ms"`
	TTFBMS       *float64 `json:"ttfb_ms"`
	RangeMS      *float64 `json:"range_ms"`
	SingleMbps   *float64 `json:"single_mbps"`
	ParallelMbps *float64 `json:"parallel_mbps"`
	Capped       bool     `json:"capped"`
	ErrorRate    *float64 `json:"error_rate"`
	CacheSecond  string   `json:"cache_second"`
}

// TrendSeries is one endpoint's history.
type TrendSeries struct {
	EndpointID int64        `json:"endpoint_id"`
	Label      string       `json:"label"`
	Kind       string       `json:"kind"`
	Points     []TrendPoint `json:"points"`
	Truncated  bool         `json:"truncated"`
}

const maxTrendPoints = 2000

// Trend returns the history of each current member of a group within
// [from, to), oldest first.
func (s *Service) Trend(ctx context.Context, groupID, from, to int64) ([]TrendSeries, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT e.id, e.label, e.kind FROM diag_endpoint_group_members m JOIN diag_endpoints e ON e.id=m.endpoint_id
		WHERE m.group_id=? ORDER BY m.position`, groupID)
	if err != nil {
		return nil, err
	}
	out := []TrendSeries{}
	for rows.Next() {
		var t TrendSeries
		if err := rows.Scan(&t.EndpointID, &t.Label, &t.Kind); err != nil {
			rows.Close()
			return nil, err
		}
		t.Points = []TrendPoint{}
		out = append(out, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		// Newest first so truncation keeps the most recent points.
		prow, err := s.db.R.QueryContext(ctx, `SELECT p.ts, p.comparison_id, p.ok, p.dns_ms, p.connect_ms, p.tls_ms, p.ttfb_ms, p.range_ms, p.single_mbps, p.parallel_mbps,
			p.capped, p.requests, p.failed_requests, p.cache_second FROM diag_comparison_points p JOIN diag_comparisons c ON c.id=p.comparison_id
			WHERE p.endpoint_id=? AND c.group_id=? AND p.ts>=? AND p.ts<? ORDER BY p.ts DESC LIMIT ?`, out[i].EndpointID, groupID, from, to, maxTrendPoints+1)
		if err != nil {
			return nil, err
		}
		var pts []TrendPoint
		for prow.Next() {
			var p TrendPoint
			var dns, conn, tlsv, ttfb, rng, single, par sql.NullFloat64
			var reqs, failed int
			if err := prow.Scan(&p.TS, &p.ComparisonID, &p.OK, &dns, &conn, &tlsv, &ttfb, &rng, &single, &par, &p.Capped, &reqs, &failed, &p.CacheSecond); err != nil {
				prow.Close()
				return nil, err
			}
			p.DNSMS, p.ConnectMS, p.TLSMS, p.TTFBMS, p.RangeMS = nullable(dns), nullable(conn), nullable(tlsv), nullable(ttfb), nullable(rng)
			p.SingleMbps, p.ParallelMbps = nullable(single), nullable(par)
			if reqs > 0 {
				p.ErrorRate = fp(float64(failed) / float64(reqs))
			}
			pts = append(pts, p)
		}
		prow.Close()
		if len(pts) > maxTrendPoints {
			pts, out[i].Truncated = pts[:maxTrendPoints], true
		}
		for j := len(pts) - 1; j >= 0; j-- {
			out[i].Points = append(out[i].Points, pts[j])
		}
	}
	return out, nil
}

// ---------------------------------------------------------------- events

// recentRuns loads a group's newest runs (newest first) for its current
// members, in member order.
func (s *Service) recentRuns(ctx context.Context, groupID int64) ([]Run, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT id, ts FROM diag_comparisons WHERE group_id=? ORDER BY ts DESC, id DESC LIMIT ?`, groupID, MaxEventRuns)
	if err != nil {
		return nil, err
	}
	var runs []Run
	for rows.Next() {
		var r Run
		if err := rows.Scan(&r.ComparisonID, &r.TS); err != nil {
			rows.Close()
			return nil, err
		}
		r.Points = []RunPoint{}
		runs = append(runs, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range runs {
		prow, err := s.db.R.QueryContext(ctx, `SELECT p.endpoint_id, e.label, e.kind, p.ok, p.ttfb_ms, p.single_mbps, p.capped
			FROM diag_comparison_points p JOIN diag_endpoints e ON e.id=p.endpoint_id
			JOIN diag_endpoint_group_members m ON m.group_id=? AND m.endpoint_id=p.endpoint_id
			WHERE p.comparison_id=? ORDER BY m.position`, groupID, runs[i].ComparisonID)
		if err != nil {
			return nil, err
		}
		for prow.Next() {
			var p RunPoint
			var ttfb, single sql.NullFloat64
			if err := prow.Scan(&p.EndpointID, &p.Label, &p.Kind, &p.OK, &ttfb, &single, &p.Capped); err != nil {
				prow.Close()
				return nil, err
			}
			p.TTFBMS, p.SingleMbps = nullable(ttfb), nullable(single)
			runs[i].Points = append(runs[i].Points, p)
		}
		prow.Close()
	}
	return runs, nil
}

func staleAfter(scheduleMinutes int) int64 {
	if scheduleMinutes > 0 {
		return int64(3*scheduleMinutes) * 60_000
	}
	return 24 * 3600_000
}

func (s *Service) comparisonEvent(ctx context.Context, g *Group, id, ts int64, source string) (*ComparisonEvent, error) {
	runs, err := s.recentRuns(ctx, g.ID)
	if err != nil {
		return nil, err
	}
	if runs == nil {
		runs = []Run{}
	}
	return &ComparisonEvent{GroupID: g.ID, GroupName: g.Name, ServerID: g.ServerID, ComparisonID: id, TS: ts, Source: source,
		StaleAfterMS: staleAfter(g.ScheduleMinutes), Runs: runs}, nil
}

func (s *Service) publishComparison(ctx context.Context, g *Group, cmp *Comparison) {
	if s.hub == nil {
		return
	}
	ev, err := s.comparisonEvent(ctx, g, cmp.ID, cmp.TS, cmp.Source)
	if err != nil {
		s.log.Warn("comparison event", "group_id", g.ID, "err", err)
		return
	}
	// The newest run carries the error text the points table does not keep.
	if len(ev.Runs) > 0 && ev.Runs[0].ComparisonID == cmp.ID {
		for i := range ev.Runs[0].Points {
			for _, e := range cmp.Endpoints {
				if e.EndpointID == ev.Runs[0].Points[i].EndpointID {
					ev.Runs[0].Points[i].Error = e.Point.Error
				}
			}
		}
	}
	s.hub.Publish(events.Event{Topic: events.TopicCDNComparison, ServerID: g.ServerID, At: time.UnixMilli(cmp.TS).UTC(), Data: *ev})
}

// RecentComparisons returns the latest comparison event of every group
// compared within the last two days. The rules engine uses it to fill its
// cache at start and to resynchronize, since hub subscribers may drop
// events.
func (s *Service) RecentComparisons(ctx context.Context) ([]ComparisonEvent, error) {
	groups, err := s.Groups(ctx, 0, nil)
	if err != nil {
		return nil, err
	}
	cutoff := s.now().Add(-48 * time.Hour).UnixMilli()
	out := []ComparisonEvent{}
	for _, g := range groups {
		if g.LastComparison == nil || g.LastComparison.TS < cutoff {
			continue
		}
		ev, err := s.comparisonEvent(ctx, g, g.LastComparison.ID, g.LastComparison.TS, g.LastComparison.Source)
		if err != nil {
			return nil, err
		}
		out = append(out, *ev)
	}
	return out, nil
}

// ---------------------------------------------------------------- schedule

func minutesDur(m int) time.Duration { return time.Duration(m) * time.Minute }

// runScheduled runs at most one due comparison. Groups are run one at a
// time; a group that is busy is tried again five minutes later.
func (s *Service) runScheduled(ctx context.Context) {
	now := s.now()
	var id int64
	var minutes int
	err := s.db.R.QueryRowContext(ctx, `SELECT id, schedule_minutes FROM diag_endpoint_groups WHERE schedule_minutes>0 AND (next_run_at IS NULL OR next_run_at<=?)
		ORDER BY COALESCE(next_run_at,0), id LIMIT 1`, now.UnixMilli()).Scan(&id, &minutes)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) && ctx.Err() == nil {
			s.log.Warn("scheduled comparison", "err", err)
		}
		return
	}
	// Move the next run first, so a failing run cannot repeat every tick.
	if _, err := s.db.W.ExecContext(ctx, `UPDATE diag_endpoint_groups SET next_run_at=? WHERE id=?`, now.Add(minutesDur(minutes)).UnixMilli(), id); err != nil {
		return
	}
	_, err = s.RunComparison(ctx, id, SourceScheduled)
	switch {
	case errors.Is(err, ErrBusy):
		_, _ = s.db.W.ExecContext(context.WithoutCancel(ctx), `UPDATE diag_endpoint_groups SET next_run_at=? WHERE id=?`, now.Add(5*time.Minute).UnixMilli(), id)
	case err != nil && ctx.Err() == nil:
		s.log.Warn("scheduled comparison", "group_id", id, "err", err)
	}
}

// ---------------------------------------------------------------- findings

func originEndpoint(list []ComparisonEndpoint) *ComparisonEndpoint {
	for i := range list {
		if list[i].Kind == "origin" {
			return &list[i]
		}
	}
	return nil
}

func ev(label, value string) Evidence {
	return Evidence{Label: label, Value: value, Source: "endpoint_comparison"}
}

// Single-run thresholds for the comparison findings.
const (
	slowerShare   = 0.75 // throughput below 75 % of the origin's
	ttfbFactor    = 1.5  // first byte 50 % later than the origin's ...
	ttfbMinDiffMS = 50   // ... and at least 50 ms later
)

const singleRunCaveat = "One run from one location. Network conditions change from minute to minute; repeat the comparison or schedule it before drawing conclusions."

// CompareFindings derives findings from one comparison. They describe what
// the Waywatch host observed in this run; none of them blames a CDN for
// what viewers experience.
func CompareFindings(list []ComparisonEndpoint) []Finding {
	out := []Finding{}
	origin := originEndpoint(list)
	anyOK := false
	for _, e := range list {
		anyOK = anyOK || e.Point.OK
	}
	for _, e := range list {
		p := e.Point
		if !p.OK && anyOK {
			out = append(out, Finding{Code: "endpoint_failed", Category: "endpoint_comparison", Title: e.Label + ": test failed",
				Severity: SevProblem, Confidence: Confirmed,
				Summary:  fmt.Sprintf("The test of %s failed while at least one other endpoint of the group succeeded in the same comparison.", e.Label),
				Evidence: []Evidence{ev("Error", nonEmpty(p.Error, "unknown error"))}})
		}
		if p.FailedRequests > 0 && p.OK {
			out = append(out, Finding{Code: "http_errors", Category: "endpoint_comparison", Title: e.Label + ": failed requests",
				Severity: SevWarning, Confidence: Confirmed,
				Summary:  fmt.Sprintf("%d of %d requests to %s failed (transport error or HTTP 4xx/5xx).", p.FailedRequests, p.Requests, e.Label),
				Evidence: []Evidence{ev("Failed requests", fmt.Sprintf("%d of %d", p.FailedRequests, p.Requests))}})
		}
		if p.RangeSupported != nil && !*p.RangeSupported {
			out = append(out, Finding{Code: "range_unsupported", Category: "endpoint_comparison", Title: e.Label + ": no range support",
				Severity: SevWarning, Confidence: Confirmed,
				Summary:  fmt.Sprintf("%s did not answer a Range request for the test file with 206 Partial Content. Players need range requests to seek.", e.Label),
				Evidence: []Evidence{ev("Status", fmt.Sprint(e.Result.Range.Status))}})
		}
		if p.Capped {
			out = append(out, Finding{Code: "bandwidth_capped", Category: "endpoint_comparison", Title: e.Label + ": reached the bandwidth limit",
				Severity: SevInfo, Confidence: Confirmed,
				Summary: fmt.Sprintf("A transfer from %s ran at the configured bandwidth limit (%d Mbit/s), so its real throughput may be higher and throughput comparisons with it are limited.", e.Label, e.Result.Limits.MaxMbps)})
		}
		if p.OK && (e.Kind == "cdn" || e.Kind == "proxy" || e.CDN != nil) {
			switch e.CacheVerdict {
			case VerdictCachedOnRepeat, VerdictCached:
				out = append(out, Finding{Code: "cache_hit", Category: "endpoint_comparison", Title: e.Label + ": repeat served from cache",
					Severity: SevInfo, Confidence: Confirmed,
					Summary:  fmt.Sprintf("The cache headers of %s report that the repeated request for the test file was served from a cache.", e.Label),
					Evidence: cacheEvidence(e)})
			case VerdictNotCached:
				out = append(out, Finding{Code: "cache_not_used", Category: "endpoint_comparison", Title: e.Label + ": test file not served from cache",
					Severity: SevInfo, Confidence: Confirmed,
					Summary:  fmt.Sprintf("The cache headers of %s report a miss or a bypass for both requests. Every request went past the cache, as far as the headers say.", e.Label),
					Caveat:   "Caches often do not store large files, ranged responses or files on their first requests; check the cache rules for the test file.",
					Evidence: cacheEvidence(e)})
			case VerdictNoHeaders:
				if e.Kind == "cdn" {
					out = append(out, Finding{Code: "no_cache_headers", Category: "endpoint_comparison", Title: e.Label + ": no cache headers",
						Severity: SevInfo, Confidence: Confirmed,
						Summary: fmt.Sprintf("%s sent none of the documented cache status headers, and no Age header, so Waywatch cannot tell whether a cache served the test file.", e.Label)})
				}
			}
		}
		if origin == nil || e.EndpointID == origin.EndpointID || e.Kind != "cdn" || !p.OK || !origin.Point.OK {
			continue
		}
		o := origin.Point
		if p.SingleMbps != nil && o.SingleMbps != nil && !p.Capped && *p.SingleMbps < *o.SingleMbps*slowerShare {
			out = append(out, Finding{Code: "cdn_slower_than_origin", Category: "endpoint_comparison", Title: e.Label + ": slower than the origin in this run",
				Severity: SevWarning, Confidence: Suspected,
				Summary: fmt.Sprintf("From the Waywatch host, %s delivered %.1f Mbit/s on one connection, the origin %s %.1f Mbit/s, measured minutes apart.",
					e.Label, *p.SingleMbps, origin.Label, *o.SingleMbps),
				Caveat:   singleRunCaveat,
				Evidence: []Evidence{ev(e.Label, fmt.Sprintf("%.1f Mbit/s", *p.SingleMbps)), ev(origin.Label, fmt.Sprintf("%.1f Mbit/s", *o.SingleMbps))}})
		}
		if p.TTFBMS != nil && o.TTFBMS != nil && *p.TTFBMS > *o.TTFBMS*ttfbFactor && *p.TTFBMS-*o.TTFBMS >= ttfbMinDiffMS {
			out = append(out, Finding{Code: "cdn_ttfb_higher_than_origin", Category: "endpoint_comparison", Title: e.Label + ": first byte later than the origin in this run",
				Severity: SevInfo, Confidence: Suspected,
				Summary: fmt.Sprintf("From the Waywatch host, the first byte from %s arrived after %.0f ms, from the origin %s after %.0f ms (including connection setup).",
					e.Label, *p.TTFBMS, origin.Label, *o.TTFBMS),
				Caveat:   singleRunCaveat,
				Evidence: []Evidence{ev(e.Label, fmt.Sprintf("%.0f ms", *p.TTFBMS)), ev(origin.Label, fmt.Sprintf("%.0f ms", *o.TTFBMS))}})
		}
	}
	return out
}

func cacheEvidence(e ComparisonEndpoint) []Evidence {
	out := []Evidence{}
	r := e.Result
	if r == nil || r.Cache == nil {
		return out
	}
	for i, p := range []*Probe{r.Cache.First, r.Cache.Second} {
		if p == nil {
			continue
		}
		name := "First request"
		if i == 1 {
			name = "Repeat request"
		}
		switch {
		case p.CacheHeader == "age":
			out = append(out, ev(name, "Age: "+p.Age))
		case p.CacheHeader != "":
			out = append(out, ev(name, p.CacheHeader+": "+p.CacheStatus))
		}
	}
	return out
}

func nonEmpty(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}
