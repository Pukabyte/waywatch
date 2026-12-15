package reports

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/analytics"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/notify"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

// Deliverer sends a pre-rendered message to one notification channel.
// *notify.Service implements it.
type Deliverer interface {
	DeliverMessage(ctx context.Context, channelID int64, m *notify.Message, attempts int) notify.MessageResult
}

// MessageKind is the delivery log trigger and webhook event of reports.
const MessageKind = "scheduled_report"

// Options bounds the scheduler. Zero values use the defaults.
type Options struct {
	Tick          time.Duration // how often due reports are checked (default 30s)
	CatchUp       time.Duration // missed runs younger than this still run late (default 12h)
	Attempts      int           // delivery attempts per channel for scheduled runs (default 3)
	MaxConcurrent int           // runs at the same time (default 2)
	PruneInterval time.Duration // run history pruning (default 1h)
}

func (o *Options) defaults() {
	if o.Tick <= 0 {
		o.Tick = 30 * time.Second
	}
	if o.CatchUp <= 0 {
		o.CatchUp = 12 * time.Hour
	}
	if o.Attempts <= 0 {
		o.Attempts = 3
	}
	if o.MaxConcurrent <= 0 {
		o.MaxConcurrent = 2
	}
	if o.PruneInterval <= 0 {
		o.PruneInterval = time.Hour
	}
}

// Service manages report definitions, builds reports and runs the schedule.
type Service struct {
	st   *store
	b    *builder
	send Deliverer
	log  *slog.Logger
	opts Options
	now  func() time.Time

	wake    chan struct{}
	sem     chan struct{}
	mu      sync.Mutex
	running map[int64]bool
	wg      sync.WaitGroup
}

// New creates the service. prov may be nil (recently added is then
// reported as unavailable).
func New(db *database.DB, an *analytics.Service, srv *servers.Store, prov ProviderSource, send Deliverer, log *slog.Logger, opts Options) *Service {
	opts.defaults()
	s := &Service{st: &store{db: db}, send: send, log: log, opts: opts, now: time.Now,
		wake: make(chan struct{}, 1), sem: make(chan struct{}, opts.MaxConcurrent), running: map[int64]bool{}}
	s.b = &builder{an: an, servers: srv, prov: prov, now: func() time.Time { return s.now() }}
	return s
}

// ---------------------------------------------------------------- definitions

// List returns every report.
func (s *Service) List(ctx context.Context) ([]*Report, error) { return s.st.list(ctx) }

// Get returns one report.
func (s *Service) Get(ctx context.Context, id int64) (*Report, error) { return s.st.get(ctx, id) }

func (s *Service) nextRun(in *Input) *int64 {
	if !*in.Enabled {
		return nil
	}
	n := in.Schedule.Next(s.now()).UnixMilli()
	return &n
}

// Create validates and stores a new report.
func (s *Service) Create(ctx context.Context, in Input) (*Report, error) {
	if err := in.normalize(); err != nil {
		return nil, err
	}
	id, err := s.st.create(ctx, &in, s.nextRun(&in), s.now().UnixMilli())
	if err != nil {
		return nil, err
	}
	s.poke()
	return s.st.get(ctx, id)
}

// Update replaces a report. The next run is recomputed from now.
func (s *Service) Update(ctx context.Context, id int64, in Input) (*Report, error) {
	if err := in.normalize(); err != nil {
		return nil, err
	}
	if err := s.st.update(ctx, id, &in, s.nextRun(&in), s.now().UnixMilli()); err != nil {
		return nil, err
	}
	s.poke()
	return s.st.get(ctx, id)
}

// Delete removes a report and its run history.
func (s *Service) Delete(ctx context.Context, id int64) error { return s.st.delete(ctx, id) }

// Runs lists a report's run history, newest first.
func (s *Service) Runs(ctx context.Context, reportID, before int64, limit int) ([]*Run, error) {
	if _, err := s.st.get(ctx, reportID); err != nil {
		return nil, err
	}
	return s.st.runs(ctx, reportID, before, limit)
}

// Run returns one run of a report.
func (s *Service) Run(ctx context.Context, reportID, runID int64) (*Run, error) {
	return s.st.run(ctx, reportID, runID)
}

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// ---------------------------------------------------------------- building

// Build validates in and builds its data for period p, limited to the
// caller's server scope (nil = every server). Channels are not required.
func (s *Service) Build(ctx context.Context, in Input, p Period, scope []int64) (*Data, error) {
	en := false
	in.Enabled = &en
	if err := in.normalize(); err != nil {
		return nil, err
	}
	return s.b.build(ctx, &in, p, scope)
}

// CurrentPeriod is the period a report run now would cover.
func (s *Service) CurrentPeriod(in Input) (Period, error) {
	loc, err := LoadZone(in.Schedule.Timezone)
	if err != nil {
		return Period{}, invalid("schedule.timezone: %v", err)
	}
	kind := in.Range
	if kind == "" {
		kind = defaultRange(in.Schedule.Frequency)
	}
	return PeriodFor(kind, s.now(), loc), nil
}

// BuildReport builds a stored report for the period it would cover now,
// or for the period of one of its runs.
func (s *Service) BuildReport(ctx context.Context, r *Report, run *Run, scope []int64) (*Data, error) {
	in := r.input()
	p, err := s.CurrentPeriod(in)
	if err != nil {
		return nil, err
	}
	if run != nil {
		loc, err := LoadZone(run.Timezone)
		if err != nil {
			loc = time.UTC
		}
		p.From, p.To = time.UnixMilli(run.RangeFrom).In(loc), time.UnixMilli(run.RangeTo).In(loc)
		p.Timezone = loc.String()
		p.Label = periodLabel(p.Kind, p.From, p.To)
		in.Schedule.Timezone = p.Timezone
	}
	d, err := s.Build(ctx, in, p, scope)
	if err != nil {
		return nil, err
	}
	d.ReportID = r.ID
	return d, nil
}

// Message renders d for delivery: the HTML document with the logo as an
// inline image, a plain-text summary and highlights.
func Message(d *Data) (*notify.Message, error) {
	html, err := RenderHTML(d, LogoCID)
	if err != nil {
		return nil, err
	}
	lead, text, fields := RenderSummary(d)
	m := &notify.Message{Kind: MessageKind, Title: d.Title + " – " + d.Period.Label, Text: text, Lead: lead, Fields: fields, HTML: html,
		Data: map[string]any{"report": d}, At: d.GeneratedAt}
	if d.Branding.ShowLogo {
		m.Inline = []notify.InlineImage{{ContentID: logoCID, ContentType: "image/png", Data: logoPNG}}
	}
	// In-app notifications without a server are visible to every account
	// with notifications.view, including accounts limited to other servers,
	// so only single-server reports carry their figures in-app.
	if len(d.Servers) == 1 && !d.AllServers {
		m.ServerID, m.ServerName = d.Servers[0].ID, d.Servers[0].Name
	} else {
		m.InAppText = fmt.Sprintf("The report \"%s\" for %s was sent. Open Reports in Waywatch to view or download it.", d.Name, d.Period.Label)
	}
	return m, nil
}

// ---------------------------------------------------------------- running

func (s *Service) claim(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running[id] {
		return false
	}
	s.running[id] = true
	return true
}

func (s *Service) release(id int64) {
	s.mu.Lock()
	delete(s.running, id)
	s.mu.Unlock()
}

// SendNow builds and sends a report for the period it would cover now. It
// makes one delivery attempt per channel and returns the finished run.
func (s *Service) SendNow(ctx context.Context, id int64, actor string) (*Run, error) {
	r, err := s.st.get(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(r.ChannelIDs) == 0 {
		return nil, invalid("this report has no channels; add one to send it")
	}
	if !s.claim(id) {
		return nil, ErrBusy
	}
	defer s.release(id)
	p, err := s.CurrentPeriod(r.input())
	if err != nil {
		return nil, err
	}
	return s.execute(ctx, r, p, TriggerManual, nil, actor, 1), nil
}

// execute builds and delivers a report and records the run.
func (s *Service) execute(ctx context.Context, r *Report, p Period, trigger string, scheduledAt *int64, actor string, attempts int) *Run {
	start := s.now()
	run := &Run{ReportID: r.ID, Trigger: trigger, Status: RunRunning, ScheduledAt: scheduledAt, StartedAt: start.UnixMilli(),
		RangeFrom: p.From.UnixMilli(), RangeTo: p.To.UnixMilli(), Timezone: p.Timezone, Deliveries: []notify.MessageResult{}, Actor: actor}
	var err error
	if run.ID, err = s.st.startRun(dbctx(ctx), run); err != nil {
		s.log.Warn("record report run", "report_id", r.ID, "err", err)
	}
	finish := func() *Run {
		end := s.now()
		fin, dur := end.UnixMilli(), end.Sub(start).Milliseconds()
		run.FinishedAt, run.DurationMS = &fin, &dur
		if run.ID > 0 {
			if err := s.st.finishRun(dbctx(ctx), run); err != nil {
				s.log.Warn("record report run", "report_id", r.ID, "err", err)
			}
		}
		return run
	}
	in := r.input()
	en := false
	in.Enabled = &en
	if err := in.normalize(); err != nil {
		run.Status, run.Error = RunFailed, "invalid report: "+err.Error()
		return finish()
	}
	d, err := s.b.build(ctx, &in, p, nil)
	if err != nil {
		run.Status, run.Error = RunFailed, "building the report failed: "+err.Error()
		s.log.Warn("build report", "report_id", r.ID, "err", err)
		return finish()
	}
	d.ReportID = r.ID
	msg, err := Message(d)
	if err != nil {
		run.Status, run.Error = RunFailed, "rendering the report failed: "+err.Error()
		return finish()
	}
	results := make([]notify.MessageResult, len(r.ChannelIDs))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, ch := range r.ChannelIDs {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = s.send.DeliverMessage(ctx, ch, msg, attempts)
		}()
	}
	wg.Wait()
	run.Deliveries = results
	ok := 0
	for _, res := range results {
		if res.OK {
			ok++
		}
	}
	switch {
	case ok == len(results):
		run.Status = RunSent
	case ok == 0:
		run.Status, run.Error = RunFailed, "no channel accepted the report"
	default:
		run.Status, run.Error = RunPartial, fmt.Sprintf("%d of %d channels failed", len(results)-ok, len(results))
	}
	return finish()
}

// dbctx keeps final bookkeeping writes working while shutting down.
func dbctx(ctx context.Context) context.Context {
	if ctx.Err() != nil {
		return context.WithoutCancel(ctx)
	}
	return ctx
}

// ---------------------------------------------------------------- scheduler

// Start launches the scheduler; it stops when ctx ends. Call Wait after.
func (s *Service) Start(ctx context.Context) error {
	if err := s.st.abandonRunning(ctx, s.now().UnixMilli()); err != nil {
		return err
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.loop(ctx)
	}()
	return nil
}

// Wait blocks until the scheduler and every run it started have stopped.
func (s *Service) Wait() { s.wg.Wait() }

func (s *Service) loop(ctx context.Context) {
	tick := time.NewTicker(s.opts.Tick)
	defer tick.Stop()
	prune := time.NewTicker(s.opts.PruneInterval)
	defer prune.Stop()
	s.checkDue(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.checkDue(ctx)
		case <-s.wake:
			s.checkDue(ctx)
		case <-prune.C:
			if err := s.st.prune(ctx, s.now()); err != nil && ctx.Err() == nil {
				s.log.Warn("prune report runs", "err", err)
			}
		}
	}
}

// checkDue starts every due report. Runs missed by more than CatchUp (for
// example while Waywatch was stopped) are recorded as skipped instead.
func (s *Service) checkDue(ctx context.Context) {
	now := s.now()
	due, err := s.st.due(ctx, now.UnixMilli())
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("load due reports", "err", err)
		}
		return
	}
	for _, r := range due {
		if ctx.Err() != nil {
			return
		}
		scheduled := *r.NextRunAt
		next := r.Schedule.Next(now).UnixMilli()
		advanced, err := s.st.advance(ctx, r.ID, scheduled, &next)
		if err != nil || !advanced {
			continue
		}
		loc, err := LoadZone(r.Schedule.Timezone)
		if err != nil {
			loc = time.UTC
		}
		p := PeriodFor(r.Range, time.UnixMilli(scheduled), loc)
		if now.Sub(time.UnixMilli(scheduled)) > s.opts.CatchUp {
			s.skip(ctx, r, p, scheduled)
			continue
		}
		if !s.claim(r.ID) {
			s.skipBusy(ctx, r, p, scheduled)
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer s.release(r.ID)
			select {
			case s.sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-s.sem }()
			run := s.execute(ctx, r, p, TriggerSchedule, &scheduled, "", s.opts.Attempts)
			if run.Status != RunSent {
				s.log.Warn("scheduled report not fully delivered", "report_id", r.ID, "status", run.Status, "err", run.Error)
			}
		}()
	}
}

func (s *Service) skip(ctx context.Context, r *Report, p Period, scheduled int64) {
	now := s.now().UnixMilli()
	zero := int64(0)
	run := &Run{ReportID: r.ID, Trigger: TriggerSchedule, Status: RunSkipped, ScheduledAt: &scheduled, StartedAt: now, FinishedAt: &now, DurationMS: &zero,
		RangeFrom: p.From.UnixMilli(), RangeTo: p.To.UnixMilli(), Timezone: p.Timezone, Deliveries: []notify.MessageResult{},
		Error: fmt.Sprintf("Missed: Waywatch was not running at the scheduled time, and runs more than %s late are skipped.", s.opts.CatchUp)}
	s.recordOnly(ctx, run)
}

func (s *Service) skipBusy(ctx context.Context, r *Report, p Period, scheduled int64) {
	now := s.now().UnixMilli()
	zero := int64(0)
	run := &Run{ReportID: r.ID, Trigger: TriggerSchedule, Status: RunSkipped, ScheduledAt: &scheduled, StartedAt: now, FinishedAt: &now, DurationMS: &zero,
		RangeFrom: p.From.UnixMilli(), RangeTo: p.To.UnixMilli(), Timezone: p.Timezone, Deliveries: []notify.MessageResult{},
		Error: "Skipped: the report was still running when it was due again."}
	s.recordOnly(ctx, run)
}

func (s *Service) recordOnly(ctx context.Context, run *Run) {
	var err error
	if run.ID, err = s.st.startRun(ctx, run); err == nil {
		err = s.st.finishRun(ctx, run)
	}
	if err != nil && ctx.Err() == nil {
		s.log.Warn("record report run", "report_id", run.ReportID, "err", err)
	}
}

// IsValidation reports whether err is a user-facing validation error and
// returns its message.
func IsValidation(err error) (string, bool) {
	var ve *ValidationError
	if errors.As(err, &ve) {
		return ve.Msg, true
	}
	return "", false
}
