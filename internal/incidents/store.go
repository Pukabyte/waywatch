package incidents

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

// Incident severities and statuses.
const (
	SevMinor    = "minor"
	SevMajor    = "major"
	SevCritical = "critical"

	StatusOpen     = "open"
	StatusResolved = "resolved"

	OriginAutomatic = "automatic"
	OriginManual    = "manual"

	// SourceWaywatch is the built-in availability source: Waywatch's own
	// polls of each media server.
	SourceWaywatch = "waywatch"
)

// Update kinds.
const (
	UpdOpened    = "opened"
	UpdNote      = "note"
	UpdResolved  = "resolved"
	UpdRecovered = "recovered"
	UpdReopened  = "reopened"
)

// Limits on stored text and growth.
const (
	maxTitle          = 200
	maxBody           = 5000
	maxUpdatesPerInc  = 500
	maxServersPerItem = 200
)

// ErrNotFound is returned for unknown incidents and maintenance windows.
var ErrNotFound = errors.New("not found")

// ValidationError is a user-facing input problem.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(format, a...)} }

// Incident is one incident with its affected servers.
type Incident struct {
	ID          int64    `json:"id"`
	Title       string   `json:"title"`
	Severity    string   `json:"severity"`
	Status      string   `json:"status"`
	Origin      string   `json:"origin"`
	Source      string   `json:"source"`
	Region      string   `json:"region"`
	StartedAt   int64    `json:"started_at"`
	ResolvedAt  *int64   `json:"resolved_at"`
	DurationMS  int64    `json:"duration_ms"`
	Public      bool     `json:"public"`
	PublicTitle string   `json:"public_title"`
	ReopenCount int      `json:"reopen_count"`
	CreatedBy   string   `json:"created_by"`
	CreatedAt   int64    `json:"created_at"`
	UpdatedAt   int64    `json:"updated_at"`
	ServerIDs   []int64  `json:"server_ids"`
	Updates     []Update `json:"updates,omitempty"`
}

// Update is one entry of an incident's timeline.
type Update struct {
	ID         int64          `json:"id"`
	IncidentID int64          `json:"incident_id"`
	TS         int64          `json:"ts"`
	Kind       string         `json:"kind"`
	Author     string         `json:"author"`
	Body       string         `json:"body"`
	Public     bool           `json:"public"`
	Evidence   map[string]any `json:"evidence"`
}

// Store persists incidents, maintenance windows and uptime rollups.
type Store struct {
	db *database.DB
}

// NewStore creates a store.
func NewStore(db *database.DB) *Store { return &Store{db: db} }

func cleanText(name, v string, max int, required bool) (string, error) {
	v = strings.TrimSpace(v)
	if required && v == "" {
		return "", invalid("%s is required", name)
	}
	if utf8.RuneCountInString(v) > max {
		return "", invalid("%s must be at most %d characters", name, max)
	}
	return v, nil
}

func validSeverity(s string) bool { return s == SevMinor || s == SevMajor || s == SevCritical }

func cleanServerIDs(ids []int64) ([]int64, error) {
	if len(ids) > maxServersPerItem {
		return nil, invalid("at most %d servers", maxServersPerItem)
	}
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return nil, invalid("invalid server id %d", id)
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out, nil
}

func checkServersExist(ctx context.Context, tx *sql.Tx, ids []int64) error {
	for _, id := range ids {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM servers WHERE id=?`, id).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return invalid("server %d does not exist", id)
		}
	}
	return nil
}

// ---------------------------------------------------------------- incidents

const incCols = `id,title,severity,status,origin,source,region,started_at,resolved_at,public,public_title,reopen_count,created_by,created_at,updated_at`

func scanIncident(row interface{ Scan(...any) error }, now int64) (*Incident, error) {
	var in Incident
	var resolved sql.NullInt64
	if err := row.Scan(&in.ID, &in.Title, &in.Severity, &in.Status, &in.Origin, &in.Source, &in.Region, &in.StartedAt, &resolved,
		&in.Public, &in.PublicTitle, &in.ReopenCount, &in.CreatedBy, &in.CreatedAt, &in.UpdatedAt); err != nil {
		return nil, err
	}
	end := now
	if resolved.Valid {
		in.ResolvedAt = &resolved.Int64
		end = resolved.Int64
	}
	in.DurationMS = max(0, end-in.StartedAt)
	in.ServerIDs = []int64{}
	return &in, nil
}

func (s *Store) loadServers(ctx context.Context, list []*Incident) error {
	if len(list) == 0 {
		return nil
	}
	byID := make(map[int64]*Incident, len(list))
	ph := make([]string, 0, len(list))
	args := make([]any, 0, len(list))
	for _, in := range list {
		byID[in.ID] = in
		ph = append(ph, "?")
		args = append(args, in.ID)
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT incident_id, server_id FROM incident_servers WHERE incident_id IN (`+strings.Join(ph, ",")+`) ORDER BY server_id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var iid, sid int64
		if err := rows.Scan(&iid, &sid); err != nil {
			return err
		}
		if in := byID[iid]; in != nil {
			in.ServerIDs = append(in.ServerIDs, sid)
		}
	}
	return rows.Err()
}

// Filter selects incidents for List.
type Filter struct {
	Status   string  // "", open or resolved
	ServerID int64   // 0 = any
	Scope    []int64 // nil = every incident; otherwise incidents without servers or touching one of these
	From, To int64   // started_at range (Unix ms); 0 = unbounded
	Before   int64   // id cursor (newest first)
	Limit    int
}

// List returns incidents, newest first, without their updates.
func (s *Store) List(ctx context.Context, f Filter, now int64) ([]*Incident, error) {
	var where []string
	var args []any
	if f.Status != "" {
		where = append(where, "status=?")
		args = append(args, f.Status)
	}
	if f.ServerID > 0 {
		where = append(where, "id IN (SELECT incident_id FROM incident_servers WHERE server_id=?)")
		args = append(args, f.ServerID)
	}
	if f.Scope != nil {
		ph := []string{"0"}
		for _, id := range f.Scope {
			ph = append(ph, "?")
			args = append(args, id)
		}
		where = append(where, "(NOT EXISTS (SELECT 1 FROM incident_servers x WHERE x.incident_id=incidents.id) OR id IN (SELECT incident_id FROM incident_servers WHERE server_id IN ("+strings.Join(ph, ",")+")))")
	}
	if f.From > 0 {
		where = append(where, "(resolved_at IS NULL OR resolved_at>=?)")
		args = append(args, f.From)
	}
	if f.To > 0 {
		where = append(where, "started_at<?")
		args = append(args, f.To)
	}
	if f.Before > 0 {
		where = append(where, "id<?")
		args = append(args, f.Before)
	}
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	q := `SELECT ` + incCols + ` FROM incidents`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, f.Limit)
	rows, err := s.db.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	out := []*Incident{}
	for rows.Next() {
		in, err := scanIncident(rows, now)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, in)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, s.loadServers(ctx, out)
}

// Get returns one incident with its servers and timeline.
func (s *Store) Get(ctx context.Context, id int64, now int64) (*Incident, error) {
	in, err := scanIncident(s.db.R.QueryRowContext(ctx, `SELECT `+incCols+` FROM incidents WHERE id=?`, id), now)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := s.loadServers(ctx, []*Incident{in}); err != nil {
		return nil, err
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT id,incident_id,ts,kind,author,body,public,evidence FROM incident_updates WHERE incident_id=? ORDER BY ts, id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	in.Updates = []Update{}
	for rows.Next() {
		var u Update
		var ev string
		if err := rows.Scan(&u.ID, &u.IncidentID, &u.TS, &u.Kind, &u.Author, &u.Body, &u.Public, &ev); err != nil {
			return nil, err
		}
		u.Evidence = map[string]any{}
		_ = json.Unmarshal([]byte(ev), &u.Evidence)
		in.Updates = append(in.Updates, u)
	}
	return in, rows.Err()
}

// CreateInput is a manual incident.
type CreateInput struct {
	Title       string  `json:"title"`
	Severity    string  `json:"severity"`
	ServerIDs   []int64 `json:"server_ids"`
	Body        string  `json:"body"` // first timeline entry
	Public      bool    `json:"public"`
	PublicTitle string  `json:"public_title"`
	// BodyPublic publishes the first timeline entry too. It is separate
	// from Public so that marking an incident public never publishes an
	// internal note by accident.
	BodyPublic bool  `json:"body_public"`
	StartedAt  int64 `json:"started_at"` // 0 = now
}

func (in *CreateInput) validate(now int64) error {
	var err error
	if in.Title, err = cleanText("title", in.Title, maxTitle, true); err != nil {
		return err
	}
	if in.Body, err = cleanText("body", in.Body, maxBody, false); err != nil {
		return err
	}
	if in.PublicTitle, err = cleanText("public_title", in.PublicTitle, maxTitle, false); err != nil {
		return err
	}
	if in.Severity == "" {
		in.Severity = SevMajor
	}
	if !validSeverity(in.Severity) {
		return invalid("severity must be minor, major or critical")
	}
	if in.ServerIDs, err = cleanServerIDs(in.ServerIDs); err != nil {
		return err
	}
	if in.StartedAt == 0 {
		in.StartedAt = now
	}
	if in.StartedAt > now+time.Minute.Milliseconds() || in.StartedAt < now-366*24*time.Hour.Milliseconds() {
		return invalid("started_at must be within the last year and not in the future")
	}
	return nil
}

// CreateManual records a manual incident and its opening update.
func (s *Store) CreateManual(ctx context.Context, in CreateInput, author string, now int64) (int64, error) {
	if err := in.validate(now); err != nil {
		return 0, err
	}
	var id int64
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		if err := checkServersExist(ctx, tx, in.ServerIDs); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO incidents(title,severity,status,origin,started_at,public,public_title,created_by,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?)`, in.Title, in.Severity, StatusOpen, OriginManual, in.StartedAt, in.Public, in.PublicTitle, author, now, now)
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		if err := setServers(ctx, tx, id, in.ServerIDs); err != nil {
			return err
		}
		body := in.Body
		if body == "" {
			body = "Incident opened."
		}
		return insertUpdate(ctx, tx, id, in.StartedAt, UpdOpened, author, body, in.Public && in.BodyPublic, nil)
	})
	return id, err
}

func setServers(ctx context.Context, tx *sql.Tx, id int64, ids []int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM incident_servers WHERE incident_id=?`, id); err != nil {
		return err
	}
	for _, sid := range ids {
		if _, err := tx.ExecContext(ctx, `INSERT INTO incident_servers(incident_id,server_id) VALUES(?,?)`, id, sid); err != nil {
			return err
		}
	}
	return nil
}

func insertUpdate(ctx context.Context, tx *sql.Tx, incID, ts int64, kind, author, body string, public bool, evidence map[string]any) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM incident_updates WHERE incident_id=?`, incID).Scan(&n); err != nil {
		return err
	}
	if n >= maxUpdatesPerInc {
		if kind == UpdNote {
			return invalid("this incident already has %d updates; open a new incident instead", maxUpdatesPerInc)
		}
		return nil // automatic entries stop being recorded; the incident row still changes
	}
	ev := "{}"
	if len(evidence) > 0 {
		b, err := json.Marshal(evidence)
		if err != nil {
			return err
		}
		ev = string(b)
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO incident_updates(incident_id,ts,kind,author,body,public,evidence) VALUES(?,?,?,?,?,?,?)`,
		incID, ts, kind, author, body, public, ev)
	return err
}

// Patch changes incident properties; nil fields are unchanged.
type Patch struct {
	Title       *string  `json:"title"`
	Severity    *string  `json:"severity"`
	Public      *bool    `json:"public"`
	PublicTitle *string  `json:"public_title"`
	ServerIDs   *[]int64 `json:"server_ids"`
}

// Update applies a patch.
func (s *Store) Update(ctx context.Context, id int64, p Patch, now int64) error {
	sets := []string{"updated_at=?"}
	args := []any{now}
	if p.Title != nil {
		v, err := cleanText("title", *p.Title, maxTitle, true)
		if err != nil {
			return err
		}
		sets, args = append(sets, "title=?"), append(args, v)
	}
	if p.Severity != nil {
		if !validSeverity(*p.Severity) {
			return invalid("severity must be minor, major or critical")
		}
		sets, args = append(sets, "severity=?"), append(args, *p.Severity)
	}
	if p.Public != nil {
		sets, args = append(sets, "public=?"), append(args, *p.Public)
	}
	if p.PublicTitle != nil {
		v, err := cleanText("public_title", *p.PublicTitle, maxTitle, false)
		if err != nil {
			return err
		}
		sets, args = append(sets, "public_title=?"), append(args, v)
	}
	var ids []int64
	if p.ServerIDs != nil {
		var err error
		if ids, err = cleanServerIDs(*p.ServerIDs); err != nil {
			return err
		}
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE incidents SET `+strings.Join(sets, ", ")+` WHERE id=?`, append(args, id)...)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		if p.ServerIDs != nil {
			if err := checkServersExist(ctx, tx, ids); err != nil {
				return err
			}
			return setServers(ctx, tx, id, ids)
		}
		return nil
	})
}

// NoteInput adds a timeline entry, optionally resolving or reopening.
type NoteInput struct {
	Body    string `json:"body"`
	Public  bool   `json:"public"`
	Resolve bool   `json:"resolve"`
	Reopen  bool   `json:"reopen"`
}

// AddNote appends an administrator update.
func (s *Store) AddNote(ctx context.Context, id int64, in NoteInput, author string, now int64) error {
	body, err := cleanText("body", in.Body, maxBody, !in.Resolve && !in.Reopen)
	if err != nil {
		return err
	}
	if in.Resolve && in.Reopen {
		return invalid("choose either resolve or reopen")
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		var status string
		if err := tx.QueryRowContext(ctx, `SELECT status FROM incidents WHERE id=?`, id).Scan(&status); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		kind := UpdNote
		switch {
		case in.Resolve:
			if status == StatusResolved {
				return invalid("the incident is already resolved")
			}
			kind = UpdResolved
			if body == "" {
				body = "Resolved."
			}
			if _, err := tx.ExecContext(ctx, `UPDATE incidents SET status=?, resolved_at=?, updated_at=? WHERE id=?`, StatusResolved, now, now, id); err != nil {
				return err
			}
		case in.Reopen:
			if status == StatusOpen {
				return invalid("the incident is already open")
			}
			kind = UpdReopened
			if body == "" {
				body = "Reopened."
			}
			if _, err := tx.ExecContext(ctx, `UPDATE incidents SET status=?, resolved_at=NULL, reopen_count=reopen_count+1, updated_at=? WHERE id=?`, StatusOpen, now, id); err != nil {
				return err
			}
		default:
			if _, err := tx.ExecContext(ctx, `UPDATE incidents SET updated_at=? WHERE id=?`, now, id); err != nil {
				return err
			}
		}
		return insertUpdate(ctx, tx, id, now, kind, author, body, in.Public, nil)
	})
}

// Delete removes an incident and its timeline.
func (s *Store) Delete(ctx context.Context, id int64) error {
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM incidents WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------------------------------------------------------------- automatic incidents

type autoKey struct {
	server         int64
	source, region string
}

// openAutomatic returns the open automatic incidents keyed by subject.
func (s *Store) openAutomatic(ctx context.Context) (map[autoKey]autoOpen, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT i.id, i.source, i.region, i.started_at, s.server_id FROM incidents i
		JOIN incident_servers s ON s.incident_id=i.id WHERE i.status='open' AND i.origin='automatic'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[autoKey]autoOpen{}
	for rows.Next() {
		var k autoKey
		var o autoOpen
		if err := rows.Scan(&o.id, &k.source, &k.region, &o.startedAt, &k.server); err != nil {
			return nil, err
		}
		out[k] = o
	}
	return out, rows.Err()
}

type autoOpen struct {
	id        int64
	startedAt int64
}

type autoOpenInput struct {
	key       autoKey
	title     string
	startedAt int64
	public    bool
	evidence  map[string]any
	// reopenAfter: a resolved automatic incident for the same subject that
	// was resolved at or after this time is reopened instead of creating a
	// new one (flap suppression).
	reopenAfter int64
}

const (
	publicOpenedBody    = "Monitoring detected that this service is unreachable."
	publicRecoveredBody = "The service is reachable again."
	publicReopenedBody  = "The service became unreachable again shortly after recovering."
)

// openOrReopen records an automatic incident. It returns the incident id
// and whether an existing incident was reopened.
func (s *Store) openOrReopen(ctx context.Context, in autoOpenInput, now int64) (int64, bool, error) {
	var id int64
	var reopened bool
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM servers WHERE id=?`, in.key.server).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return ErrNotFound
		}
		err := tx.QueryRowContext(ctx, `SELECT i.id FROM incidents i JOIN incident_servers s ON s.incident_id=i.id
			WHERE i.origin='automatic' AND i.status='resolved' AND i.source=? AND i.region=? AND s.server_id=? AND i.resolved_at>=?
			ORDER BY i.resolved_at DESC LIMIT 1`, in.key.source, in.key.region, in.key.server, in.reopenAfter).Scan(&id)
		switch {
		case err == nil:
			reopened = true
			var public bool
			if err := tx.QueryRowContext(ctx, `SELECT public FROM incidents WHERE id=?`, id).Scan(&public); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE incidents SET status='open', resolved_at=NULL, reopen_count=reopen_count+1, updated_at=? WHERE id=?`, now, id); err != nil {
				return err
			}
			return insertUpdate(ctx, tx, id, in.startedAt, UpdReopened, "system", publicReopenedBody, public, in.evidence)
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO incidents(title,severity,status,origin,source,region,started_at,public,created_by,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?)`, in.title, SevMajor, StatusOpen, OriginAutomatic, in.key.source, in.key.region, in.startedAt, in.public, "system", now, now)
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		if err := setServers(ctx, tx, id, []int64{in.key.server}); err != nil {
			return err
		}
		return insertUpdate(ctx, tx, id, in.startedAt, UpdOpened, "system", publicOpenedBody, in.public, in.evidence)
	})
	return id, reopened, err
}

// resolveAutomatic resolves an open automatic incident.
func (s *Store) resolveAutomatic(ctx context.Context, id, at int64, body string, evidence map[string]any, now int64) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		var status string
		var public bool
		if err := tx.QueryRowContext(ctx, `SELECT status, public FROM incidents WHERE id=?`, id).Scan(&status, &public); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil // deleted by an administrator meanwhile
			}
			return err
		}
		if status != StatusOpen {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE incidents SET status='resolved', resolved_at=?, updated_at=? WHERE id=?`, at, now, id); err != nil {
			return err
		}
		if body == "" {
			body = publicRecoveredBody
		}
		return insertUpdate(ctx, tx, id, at, UpdRecovered, "system", body, public, evidence)
	})
}

// ---------------------------------------------------------------- maintenance windows

// Window is a maintenance window. ServerIDs nil means every server.
type Window struct {
	ID          int64   `json:"id"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	StartsAt    int64   `json:"starts_at"`
	EndsAt      int64   `json:"ends_at"`
	ServerIDs   []int64 `json:"server_ids"`
	Public      bool    `json:"public"`
	CreatedBy   string  `json:"created_by"`
	CreatedAt   int64   `json:"created_at"`
	UpdatedAt   int64   `json:"updated_at"`
	State       string  `json:"state"` // scheduled, active, ended
}

// Covers reports whether the window applies to serverID at t (Unix ms).
func (w *Window) Covers(serverID, t int64) bool {
	if t < w.StartsAt || t >= w.EndsAt {
		return false
	}
	return w.ServerIDs == nil || slices.Contains(w.ServerIDs, serverID)
}

// AppliesTo reports whether the window covers serverID at any time.
func (w *Window) AppliesTo(serverID int64) bool {
	return w.ServerIDs == nil || slices.Contains(w.ServerIDs, serverID)
}

// WindowInput creates or replaces a maintenance window.
type WindowInput struct {
	Title       string   `json:"title"`
	Description string   `json:"description"`
	StartsAt    int64    `json:"starts_at"`
	EndsAt      int64    `json:"ends_at"`
	ServerIDs   *[]int64 `json:"server_ids"` // null = every server
	Public      bool     `json:"public"`
}

const maxWindowLength = 31 * 24 * time.Hour

func (in *WindowInput) validate(now int64) ([]int64, error) {
	var err error
	if in.Title, err = cleanText("title", in.Title, maxTitle, true); err != nil {
		return nil, err
	}
	if in.Description, err = cleanText("description", in.Description, maxBody, false); err != nil {
		return nil, err
	}
	if in.StartsAt <= 0 || in.EndsAt <= in.StartsAt {
		return nil, invalid("ends_at must be after starts_at")
	}
	if time.Duration(in.EndsAt-in.StartsAt)*time.Millisecond > maxWindowLength {
		return nil, invalid("a maintenance window can last at most 31 days")
	}
	if in.StartsAt < now-366*24*time.Hour.Milliseconds() || in.StartsAt > now+366*24*time.Hour.Milliseconds() {
		return nil, invalid("starts_at must be within a year of now")
	}
	if in.ServerIDs == nil {
		return nil, nil
	}
	ids, err := cleanServerIDs(*in.ServerIDs)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, invalid("choose at least one server, or null for every server")
	}
	return ids, nil
}

func windowState(w *Window, now int64) string {
	switch {
	case now < w.StartsAt:
		return "scheduled"
	case now < w.EndsAt:
		return "active"
	}
	return "ended"
}

const winCols = `id,title,description,starts_at,ends_at,server_ids,public,created_by,created_at,updated_at`

func scanWindow(row interface{ Scan(...any) error }, now int64) (*Window, error) {
	var w Window
	var ids sql.NullString
	if err := row.Scan(&w.ID, &w.Title, &w.Description, &w.StartsAt, &w.EndsAt, &ids, &w.Public, &w.CreatedBy, &w.CreatedAt, &w.UpdatedAt); err != nil {
		return nil, err
	}
	if ids.Valid {
		w.ServerIDs = []int64{}
		_ = json.Unmarshal([]byte(ids.String), &w.ServerIDs)
	}
	w.State = windowState(&w, now)
	return &w, nil
}

// Windows lists maintenance windows that end at or after since (0 = all),
// newest start first, at most limit.
func (s *Store) Windows(ctx context.Context, since int64, limit int, now int64) ([]*Window, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+winCols+` FROM maintenance_windows WHERE ends_at>=? ORDER BY starts_at DESC LIMIT ?`, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Window{}
	for rows.Next() {
		w, err := scanWindow(rows, now)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// WindowsBetween lists windows overlapping [from, to).
func (s *Store) WindowsBetween(ctx context.Context, from, to, now int64) ([]*Window, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+winCols+` FROM maintenance_windows WHERE ends_at>? AND starts_at<? ORDER BY starts_at`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Window{}
	for rows.Next() {
		w, err := scanWindow(rows, now)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// Window returns one maintenance window.
func (s *Store) Window(ctx context.Context, id, now int64) (*Window, error) {
	w, err := scanWindow(s.db.R.QueryRowContext(ctx, `SELECT `+winCols+` FROM maintenance_windows WHERE id=?`, id), now)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return w, err
}

func idsJSON(ids []int64) any {
	if ids == nil {
		return nil
	}
	b, _ := json.Marshal(ids)
	return string(b)
}

// CreateWindow stores a maintenance window.
func (s *Store) CreateWindow(ctx context.Context, in WindowInput, author string, now int64) (int64, error) {
	ids, err := in.validate(now)
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		if err := checkServersExist(ctx, tx, ids); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO maintenance_windows(title,description,starts_at,ends_at,server_ids,public,created_by,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?)`, in.Title, in.Description, in.StartsAt, in.EndsAt, idsJSON(ids), in.Public, author, now, now)
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		return nil
	})
	return id, err
}

// UpdateWindow replaces a maintenance window.
func (s *Store) UpdateWindow(ctx context.Context, id int64, in WindowInput, now int64) error {
	ids, err := in.validate(now)
	if err != nil {
		return err
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if err := checkServersExist(ctx, tx, ids); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE maintenance_windows SET title=?, description=?, starts_at=?, ends_at=?, server_ids=?, public=?, updated_at=? WHERE id=?`,
			in.Title, in.Description, in.StartsAt, in.EndsAt, idsJSON(ids), in.Public, now, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// DeleteWindow removes a maintenance window.
func (s *Store) DeleteWindow(ctx context.Context, id int64) error {
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM maintenance_windows WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------------------------------------------------------------- retention

// Retention bounds the tables owned by this package.
type Retention struct {
	Incidents   time.Duration // resolved incidents (default 365 days)
	Maintenance time.Duration // ended maintenance windows (default 365 days)
	UptimeDays  int           // daily uptime rows (default 400)
}

func (s *Store) prune(ctx context.Context, r Retention, now time.Time) error {
	ms := now.UnixMilli()
	day := now.UTC().AddDate(0, 0, -r.UptimeDays).Format(dayLayout)
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM incidents WHERE status='resolved' AND resolved_at<?`, []any{ms - r.Incidents.Milliseconds()}},
		{`DELETE FROM maintenance_windows WHERE ends_at<?`, []any{ms - r.Maintenance.Milliseconds()}},
		{`DELETE FROM uptime_daily WHERE day<?`, []any{day}},
	} {
		if _, err := s.db.W.ExecContext(ctx, q.sql, q.args...); err != nil {
			return err
		}
	}
	return nil
}
