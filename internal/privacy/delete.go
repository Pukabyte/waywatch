package privacy

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ErrNoCriteria is returned when a history deletion names no criteria.
var ErrNoCriteria = errors.New("choose at least one of server, user or date range")

// ErrNotFound is returned for an unknown (or out-of-scope) media user.
var ErrNotFound = errors.New("not found")

// deleteBatch is the number of plays removed per statement. Their event
// timelines cascade, so a batch touches several times as many rows.
const deleteBatch = 500

// HistoryFilter selects finished plays for deletion. Plays still in
// progress are never selected.
type HistoryFilter struct {
	ServerID *int64 `json:"server_id"`
	UserID   *int64 `json:"user_id"` // Waywatch media user id
	From     *int64 `json:"from"`    // started_at >= from (Unix ms)
	To       *int64 `json:"to"`      // started_at < to (Unix ms)
	// Scope limits the selection to these servers; nil means every server.
	Scope []int64 `json:"-"`
}

func (f HistoryFilter) empty() bool {
	return f.ServerID == nil && f.UserID == nil && f.From == nil && f.To == nil
}

// finished selects plays that are over, counted or not.
const finished = "p.state IN ('ended','short')"

// where returns the condition (on plays aliased p) and its arguments.
func (f HistoryFilter) where() (string, []any) {
	conds := []string{finished}
	var args []any
	if f.Scope != nil {
		if len(f.Scope) == 0 {
			conds = append(conds, "0")
		} else {
			conds = append(conds, "p.server_id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(f.Scope)), ",")+")")
			for _, id := range f.Scope {
				args = append(args, id)
			}
		}
	}
	for _, c := range []struct {
		v    *int64
		cond string
	}{{f.ServerID, "p.server_id = ?"}, {f.UserID, "p.media_user_id = ?"}, {f.From, "p.started_at >= ?"}, {f.To, "p.started_at < ?"}} {
		if c.v != nil {
			conds = append(conds, c.cond)
			args = append(args, *c.v)
		}
	}
	return strings.Join(conds, " AND "), args
}

// HistoryCounts describes the plays a deletion selects.
type HistoryCounts struct {
	Plays  int64 `json:"plays"`
	Events int64 `json:"events"`
	// WithIP is how many of the plays carry an IP address.
	WithIP int64 `json:"with_ip"`
	// Users is how many distinct media users the plays belong to.
	Users int64 `json:"users"`
	// Oldest and Newest are the start times of the first and last play.
	Oldest *int64 `json:"oldest"`
	Newest *int64 `json:"newest"`
	// Active is how many matching plays are still in progress; they are
	// kept and can be deleted once they finish.
	Active int64 `json:"active"`
}

// PreviewHistory counts what DeleteHistory would delete.
func (s *Service) PreviewHistory(ctx context.Context, f HistoryFilter) (HistoryCounts, error) {
	var c HistoryCounts
	if f.empty() {
		return c, ErrNoCriteria
	}
	where, args := f.where()
	err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(p.ip_address <> ''),0), COUNT(DISTINCT p.media_user_id),
		MIN(p.started_at), MAX(p.started_at) FROM plays p WHERE `+where, args...).Scan(&c.Plays, &c.WithIP, &c.Users, &c.Oldest, &c.Newest)
	if err != nil {
		return c, err
	}
	if err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM play_events WHERE play_id IN (SELECT p.id FROM plays p WHERE `+where+`)`, args...).Scan(&c.Events); err != nil {
		return c, err
	}
	activeWhere := strings.Replace(where, finished, "p.state NOT IN ('ended','short')", 1)
	err = s.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM plays p WHERE `+activeWhere, args...).Scan(&c.Active)
	return c, err
}

// DeleteHistory deletes the finished plays f selects, with their event
// timelines, in batches. It returns what was deleted.
func (s *Service) DeleteHistory(ctx context.Context, f HistoryFilter) (HistoryCounts, error) {
	before, err := s.PreviewHistory(ctx, f)
	if err != nil {
		return before, err
	}
	where, args := f.where()
	var deleted int64
	for {
		n, err := s.execCount(ctx, `DELETE FROM plays WHERE id IN (SELECT p.id FROM plays p WHERE `+where+` LIMIT ?)`, append(args, deleteBatch)...)
		deleted += n
		if err != nil {
			return s.deletedSince(ctx, f, before), err
		}
		if n < deleteBatch {
			break
		}
		if err := pause(ctx); err != nil {
			return s.deletedSince(ctx, f, before), err
		}
	}
	return s.deletedSince(ctx, f, before), nil
}

// deletedSince reports what disappeared between before and now.
func (s *Service) deletedSince(ctx context.Context, f HistoryFilter, before HistoryCounts) HistoryCounts {
	after, err := s.PreviewHistory(context.WithoutCancel(ctx), f)
	if err != nil {
		return before
	}
	return HistoryCounts{Plays: before.Plays - after.Plays, Events: before.Events - after.Events, WithIP: before.WithIP - after.WithIP,
		Users: before.Users, Oldest: before.Oldest, Newest: before.Newest, Active: after.Active}
}

// ForgetCounts describes what forgetting a media user removes.
type ForgetCounts struct {
	UserID   int64  `json:"user_id"`
	ServerID int64  `json:"server_id"`
	UserName string `json:"user_name"`
	Plays    int64  `json:"plays"`
	Events   int64  `json:"events"`
	WithIP   int64  `json:"with_ip"`
	// Devices only this user played on.
	Devices int64 `json:"devices"`
	// Active plays are kept until they finish.
	Active int64 `json:"active"`
}

// mediaUser loads a media user's server and name, honouring scope.
func (s *Service) mediaUser(ctx context.Context, userID int64, scope []int64) (int64, string, error) {
	var serverID int64
	var name string
	err := s.db.R.QueryRowContext(ctx, `SELECT server_id, name FROM media_users WHERE id=?`, userID).Scan(&serverID, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", ErrNotFound
	}
	if err != nil {
		return 0, "", err
	}
	if scope != nil && !contains(scope, serverID) {
		return 0, "", ErrNotFound
	}
	return serverID, name, nil
}

func contains(ids []int64, id int64) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// exclusiveDevices selects devices last used by the user that no other
// user's play refers to.
const exclusiveDevices = `SELECT d.id FROM devices d WHERE d.last_user_id = ?
	AND NOT EXISTS (SELECT 1 FROM plays p WHERE p.device_id = d.id AND (p.media_user_id IS NOT ? OR p.state NOT IN ('ended','short')))`

// PreviewForget counts what ForgetUser would remove.
func (s *Service) PreviewForget(ctx context.Context, userID int64, scope []int64) (ForgetCounts, error) {
	c := ForgetCounts{UserID: userID}
	var err error
	if c.ServerID, c.UserName, err = s.mediaUser(ctx, userID, scope); err != nil {
		return c, err
	}
	h, err := s.PreviewHistory(ctx, HistoryFilter{UserID: &userID})
	if err != nil {
		return c, err
	}
	c.Plays, c.Events, c.WithIP, c.Active = h.Plays, h.Events, h.WithIP, h.Active
	err = s.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM (`+exclusiveDevices+`)`, userID, userID).Scan(&c.Devices)
	return c, err
}

// ForgetUser deletes a media user's finished plays (with their timelines and
// IP addresses) and the devices only they used, and clears their email
// address and last activity time. The user's account on the media server is not touched,
// and Waywatch keeps the user entry so the next inventory sync does not
// announce them as a new user.
func (s *Service) ForgetUser(ctx context.Context, userID int64, scope []int64) (ForgetCounts, error) {
	before, err := s.PreviewForget(ctx, userID, scope)
	if err != nil {
		return before, err
	}
	h, err := s.DeleteHistory(ctx, HistoryFilter{UserID: &userID})
	out := before
	out.Plays, out.Events, out.WithIP, out.Active = h.Plays, h.Events, h.WithIP, h.Active
	if err != nil {
		out.Devices = 0
		return out, err
	}
	n, err := s.execCount(ctx, `DELETE FROM devices WHERE id IN (`+exclusiveDevices+`)`, userID, userID)
	out.Devices = n
	if err != nil {
		return out, err
	}
	if _, err := s.db.W.ExecContext(ctx, `UPDATE media_users SET email = '', email_manual = 0 WHERE id = ?`, userID); err != nil {
		return out, err
	}
	if h.Active == 0 {
		_, err = s.db.W.ExecContext(ctx, `UPDATE media_users SET last_activity_at = NULL WHERE id = ?`, userID)
	}
	return out, err
}

func (s *Service) execCount(ctx context.Context, q string, args ...any) (int64, error) {
	res, err := s.db.W.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// pause yields the writer between batches.
func pause(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(10 * time.Millisecond):
		return nil
	}
}
