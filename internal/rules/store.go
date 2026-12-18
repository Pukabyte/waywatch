package rules

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

// ErrNotFound is returned for unknown rule ids.
var ErrNotFound = errors.New("rule not found")

// Log entry statuses.
const (
	StatusTriggered = "triggered" // actions ran (or were attempted)
	StatusDryRun    = "dry_run"   // nothing ran; the actions say what would have happened
	StatusCooldown  = "cooldown"  // suppressed by the cooldown
)

// Action result statuses.
const (
	ResDone    = "done"
	ResQueued  = "queued"
	ResWould   = "would"
	ResSkipped = "skipped"
	ResFailed  = "failed"
)

// ActionResult is what happened (or would happen) for one action and target.
type ActionResult struct {
	Kind      ActionKind `json:"kind"`
	Status    string     `json:"status"`
	Reason    string     `json:"reason,omitempty"`
	Target    string     `json:"target,omitempty"`
	ServerID  int64      `json:"server_id,omitempty"`
	SessionID string     `json:"session_id,omitempty"`
}

// LogDetails are the measured values of a log entry.
type LogDetails struct {
	Value       float64   `json:"value"`
	Threshold   float64   `json:"threshold"`
	Unit        string    `json:"unit"`
	HeldSeconds int       `json:"held_seconds,omitempty"`
	Sessions    []Session `json:"sessions"`
}

// LogEntry is one row of the rules activity log.
type LogEntry struct {
	ID         int64          `json:"id"`
	TS         int64          `json:"ts"`
	RuleID     *int64         `json:"rule_id"`
	RuleName   string         `json:"rule_name"`
	Condition  ConditionKind  `json:"condition"`
	ServerID   *int64         `json:"server_id"`
	SubjectKey string         `json:"subject_key"`
	Subject    string         `json:"subject"`
	Status     string         `json:"status"`
	Summary    string         `json:"summary"`
	Details    LogDetails     `json:"details"`
	Actions    []ActionResult `json:"actions"`
}

// Settings are the global enforcement switches. Both are off by default.
type Settings struct {
	AllowMessages bool   `json:"allow_messages"`
	AllowStops    bool   `json:"allow_stops"`
	UpdatedAt     int64  `json:"updated_at,omitempty"`
	UpdatedBy     string `json:"updated_by,omitempty"`
}

// allows reports whether the global switch for k is on.
func (s Settings) allows(k ActionKind) bool {
	switch k {
	case ActMessage:
		return s.AllowMessages
	case ActStop:
		return s.AllowStops
	}
	return true
}

const settingsKey = "rules.enforcement"

// logMaxRows caps the activity log. The age limit is the rule_events
// retention policy (see retention.go).
const logMaxRows = 20000

// Store persists rules, the activity log and the enforcement settings.
type Store struct{ db *database.DB }

// NewStore creates a store.
func NewStore(db *database.DB) *Store { return &Store{db: db} }

const ruleCols = `r.id,r.name,r.description,r.enabled,r.condition,r.params,r.filters,r.exceptions,r.actions,r.hold_seconds,
	r.cooldown_seconds,r.dry_run,r.enforce,r.enforce_account_id,COALESCE(a.username,''),r.created_at,r.updated_at`

func scanRule(row interface{ Scan(...any) error }) (*Rule, error) {
	var r Rule
	var params, filters, exceptions, actions string
	var acct sql.NullInt64
	if err := row.Scan(&r.ID, &r.Name, &r.Description, &r.Enabled, &r.Condition, &params, &filters, &exceptions, &actions,
		&r.HoldSeconds, &r.CooldownSeconds, &r.DryRun, &r.Enforce, &acct, &r.EnforceAccount, &r.CreatedAt, &r.UpdatedAt); err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(params), &r.Params)
	_ = json.Unmarshal([]byte(filters), &r.Filters)
	_ = json.Unmarshal([]byte(exceptions), &r.Exceptions)
	_ = json.Unmarshal([]byte(actions), &r.Actions)
	if r.Params == nil {
		r.Params = Params{}
	}
	if r.Actions == nil {
		r.Actions = []Action{}
	}
	if acct.Valid {
		r.EnforceAccountID = &acct.Int64
	}
	r.compile()
	return &r, nil
}

// List returns every rule.
func (s *Store) List(ctx context.Context) ([]*Rule, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+ruleCols+` FROM rules r LEFT JOIN accounts a ON a.id=r.enforce_account_id ORDER BY r.name COLLATE NOCASE, r.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Rule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Get returns one rule.
func (s *Store) Get(ctx context.Context, id int64) (*Rule, error) {
	r, err := scanRule(s.db.R.QueryRowContext(ctx, `SELECT `+ruleCols+` FROM rules r LEFT JOIN accounts a ON a.id=r.enforce_account_id WHERE r.id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return r, err
}

func ruleArgs(r *Rule) []any {
	j := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	var acct any
	if r.Enforce && r.EnforceAccountID != nil {
		acct = *r.EnforceAccountID
	}
	return []any{r.Name, r.Description, r.Enabled, string(r.Condition), j(r.Params), j(r.Filters), j(r.Exceptions), j(r.Actions),
		r.HoldSeconds, r.CooldownSeconds, r.DryRun, r.Enforce, acct}
}

// Create stores a new rule and returns its id.
func (s *Store) Create(ctx context.Context, r *Rule) (int64, error) {
	now := database.NowMS()
	res, err := s.db.W.ExecContext(ctx, `INSERT INTO rules(name,description,enabled,condition,params,filters,exceptions,actions,hold_seconds,
		cooldown_seconds,dry_run,enforce,enforce_account_id,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		append(ruleArgs(r), now, now)...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Update replaces a rule. updated_at always increases: it identifies the rule
// version that stored alert state belongs to, so an edit within the same
// millisecond as the previous write must still count as a new version.
func (s *Store) Update(ctx context.Context, id int64, r *Rule) error {
	res, err := s.db.W.ExecContext(ctx, `UPDATE rules SET name=?,description=?,enabled=?,condition=?,params=?,filters=?,exceptions=?,actions=?,
		hold_seconds=?,cooldown_seconds=?,dry_run=?,enforce=?,enforce_account_id=?,updated_at=MAX(?, updated_at+1) WHERE id=?`,
		append(ruleArgs(r), database.NowMS(), id)...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Delete removes a rule. Its log entries are kept.
func (s *Store) Delete(ctx context.Context, id int64) error {
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM rules WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Settings returns the global enforcement switches (both off when unset).
func (s *Store) Settings(ctx context.Context) (Settings, error) {
	var v string
	err := s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, settingsKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return Settings{}, nil
	}
	if err != nil {
		return Settings{}, err
	}
	var st Settings
	if err := json.Unmarshal([]byte(v), &st); err != nil {
		// A corrupt value must never turn enforcement on.
		return Settings{}, nil
	}
	return st, nil
}

// SaveSettings stores the global enforcement switches.
func (s *Store) SaveSettings(ctx context.Context, st Settings) error {
	b, _ := json.Marshal(st)
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, settingsKey, string(b), st.UpdatedAt)
	return err
}

func (s *Store) insertLog(ctx context.Context, e *LogEntry) (int64, error) {
	d, _ := json.Marshal(e.Details)
	a, _ := json.Marshal(e.Actions)
	res, err := s.db.W.ExecContext(ctx, `INSERT INTO rule_events(ts,rule_id,rule_name,condition,server_id,subject_key,subject,status,summary,details,actions)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`, e.TS, database.NullInt(e.RuleID), e.RuleName, string(e.Condition), database.NullInt(e.ServerID),
		e.SubjectKey, truncate(e.Subject, 300), e.Status, truncate(e.Summary, 1000), string(d), string(a))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) updateLogActions(ctx context.Context, id int64, actions []ActionResult) error {
	a, _ := json.Marshal(actions)
	_, err := s.db.W.ExecContext(ctx, `UPDATE rule_events SET actions=? WHERE id=?`, string(a), id)
	return err
}

// LogFilter selects log entries.
type LogFilter struct {
	RuleID int64
	Status string
	Before int64 // id
	Limit  int
	// Scope limits entries to these servers; nil means every server.
	// Entries not tied to one server are hidden from scoped accounts.
	Scope []int64
}

// ListLog returns log entries, newest first.
func (s *Store) ListLog(ctx context.Context, f LogFilter) ([]LogEntry, error) {
	q := `SELECT id,ts,rule_id,rule_name,condition,server_id,subject_key,subject,status,summary,details,actions FROM rule_events WHERE 1=1`
	var args []any
	if f.RuleID > 0 {
		q += ` AND rule_id=?`
		args = append(args, f.RuleID)
	}
	if f.Status != "" {
		q += ` AND status=?`
		args = append(args, f.Status)
	}
	if f.Before > 0 {
		q += ` AND id<?`
		args = append(args, f.Before)
	}
	if f.Scope != nil {
		if len(f.Scope) == 0 {
			return []LogEntry{}, nil
		}
		q += ` AND server_id IN (?` + strings.Repeat(",?", len(f.Scope)-1) + `)`
		for _, id := range f.Scope {
			args = append(args, id)
		}
	}
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, f.Limit)
	rows, err := s.db.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LogEntry{}
	for rows.Next() {
		var e LogEntry
		var rid, sid sql.NullInt64
		var details, actions string
		if err := rows.Scan(&e.ID, &e.TS, &rid, &e.RuleName, &e.Condition, &sid, &e.SubjectKey, &e.Subject, &e.Status, &e.Summary, &details, &actions); err != nil {
			return nil, err
		}
		if rid.Valid {
			e.RuleID = &rid.Int64
		}
		if sid.Valid {
			e.ServerID = &sid.Int64
		}
		_ = json.Unmarshal([]byte(details), &e.Details)
		_ = json.Unmarshal([]byte(actions), &e.Actions)
		if e.Details.Sessions == nil {
			e.Details.Sessions = []Session{}
		}
		if e.Actions == nil {
			e.Actions = []ActionResult{}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// prune applies the row cap to the activity log.
func (s *Store) prune(ctx context.Context) error {
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM rule_events WHERE id <= (SELECT id FROM rule_events ORDER BY id DESC LIMIT 1 OFFSET ?)`, logMaxRows)
	return err
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }
