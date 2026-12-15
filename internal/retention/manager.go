package retention

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

// Settings keys in the settings table.
const (
	settingPolicies = "retention.policies" // {"<key>": days}; absent keys use the default
	settingLastRun  = "retention.last_run" // Report of the latest run
)

// MaxDays is the longest period that can be chosen for any policy (100 years).
const MaxDays = 36500

// ErrRunning is returned when a pruning run or compaction is already in progress.
var ErrRunning = errors.New("a retention run or database compaction is already in progress")

// ConfirmationError is returned by Update when a change would delete data
// and was not confirmed. Changes lists every change with its preview.
type ConfirmationError struct {
	Changes []Change
}

func (e *ConfirmationError) Error() string {
	return "this change deletes existing data at the next retention run; review the preview and confirm"
}

// ValidationError is an invalid policy change.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// Manager stores retention choices and runs the pruning job.
type Manager struct {
	db  *database.DB
	log *slog.Logger
	// BatchSize is the number of rows each pruning statement touches.
	BatchSize int
	// BatchPause is the pause between batches, giving other writers a turn.
	BatchPause time.Duration
	// Now is the clock; tests replace it.
	Now func() time.Time

	busy sync.Mutex // held by a run or a compaction
}

// NewManager creates a manager.
func NewManager(db *database.DB, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.Default()
	}
	return &Manager{db: db, log: log, BatchSize: 1000, BatchPause: 20 * time.Millisecond, Now: time.Now}
}

// PolicyState is a policy with its effective period, as shown to administrators.
type PolicyState struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Group       string `json:"group"`
	Unit        string `json:"unit"`
	Action      string `json:"action"`
	Note        string `json:"note,omitempty"`
	// Days is the effective period; 0 keeps forever.
	Days        int  `json:"days"`
	DefaultDays int  `json:"default_days"`
	MinDays     int  `json:"min_days"`
	MaxDays     int  `json:"max_days"`
	Fixed       bool `json:"fixed"`
	// Customized is true when an administrator chose Days.
	Customized bool `json:"customized"`
	// Due is how many rows the next run would affect; nil when counting failed.
	Due *int64 `json:"due"`
}

// Change is one proposed policy change with what it would do.
type Change struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Unit  string `json:"unit"`
	From  int    `json:"from_days"`
	To    int    `json:"to_days"`
	// Shorter is true when the new period keeps less data than the old one.
	Shorter bool `json:"shorter"`
	// Due is how many rows the next run would affect with the new period.
	Due int64 `json:"due"`
}

func (m *Manager) loadChoices(ctx context.Context) (map[string]int, error) {
	out := map[string]int{}
	var raw string
	err := m.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, settingPolicies).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("retention settings are corrupt: %w", err)
	}
	return out, nil
}

func (m *Manager) putSetting(ctx context.Context, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = m.db.W.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, key, string(b), m.Now().UnixMilli())
	return err
}

// effective returns the period that applies to p given the stored choices.
func effective(p Policy, choices map[string]int) (int, bool) {
	if p.Fixed {
		return p.DefaultDays, false
	}
	if d, ok := choices[p.Key]; ok && valid(p, d) == nil {
		return d, true
	}
	return p.DefaultDays, false
}

func valid(p Policy, days int) error {
	switch {
	case p.Fixed:
		return &ValidationError{p.Label + " cannot be changed."}
	case days < 0 || days > MaxDays:
		return &ValidationError{fmt.Sprintf("%s: choose 0 (keep forever) or 1 to %d days.", p.Label, MaxDays)}
	case days == 0 && p.MaxDays > 0:
		return &ValidationError{fmt.Sprintf("%s is kept at most %d days; choose a period of %d to %d days.", p.Label, p.MaxDays, p.MinDays, p.MaxDays)}
	case days > 0 && days < p.MinDays:
		return &ValidationError{fmt.Sprintf("%s must be kept at least %d days.", p.Label, p.MinDays)}
	case p.MaxDays > 0 && days > p.MaxDays:
		return &ValidationError{fmt.Sprintf("%s is kept at most %d days.", p.Label, p.MaxDays)}
	}
	return nil
}

func (m *Manager) cutoff(days int) int64 {
	return m.Now().UnixMilli() - int64(days)*DayMS
}

// due counts what pruning p with days would affect. Policies pruned by
// their owning module have nothing due for this job.
func (m *Manager) due(ctx context.Context, p Policy, days int) (int64, error) {
	if days <= 0 || p.OwnerPrunes {
		return 0, nil
	}
	return p.Count(ctx, m.db.R, m.cutoff(days))
}

// Policies returns every policy with its effective period and due count.
func (m *Manager) Policies(ctx context.Context) ([]PolicyState, error) {
	choices, err := m.loadChoices(ctx)
	if err != nil {
		return nil, err
	}
	var out []PolicyState
	for _, p := range Policies() {
		days, custom := effective(p, choices)
		st := PolicyState{Key: p.Key, Label: p.Label, Description: p.Description, Group: p.Group, Unit: p.Unit, Action: p.Action,
			Note: p.Note, Days: days, DefaultDays: p.DefaultDays, MinDays: p.MinDays, MaxDays: p.MaxDays, Fixed: p.Fixed, Customized: custom}
		if n, err := m.due(ctx, p, days); err == nil {
			st.Due = &n
		} else if ctx.Err() != nil {
			return nil, ctx.Err()
		} else {
			m.log.Warn("retention: count due rows", "policy", p.Key, "err", err)
		}
		out = append(out, st)
	}
	return out, nil
}

// Preview describes what changes would do without saving them. A nil value
// resets the policy to its default.
func (m *Manager) Preview(ctx context.Context, changes map[string]*int) ([]Change, error) {
	choices, err := m.loadChoices(ctx)
	if err != nil {
		return nil, err
	}
	for k := range changes {
		if _, ok := Lookup(k); !ok {
			return nil, &ValidationError{"Unknown retention policy " + k + "."}
		}
	}
	out := []Change{}
	for _, p := range Policies() {
		v, ok := changes[p.Key]
		if !ok {
			continue
		}
		to := p.DefaultDays
		if v != nil {
			to = *v
		}
		if err := valid(p, to); err != nil {
			return nil, err
		}
		from, _ := effective(p, choices)
		n, err := m.due(ctx, p, to)
		if err != nil {
			return nil, err
		}
		out = append(out, Change{Key: p.Key, Label: p.Label, Unit: p.Unit, From: from, To: to,
			Shorter: to > 0 && (from == 0 || to < from), Due: n})
	}
	return out, nil
}

// Update saves changes (nil resets to the default). A change that shortens
// a period and would delete existing rows is refused with a
// ConfirmationError unless confirm is set, so nothing is deleted without
// the administrator seeing how much first.
func (m *Manager) Update(ctx context.Context, changes map[string]*int, confirm bool) ([]Change, error) {
	preview, err := m.Preview(ctx, changes)
	if err != nil {
		return nil, err
	}
	if !confirm {
		for _, c := range preview {
			if c.Shorter && c.Due > 0 {
				return nil, &ConfirmationError{Changes: preview}
			}
		}
	}
	choices, err := m.loadChoices(ctx)
	if err != nil {
		return nil, err
	}
	for k, v := range changes {
		if v == nil {
			delete(choices, k)
		} else {
			choices[k] = *v
		}
	}
	if err := m.putSetting(ctx, settingPolicies, choices); err != nil {
		return nil, err
	}
	return preview, nil
}

// Result is what one policy did in a run.
type Result struct {
	Key        string `json:"key"`
	Label      string `json:"label"`
	Action     string `json:"action"`
	Days       int    `json:"days"`
	Affected   int64  `json:"affected"`
	Batches    int    `json:"batches"`
	DurationMS int64  `json:"duration_ms"`
	Error      string `json:"error,omitempty"`
}

// Report describes one pruning run.
type Report struct {
	Trigger        string   `json:"trigger"` // schedule or manual
	StartedAt      int64    `json:"started_at"`
	FinishedAt     int64    `json:"finished_at"`
	Results        []Result `json:"results"`
	ReclaimedBytes int64    `json:"reclaimed_bytes"`
	Error          string   `json:"error,omitempty"`
}

// Run prunes every policy with a finite period, except those their owning
// module prunes. trigger is recorded in the report ("schedule" or "manual").
func (m *Manager) Run(ctx context.Context, trigger string) (*Report, error) {
	if !m.busy.TryLock() {
		return nil, ErrRunning
	}
	defer m.busy.Unlock()
	choices, err := m.loadChoices(ctx)
	if err != nil {
		return nil, err
	}
	rep := &Report{Trigger: trigger, StartedAt: m.Now().UnixMilli(), Results: []Result{}}
	for _, p := range Policies() {
		days, _ := effective(p, choices)
		if days <= 0 || p.OwnerPrunes {
			continue
		}
		res := m.prune(ctx, p, days)
		rep.Results = append(rep.Results, res)
		if ctx.Err() != nil {
			break
		}
	}
	rep.ReclaimedBytes = m.releaseFreePages(ctx)
	rep.FinishedAt = m.Now().UnixMilli()
	if ctx.Err() != nil {
		rep.Error = "interrupted: " + ctx.Err().Error()
	}
	var total int64
	for _, r := range rep.Results {
		total += r.Affected
		if r.Error != "" {
			m.log.Warn("retention: policy failed", "policy", r.Key, "err", r.Error)
		}
	}
	if total > 0 {
		m.log.Info("retention run finished", "trigger", trigger, "affected", total, "ms", rep.FinishedAt-rep.StartedAt)
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := m.putSetting(sctx, settingLastRun, rep); err != nil {
		m.log.Warn("retention: store run report", "err", err)
	}
	return rep, nil
}

// prune runs one policy batch by batch until nothing is left.
func (m *Manager) prune(ctx context.Context, p Policy, days int) Result {
	start := time.Now()
	res := Result{Key: p.Key, Label: p.Label, Action: p.Action, Days: days}
	cutoff := m.cutoff(days)
	batch := max(m.BatchSize, 1)
	for {
		n, err := p.Prune(ctx, m.db.W, cutoff, batch)
		res.Affected += n
		res.Batches++
		if err != nil {
			res.Error = err.Error()
			break
		}
		if n < int64(batch) {
			break
		}
		if m.BatchPause > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(m.BatchPause):
			}
		}
		if ctx.Err() != nil {
			res.Error = ctx.Err().Error()
			break
		}
	}
	res.DurationMS = time.Since(start).Milliseconds()
	return res
}

// releaseFreePages returns freed pages to the file system when the database
// uses incremental auto-vacuum (set by Compact). Otherwise SQLite reuses the
// free pages for new rows and the file keeps its size.
func (m *Manager) releaseFreePages(ctx context.Context) int64 {
	var mode, pageSize, before, after int64
	if err := m.db.W.QueryRowContext(ctx, `PRAGMA auto_vacuum`).Scan(&mode); err != nil || mode != 2 {
		return 0
	}
	_ = m.db.W.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&pageSize)
	_ = m.db.W.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&before)
	if before == 0 {
		return 0
	}
	if _, err := m.db.W.ExecContext(ctx, `PRAGMA incremental_vacuum`); err != nil {
		m.log.Warn("retention: incremental vacuum", "err", err)
		return 0
	}
	_ = m.db.W.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&after)
	return (before - after) * pageSize
}

// LastRun returns the report of the latest run, or nil.
func (m *Manager) LastRun(ctx context.Context) (*Report, error) {
	var raw string
	err := m.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, settingLastRun).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rep Report
	if err := json.Unmarshal([]byte(raw), &rep); err != nil {
		return nil, nil
	}
	return &rep, nil
}

// Schedule runs the job after first and then every interval until ctx ends.
func (m *Manager) Schedule(ctx context.Context, first, every time.Duration) {
	t := time.NewTimer(first)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if _, err := m.Run(ctx, "schedule"); err != nil && !errors.Is(err, ErrRunning) && ctx.Err() == nil {
				m.log.Error("retention run failed", "err", err)
			}
			t.Reset(every)
		}
	}
}
