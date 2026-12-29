package diagnostics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/servers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
)

// Options tunes the service. Zero values use the defaults.
type Options struct {
	SampleFlush        time.Duration // how often transcoder samples are written (default 1m)
	ResultsPerEndpoint int           // newest results kept per endpoint (default 50)
	RunCooldown        time.Duration // minimum time between runs of one endpoint (default 30s)
	MaxConcurrentRuns  int           // endpoint tests running at once (default 2); a comparison holds one slot
	CompareCooldown    time.Duration // minimum time between manual comparisons of one group (default 60s)
	// ComparisonsPerGroup is how many comparisons a group keeps at most
	// (default 500), whatever the retention period.
	ComparisonsPerGroup int
	// ScheduleTick is how often due scheduled comparisons are looked for
	// (default 1m); negative turns scheduled comparisons off.
	ScheduleTick time.Duration
	// SlowSpeed: a transcoder sample below this speed counts as slower
	// than real time (default 0.9, leaving room for rounding in what the
	// servers report).
	SlowSpeed float64
}

func (o *Options) defaults() {
	def := func(p *time.Duration, v time.Duration) {
		if *p <= 0 {
			*p = v
		}
	}
	def(&o.SampleFlush, time.Minute)
	def(&o.RunCooldown, 30*time.Second)
	def(&o.CompareCooldown, time.Minute)
	if o.ScheduleTick == 0 {
		o.ScheduleTick = time.Minute
	}
	if o.ComparisonsPerGroup <= 0 {
		o.ComparisonsPerGroup = 500
	}
	if o.ResultsPerEndpoint <= 0 {
		o.ResultsPerEndpoint = 50
	}
	if o.MaxConcurrentRuns <= 0 {
		o.MaxConcurrentRuns = 2
	}
	if o.SlowSpeed <= 0 {
		o.SlowSpeed = 0.9
	}
}

// Service is the diagnostics service.
type Service struct {
	db      *database.DB
	hub     *events.Hub
	servers *servers.Store
	log     *slog.Logger
	opts    Options
	now     func() time.Time
	runner  *Runner

	aggMu sync.Mutex
	agg   map[int64]*sampleAgg

	runMu   sync.Mutex
	running map[int64]bool
	lastRun map[int64]time.Time
	runSem  chan struct{}

	groupRunning map[int64]bool
	lastCompare  map[int64]time.Time
	probes       ProbeSource // remote probe results for regional comparisons (optional)

	wg sync.WaitGroup
}

// NewService creates the service. version is sent as part of the test
// User-Agent.
func NewService(db *database.DB, hub *events.Hub, srv *servers.Store, log *slog.Logger, version string, opts Options) *Service {
	opts.defaults()
	return &Service{db: db, hub: hub, servers: srv, log: log, opts: opts, now: time.Now,
		runner: &Runner{UserAgent: "Waywatch-diagnostics/" + version},
		agg:    map[int64]*sampleAgg{}, running: map[int64]bool{}, lastRun: map[int64]time.Time{}, runSem: make(chan struct{}, opts.MaxConcurrentRuns),
		groupRunning: map[int64]bool{}, lastCompare: map[int64]time.Time{}}
}

// Start runs the transcoder sample collector and the scheduler of endpoint
// group comparisons. Stored samples and results are pruned by the retention
// job (see retention.go).
func (s *Service) Start(ctx context.Context) {
	if s.opts.ScheduleTick > 0 {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			t := time.NewTicker(s.opts.ScheduleTick)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					s.runScheduled(ctx)
				}
			}
		}()
	}
	sub := s.hub.Subscribe(128, func(e events.Event) bool { return e.Topic == events.TopicSessions })
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer sub.Close()
		flush := time.NewTicker(s.opts.SampleFlush)
		defer flush.Stop()
		for {
			select {
			case <-ctx.Done():
				fctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				s.flush(fctx, true)
				cancel()
				return
			case e, ok := <-sub.C:
				if !ok {
					return
				}
				if snap, ok := e.Data.(*sessions.ServerSnapshot); ok {
					s.observe(ctx, snap, e.At)
				}
			case <-flush.C:
				s.flush(ctx, false)
			}
		}
	}()
}

// Wait blocks until the collector has stopped.
func (s *Service) Wait() { s.wg.Wait() }

// ---------------------------------------------------------------- transcoder samples

type sampleAgg struct {
	serverID int64
	s        Samples
	sum      float64
	dirty    bool
	seen     time.Time
}

func (s *Service) observe(ctx context.Context, snap *sessions.ServerSnapshot, at time.Time) {
	if at.IsZero() {
		at = s.now()
	}
	for i := range snap.Sessions {
		ls := &snap.Sessions[i]
		if ls.PlayID == 0 || ls.Transcode == nil || (ls.Method != providers.MethodTranscode && ls.Method != providers.MethodDirectStream) {
			continue
		}
		s.sample(ctx, snap.ServerID, ls, at)
	}
}

func (s *Service) sample(ctx context.Context, serverID int64, ls *sessions.LiveSession, at time.Time) {
	s.aggMu.Lock()
	defer s.aggMu.Unlock()
	a := s.agg[ls.PlayID]
	if a == nil {
		a = &sampleAgg{serverID: serverID}
		if prev, sum, err := s.loadSamples(ctx, ls.PlayID); err == nil && prev != nil {
			a.s, a.sum = *prev, sum
		} else {
			a.s.FirstTS = at.UnixMilli()
		}
		s.agg[ls.PlayID] = a
	}
	t := at.UnixMilli()
	a.seen, a.dirty = at, true
	a.s.LastTS = t
	a.s.Samples++
	tc := ls.Transcode
	if tc.HWAccel != "" {
		a.s.HWAccel = tc.HWAccel
	}
	if tc.CPUUsage != nil && (a.s.MaxCPU == nil || *tc.CPUUsage > *a.s.MaxCPU) {
		v := *tc.CPUUsage
		a.s.MaxCPU = &v
	}
	if ls.State != providers.StatePlaying {
		return // a paused transcoder's speed says nothing
	}
	if tc.Speed != nil && *tc.Speed >= 0 {
		sp := *tc.Speed
		a.s.SpeedSamples++
		a.sum += sp
		if a.s.MinSpeed == nil || sp < *a.s.MinSpeed {
			a.s.MinSpeed = &sp
		}
		if sp < s.opts.SlowSpeed {
			a.s.SlowSamples++
			if a.s.SlowFirstTS == nil {
				a.s.SlowFirstTS = &t
			}
			last := t
			a.s.SlowLastTS = &last
		}
	}
	if tc.Progress != nil && ls.Item.DurationMS > 0 {
		lead := int64(*tc.Progress/100*float64(ls.Item.DurationMS)) - ls.PositionMS
		a.s.LeadSamples++
		if a.s.MinLeadMS == nil || lead < *a.s.MinLeadMS {
			a.s.MinLeadMS = &lead
		}
	}
}

func (s *Service) loadSamples(ctx context.Context, playID int64) (*Samples, float64, error) {
	var sm Samples
	var sum float64
	var minSpeed, maxCPU sql.NullFloat64
	var slowFirst, slowLast, minLead sql.NullInt64
	err := s.db.R.QueryRowContext(ctx, `SELECT first_ts,last_ts,samples,speed_samples,slow_samples,min_speed,sum_speed,slow_first_ts,slow_last_ts,lead_samples,min_lead_ms,max_cpu,hw_accel
		FROM diag_play_samples WHERE play_id=?`, playID).Scan(&sm.FirstTS, &sm.LastTS, &sm.Samples, &sm.SpeedSamples, &sm.SlowSamples, &minSpeed, &sum,
		&slowFirst, &slowLast, &sm.LeadSamples, &minLead, &maxCPU, &sm.HWAccel)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	if minSpeed.Valid {
		sm.MinSpeed = &minSpeed.Float64
	}
	if maxCPU.Valid {
		sm.MaxCPU = &maxCPU.Float64
	}
	if slowFirst.Valid {
		sm.SlowFirstTS = &slowFirst.Int64
	}
	if slowLast.Valid {
		sm.SlowLastTS = &slowLast.Int64
	}
	if minLead.Valid {
		sm.MinLeadMS = &minLead.Int64
	}
	if sm.SpeedSamples > 0 {
		avg := sum / float64(sm.SpeedSamples)
		sm.AvgSpeed = &avg
	}
	return &sm, sum, nil
}

func nf(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func ni(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

// flush writes changed aggregates and forgets plays not seen for a while.
func (s *Service) flush(ctx context.Context, all bool) {
	s.aggMu.Lock()
	type row struct {
		id  int64
		a   sampleAgg
		sum float64
	}
	var rows []row
	now := s.now()
	for id, a := range s.agg {
		if a.dirty {
			rows = append(rows, row{id, *a, a.sum})
			a.dirty = false
		}
		if all || now.Sub(a.seen) > 10*time.Minute {
			delete(s.agg, id)
		}
	}
	s.aggMu.Unlock()
	for _, r := range rows {
		sm := r.a.s
		_, err := s.db.W.ExecContext(ctx, `INSERT INTO diag_play_samples(play_id,server_id,first_ts,last_ts,samples,speed_samples,slow_samples,min_speed,sum_speed,slow_first_ts,slow_last_ts,lead_samples,min_lead_ms,max_cpu,hw_accel)
			SELECT ?,?,?,?,?,?,?,?,?,?,?,?,?,?,? WHERE EXISTS (SELECT 1 FROM plays WHERE id=?)
			ON CONFLICT(play_id) DO UPDATE SET last_ts=excluded.last_ts, samples=excluded.samples, speed_samples=excluded.speed_samples,
			slow_samples=excluded.slow_samples, min_speed=excluded.min_speed, sum_speed=excluded.sum_speed, slow_first_ts=excluded.slow_first_ts,
			slow_last_ts=excluded.slow_last_ts, lead_samples=excluded.lead_samples, min_lead_ms=excluded.min_lead_ms, max_cpu=excluded.max_cpu, hw_accel=excluded.hw_accel`,
			r.id, r.a.serverID, sm.FirstTS, sm.LastTS, sm.Samples, sm.SpeedSamples, sm.SlowSamples, nf(sm.MinSpeed), r.sum, ni(sm.SlowFirstTS), ni(sm.SlowLastTS),
			sm.LeadSamples, ni(sm.MinLeadMS), nf(sm.MaxCPU), sm.HWAccel, r.id)
		if err != nil && ctx.Err() == nil {
			s.log.Warn("store transcoder samples", "play_id", r.id, "err", err)
		}
	}
}

// ---------------------------------------------------------------- play diagnosis

const playCols = `p.id,p.server_id,COALESCE(s.name,''),p.user_name,p.title,p.series_title,p.item_type,p.client,p.app_version,p.device_name,p.device_id,p.is_remote,
	p.started_at,p.stopped_at,p.last_seen_at,p.state,p.outcome,p.end_reason,p.play_method,p.video_decision,p.audio_decision,p.transcode_reasons,p.hw_accel,
	p.container,p.source_video_codec,p.source_audio_codec,p.source_height,p.source_bitrate,p.stream_video_codec,p.stream_audio_codec,p.stream_height,p.stream_bitrate,
	p.subtitle_codec,p.subtitle_burn_in,p.watched_ms,p.source`

func scanPlay(row interface{ Scan(...any) error }, extra ...any) (*Play, error) {
	var p Play
	var reasons string
	var deviceID, stopped, srcBitrate, strBitrate sql.NullInt64
	var remote, burn sql.NullBool
	var outcome sql.NullString
	var srcH, strH sql.NullInt64
	dest := []any{&p.ID, &p.ServerID, &p.ServerName, &p.UserName, &p.Title, &p.SeriesTitle, &p.ItemType, &p.Client, &p.ClientVersion, &p.DeviceName, &deviceID, &remote,
		&p.StartedAt, &stopped, &p.LastSeenAt, &p.State, &outcome, &p.EndReason, &p.Method, &p.VideoDecision, &p.AudioDecision, &reasons, &p.HWAccel,
		&p.Container, &p.SourceVideoCodec, &p.SourceAudioCodec, &srcH, &srcBitrate, &p.StreamVideoCodec, &p.StreamAudioCodec, &strH, &strBitrate,
		&p.SubtitleCodec, &burn, &p.WatchedMS, &p.Source}
	if err := row.Scan(append(dest, extra...)...); err != nil {
		return nil, err
	}
	p.Reasons = []string{}
	_ = json.Unmarshal([]byte(reasons), &p.Reasons)
	if deviceID.Valid {
		p.DeviceID = &deviceID.Int64
	}
	if remote.Valid {
		p.IsRemote = &remote.Bool
	}
	if stopped.Valid {
		p.StoppedAt = &stopped.Int64
	}
	if outcome.Valid {
		p.Outcome = &outcome.String
	}
	if srcH.Valid {
		v := int(srcH.Int64)
		p.SourceHeight = &v
	}
	if strH.Valid {
		v := int(strH.Int64)
		p.StreamHeight = &v
	}
	if srcBitrate.Valid {
		p.SourceBitrate = &srcBitrate.Int64
	}
	if strBitrate.Valid {
		p.StreamBitrate = &strBitrate.Int64
	}
	if burn.Valid {
		p.SubtitleBurnIn = &burn.Bool
	}
	return &p, nil
}

// TimelineItem is one entry of a play's diagnostic timeline.
type TimelineItem struct {
	TS       int64          `json:"ts"`
	Source   string         `json:"source"` // play, server_check, incident, maintenance, transcoder
	Kind     string         `json:"kind"`
	Label    string         `json:"label"`
	Detail   string         `json:"detail,omitempty"`
	Severity string         `json:"severity"`
	Data     map[string]any `json:"data,omitempty"`
}

// PlayDiagnosis is the per-play report.
type PlayDiagnosis struct {
	Play      *Play          `json:"play"`
	Findings  []Finding      `json:"findings"`
	Timeline  []TimelineItem `json:"timeline"`
	Samples   *Samples       `json:"transcoder"`
	Checks    CheckSummary   `json:"checks"`
	Generated int64          `json:"generated_at"`
}

// CheckSummary summarizes Waywatch's polls during the play.
type CheckSummary struct {
	Total        int    `json:"total"`
	Failed       int    `json:"failed"`
	ObservedFrom string `json:"observed_from"`
}

func scopeAllows(scope []int64, id int64) bool { return scope == nil || slices.Contains(scope, id) }

// DiagnosePlay builds the per-play report.
func (s *Service) DiagnosePlay(ctx context.Context, playID int64, scope []int64) (*PlayDiagnosis, error) {
	p, err := scanPlay(s.db.R.QueryRowContext(ctx, `SELECT `+playCols+` FROM plays p LEFT JOIN servers s ON s.id=p.server_id WHERE p.id=?`, playID))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !scopeAllows(scope, p.ServerID)) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	in := PlayInput{Play: *p}

	rows, err := s.db.R.QueryContext(ctx, `SELECT ts, kind, position_ms, details FROM play_events WHERE play_id=? ORDER BY ts, id LIMIT 2000`, playID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var e Event
		var pos sql.NullInt64
		var d string
		if err := rows.Scan(&e.TS, &e.Kind, &pos, &d); err != nil {
			rows.Close()
			return nil, err
		}
		if pos.Valid {
			e.PositionMS = &pos.Int64
		}
		e.Details = map[string]any{}
		_ = json.Unmarshal([]byte(d), &e.Details)
		in.Events = append(in.Events, e)
	}
	rows.Close()

	end := p.End()
	rows, err = s.db.R.QueryContext(ctx, `SELECT ts, ok, latency_ms, error FROM server_checks WHERE server_id=? AND ts>=? AND ts<=? ORDER BY ts LIMIT 20000`,
		p.ServerID, p.StartedAt, end)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var c Check
		var lat sql.NullInt64
		if err := rows.Scan(&c.TS, &c.OK, &lat, &c.Error); err != nil {
			rows.Close()
			return nil, err
		}
		if lat.Valid {
			c.LatencyMS = &lat.Int64
		}
		in.Checks = append(in.Checks, c)
	}
	rows.Close()

	if sm, _, err := s.loadSamples(ctx, playID); err != nil {
		return nil, err
	} else if sm != nil {
		in.Samples = sm
	}
	s.aggMu.Lock()
	if a := s.agg[playID]; a != nil { // fresher than the last flush
		cp := a.s
		if cp.SpeedSamples > 0 {
			avg := a.sum / float64(cp.SpeedSamples)
			cp.AvgSpeed = &avg
		}
		in.Samples = &cp
	}
	s.aggMu.Unlock()

	rows, err = s.db.R.QueryContext(ctx, `SELECT i.id, i.title, i.origin, i.started_at, i.resolved_at FROM incidents i
		WHERE (NOT EXISTS (SELECT 1 FROM incident_servers x WHERE x.incident_id=i.id) OR i.id IN (SELECT incident_id FROM incident_servers WHERE server_id=?))
		AND i.started_at<=? AND (i.resolved_at IS NULL OR i.resolved_at>=?) ORDER BY i.started_at LIMIT 20`, p.ServerID, end, p.StartedAt)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r IncidentRef
		var res sql.NullInt64
		if err := rows.Scan(&r.ID, &r.Title, &r.Origin, &r.StartedAt, &res); err != nil {
			rows.Close()
			return nil, err
		}
		if res.Valid {
			r.ResolvedAt = &res.Int64
		}
		in.Incidents = append(in.Incidents, r)
	}
	rows.Close()

	d := &PlayDiagnosis{Play: p, Findings: AnalyzePlay(in), Samples: in.Samples, Generated: s.now().UnixMilli(),
		Checks: CheckSummary{Total: len(in.Checks), ObservedFrom: ObservedFrom}}
	for _, c := range in.Checks {
		if !c.OK {
			d.Checks.Failed++
		}
	}
	d.Timeline, err = s.timeline(ctx, in)
	if err != nil {
		return nil, err
	}
	// Empty lists are sent as [] rather than null.
	if d.Findings == nil {
		d.Findings = []Finding{}
	}
	if d.Timeline == nil {
		d.Timeline = []TimelineItem{}
	}
	return d, nil
}

var eventLabels = map[string]string{
	"start": "Playback started", "pause": "Paused", "resume": "Resumed", "seek": "Seeked", "stop": "Stopped",
	"method_change": "Playback method changed", "stall_suspected": "Position stopped advancing (suspected stall, not confirmed)",
	"gap": "Observation gap", "stale": "No longer reported",
}

func (s *Service) timeline(ctx context.Context, in PlayInput) ([]TimelineItem, error) {
	p := &in.Play
	items := []TimelineItem{}
	for _, e := range in.Events {
		label := eventLabels[e.Kind]
		if label == "" {
			label = e.Kind
		}
		sev := SevInfo
		switch e.Kind {
		case "stall_suspected", "gap":
			sev = SevWarning
		}
		it := TimelineItem{TS: e.TS, Source: "play", Kind: e.Kind, Label: label, Severity: sev, Data: e.Details}
		if e.PositionMS != nil {
			it.Detail = "at " + clock(*e.PositionMS)
		}
		items = append(items, it)
	}
	// Poll transitions only: the first failure and the first success after.
	prevOK := true
	for _, c := range in.Checks {
		switch {
		case !c.OK && prevOK:
			items = append(items, TimelineItem{TS: c.TS, Source: "server_check", Kind: "unreachable", Label: "Waywatch could not reach the server",
				Detail: c.Error, Severity: SevProblem})
		case c.OK && !prevOK:
			it := TimelineItem{TS: c.TS, Source: "server_check", Kind: "reachable", Label: "Server reachable again", Severity: SevInfo}
			if c.LatencyMS != nil {
				it.Detail = fmt.Sprintf("poll took %d ms", *c.LatencyMS)
			}
			items = append(items, it)
		}
		prevOK = c.OK
	}
	for _, inc := range in.Incidents {
		items = append(items, TimelineItem{TS: inc.StartedAt, Source: "incident", Kind: "incident_opened", Label: "Incident opened: " + inc.Title,
			Severity: SevWarning, Data: map[string]any{"incident_id": inc.ID}})
		if inc.ResolvedAt != nil {
			items = append(items, TimelineItem{TS: *inc.ResolvedAt, Source: "incident", Kind: "incident_resolved", Label: "Incident resolved: " + inc.Title,
				Severity: SevInfo, Data: map[string]any{"incident_id": inc.ID}})
		}
	}
	end := p.End()
	rows, err := s.db.R.QueryContext(ctx, `SELECT title, starts_at, ends_at, server_ids FROM maintenance_windows WHERE starts_at<=? AND ends_at>=? LIMIT 20`, end, p.StartedAt)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var title string
		var from, to int64
		var ids sql.NullString
		if err := rows.Scan(&title, &from, &to, &ids); err != nil {
			rows.Close()
			return nil, err
		}
		if ids.Valid {
			var list []int64
			_ = json.Unmarshal([]byte(ids.String), &list)
			if !slices.Contains(list, p.ServerID) {
				continue
			}
		}
		items = append(items, TimelineItem{TS: from, Source: "maintenance", Kind: "maintenance_start", Label: "Maintenance window started: " + title, Severity: SevInfo},
			TimelineItem{TS: to, Source: "maintenance", Kind: "maintenance_end", Label: "Maintenance window ended: " + title, Severity: SevInfo})
	}
	rows.Close()
	if sm := in.Samples; sm != nil && sm.SlowFirstTS != nil {
		items = append(items, TimelineItem{TS: *sm.SlowFirstTS, Source: "transcoder", Kind: "slow_first", Label: "Transcoder first seen below real time", Severity: SevWarning})
		if sm.SlowLastTS != nil && *sm.SlowLastTS != *sm.SlowFirstTS {
			items = append(items, TimelineItem{TS: *sm.SlowLastTS, Source: "transcoder", Kind: "slow_last", Label: "Transcoder last seen below real time", Severity: SevWarning})
		}
	}
	slices.SortStableFunc(items, func(a, b TimelineItem) int {
		switch {
		case a.TS < b.TS:
			return -1
		case a.TS > b.TS:
			return 1
		}
		return 0
	})
	if len(items) > 500 {
		items = items[:500]
	}
	return items, nil
}

// ---------------------------------------------------------------- overview

// OverviewFilter selects plays for the overview.
type OverviewFilter struct {
	From, To int64
	ServerID int64
	Scope    []int64
}

// FlaggedPlay is a play with at least one finding.
type FlaggedPlay struct {
	ID         int64    `json:"id"`
	ServerID   int64    `json:"server_id"`
	ServerName string   `json:"server_name"`
	StartedAt  int64    `json:"started_at"`
	UserName   string   `json:"user_name"`
	Title      string   `json:"title"`
	Series     string   `json:"series_title"`
	Client     string   `json:"client"`
	DeviceName string   `json:"device_name"`
	Method     string   `json:"play_method"`
	Codes      []string `json:"codes"`
	Severity   string   `json:"severity"`
}

// OverviewSummary are headline counts.
type OverviewSummary struct {
	Plays          int  `json:"plays"`
	Converted      int  `json:"converted"` // direct stream or transcode
	WithStalls     int  `json:"with_suspected_stalls"`
	SlowTranscodes int  `json:"slow_transcodes"`
	Interrupted    int  `json:"interrupted_by_server"`
	SpeedSampled   int  `json:"with_transcoder_samples"`
	Truncated      bool `json:"truncated"`
}

// Overview is the aggregate report.
type Overview struct {
	From         int64                `json:"from"`
	To           int64                `json:"to"`
	Summary      OverviewSummary      `json:"summary"`
	Findings     []Finding            `json:"findings"`
	Flagged      []FlaggedPlay        `json:"flagged_plays"`
	Availability []ServerAvailability `json:"availability"`
	ObservedFrom string               `json:"observed_from"`
}

const maxOverviewPlays = 20000

// Overview analyses every play that started in the window.
func (s *Service) Overview(ctx context.Context, f OverviewFilter) (*Overview, error) {
	where := []string{"p.started_at>=?", "p.started_at<?", "p.state<>'short'"}
	args := []any{f.From, f.To}
	if f.ServerID > 0 {
		where, args = append(where, "p.server_id=?"), append(args, f.ServerID)
	}
	if f.Scope != nil {
		w, a := inScope("p.server_id", f.Scope)
		where, args = append(where, w), append(args, a...)
	}
	// Server availability is independent of the plays; read it meanwhile.
	var avail []ServerAvailability
	var availErr error
	var wg sync.WaitGroup
	wg.Go(func() { avail, availErr = s.availability(ctx, f) })
	list, fss, truncated, err := s.overviewPlays(ctx, strings.Join(where, " AND "), args)
	wg.Wait()
	if err != nil {
		return nil, err
	}
	if availErr != nil {
		return nil, availErr
	}
	ov := &Overview{From: f.From, To: f.To, Findings: []Finding{}, Flagged: []FlaggedPlay{}, Availability: avail, ObservedFrom: ObservedFrom}
	ov.Summary.Truncated = truncated
	for i := range list {
		r := &list[i]
		ov.Summary.Plays++
		if isTranscoding(&r.Play) {
			ov.Summary.Converted++
		}
		if r.Stalls > 0 {
			ov.Summary.WithStalls++
		}
		if r.EndReason == "server_offline" {
			ov.Summary.Interrupted++
		}
		if r.Samples != nil && r.Samples.SpeedSamples > 0 {
			ov.Summary.SpeedSampled++
		}
		if slowNotAhead(r.Samples) {
			ov.Summary.SlowTranscodes++
		}
		fs := fss[i]
		var codes []string
		for _, f := range fs {
			if f.Code == "incomplete_observation" || f.Code == "method_changed" {
				continue
			}
			codes = append(codes, f.Code)
		}
		if len(codes) > 0 && len(ov.Flagged) < 200 {
			ov.Flagged = append(ov.Flagged, FlaggedPlay{ID: r.ID, ServerID: r.ServerID, ServerName: r.ServerName, StartedAt: r.StartedAt,
				UserName: r.UserName, Title: r.Title, Series: r.SeriesTitle, Client: r.Client, DeviceName: r.DeviceName, Method: r.Method,
				Codes: codes, Severity: WorstSeverity(fs)})
		}
	}
	ov.Findings = AnalyzeAggregate(list, ov.Availability)
	if ov.Findings == nil {
		ov.Findings = []Finding{}
	}
	return ov, nil
}

// overviewChunk is the most plays one overview query reads; larger windows
// are read in parallel parts on the read pool.
const overviewChunk = 2500

// overviewPlays returns the newest maxOverviewPlays plays matching where
// (newest first; plays starting at the same instant newest id first), the
// per-play findings of each, and whether there were more. The ids are read
// first from the start time index; the plays themselves, which is most of
// the cost, are then read and analysed in parallel parts. A play deleted
// between the two steps is left out.
func (s *Service) overviewPlays(ctx context.Context, where string, args []any) ([]PlayRow, [][]Finding, bool, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT p.id FROM plays p WHERE `+where+` ORDER BY p.started_at DESC, p.id DESC LIMIT ?`,
		append(slices.Clip(args), maxOverviewPlays+1)...)
	if err != nil {
		return nil, nil, false, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, nil, false, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, false, err
	}
	truncated := len(ids) > maxOverviewPlays
	if truncated {
		ids = ids[:maxOverviewPlays]
	}
	pos := make(map[int64]int, len(ids))
	for i, id := range ids {
		pos[id] = i
	}
	list := make([]PlayRow, len(ids))
	fss := make([][]Finding, len(ids))
	found := make([]bool, len(ids))
	size := max(min(overviewChunk, (len(ids)+database.ReadConns()-1)/database.ReadConns()), 500)
	var errs []error
	var mu sync.Mutex
	var wg sync.WaitGroup
	for lo := 0; lo < len(ids); lo += size {
		chunk := ids[lo:min(lo+size, len(ids))]
		wg.Go(func() {
			if err := s.overviewRows(ctx, chunk, func(r PlayRow) {
				i := pos[r.ID]
				list[i], fss[i], found[i] = r, AnalyzePlay(quickInput(&r)), true
			}); err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, nil, false, err
	}
	n := 0
	for i := range list {
		if found[i] {
			list[n], fss[n] = list[i], fss[i]
			n++
		}
	}
	return list[:n], fss[:n], truncated, nil
}

// overviewRows reads the plays with the given ids, in no particular order,
// with their flagged event counts and transcoder samples.
func (s *Service) overviewRows(ctx context.Context, ids []int64, fn func(PlayRow)) error {
	idList := make([]byte, 0, len(ids)*8+2)
	idList = append(idList, '[')
	for i, id := range ids {
		if i > 0 {
			idList = append(idList, ',')
		}
		idList = strconv.AppendInt(idList, id, 10)
	}
	idList = append(idList, ']')
	q := `SELECT ` + playCols + `,
		(SELECT group_concat(e.kind) FROM play_events e WHERE e.play_id=p.id AND e.kind IN ('stall_suspected', 'gap', 'method_change')),
		d.speed_samples, d.slow_samples, d.min_speed, d.sum_speed, d.min_lead_ms, d.max_cpu, d.hw_accel, d.slow_first_ts, d.slow_last_ts
		FROM plays p LEFT JOIN servers s ON s.id=p.server_id LEFT JOIN diag_play_samples d ON d.play_id=p.id
		WHERE p.id IN (SELECT value FROM json_each(?))`
	rows, err := s.db.R.QueryContext(ctx, q, string(idList))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r PlayRow
		var speedN, slowN sql.NullInt64
		var minSpeed, sum, maxCPU sql.NullFloat64
		var minLead, slowFirst, slowLast sql.NullInt64
		var hw, flags sql.NullString
		p, err := scanPlay(rows, &flags, &speedN, &slowN, &minSpeed, &sum, &minLead, &maxCPU, &hw, &slowFirst, &slowLast)
		if err != nil {
			return err
		}
		r.Play = *p
		// One read of the play's flagged events (index play_events_flags)
		// instead of one per kind.
		if flags.Valid {
			for _, k := range strings.Split(flags.String, ",") {
				switch k {
				case "stall_suspected":
					r.Stalls++
				case "gap":
					r.Gaps++
				case "method_change":
					r.MethodChanges++
				}
			}
		}
		if speedN.Valid {
			sm := &Samples{SpeedSamples: int(speedN.Int64), SlowSamples: int(slowN.Int64), HWAccel: hw.String}
			if minSpeed.Valid {
				sm.MinSpeed = &minSpeed.Float64
			}
			if sum.Valid && sm.SpeedSamples > 0 {
				avg := sum.Float64 / float64(sm.SpeedSamples)
				sm.AvgSpeed = &avg
			}
			if minLead.Valid {
				sm.MinLeadMS = &minLead.Int64
			}
			if maxCPU.Valid {
				sm.MaxCPU = &maxCPU.Float64
			}
			if slowFirst.Valid {
				sm.SlowFirstTS = &slowFirst.Int64
			}
			if slowLast.Valid {
				sm.SlowLastTS = &slowLast.Int64
			}
			r.Samples = sm
		}
		fn(r)
	}
	return rows.Err()
}

// quickInput builds a per-play input from aggregate counts, for flagging
// plays in the overview without loading every event.
func quickInput(r *PlayRow) PlayInput {
	in := PlayInput{Play: r.Play, Samples: r.Samples}
	for i := 0; i < r.Stalls; i++ {
		in.Events = append(in.Events, Event{Kind: "stall_suspected"})
	}
	for i := 0; i < r.Gaps; i++ {
		in.Events = append(in.Events, Event{Kind: "gap"})
	}
	return in
}

func (s *Service) availability(ctx context.Context, f OverviewFilter) ([]ServerAvailability, error) {
	list, err := s.servers.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []ServerAvailability{}
	for _, sv := range list {
		if (f.ServerID > 0 && sv.ID != f.ServerID) || !scopeAllows(f.Scope, sv.ID) {
			continue
		}
		a := ServerAvailability{ServerID: sv.ID, ServerName: sv.Name}
		if err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(1-ok),0) FROM server_checks WHERE server_id=? AND ts>=? AND ts<?`,
			sv.ID, f.From, f.To).Scan(&a.Checks, &a.Failed); err != nil {
			return nil, err
		}
		if err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM incidents i JOIN incident_servers x ON x.incident_id=i.id
			WHERE x.server_id=? AND i.started_at<? AND (i.resolved_at IS NULL OR i.resolved_at>=?)`, sv.ID, f.To, f.From).Scan(&a.Incidents); err != nil {
			return nil, err
		}
		if err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM plays WHERE server_id=? AND started_at>=? AND started_at<? AND end_reason='server_offline'`,
			sv.ID, f.From, f.To).Scan(&a.InterruptedPlays); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}
