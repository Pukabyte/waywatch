package rules

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/people"
)

// Test modes.
const (
	ModeNow    = "now"
	ModeReplay = "replay"
)

// Replay limits.
const (
	MaxReplayDays     = 30
	maxReplayPlays    = 50000
	maxReplayPoints   = 300000
	maxReplayChecks   = 500000
	maxTestResults    = 500
	replayOfflineLook = 7 * 24 * time.Hour
)

// TestMatch is one match found by a test. Nothing is ever executed.
type TestMatch struct {
	Match
	At          time.Time      `json:"at"`
	Decision    Decision       `json:"decision,omitempty"` // replay only: fire or cooldown
	HeldSeconds int            `json:"held_seconds,omitempty"`
	Actions     []ActionResult `json:"actions"`
}

// TestResult is the outcome of a rule test.
type TestResult struct {
	Mode      string      `json:"mode"`
	From      time.Time   `json:"from,omitzero"`
	To        time.Time   `json:"to"`
	Matches   []TestMatch `json:"matches"`
	Fired     int         `json:"fired"`
	Cooldowns int         `json:"cooldowns"`
	Truncated bool        `json:"truncated"`
	Scanned   int         `json:"scanned"` // sessions (now) or plays / checks (replay) examined
	Notes     []string    `json:"notes"`
}

// testGate is the gate a test reports against: current global settings, and
// the caller as the authority (saving the rule would make them the one).
func (e *Engine) testGate(r *Rule, caller *auth.Principal, srv map[int64]*ServerState) gate {
	g := gate{settings: e.Settings(), servers: srv}
	if r.Enforce {
		g.authority = caller
	}
	return g
}

// TestNow evaluates r against the current live sessions without hold time
// or cooldown and returns what would happen. Nothing is sent or changed.
func (e *Engine) TestNow(ctx context.Context, r *Rule, caller *auth.Principal) (*TestResult, error) {
	def, ok := Lookup(r.Condition)
	if !ok || !def.Available {
		return nil, invalid("unknown or unavailable condition")
	}
	r.compile()
	list, err := e.servers.List(ctx)
	if err != nil {
		return nil, err
	}
	srv := buildServerStates(list, nil)
	now := e.now()
	tc, err := recentTranscodes(ctx, e.db, now.Add(-transcodeMemory))
	if err != nil {
		return nil, err
	}
	persons, err := loadPersons(ctx, e.db)
	if err != nil {
		return nil, err
	}
	w := liveWorld(now, e.live.Snapshots(), srv, nil, persons)
	if def.Kind == CondNewDevice {
		m, err := loadRecentDevices(ctx, e.db, now)
		if err != nil {
			return nil, err
		}
		w.applyDeviceFirstSeen(m)
	}
	// Live transcodes that have not been written to history yet count too.
	seen := map[string]bool{}
	for _, s := range tc {
		seen[s.key()] = true
	}
	for _, s := range w.Sessions {
		if s.Method == "transcode" && !seen[s.key()] {
			if s.StartedAt.IsZero() {
				s.StartedAt = now
			}
			tc = append(tc, s)
		}
	}
	w.Transcoded = tc
	if def.Recent {
		if w.Recent, err = recentPlays(ctx, e.db, now.Add(-recentMemory), false); err != nil {
			return nil, err
		}
	}
	if r.Condition == CondManyPlays {
		window := r.Params.Int("window_minutes")
		list, err := loadAttempts(ctx, e.db, now.Add(-minutesParam(r, "window_minutes")))
		if err != nil {
			return nil, err
		}
		w.Attempts = map[int][]Attempts{window: list}
	}
	if usesAddresses(r.Condition) {
		list, err := e.loadAddresses(ctx, r, now)
		if err != nil {
			return nil, err
		}
		w.Addresses = map[int][]people.AddressUse{r.Params.Int("window_days"): list}
	}
	res := &TestResult{Mode: ModeNow, To: now.UTC(), Matches: []TestMatch{}, Scanned: len(w.Sessions), Notes: []string{
		"Evaluated against the sessions playing right now. Hold time and cooldown are not applied in a test.",
		"Nothing was sent or changed. Actions show what the rule would do with the current settings.",
	}}
	if r.Condition == CondManyPlays {
		res.Scanned = 0
		for _, a := range w.Attempts[r.Params.Int("window_minutes")] {
			res.Scanned += a.Count
		}
		res.Notes[0] = "Evaluated against the plays started within the window. The cooldown is not applied in a test."
	}
	if usesAddresses(r.Condition) {
		res.Scanned = 0
		for _, u := range w.Addresses[r.Params.Int("window_days")] {
			res.Scanned += int(u.Plays)
		}
		res.Notes[0] = "Evaluated against the plays with an address within the window. The cooldown is not applied in a test."
	}
	if isInfraCondition(r.Condition) {
		if err := e.testInfraWorld(ctx, r, w, res); err != nil {
			return nil, err
		}
	}
	if r.Condition == CondCDNDegraded {
		if err := e.testCDNWorld(ctx, w, res); err != nil {
			return nil, err
		}
	}
	if def.Hold && r.HoldSeconds > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("When live, a match must last %s before the rule acts.", minutes(time.Duration(r.HoldSeconds)*time.Second)))
	}
	g := e.testGate(r, caller, srv)
	for _, m := range def.Evaluate(r, w) {
		res.Matches = append(res.Matches, TestMatch{Match: m, At: now.UTC(), Actions: results(plan(r, def, m, g, true))})
	}
	res.Fired = len(res.Matches)
	return res, nil
}

// Replay runs r against the last days of recorded history, applying hold
// time and cooldown as the live engine would, and returns the firings.
// Nothing is sent or changed.
func (e *Engine) Replay(ctx context.Context, r *Rule, days int, caller *auth.Principal) (*TestResult, error) {
	def, ok := Lookup(r.Condition)
	if !ok || !def.Available {
		return nil, invalid("unknown or unavailable condition")
	}
	if def.Replay == ReplayNone {
		return nil, invalid("the condition %q cannot be replayed against history", def.Name)
	}
	if days < 1 || days > MaxReplayDays {
		return nil, invalid("days must be between 1 and %d", MaxReplayDays)
	}
	r.compile()
	list, err := e.servers.List(ctx)
	if err != nil {
		return nil, err
	}
	srv := buildServerStates(list, nil)
	to := e.now()
	from := to.Add(-time.Duration(days) * 24 * time.Hour)
	res := &TestResult{Mode: ModeReplay, From: from.UTC(), To: to.UTC(), Matches: []TestMatch{}, Notes: []string{
		"Replayed with the rule's hold time and cooldown. Nothing was sent or changed.",
		"Actions show what the rule would do with the current settings and permissions.",
	}}
	if def.ReplayNote != "" {
		res.Notes = append(res.Notes, def.ReplayNote)
	}
	g := e.testGate(r, caller, srv)
	tr := newTracker()
	record := func(fs []Firing) {
		for _, f := range fs {
			if f.Decision == DecCooldown {
				res.Cooldowns++
			} else {
				res.Fired++
			}
			if len(res.Matches) >= maxTestResults {
				res.Truncated = true
				continue
			}
			tm := TestMatch{Match: f.Match, At: f.At.UTC(), Decision: f.Decision, HeldSeconds: int(f.HeldFor.Seconds()), Actions: []ActionResult{}}
			if f.Decision == DecFire {
				tm.Actions = results(plan(r, def, f.Match, g, true))
			}
			res.Matches = append(res.Matches, tm)
		}
	}
	switch def.Replay {
	case ReplayPlays:
		persons, err := loadPersons(ctx, e.db)
		if err != nil {
			return nil, err
		}
		if err := replayPlays(ctx, e.db, r, def, from, to, srv, persons, tr, record, res); err != nil {
			return nil, err
		}
	case ReplayServerChecks:
		if err := replayChecks(ctx, e.db, r, def, from, to, srv, tr, record, res); err != nil {
			return nil, err
		}
	}
	if res.Truncated {
		res.Notes = append(res.Notes, fmt.Sprintf("Only the first %d results are listed.", maxTestResults))
	}
	return res, nil
}

func serverClause(r *Rule, col string) (string, []any) {
	if r.Filters.ServerIDs == nil {
		return "", nil
	}
	args := make([]any, len(r.Filters.ServerIDs))
	for i, id := range r.Filters.ServerIDs {
		args[i] = id
	}
	return " AND " + col + " IN (?" + strings.Repeat(",?", len(args)-1) + ")", args
}

// replayPoints returns the sorted, de-duplicated evaluation times: every
// start and end, window expiries and hold deadlines.
func replayPoints(base []time.Time, from, to time.Time, hold time.Duration) []time.Time {
	pts := make([]time.Time, 0, len(base)*2+1)
	pts = append(pts, from)
	for _, t := range base {
		if !t.Before(from) && !t.After(to) {
			pts = append(pts, t)
		}
	}
	if hold > 0 {
		n := len(pts)
		for i := 0; i < n; i++ {
			if t := pts[i].Add(hold); !t.After(to) {
				pts = append(pts, t)
			}
		}
	}
	sort.Slice(pts, func(i, j int) bool { return pts[i].Before(pts[j]) })
	out := pts[:0]
	for _, t := range pts {
		if len(out) == 0 || !t.Equal(out[len(out)-1]) {
			out = append(out, t)
		}
	}
	return out
}

func replayPlays(ctx context.Context, db *database.DB, r *Rule, def *ConditionDef, from, to time.Time, srv map[int64]*ServerState,
	persons map[string]Person, tr *tracker, record func([]Firing), res *TestResult) error {
	window, lookback := time.Duration(0), transcodeMemory
	if def.Recent {
		lookback = recentMemory
	}
	if _, ok := def.param("window_minutes"); ok {
		window = minutesParam(r, "window_minutes")
	}
	clause, args := serverClause(r, "p.server_id")
	q := `SELECT ` + playCols + playFrom + ` WHERE p.source='live' AND p.started_at<? AND COALESCE(p.stopped_at,p.last_seen_at)>?` + clause +
		` ORDER BY p.started_at LIMIT ?`
	rows, err := db.R.QueryContext(ctx, q, append(append([]any{to.UnixMilli(), from.Add(-lookback).UnixMilli()}, args...), maxReplayPlays)...)
	if err != nil {
		return err
	}
	plays, err := scanPlays(rows)
	if err != nil {
		return err
	}
	res.Scanned = len(plays)
	if len(plays) == maxReplayPlays {
		res.Truncated = true
		res.Notes = append(res.Notes, fmt.Sprintf("History is limited to %d plays; later plays were not replayed.", maxReplayPlays))
	}
	base := make([]time.Time, 0, len(plays)*3)
	for _, p := range plays {
		base = append(base, p.StartedAt, p.end)
		if window > 0 && (def.Recent || p.Method == "transcode") {
			base = append(base, p.StartedAt.Add(window))
		}
	}
	pts := replayPoints(base, from, to, time.Duration(r.HoldSeconds)*time.Second)
	if len(pts) > maxReplayPoints {
		pts = pts[:maxReplayPoints]
		res.Truncated = true
	}
	// Replayed servers are considered online; only their recorded plays matter.
	states := make(map[int64]*ServerState, len(srv))
	for id, s := range srv {
		c := *s
		c.Status, c.OfflineSince = "online", time.Time{}
		states[id] = &c
	}
	byEnd := make([]int, len(plays))
	for i := range byEnd {
		byEnd[i] = i
	}
	sort.Slice(byEnd, func(a, b int) bool { return plays[byEnd[a]].end.Before(plays[byEnd[b]].end) })
	active := map[int]bool{}
	var tq []int // transcoded plays by start time
	var rq []int // all plays by start time (window conditions)
	si, ei := 0, 0
	for _, t := range pts {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		for si < len(plays) && !plays[si].StartedAt.After(t) {
			active[si] = true
			if plays[si].Method == "transcode" {
				tq = append(tq, si)
			}
			if def.Recent {
				rq = append(rq, si)
			}
			si++
		}
		for ei < len(byEnd) && !plays[byEnd[ei]].end.After(t) {
			delete(active, byEnd[ei])
			ei++
		}
		for len(tq) > 0 && !plays[tq[0]].StartedAt.After(t.Add(-transcodeMemory)) {
			tq = tq[1:]
		}
		for len(rq) > 0 && window > 0 && !plays[rq[0]].StartedAt.After(t.Add(-window)) {
			rq = rq[1:]
		}
		w := &World{Now: t, Servers: states, Persons: persons}
		for _, i := range rq {
			w.Recent = append(w.Recent, plays[i].Session)
		}
		idx := make([]int, 0, len(active))
		for i := range active {
			idx = append(idx, i)
		}
		sort.Ints(idx)
		for _, i := range idx {
			s := plays[i].Session
			if states[s.ServerID] == nil {
				// The server was deleted or disabled; keep its name.
				states[s.ServerID] = &ServerState{ID: s.ServerID, Name: s.ServerName, Status: "online"}
			}
			w.Sessions = append(w.Sessions, s)
		}
		for _, i := range tq {
			w.Transcoded = append(w.Transcoded, plays[i].Session)
		}
		record(tr.step(r, def.Evaluate(r, w), t))
	}
	return nil
}

type outage struct {
	server              int64
	since, reached, end time.Time
}

func replayChecks(ctx context.Context, db *database.DB, r *Rule, def *ConditionDef, from, to time.Time, srv map[int64]*ServerState,
	tr *tracker, record func([]Firing), res *TestResult) error {
	clause, args := serverClause(r, "server_id")
	rows, err := db.R.QueryContext(ctx, `SELECT server_id,ts,ok FROM server_checks WHERE ts>=? AND ts<=?`+clause+` ORDER BY ts LIMIT ?`,
		append(append([]any{from.Add(-replayOfflineLook).UnixMilli(), to.UnixMilli()}, args...), maxReplayChecks)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	type run struct {
		fails int
		since time.Time
		cur   *outage
	}
	runs := map[int64]*run{}
	var outages []*outage
	for rows.Next() {
		var sid, ts int64
		var ok bool
		if err := rows.Scan(&sid, &ts, &ok); err != nil {
			return err
		}
		res.Scanned++
		t := time.UnixMilli(ts)
		st := runs[sid]
		if st == nil {
			st = &run{}
			runs[sid] = st
		}
		if ok {
			if st.cur != nil {
				st.cur.end = t
			}
			*st = run{}
			continue
		}
		st.fails++
		if st.fails == 1 {
			st.since = t
		}
		// Like the tracker: offline after two failed polls in a row.
		if st.fails == 2 {
			st.cur = &outage{server: sid, since: st.since, reached: t, end: to}
			outages = append(outages, st.cur)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if res.Scanned == maxReplayChecks {
		res.Truncated = true
	}
	need := minutesParam(r, "offline_minutes")
	var base []time.Time
	for _, o := range outages {
		base = append(base, o.reached, o.since.Add(need), o.end)
	}
	pts := replayPoints(base, from, to, 0)
	for _, t := range pts {
		states := make(map[int64]*ServerState, len(srv))
		for id, s := range srv {
			c := *s
			c.Status, c.OfflineSince = "online", time.Time{}
			states[id] = &c
		}
		for _, o := range outages {
			if t.Before(o.reached) || !t.Before(o.end) {
				continue
			}
			st := states[o.server]
			if st == nil {
				st = &ServerState{ID: o.server, Name: fmt.Sprintf("server %d", o.server)}
				states[o.server] = st
			}
			st.Status, st.OfflineSince = "offline", o.since
		}
		record(tr.step(r, def.Evaluate(r, &World{Now: t, Servers: states}), t))
	}
	return nil
}

// testInfraWorld loads the stored infrastructure state for a test and
// replaces the session-based notes.
func (e *Engine) testInfraWorld(ctx context.Context, r *Rule, w *World, res *TestResult) error {
	res.Scanned = 0
	if e.infra == nil {
		res.Notes = []string{"Infrastructure monitoring is not running, so there is nothing to evaluate."}
		return nil
	}
	hosts, probes, err := loadInfra(ctx, e.infra)
	if err != nil {
		return err
	}
	w.Hosts, w.Probes = hosts, probes
	if r.Condition == CondProbeFailures {
		res.Scanned = len(probes)
		res.Notes = []string{"Evaluated against the current status of every probe check. Hold time and cooldown are not applied in a test."}
	} else {
		res.Scanned = len(w.hosts(r))
		res.Notes = []string{"Evaluated against the latest sample of every agent that reported within its last three report intervals. Hold time and cooldown are not applied in a test."}
	}
	res.Notes = append(res.Notes, "Nothing was sent or changed. Actions show what the rule would do with the current settings.")
	return nil
}
