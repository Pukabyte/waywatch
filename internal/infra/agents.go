package infra

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

// Agent statuses.
const (
	StatusOnline  = "online"
	StatusOffline = "offline"
	StatusRevoked = "revoked"
)

// Agent is an enrolled agent as shown to administrators. Credentials are
// never included.
type Agent struct {
	ID               int64                   `json:"id"`
	Name             string                  `json:"name"`
	Location         string                  `json:"location"`
	Roles            []string                `json:"roles"`
	AgentRoles       []string                `json:"agent_roles"`
	IntervalSeconds  int                     `json:"interval_seconds"`
	Status           string                  `json:"status"`
	CredentialPrefix string                  `json:"credential_prefix"`
	RevokedAt        *int64                  `json:"revoked_at"`
	CreatedAt        int64                   `json:"created_at"`
	LastSeenAt       *int64                  `json:"last_seen_at"`
	LastSampleAt     *int64                  `json:"last_sample_at"`
	LastIP           string                  `json:"last_ip"`
	Version          string                  `json:"version"`
	Hostname         string                  `json:"hostname"`
	OS               string                  `json:"os"`
	Arch             string                  `json:"arch"`
	Capabilities     []agentproto.Capability `json:"capabilities"`
	// ServerID links the agent to the media server on its host (nil = not
	// linked). Alerts about the agent are routed like that server's events.
	ServerID *int64 `json:"server_id"`
}

// AgentIdentity is the authenticated agent behind an agent-facing request.
type AgentIdentity struct {
	ID              int64
	Name            string
	Location        string
	Roles           []string
	IntervalSeconds int
	ServerID        *int64
}

// HasRole reports whether the administrator enabled role for this agent.
func (a *AgentIdentity) HasRole(role string) bool { return slices.Contains(a.Roles, role) }

// AgentStatusEvent is the payload of events.TopicAgentStatus.
type AgentStatusEvent struct {
	AgentID  int64  `json:"agent_id"`
	Name     string `json:"name"`
	Location string `json:"location"`
	Status   string `json:"status"`   // online, offline, revoked, enrolled
	Previous string `json:"previous"` // empty for enrolled
	ServerID *int64 `json:"server_id"`
	// LastSeenAt is the last time the agent reported (Unix ms, 0 = never).
	LastSeenAt int64 `json:"last_seen_at,omitempty"`
}

// AgentMetricsEvent is the payload of events.TopicAgentMetrics: the newest
// sample of an accepted report. Metrics the host does not report are absent
// from Values, never zero.
type AgentMetricsEvent struct {
	AgentID         int64         `json:"agent_id"`
	Name            string        `json:"name"`
	Location        string        `json:"location"`
	ServerID        *int64        `json:"server_id"`
	IntervalSeconds int           `json:"interval_seconds"`
	TS              int64         `json:"ts"`
	Values          []LatestValue `json:"values"`
}

// StaleAfter is how long a sample stays current for alerting: three report
// intervals plus 15 s, the same grace after which the agent counts as
// offline.
func StaleAfter(intervalSeconds int) time.Duration {
	if intervalSeconds <= 0 {
		intervalSeconds = agentproto.DefaultIntervalSecond
	}
	return time.Duration(intervalSeconds)*3*time.Second + 15*time.Second
}

func sid(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func statusOf(revokedAt, lastSeen *int64, interval int, now int64) string {
	if revokedAt != nil {
		return StatusRevoked
	}
	if lastSeen == nil {
		return StatusOffline
	}
	if interval <= 0 {
		interval = agentproto.DefaultIntervalSecond
	}
	if now-*lastSeen <= StaleAfter(interval).Milliseconds() {
		return StatusOnline
	}
	return StatusOffline
}

// ---------------------------------------------------------------- validation helpers

func cleanText(s string, max int) string {
	s = strings.TrimSpace(s)
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	if len(s) > max {
		s = s[:max]
		for !utf8.ValidString(s) && len(s) > 0 {
			s = s[:len(s)-1]
		}
	}
	return s
}

func normalizeRoles(in []string) ([]string, error) {
	out := []string{}
	for _, r := range in {
		r = strings.TrimSpace(strings.ToLower(r))
		if !agentproto.ValidRole(r) {
			return nil, invalid("unknown role " + r + "; use metrics and/or probe")
		}
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return nil, invalid("choose at least one role: metrics or probe")
	}
	slices.Sort(out)
	return out, nil
}

func validName(name string) (string, error) {
	n := cleanText(name, 200)
	if n == "" || utf8.RuneCountInString(n) > 100 {
		return "", invalid("name must be 1 to 100 characters")
	}
	return n, nil
}

func validLocation(loc string) (string, error) {
	l := cleanText(loc, 200)
	if utf8.RuneCountInString(l) > 60 {
		return "", invalid("location must be at most 60 characters")
	}
	return l, nil
}

// ---------------------------------------------------------------- enrollment

// Enrollment is a pending or used enrollment token (without the secret).
type Enrollment struct {
	ID        int64    `json:"id"`
	Prefix    string   `json:"prefix"`
	Name      string   `json:"name"`
	Location  string   `json:"location"`
	Roles     []string `json:"roles"`
	CreatedAt int64    `json:"created_at"`
	ExpiresAt int64    `json:"expires_at"`
	UsedAt    *int64   `json:"used_at"`
	AgentID   *int64   `json:"agent_id"`
}

// EnrollmentInput is what an administrator supplies.
type EnrollmentInput struct {
	Name       string   `json:"name"`
	Location   string   `json:"location"`
	Roles      []string `json:"roles"`
	TTLMinutes int      `json:"ttl_minutes"`
}

// CreateEnrollment issues a single-use token. The raw token is returned once.
func (s *Service) CreateEnrollment(ctx context.Context, accountID int64, in EnrollmentInput) (string, Enrollment, error) {
	var e Enrollment
	name := cleanText(in.Name, 200)
	if utf8.RuneCountInString(name) > 100 {
		return "", e, invalid("name must be at most 100 characters")
	}
	loc, err := validLocation(in.Location)
	if err != nil {
		return "", e, err
	}
	roles, err := normalizeRoles(in.Roles)
	if err != nil {
		return "", e, err
	}
	ttl := in.TTLMinutes
	if ttl == 0 {
		ttl = 60
	}
	if ttl < 5 || ttl > 7*24*60 {
		return "", e, invalid("expiry must be between 5 minutes and 7 days")
	}
	raw := agentproto.EnrollTokenPrefix + security.RandomToken(32)
	now := s.nowMS()
	rolesJSON, _ := json.Marshal(roles)
	var creator any
	if accountID > 0 {
		creator = accountID
	}
	res, err := s.db.W.ExecContext(ctx, `INSERT INTO infra_enrollments(token_hash,prefix,name,location,roles,created_by,created_at,expires_at)
		VALUES(?,?,?,?,?,?,?,?)`, security.HashToken(raw), raw[:len(agentproto.EnrollTokenPrefix)+6], name, loc, string(rolesJSON), creator, now, now+int64(ttl)*60_000)
	if err != nil {
		return "", e, err
	}
	id, _ := res.LastInsertId()
	e = Enrollment{ID: id, Prefix: raw[:len(agentproto.EnrollTokenPrefix)+6], Name: name, Location: loc, Roles: roles, CreatedAt: now, ExpiresAt: now + int64(ttl)*60_000}
	return raw, e, nil
}

// ListEnrollments returns tokens created in the last 7 days, newest first.
func (s *Service) ListEnrollments(ctx context.Context) ([]Enrollment, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT id,prefix,name,location,roles,created_at,expires_at,used_at,agent_id
		FROM infra_enrollments WHERE created_at > ? ORDER BY created_at DESC LIMIT 200`, s.nowMS()-7*24*3600_000)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Enrollment{}
	for rows.Next() {
		var e Enrollment
		var roles string
		var used, agent sql.NullInt64
		if err := rows.Scan(&e.ID, &e.Prefix, &e.Name, &e.Location, &roles, &e.CreatedAt, &e.ExpiresAt, &used, &agent); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(roles), &e.Roles)
		e.UsedAt = nullable(used)
		e.AgentID = nullable(agent)
		out = append(out, e)
	}
	return out, rows.Err()
}

// DeleteEnrollment removes a token so it can no longer be used.
func (s *Service) DeleteEnrollment(ctx context.Context, id int64) error {
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM infra_enrollments WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Enroll exchanges a valid, unused, unexpired token for a new agent and its
// credential. The token is consumed in the same transaction.
func (s *Service) Enroll(ctx context.Context, req agentproto.EnrollRequest, ip string) (agentproto.EnrollResponse, error) {
	var out agentproto.EnrollResponse
	tok := strings.TrimSpace(req.Token)
	if !strings.HasPrefix(tok, agentproto.EnrollTokenPrefix) || len(tok) > 200 {
		return out, ErrTokenInvalid
	}
	now := s.nowMS()
	cred := agentproto.CredentialPrefix + security.RandomToken(32)
	hostname := cleanText(req.Hostname, 255)
	var (
		agentID  int64
		name     string
		location string
		roles    []string
	)
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		var (
			eid       int64
			rolesJSON string
			expires   int64
			used      sql.NullInt64
		)
		err := tx.QueryRowContext(ctx, `SELECT id,name,location,roles,expires_at,used_at FROM infra_enrollments WHERE token_hash=?`,
			security.HashToken(tok)).Scan(&eid, &name, &location, &rolesJSON, &expires, &used)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrTokenInvalid
		}
		if err != nil {
			return err
		}
		if used.Valid || now > expires {
			return ErrTokenInvalid
		}
		_ = json.Unmarshal([]byte(rolesJSON), &roles)
		if name == "" {
			name = hostname
		}
		if name == "" {
			name = "Agent"
		}
		if utf8.RuneCountInString(name) > 100 {
			name = string([]rune(name)[:100])
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO infra_agents(name,location,roles,interval_seconds,credential_hash,credential_prefix,created_at,updated_at,last_seen_at,last_ip,version,hostname,os,arch)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, name, location, rolesJSON, agentproto.DefaultIntervalSecond, security.HashToken(cred),
			cred[:len(agentproto.CredentialPrefix)+6], now, now, now, cleanText(ip, 64), cleanText(req.Version, 64), hostname,
			cleanText(req.OS, 32), cleanText(req.Arch, 32))
		if err != nil {
			return err
		}
		agentID, _ = res.LastInsertId()
		r, err := tx.ExecContext(ctx, `UPDATE infra_enrollments SET used_at=?, agent_id=? WHERE id=? AND used_at IS NULL`, now, agentID, eid)
		if err != nil {
			return err
		}
		if n, _ := r.RowsAffected(); n != 1 {
			return ErrTokenInvalid
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	s.bump()
	s.setAgentStatus(agentID, StatusOnline)
	s.publish(eventsTopicAgentStatus, 0, AgentStatusEvent{AgentID: agentID, Name: name, Location: location, Status: "enrolled"})
	return agentproto.EnrollResponse{AgentID: agentID, Name: name, Credential: cred, Roles: roles, IntervalSeconds: agentproto.DefaultIntervalSecond}, nil
}

// Authenticate resolves an agent credential. Revoked or unknown credentials
// fail with ErrUnauthorized.
func (s *Service) Authenticate(ctx context.Context, credential string) (*AgentIdentity, error) {
	if !strings.HasPrefix(credential, agentproto.CredentialPrefix) || len(credential) > 200 {
		return nil, ErrUnauthorized
	}
	var (
		a     AgentIdentity
		roles string
	)
	var server sql.NullInt64
	err := s.db.R.QueryRowContext(ctx, `SELECT id,name,location,roles,interval_seconds,server_id FROM infra_agents
		WHERE credential_hash=? AND revoked_at IS NULL`, security.HashToken(credential)).Scan(&a.ID, &a.Name, &a.Location, &roles, &a.IntervalSeconds, &server)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUnauthorized
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(roles), &a.Roles)
	a.ServerID = nullable(server)
	return &a, nil
}

// Touch records that the agent was seen.
func (s *Service) Touch(ctx context.Context, a *AgentIdentity, ip string) error {
	_, err := s.db.W.ExecContext(ctx, `UPDATE infra_agents SET last_seen_at=?, last_ip=? WHERE id=?`, s.nowMS(), cleanText(ip, 64), a.ID)
	if err == nil {
		s.markOnline(a)
	}
	return err
}

func (s *Service) markOnline(a *AgentIdentity) {
	prev := s.setAgentStatus(a.ID, StatusOnline)
	if prev != StatusOnline && prev != "" {
		s.publish(eventsTopicAgentStatus, sid(a.ServerID), AgentStatusEvent{AgentID: a.ID, Name: a.Name, Location: a.Location, Status: StatusOnline,
			Previous: prev, ServerID: a.ServerID, LastSeenAt: s.nowMS()})
	}
}

func (s *Service) setAgentStatus(id int64, st string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.agentStatus[id]
	s.agentStatus[id] = st
	return prev
}

const agentCols = `id,name,location,roles,agent_roles,interval_seconds,credential_prefix,revoked_at,created_at,last_seen_at,last_sample_at,
	last_ip,version,hostname,os,arch,capabilities,server_id`

func (s *Service) scanAgent(sc interface{ Scan(...any) error }, now int64) (Agent, error) {
	var (
		a                          Agent
		roles, agentRoles, caps    string
		revoked, seen, lastSampled sql.NullInt64
		server                     sql.NullInt64
	)
	if err := sc.Scan(&a.ID, &a.Name, &a.Location, &roles, &agentRoles, &a.IntervalSeconds, &a.CredentialPrefix, &revoked, &a.CreatedAt,
		&seen, &lastSampled, &a.LastIP, &a.Version, &a.Hostname, &a.OS, &a.Arch, &caps, &server); err != nil {
		return a, err
	}
	a.Roles, a.AgentRoles, a.Capabilities = []string{}, []string{}, []agentproto.Capability{}
	_ = json.Unmarshal([]byte(roles), &a.Roles)
	_ = json.Unmarshal([]byte(agentRoles), &a.AgentRoles)
	_ = json.Unmarshal([]byte(caps), &a.Capabilities)
	a.RevokedAt, a.LastSeenAt, a.LastSampleAt = nullable(revoked), nullable(seen), nullable(lastSampled)
	a.ServerID = nullable(server)
	a.Status = statusOf(a.RevokedAt, a.LastSeenAt, a.IntervalSeconds, now)
	return a, nil
}

// ListAgents returns every agent, revoked ones last.
func (s *Service) ListAgents(ctx context.Context) ([]Agent, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+agentCols+` FROM infra_agents ORDER BY revoked_at IS NOT NULL, name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := s.nowMS()
	out := []Agent{}
	for rows.Next() {
		a, err := s.scanAgent(rows, now)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetAgent returns one agent.
func (s *Service) GetAgent(ctx context.Context, id int64) (Agent, error) {
	a, err := s.scanAgent(s.db.R.QueryRowContext(ctx, `SELECT `+agentCols+` FROM infra_agents WHERE id=?`, id), s.nowMS())
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

// AgentUpdate holds optional changes.
type AgentUpdate struct {
	Name            *string   `json:"name"`
	Location        *string   `json:"location"`
	Roles           *[]string `json:"roles"`
	IntervalSeconds *int      `json:"interval_seconds"`
	// ServerID links the agent to a media server; null removes the link,
	// absent keeps it.
	ServerID OptionalID `json:"server_id"`
}

// OptionalID is a JSON id that distinguishes an absent field (Set false)
// from an explicit null (Set true, Value nil).
type OptionalID struct {
	Set   bool
	Value *int64
}

// UnmarshalJSON records that the field was present.
func (o *OptionalID) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		o.Value = nil
		return nil
	}
	var v int64
	if err := json.Unmarshal(b, &v); err != nil {
		return invalid("server_id must be a server id or null")
	}
	o.Value = &v
	return nil
}

// UpdateAgent applies administrator changes.
func (s *Service) UpdateAgent(ctx context.Context, id int64, u AgentUpdate) (Agent, error) {
	a, err := s.GetAgent(ctx, id)
	if err != nil {
		return a, err
	}
	name, loc, roles, interval, server := a.Name, a.Location, a.Roles, a.IntervalSeconds, a.ServerID
	if u.Name != nil {
		if name, err = validName(*u.Name); err != nil {
			return a, err
		}
	}
	if u.Location != nil {
		if loc, err = validLocation(*u.Location); err != nil {
			return a, err
		}
	}
	if u.Roles != nil {
		if roles, err = normalizeRoles(*u.Roles); err != nil {
			return a, err
		}
	}
	if u.IntervalSeconds != nil {
		interval = *u.IntervalSeconds
		if interval < 10 || interval > 300 {
			return a, invalid("report interval must be between 10 and 300 seconds")
		}
	}
	if u.ServerID.Set {
		server = u.ServerID.Value
		if server != nil && *server <= 0 {
			return a, invalid("server_id must be a server id or null")
		}
		if err := validServerID(ctx, s.db.R, server); err != nil {
			return a, err
		}
	}
	rolesJSON, _ := json.Marshal(roles)
	if _, err := s.db.W.ExecContext(ctx, `UPDATE infra_agents SET name=?,location=?,roles=?,interval_seconds=?,server_id=?,updated_at=? WHERE id=?`,
		name, loc, string(rolesJSON), interval, server, s.nowMS(), id); err != nil {
		return a, err
	}
	s.bump()
	return s.GetAgent(ctx, id)
}

// RevokeAgent invalidates the agent's credential immediately. Stored data is
// kept until the agent is deleted.
func (s *Service) RevokeAgent(ctx context.Context, id int64) (Agent, error) {
	a, err := s.GetAgent(ctx, id)
	if err != nil {
		return a, err
	}
	if a.RevokedAt != nil {
		return a, nil
	}
	now := s.nowMS()
	if _, err := s.db.W.ExecContext(ctx, `UPDATE infra_agents SET credential_hash=NULL, revoked_at=?, updated_at=? WHERE id=?`, now, now, id); err != nil {
		return a, err
	}
	s.bump()
	prev := s.setAgentStatus(id, StatusRevoked)
	s.publish(eventsTopicAgentStatus, sid(a.ServerID), AgentStatusEvent{AgentID: id, Name: a.Name, Location: a.Location, Status: StatusRevoked,
		Previous: prev, ServerID: a.ServerID})
	return s.GetAgent(ctx, id)
}

// DeleteAgent removes the agent, its metrics and its probe results.
func (s *Service) DeleteAgent(ctx context.Context, id int64) error {
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM infra_agents WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.mu.Lock()
	delete(s.agentStatus, id)
	s.mu.Unlock()
	s.bump()
	return nil
}

// ---------------------------------------------------------------- reports

// IngestReport stores a heartbeat, capabilities and metric samples.
func (s *Service) IngestReport(ctx context.Context, a *AgentIdentity, r agentproto.Report, ip string) (agentproto.ReportResponse, error) {
	now := s.nowMS()
	var agentRoles []string
	for _, x := range r.Roles {
		if agentproto.ValidRole(x) && !slices.Contains(agentRoles, x) {
			agentRoles = append(agentRoles, x)
		}
	}
	if agentRoles == nil {
		agentRoles = []string{}
	}
	rolesJSON, _ := json.Marshal(agentRoles)

	var capsJSON any // nil keeps the stored list
	if r.Capabilities != nil {
		if len(r.Capabilities) > agentproto.MaxCapabilities {
			return agentproto.ReportResponse{}, invalid("too many capabilities")
		}
		caps := make([]agentproto.Capability, 0, len(r.Capabilities))
		for _, c := range r.Capabilities {
			id := cleanText(c.ID, 64)
			if id == "" {
				continue
			}
			caps = append(caps, agentproto.Capability{ID: id, Supported: c.Supported,
				Source: cleanText(c.Source, agentproto.MaxCapabilityTextLen), Reason: cleanText(c.Reason, agentproto.MaxCapabilityTextLen)})
		}
		b, _ := json.Marshal(caps)
		capsJSON = string(b)
	}

	type row struct {
		ts            int64
		metric, label string
		v             float64
	}
	var rows []row
	var lastTS int64
	accepted := 0
	if len(r.Samples) > agentproto.MaxSamplesPerReport {
		return agentproto.ReportResponse{}, invalid("too many samples in one report")
	}
	if len(r.Samples) > 0 && !a.HasRole(agentproto.RoleMetrics) {
		return agentproto.ReportResponse{}, ErrRole
	}
	for _, smp := range r.Samples {
		if smp.TS < now-2*3600_000 || smp.TS > now+5*60_000 {
			continue // outside the accepted clock window
		}
		if len(smp.Values) > agentproto.MaxValuesPerSample {
			return agentproto.ReportResponse{}, invalid("too many values in one sample")
		}
		n := 0
		for _, v := range smp.Values {
			if !agentproto.KnownMetric(v.Metric) || !finite(v.Value) {
				continue
			}
			label := cleanText(v.Label, agentproto.MaxLabelLen)
			rows = append(rows, row{smp.TS, v.Metric, label, v.Value})
			n++
		}
		if n > 0 {
			accepted++
			lastTS = max(lastTS, smp.TS)
		}
	}

	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE infra_agents SET last_seen_at=?, last_ip=?, version=?, hostname=?, os=?, arch=?, agent_roles=?,
			capabilities=COALESCE(?, capabilities), last_sample_at=MAX(COALESCE(last_sample_at,0), ?) WHERE id=?`,
			now, cleanText(ip, 64), cleanText(r.Version, 64), cleanText(r.Hostname, 255), cleanText(r.OS, 32), cleanText(r.Arch, 32),
			string(rolesJSON), capsJSON, lastTS, a.ID); err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		st, err := tx.PrepareContext(ctx, `INSERT INTO infra_metrics(agent_id,res,metric,label,ts,avg,min,max,n) VALUES(?,0,?,?,?,?,?,?,1)
			ON CONFLICT(agent_id,res,metric,label,ts) DO UPDATE SET avg=excluded.avg,min=excluded.min,max=excluded.max`)
		if err != nil {
			return err
		}
		defer st.Close()
		for _, x := range rows {
			if _, err := st.ExecContext(ctx, a.ID, x.metric, x.label, x.ts, x.v, x.v, x.v); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return agentproto.ReportResponse{}, err
	}
	s.markOnline(a)
	if accepted > 0 {
		ev := AgentMetricsEvent{AgentID: a.ID, Name: a.Name, Location: a.Location, ServerID: a.ServerID, IntervalSeconds: a.IntervalSeconds,
			TS: lastTS, Values: []LatestValue{}}
		for _, x := range rows {
			if x.ts == lastTS {
				ev.Values = append(ev.Values, LatestValue{Metric: x.metric, Label: x.label, Value: x.v})
			}
		}
		s.publish(events.TopicAgentMetrics, sid(a.ServerID), ev)
	}
	return agentproto.ReportResponse{IntervalSeconds: a.IntervalSeconds, Roles: a.Roles, ProbesRevision: s.Revision(), Accepted: accepted}, nil
}

// ---------------------------------------------------------------- status monitor

// refreshStatuses publishes agent online/offline transitions and probe
// status changes caused by results going stale.
func (s *Service) refreshStatuses(ctx context.Context) {
	agents, err := s.ListAgents(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("infrastructure status refresh failed", "err", err)
		}
		return
	}
	s.mu.Lock()
	primed := s.primed
	s.primed = true
	var changes []AgentStatusEvent
	for _, a := range agents {
		prev, seen := s.agentStatus[a.ID]
		s.agentStatus[a.ID] = a.Status
		if primed && seen && prev != a.Status {
			var last int64
			if a.LastSeenAt != nil {
				last = *a.LastSeenAt
			}
			changes = append(changes, AgentStatusEvent{AgentID: a.ID, Name: a.Name, Location: a.Location, Status: a.Status, Previous: prev,
				ServerID: a.ServerID, LastSeenAt: last})
		}
	}
	s.mu.Unlock()
	for _, c := range changes {
		s.publish(eventsTopicAgentStatus, sid(c.ServerID), c)
	}
	s.refreshCheckStatuses(ctx, nil, !primed)
}

func nullable(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	v := n.Int64
	return &v
}

func finite(f float64) bool { return f == f && f < 1e300 && f > -1e300 }

// ago returns now minus d in Unix ms.
func (s *Service) ago(d time.Duration) int64 { return s.nowMS() - d.Milliseconds() }
