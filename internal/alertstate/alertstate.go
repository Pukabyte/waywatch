// Package alertstate persists the state of the notification engine (package
// notify) and the automated rules engine (package rules) that decides
// whether an alert is sent: cooldowns, deduplication, open episodes and hold
// timers, pending escalations, and the last known state of agents and probe
// checks. With it a restart neither sends an alert again nor loses one that
// was pending.
//
// The engines keep their state in memory, as before, and use this package as
// a write-behind log: every change is recorded in a Batch while an event is
// handled, and the batch is written in one transaction afterwards. Nothing is
// written while the state does not change. At start the engines load their
// rows back. Rows are pruned hourly (Prune): those of deleted rules, agents,
// probe checks and servers, and those older than each kind's maximum age.
package alertstate

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/retention"
)

// Engines.
const (
	Notify = "notify"
	Rules  = "rules"
)

// Reference kinds: what a row is about, so it can be dropped when that is
// deleted.
const (
	RefAgent  = "agent"
	RefCheck  = "check"
	RefServer = "server"
)

// Key identifies one row within an engine.
type Key struct {
	Kind    string
	Rule    int64
	Subject string
}

// Row is one stored state.
type Row struct {
	Key
	RefKind   string
	RefID     int64
	Data      json.RawMessage
	UpdatedAt int64 // Unix ms
}

// Decode unmarshals the row's data into v.
func (r Row) Decode(v any) error { return json.Unmarshal(r.Data, v) }

// Batch collects changes; the last change of a key wins.
type Batch struct {
	puts map[Key]Row
	dels map[Key]bool
}

// Put records that k now has data v.
func (b *Batch) Put(k Key, refKind string, refID int64, v any, at time.Time) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	if b.puts == nil {
		b.puts = map[Key]Row{}
	}
	delete(b.dels, k)
	b.puts[k] = Row{Key: k, RefKind: refKind, RefID: refID, Data: data, UpdatedAt: at.UnixMilli()}
}

// Delete records that k no longer exists.
func (b *Batch) Delete(k Key) {
	if b.dels == nil {
		b.dels = map[Key]bool{}
	}
	delete(b.puts, k)
	b.dels[k] = true
}

// Len is the number of pending changes.
func (b *Batch) Len() int { return len(b.puts) + len(b.dels) }

func (b *Batch) reset() { b.puts, b.dels = nil, nil }

// Store reads and writes one engine's rows.
type Store struct {
	db     *database.DB
	engine string
}

// New returns the store of engine (Notify or Rules).
func New(db *database.DB, engine string) *Store { return &Store{db: db, engine: engine} }

// Load returns every row of the engine.
func (s *Store) Load(ctx context.Context) ([]Row, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT kind, rule_id, subject, ref_kind, ref_id, data, updated_at FROM alert_state WHERE engine = ?`, s.engine)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Row
	for rows.Next() {
		var r Row
		var data string
		if err := rows.Scan(&r.Kind, &r.Rule, &r.Subject, &r.RefKind, &r.RefID, &data, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.Data = json.RawMessage(data)
		out = append(out, r)
	}
	return out, rows.Err()
}

// Flush writes the batch in one transaction and empties it. On error the
// changes are dropped: the in-memory state stays authoritative, only a
// restart would miss them.
func (s *Store) Flush(ctx context.Context, b *Batch) error {
	if b.Len() == 0 {
		return nil
	}
	defer b.reset()
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if len(b.dels) > 0 {
			st, err := tx.PrepareContext(ctx, `DELETE FROM alert_state WHERE engine=? AND kind=? AND rule_id=? AND subject=?`)
			if err != nil {
				return err
			}
			defer st.Close()
			for k := range b.dels {
				if _, err := st.ExecContext(ctx, s.engine, k.Kind, k.Rule, k.Subject); err != nil {
					return err
				}
			}
		}
		if len(b.puts) > 0 {
			st, err := tx.PrepareContext(ctx, `INSERT INTO alert_state(engine,kind,rule_id,subject,ref_kind,ref_id,data,updated_at) VALUES(?,?,?,?,?,?,?,?)
				ON CONFLICT(engine,kind,rule_id,subject) DO UPDATE SET ref_kind=excluded.ref_kind, ref_id=excluded.ref_id, data=excluded.data, updated_at=excluded.updated_at`)
			if err != nil {
				return err
			}
			defer st.Close()
			for _, r := range b.puts {
				if _, err := st.ExecContext(ctx, s.engine, r.Kind, r.Rule, r.Subject, r.RefKind, r.RefID, string(r.Data), r.UpdatedAt); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// Prune deletes the rows of rules that no longer exist in ruleTable, of
// deleted or revoked agents, deleted probe checks and deleted servers, and
// rows of each kind in maxAge that were not updated for that long. It
// returns the number of rows deleted.
func (s *Store) Prune(ctx context.Context, ruleTable string, maxAge map[string]time.Duration, now time.Time) (int64, error) {
	if ruleTable != "notification_rules" && ruleTable != "rules" {
		panic("alertstate: unknown rule table " + ruleTable)
	}
	qs := []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM alert_state WHERE engine=? AND rule_id<>0 AND rule_id NOT IN (SELECT id FROM ` + ruleTable + `)`, []any{s.engine}},
		{`DELETE FROM alert_state WHERE engine=? AND ref_kind='agent' AND ref_id NOT IN (SELECT id FROM infra_agents WHERE revoked_at IS NULL)`, []any{s.engine}},
		{`DELETE FROM alert_state WHERE engine=? AND ref_kind='check' AND ref_id NOT IN (SELECT id FROM infra_probe_checks)`, []any{s.engine}},
		{`DELETE FROM alert_state WHERE engine=? AND ref_kind='server' AND ref_id NOT IN (SELECT id FROM servers)`, []any{s.engine}},
	}
	for kind, age := range maxAge {
		qs = append(qs, struct {
			sql  string
			args []any
		}{`DELETE FROM alert_state WHERE engine=? AND kind=? AND updated_at<?`, []any{s.engine, kind, now.Add(-age).UnixMilli()}})
	}
	var n int64
	for _, q := range qs {
		res, err := s.db.W.ExecContext(ctx, q.sql, q.args...)
		if err != nil {
			return n, err
		}
		c, _ := res.RowsAffected()
		n += c
	}
	return n, nil
}

// DeleteRule removes every row of one rule, for example right after the
// rule was deleted.
func (s *Store) DeleteRule(ctx context.Context, ruleID int64) error {
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM alert_state WHERE engine=? AND rule_id=?`, s.engine, ruleID)
	return err
}

// RefOf derives the reference of a subject that starts with "agent:<id>",
// "check:<id>" or "server:<id>". Other subjects have no reference.
func RefOf(subject string) (string, int64) {
	for _, kind := range []string{RefAgent, RefCheck, RefServer} {
		rest, ok := strings.CutPrefix(subject, kind+":")
		if !ok {
			continue
		}
		end := strings.IndexFunc(rest, func(r rune) bool { return r < '0' || r > '9' })
		if end < 0 {
			end = len(rest)
		}
		if id, err := strconv.ParseInt(rest[:end], 10, 64); err == nil && id > 0 {
			return kind, id
		}
	}
	return "", 0
}

func init() {
	retention.Register(retention.Policy{
		Key:   "alert_state",
		Label: "Alert state",
		Description: "What the notification and automated rules engines need to survive a restart: cooldowns, recently sent alerts, " +
			"open episodes and hold timers, pending escalations, and the last known state of agents and probe checks.",
		Group:       "Automation",
		Unit:        "entries",
		DefaultDays: 7,
		Fixed:       true,
		OwnerPrunes: true,
		Note: "Removed hourly by the engines: entries of deleted rules, agents, probe checks and servers, and entries that can no longer " +
			"apply (cooldowns after 7 days, sent-alert records after 24 hours, episodes not seen for 24 hours).",
	})
}
