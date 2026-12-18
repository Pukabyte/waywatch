package diagnostics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"
)

// Endpoint groups associate several test endpoints of one media server, for
// example a CDN hostname, the direct origin and an internal reverse proxy,
// so they can be compared with the same bounded suite (see compare.go).

// Group limits.
const (
	maxGroupsPerServer  = 10
	minGroupMembers     = 2
	maxGroupMembers     = 6
	maxGroupProbes      = 10
	minScheduleMinutes  = 30
	maxScheduleMinutes  = 1440
	DefaultScheduleMins = 60 // suggested in the UI when a schedule is turned on
)

// Group is an endpoint group.
type Group struct {
	ID              int64   `json:"id"`
	ServerID        int64   `json:"server_id"`
	Name            string  `json:"name"`
	EndpointIDs     []int64 `json:"endpoint_ids"` // test order
	ProbeCheckIDs   []int64 `json:"probe_check_ids"`
	ScheduleMinutes int     `json:"schedule_minutes"` // 0 = no schedule
	NextRunAt       *int64  `json:"next_run_at"`
	CreatedAt       int64   `json:"created_at"`
	UpdatedAt       int64   `json:"updated_at"`
	// LastComparison is the newest stored run, without its endpoint results.
	LastComparison *ComparisonRef `json:"last_comparison"`
}

// ComparisonRef identifies a stored comparison.
type ComparisonRef struct {
	ID         int64  `json:"id"`
	TS         int64  `json:"ts"`
	Source     string `json:"source"`
	DurationMS int64  `json:"duration_ms"`
}

// GroupInput creates or replaces a group.
type GroupInput struct {
	ServerID        int64   `json:"server_id"`
	Name            string  `json:"name"`
	EndpointIDs     []int64 `json:"endpoint_ids"`
	ProbeCheckIDs   []int64 `json:"probe_check_ids"`
	ScheduleMinutes int     `json:"schedule_minutes"`
}

// Limits of groups, for the API.
type GroupLimits struct {
	MaxGroupsPerServer     int `json:"max_groups_per_server"`
	MinMembers             int `json:"min_members"`
	MaxMembers             int `json:"max_members"`
	MaxProbes              int `json:"max_probes"`
	MinScheduleMinutes     int `json:"min_schedule_minutes"`
	MaxScheduleMinutes     int `json:"max_schedule_minutes"`
	DefaultScheduleMinutes int `json:"default_schedule_minutes"`
	CompareCooldownSeconds int `json:"compare_cooldown_seconds"`
}

// GroupLimitsInfo returns the group limits.
func (s *Service) GroupLimitsInfo() GroupLimits {
	return GroupLimits{MaxGroupsPerServer: maxGroupsPerServer, MinMembers: minGroupMembers, MaxMembers: maxGroupMembers,
		MaxProbes: maxGroupProbes, MinScheduleMinutes: minScheduleMinutes, MaxScheduleMinutes: maxScheduleMinutes,
		DefaultScheduleMinutes: DefaultScheduleMins, CompareCooldownSeconds: int(s.opts.CompareCooldown.Seconds())}
}

func uniqueIDs(in []int64) ([]int64, bool) {
	out := []int64{}
	for _, id := range in {
		if id <= 0 {
			return nil, false
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, true
}

// validateGroup normalizes the input. Endpoints must belong to the group's
// server; probe checks must exist and be linked to it.
func (s *Service) validateGroup(ctx context.Context, in *GroupInput) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 100 {
		return invalid("name must be 1 to 100 characters")
	}
	ids, ok := uniqueIDs(in.EndpointIDs)
	if !ok || len(ids) < minGroupMembers || len(ids) > maxGroupMembers {
		return invalid("choose %d to %d different endpoints of the same server", minGroupMembers, maxGroupMembers)
	}
	in.EndpointIDs = ids
	for _, id := range ids {
		e, err := s.Endpoint(ctx, id)
		if errors.Is(err, ErrNotFound) || (err == nil && e.ServerID != in.ServerID) {
			return invalid("endpoint %d is not an endpoint of this server", id)
		}
		if err != nil {
			return err
		}
	}
	probes, ok := uniqueIDs(in.ProbeCheckIDs)
	if !ok || len(probes) > maxGroupProbes {
		return invalid("choose at most %d probe checks", maxGroupProbes)
	}
	in.ProbeCheckIDs = probes
	if len(probes) > 0 {
		if s.probes == nil {
			return invalid("remote probes are not available")
		}
		for _, id := range probes {
			c, err := s.probes.GetCheck(ctx, id)
			if err != nil || c.ServerID == nil || *c.ServerID != in.ServerID {
				return invalid("probe check %d is not a check linked to this server", id)
			}
		}
	}
	if in.ScheduleMinutes != 0 && (in.ScheduleMinutes < minScheduleMinutes || in.ScheduleMinutes > maxScheduleMinutes) {
		return invalid("schedule_minutes must be 0 (no schedule) or between %d and %d", minScheduleMinutes, maxScheduleMinutes)
	}
	return nil
}

const groupCols = `id,server_id,name,probe_check_ids,schedule_minutes,next_run_at,created_at,updated_at`

func (s *Service) scanGroups(ctx context.Context, rows *sql.Rows) ([]*Group, error) {
	out := []*Group{}
	for rows.Next() {
		var g Group
		var probes string
		var next sql.NullInt64
		if err := rows.Scan(&g.ID, &g.ServerID, &g.Name, &probes, &g.ScheduleMinutes, &next, &g.CreatedAt, &g.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		g.ProbeCheckIDs = []int64{}
		_ = json.Unmarshal([]byte(probes), &g.ProbeCheckIDs)
		if next.Valid {
			g.NextRunAt = &next.Int64
		}
		out = append(out, &g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, g := range out {
		g.EndpointIDs = []int64{}
		mrows, err := s.db.R.QueryContext(ctx, `SELECT endpoint_id FROM diag_endpoint_group_members WHERE group_id=? ORDER BY position`, g.ID)
		if err != nil {
			return nil, err
		}
		for mrows.Next() {
			var id int64
			if err := mrows.Scan(&id); err != nil {
				mrows.Close()
				return nil, err
			}
			g.EndpointIDs = append(g.EndpointIDs, id)
		}
		mrows.Close()
		var ref ComparisonRef
		err = s.db.R.QueryRowContext(ctx, `SELECT id, ts, source, duration_ms FROM diag_comparisons WHERE group_id=? ORDER BY ts DESC, id DESC LIMIT 1`, g.ID).
			Scan(&ref.ID, &ref.TS, &ref.Source, &ref.DurationMS)
		if err == nil {
			g.LastComparison = &ref
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	return out, nil
}

// Groups lists groups, optionally of one server or within a scope.
func (s *Service) Groups(ctx context.Context, serverID int64, scope []int64) ([]*Group, error) {
	q := `SELECT ` + groupCols + ` FROM diag_endpoint_groups`
	var where []string
	var args []any
	if serverID > 0 {
		where, args = append(where, "server_id=?"), append(args, serverID)
	}
	if scope != nil {
		w, a := inScope("server_id", scope)
		where, args = append(where, w), append(args, a...)
	}
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	rows, err := s.db.R.QueryContext(ctx, q+` ORDER BY server_id, name COLLATE NOCASE, id`, args...)
	if err != nil {
		return nil, err
	}
	return s.scanGroups(ctx, rows)
}

// Group returns one group.
func (s *Service) Group(ctx context.Context, id int64) (*Group, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+groupCols+` FROM diag_endpoint_groups WHERE id=?`, id)
	if err != nil {
		return nil, err
	}
	list, err := s.scanGroups(ctx, rows)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return list[0], nil
}

func (s *Service) nextRun(minutes int) any {
	if minutes == 0 {
		return nil
	}
	return s.now().Add(minutesDur(minutes)).UnixMilli()
}

func (s *Service) writeMembers(ctx context.Context, tx *sql.Tx, id int64, ids []int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM diag_endpoint_group_members WHERE group_id=?`, id); err != nil {
		return err
	}
	for i, eid := range ids {
		if _, err := tx.ExecContext(ctx, `INSERT INTO diag_endpoint_group_members(group_id,endpoint_id,position) VALUES(?,?,?)`, id, eid, i); err != nil {
			return err
		}
	}
	return nil
}

// CreateGroup stores a group.
func (s *Service) CreateGroup(ctx context.Context, in GroupInput) (*Group, error) {
	if _, err := s.servers.Get(ctx, in.ServerID); err != nil {
		return nil, invalid("server %d does not exist", in.ServerID)
	}
	if err := s.validateGroup(ctx, &in); err != nil {
		return nil, err
	}
	var n int
	if err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM diag_endpoint_groups WHERE server_id=?`, in.ServerID).Scan(&n); err != nil {
		return nil, err
	}
	if n >= maxGroupsPerServer {
		return nil, invalid("a server can have at most %d endpoint groups", maxGroupsPerServer)
	}
	probes, _ := json.Marshal(in.ProbeCheckIDs)
	now := s.now().UnixMilli()
	var id int64
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO diag_endpoint_groups(server_id,name,probe_check_ids,schedule_minutes,next_run_at,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
			in.ServerID, in.Name, string(probes), in.ScheduleMinutes, s.nextRun(in.ScheduleMinutes), now, now)
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		return s.writeMembers(ctx, tx, id, in.EndpointIDs)
	})
	if err != nil {
		return nil, err
	}
	return s.Group(ctx, id)
}

// UpdateGroup replaces a group. The server cannot change. Changing the
// schedule restarts its interval.
func (s *Service) UpdateGroup(ctx context.Context, id int64, in GroupInput) (*Group, error) {
	old, err := s.Group(ctx, id)
	if err != nil {
		return nil, err
	}
	in.ServerID = old.ServerID
	if err := s.validateGroup(ctx, &in); err != nil {
		return nil, err
	}
	probes, _ := json.Marshal(in.ProbeCheckIDs)
	next := any(old.NextRunAt)
	if old.NextRunAt == nil || in.ScheduleMinutes != old.ScheduleMinutes {
		next = s.nextRun(in.ScheduleMinutes)
	}
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE diag_endpoint_groups SET name=?, probe_check_ids=?, schedule_minutes=?, next_run_at=?, updated_at=? WHERE id=?`,
			in.Name, string(probes), in.ScheduleMinutes, next, s.now().UnixMilli(), id); err != nil {
			return err
		}
		return s.writeMembers(ctx, tx, id, in.EndpointIDs)
	})
	if err != nil {
		return nil, err
	}
	return s.Group(ctx, id)
}

// DeleteGroup removes a group and its comparisons. The endpoints stay.
func (s *Service) DeleteGroup(ctx context.Context, id int64) error {
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM diag_endpoint_groups WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
