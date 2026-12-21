package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

// Errors returned by the store.
var (
	ErrChannelNotFound = errors.New("notification channel not found")
	ErrRuleNotFound    = errors.New("notification rule not found")
)

// ValidationError is a user-facing input error.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(format, a...)} }

// Store persists channels, rules, the delivery log and in-app notifications.
type Store struct {
	db  *database.DB
	box *security.SecretBox
}

// NewStore creates a store.
func NewStore(db *database.DB, box *security.SecretBox) *Store { return &Store{db: db, box: box} }

// ---------------------------------------------------------------- channels

// Channel is a configured destination, safe to return from the API: secret
// values are never included, only which secret fields are set.
type Channel struct {
	ID           int64           `json:"id"`
	Name         string          `json:"name"`
	Kind         Kind            `json:"kind"`
	Enabled      bool            `json:"enabled"`
	Config       json.RawMessage `json:"config"`
	HasSecret    bool            `json:"has_secret"`
	SecretFields []string        `json:"secret_fields"`
	QuietHours   QuietHours      `json:"quiet_hours"`
	CreatedAt    int64           `json:"created_at"`
	UpdatedAt    int64           `json:"updated_at"`
}

// ChannelInput creates or replaces a channel. On update, secret fields that
// are empty or absent keep their stored value; list fields to remove in
// ClearSecrets.
type ChannelInput struct {
	Name         string            `json:"name"`
	Kind         Kind              `json:"kind"`
	Enabled      *bool             `json:"enabled"`
	Config       json.RawMessage   `json:"config"`
	Secret       map[string]string `json:"secret"`
	ClearSecrets []string          `json:"clear_secrets"`
	QuietHours   *QuietHours       `json:"quiet_hours"`
}

const channelCols = `id,name,kind,enabled,config,secret_enc,quiet_hours,created_at,updated_at`

func (s *Store) scanChannel(row interface{ Scan(...any) error }) (*Channel, map[string]string, error) {
	var c Channel
	var cfg, quiet string
	var enc []byte
	if err := row.Scan(&c.ID, &c.Name, &c.Kind, &c.Enabled, &cfg, &enc, &quiet, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return nil, nil, err
	}
	c.Config = json.RawMessage(cfg)
	_ = json.Unmarshal([]byte(quiet), &c.QuietHours)
	sec, err := s.openSecret(enc)
	if err != nil {
		return nil, nil, fmt.Errorf("channel %d secret: %w", c.ID, err)
	}
	c.SecretFields = []string{}
	for k, v := range sec {
		if v != "" {
			c.SecretFields = append(c.SecretFields, k)
		}
	}
	sort.Strings(c.SecretFields)
	c.HasSecret = len(c.SecretFields) > 0
	return &c, sec, nil
}

func (s *Store) openSecret(enc []byte) (map[string]string, error) {
	sec := map[string]string{}
	if len(enc) == 0 {
		return sec, nil
	}
	pt, err := s.box.Open(enc)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(pt, &sec); err != nil {
		return nil, err
	}
	return sec, nil
}

func (s *Store) sealSecret(sec map[string]string) ([]byte, error) {
	clean := map[string]string{}
	for k, v := range sec {
		if v != "" {
			clean[k] = v
		}
	}
	if len(clean) == 0 {
		return nil, nil
	}
	b, err := json.Marshal(clean)
	if err != nil {
		return nil, err
	}
	return s.box.Seal(b)
}

// ListChannels returns every channel.
func (s *Store) ListChannels(ctx context.Context) ([]*Channel, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+channelCols+` FROM notification_channels ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Channel{}
	for rows.Next() {
		c, _, err := s.scanChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetChannel returns one channel without secrets.
func (s *Store) GetChannel(ctx context.Context, id int64) (*Channel, error) {
	c, _, err := s.channelWithSecret(ctx, id)
	return c, err
}

func (s *Store) channelWithSecret(ctx context.Context, id int64) (*Channel, map[string]string, error) {
	c, sec, err := s.scanChannel(s.db.R.QueryRowContext(ctx, `SELECT `+channelCols+` FROM notification_channels WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrChannelNotFound
	}
	return c, sec, err
}

// channelDriver loads a channel and builds its driver (for sending).
func (s *Store) channelDriver(ctx context.Context, id int64) (*Channel, driver, map[string]string, error) {
	c, sec, err := s.channelWithSecret(ctx, id)
	if err != nil {
		return nil, nil, nil, err
	}
	d, err := newDriver(c.Kind, c.Config, sec)
	if err != nil {
		return nil, nil, nil, err
	}
	// validate also normalizes (for example trims host names).
	if err := d.validate(); err != nil {
		return nil, nil, nil, fmt.Errorf("invalid channel settings: %w", err)
	}
	return c, d, sec, nil
}

// normalizeChannel validates in and returns the config JSON, the quiet
// hours JSON and the merged secret.
func normalizeChannel(in *ChannelInput, old map[string]string) (string, string, map[string]string, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 100 {
		return "", "", nil, invalid("name must be 1 to 100 characters")
	}
	spec := kinds[in.Kind]
	if spec == nil {
		return "", "", nil, invalid("kind must be one of discord, slack, teams, telegram, email, gotify, ntfy, pushover, matrix, webhook, inapp, browser_push")
	}
	allowed := secretKeys(in.Kind)
	sec := map[string]string{}
	for k, v := range old {
		sec[k] = v
	}
	for k, v := range in.Secret {
		if !slices.Contains(allowed, k) {
			return "", "", nil, invalid("secret: unknown field %q for %s", k, in.Kind)
		}
		if v = strings.TrimSpace(v); v != "" {
			if len(v) > 4096 {
				return "", "", nil, invalid("secret: %s is too long", k)
			}
			sec[k] = v
		}
	}
	for _, k := range in.ClearSecrets {
		if !slices.Contains(allowed, k) {
			return "", "", nil, invalid("clear_secrets: unknown field %q for %s", k, in.Kind)
		}
		delete(sec, k)
	}
	cfg := in.Config
	if len(cfg) == 0 || string(cfg) == "null" {
		cfg = json.RawMessage("{}")
	}
	if len(cfg) > 16<<10 {
		return "", "", nil, invalid("config is too large")
	}
	d, err := newDriver(in.Kind, cfg, sec)
	if err != nil {
		return "", "", nil, invalid("%v", err)
	}
	if err := d.validate(); err != nil {
		return "", "", nil, invalid("%v", err)
	}
	// Re-encode the validated config so stored JSON is canonical.
	var anyCfg map[string]any
	if err := json.Unmarshal(cfg, &anyCfg); err != nil {
		return "", "", nil, invalid("config must be a JSON object")
	}
	cb, _ := json.Marshal(anyCfg)
	q := QuietHours{}
	if in.QuietHours != nil {
		q = *in.QuietHours
	}
	if _, err := q.compile(); err != nil {
		return "", "", nil, invalid("%v", err)
	}
	qb, _ := json.Marshal(q)
	return string(cb), string(qb), sec, nil
}

// CreateChannel validates and inserts a channel.
func (s *Store) CreateChannel(ctx context.Context, in ChannelInput) (int64, error) {
	cfg, quiet, sec, err := normalizeChannel(&in, nil)
	if err != nil {
		return 0, err
	}
	enc, err := s.sealSecret(sec)
	if err != nil {
		return 0, err
	}
	enabled := in.Enabled == nil || *in.Enabled
	now := database.NowMS()
	res, err := s.db.W.ExecContext(ctx, `INSERT INTO notification_channels(name,kind,enabled,config,secret_enc,quiet_hours,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?)`, in.Name, in.Kind, enabled, cfg, enc, quiet, now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateChannel replaces a channel's settings. The kind cannot change.
func (s *Store) UpdateChannel(ctx context.Context, id int64, in ChannelInput) error {
	c, old, err := s.channelWithSecret(ctx, id)
	if err != nil {
		return err
	}
	if in.Kind == "" {
		in.Kind = c.Kind
	}
	if in.Kind != c.Kind {
		return invalid("the kind of an existing channel cannot be changed")
	}
	cfg, quiet, sec, err := normalizeChannel(&in, old)
	if err != nil {
		return err
	}
	enc, err := s.sealSecret(sec)
	if err != nil {
		return err
	}
	enabled := c.Enabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	_, err = s.db.W.ExecContext(ctx, `UPDATE notification_channels SET name=?, enabled=?, config=?, secret_enc=?, quiet_hours=?, updated_at=? WHERE id=?`,
		in.Name, enabled, cfg, enc, quiet, database.NowMS(), id)
	return err
}

// DeleteChannel removes a channel; rules lose it as a target.
func (s *Store) DeleteChannel(ctx context.Context, id int64) error {
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM notification_channels WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrChannelNotFound
	}
	return nil
}

// ---------------------------------------------------------------- rules

// Escalation sends a second notification to extra channels when a server is
// still offline after AfterMinutes. It fires at most once per outage.
type Escalation struct {
	AfterMinutes int     `json:"after_minutes"`
	ChannelIDs   []int64 `json:"channel_ids"`
}

// Rule routes one trigger to channels.
type Rule struct {
	ID               int64       `json:"id"`
	Name             string      `json:"name"`
	Trigger          Trigger     `json:"trigger"`
	Enabled          bool        `json:"enabled"`
	ServerIDs        []int64     `json:"server_ids"` // null = every server
	ChannelIDs       []int64     `json:"channel_ids"`
	Conditions       Conditions  `json:"conditions"`
	Template         Template    `json:"template"`
	CooldownSeconds  int         `json:"cooldown_seconds"`
	BypassQuietHours bool        `json:"bypass_quiet_hours"`
	Escalation       *Escalation `json:"escalation"`
	CreatedAt        int64       `json:"created_at"`
	UpdatedAt        int64       `json:"updated_at"`
}

// RuleInput creates or replaces a rule. A nil CooldownSeconds uses the
// trigger's default.
type RuleInput struct {
	Name             string      `json:"name"`
	Trigger          Trigger     `json:"trigger"`
	Enabled          *bool       `json:"enabled"`
	ServerIDs        []int64     `json:"server_ids"`
	ChannelIDs       []int64     `json:"channel_ids"`
	Conditions       Conditions  `json:"conditions"`
	Template         Template    `json:"template"`
	CooldownSeconds  *int        `json:"cooldown_seconds"`
	BypassQuietHours bool        `json:"bypass_quiet_hours"`
	Escalation       *Escalation `json:"escalation"`
}

func validIDs(name string, ids []int64, max int) ([]int64, error) {
	if len(ids) > max {
		return nil, invalid("%s: at most %d entries", name, max)
	}
	out := []int64{}
	for _, id := range ids {
		if id <= 0 {
			return nil, invalid("%s: invalid id %d", name, id)
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, nil
}

func (s *Store) checkExist(ctx context.Context, tx *sql.Tx, table, name string, ids []int64) error {
	for _, id := range ids {
		var one int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM `+table+` WHERE id=?`, id).Scan(&one); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return invalid("%s: %d does not exist", name, id)
			}
			return err
		}
	}
	return nil
}

func normalizeRule(in *RuleInput) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 100 {
		return invalid("name must be 1 to 100 characters")
	}
	ti, ok := lookupTrigger(in.Trigger)
	if !ok {
		for _, u := range unavailableTriggers {
			if u.ID == in.Trigger {
				return invalid("trigger %s is not available: %s", in.Trigger, u.Reason)
			}
		}
		return invalid("unknown trigger %q", in.Trigger)
	}
	var err error
	if in.ServerIDs != nil {
		if in.ServerIDs, err = validIDs("server_ids", in.ServerIDs, 100); err != nil {
			return err
		}
		if len(in.ServerIDs) == 0 {
			return invalid("server_ids must list at least one server, or be null for every server")
		}
	}
	if in.ChannelIDs, err = validIDs("channel_ids", in.ChannelIDs, 20); err != nil {
		return err
	}
	if len(in.ChannelIDs) == 0 {
		return invalid("channel_ids must list at least one channel")
	}
	if err := in.Conditions.normalize(in.Trigger); err != nil {
		return invalid("conditions: %v", err)
	}
	if err := in.Template.Validate(in.Trigger); err != nil {
		return invalid("template: %v", err)
	}
	if in.CooldownSeconds == nil {
		d := ti.DefaultCooldownSeconds
		in.CooldownSeconds = &d
	}
	if *in.CooldownSeconds < 0 || *in.CooldownSeconds > 7*86400 {
		return invalid("cooldown_seconds must be between 0 and 604800")
	}
	if in.Escalation != nil {
		if !ti.SupportsEscalation {
			return invalid("escalation is only supported for %s", TrigServerOffline)
		}
		if in.Escalation.AfterMinutes < 1 || in.Escalation.AfterMinutes > 1440 {
			return invalid("escalation.after_minutes must be between 1 and 1440")
		}
		if in.Escalation.ChannelIDs, err = validIDs("escalation.channel_ids", in.Escalation.ChannelIDs, 10); err != nil {
			return err
		}
		if len(in.Escalation.ChannelIDs) == 0 {
			return invalid("escalation.channel_ids must list at least one channel")
		}
	}
	return nil
}

func (s *Store) writeRule(ctx context.Context, tx *sql.Tx, id int64, in *RuleInput) error {
	if err := s.checkExist(ctx, tx, "notification_channels", "channel_ids", in.ChannelIDs); err != nil {
		return err
	}
	if in.ServerIDs != nil {
		if err := s.checkExist(ctx, tx, "servers", "server_ids", in.ServerIDs); err != nil {
			return err
		}
	}
	if err := s.checkExist(ctx, tx, "infra_agents", "conditions.agents", in.Conditions.Agents); err != nil {
		return err
	}
	if err := s.checkExist(ctx, tx, "infra_probe_checks", "conditions.checks", in.Conditions.Checks); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM notification_rule_channels WHERE rule_id=?`, id); err != nil {
		return err
	}
	for _, cid := range in.ChannelIDs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO notification_rule_channels(rule_id,channel_id,escalation) VALUES(?,?,0)`, id, cid); err != nil {
			return err
		}
	}
	if in.Escalation != nil {
		if err := s.checkExist(ctx, tx, "notification_channels", "escalation.channel_ids", in.Escalation.ChannelIDs); err != nil {
			return err
		}
		for _, cid := range in.Escalation.ChannelIDs {
			if _, err := tx.ExecContext(ctx, `INSERT INTO notification_rule_channels(rule_id,channel_id,escalation) VALUES(?,?,1)`, id, cid); err != nil {
				return err
			}
		}
	}
	return nil
}

func ruleJSON(in *RuleInput) (server any, cond, tpl string, escMin int) {
	if in.ServerIDs != nil {
		b, _ := json.Marshal(in.ServerIDs)
		server = string(b)
	}
	cb, _ := json.Marshal(in.Conditions)
	tb, _ := json.Marshal(in.Template)
	if in.Escalation != nil {
		escMin = in.Escalation.AfterMinutes
	}
	return server, string(cb), string(tb), escMin
}

// CreateRule validates and inserts a rule.
func (s *Store) CreateRule(ctx context.Context, in RuleInput) (int64, error) {
	if err := normalizeRule(&in); err != nil {
		return 0, err
	}
	var id int64
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		server, cond, tpl, escMin := ruleJSON(&in)
		enabled := in.Enabled == nil || *in.Enabled
		now := database.NowMS()
		res, err := tx.ExecContext(ctx, `INSERT INTO notification_rules(name,trigger,enabled,server_ids,conditions,template,cooldown_seconds,bypass_quiet_hours,escalation_minutes,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?)`, in.Name, in.Trigger, enabled, server, cond, tpl, *in.CooldownSeconds, in.BypassQuietHours, escMin, now, now)
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		return s.writeRule(ctx, tx, id, &in)
	})
	return id, err
}

// UpdateRule replaces a rule.
func (s *Store) UpdateRule(ctx context.Context, id int64, in RuleInput) error {
	old, err := s.GetRule(ctx, id)
	if err != nil {
		return err
	}
	if err := normalizeRule(&in); err != nil {
		return err
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		server, cond, tpl, escMin := ruleJSON(&in)
		enabled := old.Enabled
		if in.Enabled != nil {
			enabled = *in.Enabled
		}
		if _, err := tx.ExecContext(ctx, `UPDATE notification_rules SET name=?, trigger=?, enabled=?, server_ids=?, conditions=?, template=?, cooldown_seconds=?,
			bypass_quiet_hours=?, escalation_minutes=?, updated_at=? WHERE id=?`, in.Name, in.Trigger, enabled, server, cond, tpl, *in.CooldownSeconds,
			in.BypassQuietHours, escMin, database.NowMS(), id); err != nil {
			return err
		}
		return s.writeRule(ctx, tx, id, &in)
	})
}

// DeleteRule removes a rule.
func (s *Store) DeleteRule(ctx context.Context, id int64) error {
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM notification_rules WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrRuleNotFound
	}
	return nil
}

const ruleCols = `id,name,trigger,enabled,server_ids,conditions,template,cooldown_seconds,bypass_quiet_hours,escalation_minutes,created_at,updated_at`

func scanRule(row interface{ Scan(...any) error }) (*Rule, error) {
	var r Rule
	var server sql.NullString
	var cond, tpl string
	var escMin int
	if err := row.Scan(&r.ID, &r.Name, &r.Trigger, &r.Enabled, &server, &cond, &tpl, &r.CooldownSeconds, &r.BypassQuietHours, &escMin, &r.CreatedAt, &r.UpdatedAt); err != nil {
		return nil, err
	}
	if server.Valid {
		_ = json.Unmarshal([]byte(server.String), &r.ServerIDs)
	}
	_ = json.Unmarshal([]byte(cond), &r.Conditions)
	_ = json.Unmarshal([]byte(tpl), &r.Template)
	r.ChannelIDs = []int64{}
	if escMin > 0 {
		r.Escalation = &Escalation{AfterMinutes: escMin, ChannelIDs: []int64{}}
	}
	return &r, nil
}

func (s *Store) attachChannels(ctx context.Context, rules []*Rule) error {
	if len(rules) == 0 {
		return nil
	}
	byID := map[int64]*Rule{}
	for _, r := range rules {
		byID[r.ID] = r
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT rule_id, channel_id, escalation FROM notification_rule_channels ORDER BY channel_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var rid, cid int64
		var esc bool
		if err := rows.Scan(&rid, &cid, &esc); err != nil {
			return err
		}
		r := byID[rid]
		switch {
		case r == nil:
		case esc && r.Escalation != nil:
			r.Escalation.ChannelIDs = append(r.Escalation.ChannelIDs, cid)
		case !esc:
			r.ChannelIDs = append(r.ChannelIDs, cid)
		}
	}
	return rows.Err()
}

// ListRules returns every rule.
func (s *Store) ListRules(ctx context.Context) ([]*Rule, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+ruleCols+` FROM notification_rules ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	out := []*Rule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, s.attachChannels(ctx, out)
}

// GetRule returns one rule.
func (s *Store) GetRule(ctx context.Context, id int64) (*Rule, error) {
	r, err := scanRule(s.db.R.QueryRowContext(ctx, `SELECT `+ruleCols+` FROM notification_rules WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRuleNotFound
	}
	if err != nil {
		return nil, err
	}
	return r, s.attachChannels(ctx, []*Rule{r})
}

// ---------------------------------------------------------------- delivery log

// Delivery statuses.
const (
	StatusQueued     = "queued"
	StatusRetrying   = "retrying"
	StatusSent       = "sent"
	StatusFailed     = "failed"
	StatusSuppressed = "suppressed"
	StatusDropped    = "dropped"
)

// Delivery is one row of the delivery log.
type Delivery struct {
	ID          int64  `json:"id"`
	TS          int64  `json:"ts"`
	UpdatedAt   int64  `json:"updated_at"`
	RuleID      *int64 `json:"rule_id"`
	ChannelID   *int64 `json:"channel_id"`
	ChannelName string `json:"channel_name"`
	ChannelKind string `json:"channel_kind"`
	Trigger     string `json:"trigger"`
	ServerID    *int64 `json:"server_id"`
	DedupKey    string `json:"dedup_key"`
	Status      string `json:"status"`
	Reason      string `json:"reason"`
	Attempts    int    `json:"attempts"`
	LastError   string `json:"last_error"`
	Title       string `json:"title"`
	Escalation  bool   `json:"escalation"`
	Test        bool   `json:"test"`
}

func nullID(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}

func (s *Store) insertDelivery(ctx context.Context, d *Delivery, now int64) (int64, error) {
	var rule, ch, srv any
	if d.RuleID != nil {
		rule = nullID(*d.RuleID)
	}
	if d.ChannelID != nil {
		ch = nullID(*d.ChannelID)
	}
	if d.ServerID != nil {
		srv = nullID(*d.ServerID)
	}
	res, err := s.db.W.ExecContext(ctx, `INSERT INTO notification_deliveries(ts,updated_at,rule_id,channel_id,channel_name,channel_kind,trigger,server_id,dedup_key,status,reason,attempts,last_error,title,escalation,test)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, now, now, rule, ch, d.ChannelName, d.ChannelKind, d.Trigger, srv, truncateRunes(d.DedupKey, 300),
		d.Status, d.Reason, d.Attempts, truncateRunes(d.LastError, 500), truncateRunes(d.Title, 300), d.Escalation, d.Test)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) updateDelivery(ctx context.Context, id int64, status, reason string, attempts int, lastErr, title string, now int64) error {
	_, err := s.db.W.ExecContext(ctx, `UPDATE notification_deliveries SET status=?, reason=?, attempts=?, last_error=?, title=CASE WHEN ?<>'' THEN ? ELSE title END, updated_at=? WHERE id=?`,
		status, reason, attempts, truncateRunes(lastErr, 500), title, truncateRunes(title, 300), now, id)
	return err
}

// DeliveryFilter selects delivery log rows.
type DeliveryFilter struct {
	RuleID, ChannelID int64
	Status            string
	Before            int64 // id cursor
	Limit             int
	// Scope restricts rows to these servers; nil = no restriction.
	Scope []int64
}

// scopeClause restricts col to scope. Rows without a server are excluded,
// unless nullCond is set: then they are included when nullCond holds.
func scopeClause(col string, scope []int64, nullCond string) (string, []any) {
	if scope == nil {
		return "", nil
	}
	includeNull := nullCond != ""
	nullPart := "(" + col + " IS NULL AND " + nullCond + ")"
	if len(scope) == 0 {
		if includeNull {
			return " AND " + nullPart, nil
		}
		return " AND 0", nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(scope)), ",")
	args := make([]any, len(scope))
	for i, v := range scope {
		args[i] = v
	}
	if includeNull {
		return " AND (" + nullPart + " OR " + col + " IN (" + ph + "))", args
	}
	return " AND " + col + " IN (" + ph + ")", args
}

// ListDeliveries returns log rows, newest first.
func (s *Store) ListDeliveries(ctx context.Context, f DeliveryFilter) ([]*Delivery, error) {
	q := `SELECT id,ts,updated_at,rule_id,channel_id,channel_name,channel_kind,trigger,server_id,dedup_key,status,reason,attempts,last_error,title,escalation,test
		FROM notification_deliveries WHERE 1=1`
	var args []any
	if f.RuleID > 0 {
		q += ` AND rule_id=?`
		args = append(args, f.RuleID)
	}
	if f.ChannelID > 0 {
		q += ` AND channel_id=?`
		args = append(args, f.ChannelID)
	}
	if f.Status != "" {
		q += ` AND status=?`
		args = append(args, f.Status)
	}
	if f.Before > 0 {
		q += ` AND id<?`
		args = append(args, f.Before)
	}
	sc, sa := scopeClause("server_id", f.Scope, "")
	q += sc
	args = append(args, sa...)
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, f.Limit)
	rows, err := s.db.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Delivery{}
	for rows.Next() {
		var d Delivery
		var rule, ch, srv sql.NullInt64
		if err := rows.Scan(&d.ID, &d.TS, &d.UpdatedAt, &rule, &ch, &d.ChannelName, &d.ChannelKind, &d.Trigger, &srv, &d.DedupKey, &d.Status,
			&d.Reason, &d.Attempts, &d.LastError, &d.Title, &d.Escalation, &d.Test); err != nil {
			return nil, err
		}
		if rule.Valid {
			d.RuleID = &rule.Int64
		}
		if ch.Valid {
			d.ChannelID = &ch.Int64
		}
		if srv.Valid {
			d.ServerID = &srv.Int64
		}
		out = append(out, &d)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- in-app

// InApp is an in-application notification as seen by one account.
type InApp struct {
	ID       int64  `json:"id"`
	TS       int64  `json:"ts"`
	Trigger  string `json:"trigger"`
	ServerID *int64 `json:"server_id"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Test     bool   `json:"test"`
	Read     bool   `json:"read"`
}

func (s *Store) insertInApp(ctx context.Context, ruleID, channelID int64, r *Rendered, now int64) (*InApp, error) {
	ev := r.event
	var srv any
	if ev.ServerID > 0 {
		srv = ev.ServerID
	}
	n := &InApp{TS: now, Trigger: string(ev.Trigger), Severity: r.Severity, Title: truncateRunes(r.Title, 300), Body: truncateRunes(r.Body, 4000), Test: ev.Test || ev.Sample}
	if ev.ServerID > 0 {
		id := ev.ServerID
		n.ServerID = &id
	}
	res, err := s.db.W.ExecContext(ctx, `INSERT INTO notifications_inapp(ts,rule_id,channel_id,trigger,server_id,severity,title,body,test) VALUES(?,?,?,?,?,?,?,?,?)`,
		now, nullID(ruleID), nullID(channelID), n.Trigger, srv, n.Severity, n.Title, n.Body, n.Test)
	if err != nil {
		return nil, err
	}
	n.ID, err = res.LastInsertId()
	return n, err
}

// inboxNullCond: server-scoped accounts see in-app notifications that are
// not tied to a server (infrastructure alerts of unlinked agents and checks,
// automated rules spanning servers) only when they are test messages.
const inboxNullCond = "n.test = 1"

// InboxFilter selects in-app notifications for one account.
type InboxFilter struct {
	AccountID  int64
	Scope      []int64 // nil = every server
	UnreadOnly bool
	Before     int64
	Limit      int
}

// ListInbox returns notifications visible to the account, newest first, and
// the number of unread ones.
func (s *Store) ListInbox(ctx context.Context, f InboxFilter) ([]*InApp, int, error) {
	sc, sa := scopeClause("n.server_id", f.Scope, inboxNullCond)
	q := `SELECT n.id,n.ts,n.trigger,n.server_id,n.severity,n.title,n.body,n.test,r.read_at IS NOT NULL
		FROM notifications_inapp n LEFT JOIN notification_reads r ON r.notification_id=n.id AND r.account_id=?
		WHERE 1=1` + sc
	args := append([]any{f.AccountID}, sa...)
	if f.UnreadOnly {
		q += ` AND r.read_at IS NULL`
	}
	if f.Before > 0 {
		q += ` AND n.id<?`
		args = append(args, f.Before)
	}
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	q += ` ORDER BY n.id DESC LIMIT ?`
	args = append(args, f.Limit)
	rows, err := s.db.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	out := []*InApp{}
	for rows.Next() {
		var n InApp
		var srv sql.NullInt64
		if err := rows.Scan(&n.ID, &n.TS, &n.Trigger, &srv, &n.Severity, &n.Title, &n.Body, &n.Test, &n.Read); err != nil {
			rows.Close()
			return nil, 0, err
		}
		if srv.Valid {
			n.ServerID = &srv.Int64
		}
		out = append(out, &n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	var unread int
	err = s.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications_inapp n
		LEFT JOIN notification_reads r ON r.notification_id=n.id AND r.account_id=? WHERE r.read_at IS NULL`+sc,
		append([]any{f.AccountID}, sa...)...).Scan(&unread)
	return out, unread, err
}

// MarkRead marks notifications read for an account. With all, every
// visible notification is marked. Ids outside the account's scope are
// ignored. It returns the number of newly read notifications.
func (s *Store) MarkRead(ctx context.Context, accountID int64, scope []int64, ids []int64, all bool) (int64, error) {
	sc, sa := scopeClause("n.server_id", scope, inboxNullCond)
	q := `INSERT OR IGNORE INTO notification_reads(notification_id,account_id,read_at)
		SELECT n.id, ?, ? FROM notifications_inapp n WHERE 1=1` + sc
	args := append([]any{accountID, database.NowMS()}, sa...)
	if !all {
		if len(ids) == 0 {
			return 0, nil
		}
		if len(ids) > 500 {
			return 0, invalid("at most 500 ids at once")
		}
		q += ` AND n.id IN (` + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + `)`
		for _, id := range ids {
			args = append(args, id)
		}
	}
	res, err := s.db.W.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ---------------------------------------------------------------- housekeeping

// Retention limits.
const (
	deliveryMaxAgeMS = 30 * 24 * 3600 * 1000
	deliveryMaxRows  = 10000
	inappMaxAgeMS    = 90 * 24 * 3600 * 1000
	inappMaxRows     = 2000
)

// prune removes old delivery log rows and in-app notifications.
func (s *Store) prune(ctx context.Context, now int64) error {
	stmts := []struct {
		q    string
		args []any
	}{
		{`DELETE FROM notification_deliveries WHERE ts<?`, []any{now - deliveryMaxAgeMS}},
		{`DELETE FROM notification_deliveries WHERE id <= (SELECT id FROM notification_deliveries ORDER BY id DESC LIMIT 1 OFFSET ?)`, []any{deliveryMaxRows}},
		{`DELETE FROM notifications_inapp WHERE ts<?`, []any{now - inappMaxAgeMS}},
		{`DELETE FROM notifications_inapp WHERE id <= (SELECT id FROM notifications_inapp ORDER BY id DESC LIMIT 1 OFFSET ?)`, []any{inappMaxRows}},
	}
	for _, st := range stmts {
		if _, err := s.db.W.ExecContext(ctx, st.q, st.args...); err != nil {
			return err
		}
	}
	return nil
}

// abandonPending marks deliveries left queued or retrying by a previous run.
func (s *Store) abandonPending(ctx context.Context, now int64) error {
	_, err := s.db.W.ExecContext(ctx, `UPDATE notification_deliveries SET status='dropped', reason='restart', updated_at=? WHERE status IN ('queued','retrying')`, now)
	return err
}
