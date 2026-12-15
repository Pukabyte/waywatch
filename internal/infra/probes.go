package infra

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"iter"
	"slices"
	"sort"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
	"github.com/TaakoOfficial/waywatch/internal/events"
)

const eventsTopicAgentStatus = events.TopicAgentStatus

// Check and region statuses.
const (
	CheckOK       = "ok"
	CheckPartial  = "partial" // some locations fail, others succeed: regional problem
	CheckDown     = "down"    // every reporting location fails
	CheckUnknown  = "unknown" // no fresh results
	CheckDisabled = "disabled"
)

// ProbeCheck is a configured check.
type ProbeCheck struct {
	ID              int64                  `json:"id"`
	Name            string                 `json:"name"`
	Kind            string                 `json:"kind"`
	Target          string                 `json:"target"`
	ServerID        *int64                 `json:"server_id"`
	IntervalSeconds int                    `json:"interval_seconds"`
	TimeoutMS       int                    `json:"timeout_ms"`
	Config          agentproto.ProbeConfig `json:"config"`
	AgentIDs        []int64                `json:"agent_ids"` // null = every probe agent
	Enabled         bool                   `json:"enabled"`
	CreatedAt       int64                  `json:"created_at"`
	UpdatedAt       int64                  `json:"updated_at"`
}

// ProbeCheckInput is the create/replace body.
type ProbeCheckInput struct {
	Name            string                 `json:"name"`
	Kind            string                 `json:"kind"`
	Target          string                 `json:"target"`
	ServerID        *int64                 `json:"server_id"`
	IntervalSeconds int                    `json:"interval_seconds"`
	TimeoutMS       int                    `json:"timeout_ms"`
	Config          agentproto.ProbeConfig `json:"config"`
	AgentIDs        []int64                `json:"agent_ids"`
	Enabled         *bool                  `json:"enabled"`
}

// ProbeKindInfo documents a probe kind for the UI.
type ProbeKindInfo struct {
	Kind        string `json:"kind"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Target      string `json:"target"`
	Available   bool   `json:"available"`
	Reason      string `json:"reason,omitempty"`
	MinInterval int    `json:"min_interval_seconds,omitempty"`
}

// ProbeKindList describes every kind, including unsupported ones.
func ProbeKindList() []ProbeKindInfo {
	return []ProbeKindInfo{
		{agentproto.ProbeHTTP, "HTTP health", "Request a URL and check the status code (and optionally a text in the first 64 KiB). Measures time to first byte.", "URL", true, "", agentproto.ProbeMinInterval},
		{agentproto.ProbeDNS, "DNS", "Resolve a host name, optionally through a specific resolver, and check the answer.", "host name", true, "", agentproto.ProbeMinInterval},
		{agentproto.ProbeTCP, "TCP connect", "Open a TCP connection and measure the connect time.", "host:port", true, "", agentproto.ProbeMinInterval},
		{agentproto.ProbeLatency, "Latency", "Several sequential TCP connects; reports min/avg/max, jitter and failures. Uses TCP, not ICMP ping, so no privileges are needed.", "host:port", true, "", agentproto.ProbeMinInterval},
		{agentproto.ProbeTLS, "TLS certificate", "TLS handshake: chain verification, expiry and days remaining.", "host[:port]", true, "", agentproto.ProbeMinInterval},
		{agentproto.ProbeHTTPRange, "HTTP range", "Request the first bytes of a file with a Range header and check for 206 Partial Content; seeking in players depends on it.", "URL of a large file", true, "", agentproto.ProbeRangeMinInterval},
		{agentproto.ProbeThroughput, "Throughput", "Download from a URL with hard byte, time and bandwidth caps; one test at a time per agent.", "URL of a large file", true, "", agentproto.ProbeThroughputMinInterval},
		{"route", "Route diagnostics", "Hop-by-hop path tracing.", "", false,
			"Not implemented: tracing a route needs raw ICMP sockets (root or CAP_NET_RAW) on most systems. Use the latency check per location, or run mtr/tracert on the probe host.", 0},
	}
}

func validServerID(ctx context.Context, tx interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id *int64) error {
	if id == nil {
		return nil
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM servers WHERE id=?`, *id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return invalid("linked server does not exist")
	}
	return nil
}

func (s *Service) normalizeCheck(ctx context.Context, in ProbeCheckInput) (ProbeCheck, error) {
	name, err := validName(in.Name)
	if err != nil {
		return ProbeCheck{}, err
	}
	pc := agentproto.ProbeCheck{Kind: strings.TrimSpace(in.Kind), Target: in.Target, IntervalSeconds: in.IntervalSeconds, TimeoutMS: in.TimeoutMS, Config: in.Config}
	if err := agentproto.NormalizeCheck(&pc); err != nil {
		return ProbeCheck{}, invalid(err.Error())
	}
	if err := validServerID(ctx, s.db.R, in.ServerID); err != nil {
		return ProbeCheck{}, err
	}
	var ids []int64
	if in.AgentIDs != nil {
		if len(in.AgentIDs) > 200 {
			return ProbeCheck{}, invalid("too many agents")
		}
		ids = []int64{}
		for _, id := range in.AgentIDs {
			var roles string
			err := s.db.R.QueryRowContext(ctx, `SELECT roles FROM infra_agents WHERE id=?`, id).Scan(&roles)
			if errors.Is(err, sql.ErrNoRows) {
				return ProbeCheck{}, invalid("unknown agent in the agent list")
			}
			if err != nil {
				return ProbeCheck{}, err
			}
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			return ProbeCheck{}, invalid("choose at least one agent, or leave the list empty for every probe agent")
		}
		slices.Sort(ids)
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	return ProbeCheck{Name: name, Kind: pc.Kind, Target: pc.Target, ServerID: in.ServerID, IntervalSeconds: pc.IntervalSeconds,
		TimeoutMS: pc.TimeoutMS, Config: pc.Config, AgentIDs: ids, Enabled: enabled}, nil
}

func agentIDsJSON(ids []int64) any {
	if ids == nil {
		return nil
	}
	b, _ := json.Marshal(ids)
	return string(b)
}

// CreateCheck adds a probe check.
func (s *Service) CreateCheck(ctx context.Context, in ProbeCheckInput) (ProbeCheck, error) {
	c, err := s.normalizeCheck(ctx, in)
	if err != nil {
		return c, err
	}
	cfg, _ := json.Marshal(c.Config)
	now := s.nowMS()
	res, err := s.db.W.ExecContext(ctx, `INSERT INTO infra_probe_checks(name,kind,target,server_id,interval_seconds,timeout_ms,config,agent_ids,enabled,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`, c.Name, c.Kind, c.Target, c.ServerID, c.IntervalSeconds, c.TimeoutMS, string(cfg), agentIDsJSON(c.AgentIDs), c.Enabled, now, now)
	if err != nil {
		return c, err
	}
	id, _ := res.LastInsertId()
	s.bump()
	return s.GetCheck(ctx, id)
}

// UpdateCheck replaces a probe check's settings.
func (s *Service) UpdateCheck(ctx context.Context, id int64, in ProbeCheckInput) (ProbeCheck, error) {
	if _, err := s.GetCheck(ctx, id); err != nil {
		return ProbeCheck{}, err
	}
	c, err := s.normalizeCheck(ctx, in)
	if err != nil {
		return c, err
	}
	cfg, _ := json.Marshal(c.Config)
	if _, err := s.db.W.ExecContext(ctx, `UPDATE infra_probe_checks SET name=?,kind=?,target=?,server_id=?,interval_seconds=?,timeout_ms=?,config=?,agent_ids=?,enabled=?,updated_at=? WHERE id=?`,
		c.Name, c.Kind, c.Target, c.ServerID, c.IntervalSeconds, c.TimeoutMS, string(cfg), agentIDsJSON(c.AgentIDs), c.Enabled, s.nowMS(), id); err != nil {
		return c, err
	}
	s.bump()
	return s.GetCheck(ctx, id)
}

// DeleteCheck removes a check and its results.
func (s *Service) DeleteCheck(ctx context.Context, id int64) error {
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM infra_probe_checks WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.mu.Lock()
	delete(s.checkStatus, id)
	s.mu.Unlock()
	s.bump()
	return nil
}

const checkCols = `id,name,kind,target,server_id,interval_seconds,timeout_ms,config,agent_ids,enabled,created_at,updated_at`

func scanCheck(sc interface{ Scan(...any) error }) (ProbeCheck, error) {
	var (
		c        ProbeCheck
		server   sql.NullInt64
		cfg      string
		agentIDs sql.NullString
	)
	if err := sc.Scan(&c.ID, &c.Name, &c.Kind, &c.Target, &server, &c.IntervalSeconds, &c.TimeoutMS, &cfg, &agentIDs, &c.Enabled, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return c, err
	}
	c.ServerID = nullable(server)
	_ = json.Unmarshal([]byte(cfg), &c.Config)
	if agentIDs.Valid {
		c.AgentIDs = []int64{}
		_ = json.Unmarshal([]byte(agentIDs.String), &c.AgentIDs)
	}
	return c, nil
}

// GetCheck returns one check.
func (s *Service) GetCheck(ctx context.Context, id int64) (ProbeCheck, error) {
	c, err := scanCheck(s.db.R.QueryRowContext(ctx, `SELECT `+checkCols+` FROM infra_probe_checks WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// ListChecks returns every check ordered by name.
func (s *Service) ListChecks(ctx context.Context) ([]ProbeCheck, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+checkCols+` FROM infra_probe_checks ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProbeCheck{}
	for rows.Next() {
		c, err := scanCheck(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (c *ProbeCheck) assignedTo(agentID int64) bool {
	return c.AgentIDs == nil || slices.Contains(c.AgentIDs, agentID)
}

// Assignments returns the enabled checks this agent must run.
func (s *Service) Assignments(ctx context.Context, a *AgentIdentity) (agentproto.ProbeAssignments, error) {
	out := agentproto.ProbeAssignments{Revision: s.Revision(), Checks: []agentproto.ProbeCheck{}}
	if !a.HasRole(agentproto.RoleProbe) {
		return out, nil
	}
	checks, err := s.ListChecks(ctx)
	if err != nil {
		return out, err
	}
	for _, c := range checks {
		if c.Enabled && c.assignedTo(a.ID) {
			out.Checks = append(out.Checks, agentproto.ProbeCheck{ID: c.ID, Kind: c.Kind, Target: c.Target,
				IntervalSeconds: c.IntervalSeconds, TimeoutMS: c.TimeoutMS, Config: c.Config})
		}
	}
	return out, nil
}

// ProbeResultEvent is the payload of events.TopicProbeResult.
type ProbeResultEvent struct {
	CheckID   int64    `json:"check_id"`
	CheckName string   `json:"check_name"`
	Kind      string   `json:"kind"`
	Target    string   `json:"target"`
	ServerID  *int64   `json:"server_id"`
	AgentID   int64    `json:"agent_id"`
	AgentName string   `json:"agent_name"`
	Location  string   `json:"location"`
	TS        int64    `json:"ts"`
	OK        bool     `json:"ok"`
	LatencyMS *float64 `json:"latency_ms"`
	Error     string   `json:"error"`
}

// IngestResults stores results for checks assigned to this agent. Results
// for checks the agent is not assigned are rejected.
func (s *Service) IngestResults(ctx context.Context, a *AgentIdentity, results []agentproto.ProbeResult, ip string) (agentproto.ProbeResultsResponse, error) {
	resp := agentproto.ProbeResultsResponse{ProbesRevision: s.Revision()}
	if !a.HasRole(agentproto.RoleProbe) {
		return resp, ErrRole
	}
	if len(results) > agentproto.MaxResultsPerPost {
		return resp, invalid("too many results in one request")
	}
	checks, err := s.ListChecks(ctx)
	if err != nil {
		return resp, err
	}
	byID := map[int64]*ProbeCheck{}
	for i := range checks {
		if checks[i].Enabled && checks[i].assignedTo(a.ID) {
			byID[checks[i].ID] = &checks[i]
		}
	}
	now := s.nowMS()
	type accepted struct {
		r      agentproto.ProbeResult
		detail string
	}
	var keep []accepted
	for _, r := range results {
		if byID[r.CheckID] == nil || r.TS < now-3600_000 || r.TS > now+5*60_000 {
			resp.Rejected++
			continue
		}
		if r.LatencyMS != nil && (!finite(*r.LatencyMS) || *r.LatencyMS < 0) {
			r.LatencyMS = nil
		}
		r.Error = cleanText(r.Error, agentproto.MaxErrorLen)
		d := sanitizeDetail(r.Detail)
		b, _ := json.Marshal(d)
		if len(b) > 4096 {
			b = []byte("{}")
		}
		r.Detail = d
		keep = append(keep, accepted{r, string(b)})
	}
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE infra_agents SET last_seen_at=?, last_ip=? WHERE id=?`, now, cleanText(ip, 64), a.ID); err != nil {
			return err
		}
		for _, k := range keep {
			if _, err := tx.ExecContext(ctx, `INSERT INTO infra_probe_results(check_id,agent_id,ts,ok,latency_ms,error,detail) VALUES(?,?,?,?,?,?,?)`,
				k.r.CheckID, a.ID, k.r.TS, k.r.OK, k.r.LatencyMS, k.r.Error, k.detail); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return resp, err
	}
	s.markOnline(a)
	resp.Accepted = len(keep)
	touched := map[int64]bool{}
	for _, k := range keep {
		c := byID[k.r.CheckID]
		touched[c.ID] = true
		var sid int64
		if c.ServerID != nil {
			sid = *c.ServerID
		}
		s.publish(events.TopicProbeResult, sid, ProbeResultEvent{CheckID: c.ID, CheckName: c.Name, Kind: c.Kind, Target: c.Target, ServerID: c.ServerID,
			AgentID: a.ID, AgentName: a.Name, Location: a.Location, TS: k.r.TS, OK: k.r.OK, LatencyMS: k.r.LatencyMS, Error: k.r.Error})
	}
	if len(touched) > 0 {
		s.refreshCheckStatuses(ctx, touched, false)
	}
	return resp, nil
}

func sanitizeDetail(d agentproto.ProbeDetail) agentproto.ProbeDetail {
	trim := func(list []string, n, each int) []string {
		if len(list) > n {
			list = list[:n]
		}
		out := make([]string, 0, len(list))
		for _, x := range list {
			out = append(out, cleanText(x, each))
		}
		return out
	}
	if d.Addresses != nil {
		d.Addresses = trim(d.Addresses, 16, 64)
	}
	if d.CertDNSNames != nil {
		d.CertDNSNames = trim(d.CertDNSNames, 10, 253)
	}
	d.StoppedBy = cleanText(d.StoppedBy, 16)
	d.ContentRange = cleanText(d.ContentRange, 100)
	d.RemoteAddr = cleanText(d.RemoteAddr, 64)
	d.TLSVersion = cleanText(d.TLSVersion, 16)
	d.CertSubject = cleanText(d.CertSubject, 300)
	d.CertIssuer = cleanText(d.CertIssuer, 300)
	for _, p := range []**float64{&d.TTFBMS, &d.ThroughputBPS, &d.Seconds, &d.MinMS, &d.MaxMS, &d.JitterMS, &d.CertDaysLeft} {
		if *p != nil && !finite(**p) {
			*p = nil
		}
	}
	return d
}

// ---------------------------------------------------------------- results & status

// ProbeResultRow is a stored result.
type ProbeResultRow struct {
	ID        int64                  `json:"id"`
	CheckID   int64                  `json:"check_id"`
	AgentID   int64                  `json:"agent_id"`
	AgentName string                 `json:"agent_name"`
	Location  string                 `json:"location"`
	TS        int64                  `json:"ts"`
	OK        bool                   `json:"ok"`
	LatencyMS *float64               `json:"latency_ms"`
	Error     string                 `json:"error"`
	Detail    agentproto.ProbeDetail `json:"detail"`
}

// ListResults returns results for a check, newest first.
func (s *Service) ListResults(ctx context.Context, checkID, agentID, from, to int64, limit int) ([]ProbeResultRow, error) {
	if _, err := s.GetCheck(ctx, checkID); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 5000 {
		limit = 500
	}
	if to <= 0 {
		to = s.nowMS() + 5*60_000
	}
	q := `SELECT r.id,r.check_id,r.agent_id,a.name,a.location,r.ts,r.ok,r.latency_ms,r.error,r.detail
		FROM infra_probe_results r JOIN infra_agents a ON a.id=r.agent_id WHERE r.check_id=? AND r.ts>=? AND r.ts<=?`
	args := []any{checkID, from, to}
	if agentID > 0 {
		q += ` AND r.agent_id=?`
		args = append(args, agentID)
	}
	q += ` ORDER BY r.ts DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProbeResultRow{}
	for rows.Next() {
		var (
			r      ProbeResultRow
			lat    sql.NullFloat64
			detail string
		)
		if err := rows.Scan(&r.ID, &r.CheckID, &r.AgentID, &r.AgentName, &r.Location, &r.TS, &r.OK, &lat, &r.Error, &detail); err != nil {
			return nil, err
		}
		if lat.Valid {
			v := lat.Float64
			r.LatencyMS = &v
		}
		_ = json.Unmarshal([]byte(detail), &r.Detail)
		out = append(out, r)
	}
	return out, rows.Err()
}

// AgentResult is one agent's latest result for a check.
type AgentResult struct {
	AgentID   int64                   `json:"agent_id"`
	AgentName string                  `json:"agent_name"`
	Status    string                  `json:"status"` // ok, down (failed), unknown (no fresh result)
	TS        *int64                  `json:"ts"`
	LatencyMS *float64                `json:"latency_ms"`
	Error     string                  `json:"error"`
	Detail    *agentproto.ProbeDetail `json:"detail"`
}

// RegionStatus aggregates the agents sharing a location label.
type RegionStatus struct {
	Location string        `json:"location"`
	Status   string        `json:"status"`
	Agents   []AgentResult `json:"agents"`
}

// CheckStatus is a check's overall and per-location state.
type CheckStatus struct {
	CheckID int64          `json:"check_id"`
	Status  string         `json:"status"`
	Regions []RegionStatus `json:"regions"`
}

// ProbeStatusEvent is the payload of events.TopicProbeStatus.
type ProbeStatusEvent struct {
	CheckID          int64    `json:"check_id"`
	CheckName        string   `json:"check_name"`
	Kind             string   `json:"kind"`
	Target           string   `json:"target"`
	ServerID         *int64   `json:"server_id"`
	Status           string   `json:"status"`
	Previous         string   `json:"previous"`
	FailingLocations []string `json:"failing_locations"`
	OKLocations      []string `json:"ok_locations"`
}

type probeAgent struct {
	id       int64
	name     string
	location string
}

type latestRow struct {
	ts     int64
	ok     bool
	lat    *float64
	err    string
	detail agentproto.ProbeDetail
}

// CheckStatuses computes the status of the given checks (nil = all).
func (s *Service) CheckStatuses(ctx context.Context, checks []ProbeCheck) (map[int64]CheckStatus, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT id,name,location,roles FROM infra_agents WHERE revoked_at IS NULL`)
	if err != nil {
		return nil, err
	}
	var agents []probeAgent
	for rows.Next() {
		var a probeAgent
		var roles string
		if err := rows.Scan(&a.id, &a.name, &a.location, &roles); err != nil {
			rows.Close()
			return nil, err
		}
		var rs []string
		_ = json.Unmarshal([]byte(roles), &rs)
		if slices.Contains(rs, agentproto.RoleProbe) {
			agents = append(agents, a)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Latest result per (check, agent) in the last day. SQLite returns the
	// bare columns from the row holding MAX(ts).
	latest := map[[2]int64]latestRow{}
	lrows, err := s.db.R.QueryContext(ctx, `SELECT check_id, agent_id, MAX(ts), ok, latency_ms, error, detail
		FROM infra_probe_results WHERE ts > ? GROUP BY check_id, agent_id`, s.ago(ResultRetention/7))
	if err != nil {
		return nil, err
	}
	for lrows.Next() {
		var (
			cid, aid int64
			r        latestRow
			lat      sql.NullFloat64
			detail   string
		)
		if err := lrows.Scan(&cid, &aid, &r.ts, &r.ok, &lat, &r.err, &detail); err != nil {
			lrows.Close()
			return nil, err
		}
		if lat.Valid {
			v := lat.Float64
			r.lat = &v
		}
		_ = json.Unmarshal([]byte(detail), &r.detail)
		latest[[2]int64{cid, aid}] = r
	}
	lrows.Close()
	if err := lrows.Err(); err != nil {
		return nil, err
	}

	now := s.nowMS()
	out := map[int64]CheckStatus{}
	for _, c := range checks {
		st := CheckStatus{CheckID: c.ID, Regions: []RegionStatus{}}
		fresh := int64(max(3*c.IntervalSeconds, c.IntervalSeconds+60)) * 1000
		regions := map[string]*RegionStatus{}
		var order []string
		for _, a := range agents {
			if !c.assignedTo(a.id) {
				continue
			}
			ar := AgentResult{AgentID: a.id, AgentName: a.name, Status: CheckUnknown}
			if r, ok := latest[[2]int64{c.ID, a.id}]; ok {
				ts := r.ts
				d := r.detail
				ar.TS, ar.LatencyMS, ar.Error, ar.Detail = &ts, r.lat, r.err, &d
				if now-r.ts <= fresh {
					ar.Status = CheckDown
					if r.ok {
						ar.Status = CheckOK
					}
				}
			}
			reg := regions[a.location]
			if reg == nil {
				reg = &RegionStatus{Location: a.location}
				regions[a.location] = reg
				order = append(order, a.location)
			}
			reg.Agents = append(reg.Agents, ar)
		}
		sort.Strings(order)
		var known []string
		for _, loc := range order {
			reg := regions[loc]
			reg.Status = aggregate(func(yield func(string) bool) {
				for _, ar := range reg.Agents {
					if !yield(ar.Status) {
						return
					}
				}
			})
			st.Regions = append(st.Regions, *reg)
			known = append(known, reg.Status)
		}
		st.Status = aggregate(slices.Values(known))
		if !c.Enabled {
			st.Status = CheckDisabled
		}
		out[c.ID] = st
	}
	return out, nil
}

// aggregate combines member statuses: ok if every known member is ok, down
// if every known member is down, partial otherwise; unknown members are
// ignored, and with no known member the result is unknown.
func aggregate(statuses iter.Seq[string]) string {
	var okN, downN int
	for st := range statuses {
		switch st {
		case CheckOK:
			okN++
		case CheckDown:
			downN++
		case CheckPartial:
			okN++
			downN++
		}
	}
	switch {
	case okN == 0 && downN == 0:
		return CheckUnknown
	case downN == 0:
		return CheckOK
	case okN == 0:
		return CheckDown
	default:
		return CheckPartial
	}
}

// refreshCheckStatuses recomputes statuses (only ids when non-nil) and
// publishes changes. silent records the baseline without publishing.
func (s *Service) refreshCheckStatuses(ctx context.Context, ids map[int64]bool, silent bool) {
	checks, err := s.ListChecks(ctx)
	if err != nil {
		return
	}
	if ids != nil {
		checks = slices.DeleteFunc(checks, func(c ProbeCheck) bool { return !ids[c.ID] })
	}
	statuses, err := s.CheckStatuses(ctx, checks)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("probe status refresh failed", "err", err)
		}
		return
	}
	var evs []events.Event
	s.mu.Lock()
	for _, c := range checks {
		st := statuses[c.ID]
		prev, seen := s.checkStatus[c.ID]
		s.checkStatus[c.ID] = st.Status
		if silent || (seen && prev == st.Status) || (!seen && st.Status == CheckUnknown) {
			continue
		}
		ev := ProbeStatusEvent{CheckID: c.ID, CheckName: c.Name, Kind: c.Kind, Target: c.Target, ServerID: c.ServerID,
			Status: st.Status, Previous: prev, FailingLocations: []string{}, OKLocations: []string{}}
		for _, r := range st.Regions {
			switch r.Status {
			case CheckDown, CheckPartial:
				ev.FailingLocations = append(ev.FailingLocations, r.Location)
			case CheckOK:
				ev.OKLocations = append(ev.OKLocations, r.Location)
			}
		}
		var sid int64
		if c.ServerID != nil {
			sid = *c.ServerID
		}
		evs = append(evs, events.Event{Topic: events.TopicProbeStatus, ServerID: sid, Data: ev})
	}
	s.mu.Unlock()
	if s.hub != nil {
		for _, e := range evs {
			s.hub.Publish(e)
		}
	}
}
