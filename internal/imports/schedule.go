package imports

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
)

// HistorySchedule controls automatic imports of recently finished plays.
type HistorySchedule struct {
	ServerID        int64  `json:"server_id"`
	Enabled         bool   `json:"enabled"`
	IntervalSeconds int64  `json:"interval_seconds"`
	TimeZone        string `json:"time_zone"`
	LastStartedAt   *int64 `json:"last_started_at,omitempty"`
	LastSuccessAt   *int64 `json:"last_success_at,omitempty"`
	LastError       string `json:"last_error,omitempty"`
}

func (s *Service) UseTracker(t *sessions.Tracker) { s.tracker = t }

func (s *Service) ListHistorySchedules(ctx context.Context) ([]HistorySchedule, error) {
	// Start the least-recently-run schedule first so several due servers share
	// the single import worker fairly.
	rows, err := s.db.R.QueryContext(ctx, `SELECT server_id,enabled,interval_seconds,time_zone,last_started_at,last_success_at,last_error FROM history_import_schedules ORDER BY COALESCE(last_started_at,0),server_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HistorySchedule
	for rows.Next() {
		var x HistorySchedule
		if err := rows.Scan(&x.ServerID, &x.Enabled, &x.IntervalSeconds, &x.TimeZone, &x.LastStartedAt, &x.LastSuccessAt, &x.LastError); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// SetHistorySchedule changes an explicitly enabled schedule. Only providers
// with a native server history reader are eligible.
func (s *Service) SetHistorySchedule(ctx context.Context, x HistorySchedule) error {
	if x.IntervalSeconds == 0 {
		x.IntervalSeconds = 900
	}
	if x.TimeZone == "" {
		x.TimeZone = "UTC"
	}
	if _, err := time.LoadLocation(x.TimeZone); err != nil {
		return inputErr("invalid history import time zone")
	}
	if x.IntervalSeconds < 300 || x.IntervalSeconds > 86400 {
		return inputErr("history import interval must be between 300 and 86400 seconds")
	}
	srv, err := s.servers.Get(ctx, x.ServerID)
	if err != nil {
		return err
	}
	switch srv.Provider {
	case providers.KindEmby, providers.KindPlex, providers.KindSilo:
	default:
		return inputErr("automatic history imports support Emby, Plex and Silo only")
	}
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO history_import_schedules(server_id,enabled,interval_seconds,time_zone,updated_at) VALUES(?,?,?,?,?) ON CONFLICT(server_id) DO UPDATE SET enabled=excluded.enabled,interval_seconds=excluded.interval_seconds,time_zone=excluded.time_zone,updated_at=excluded.updated_at`, x.ServerID, x.Enabled, x.IntervalSeconds, x.TimeZone, s.now().UnixMilli())
	return err
}

func (s *Service) scheduleLoop(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		s.runDueSchedules(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Service) runDueSchedules(ctx context.Context) {
	if s.tracker == nil || s.anyActive() {
		return
	}
	list, err := s.ListHistorySchedules(ctx)
	if err != nil {
		s.log.Warn("list history import schedules", "err", err)
		return
	}
	now := s.now().UnixMilli()
	for _, x := range list {
		if !x.Enabled || (x.LastStartedAt != nil && now-*x.LastStartedAt < x.IntervalSeconds*1000) {
			continue
		}
		s.runSchedule(ctx, x)
		return
	}
}

func (s *Service) anyActive() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.active != nil }

func (s *Service) runSchedule(ctx context.Context, schedule HistorySchedule) {
	serverID := schedule.ServerID
	_, _ = s.db.W.ExecContext(ctx, `UPDATE history_import_schedules SET last_started_at=?,last_error='' WHERE server_id=?`, s.now().UnixMilli(), serverID)
	err := s.runHistorySchedule(ctx, serverID, schedule.TimeZone)
	if err != nil {
		_, _ = s.db.W.ExecContext(ctx, `UPDATE history_import_schedules SET last_error=? WHERE server_id=?`, clean(err.Error(), 400), serverID)
		s.log.Warn("automatic history import", "server_id", serverID, "err", err)
		return
	}
	_, _ = s.db.W.ExecContext(ctx, `UPDATE history_import_schedules SET last_success_at=?,last_error='' WHERE server_id=?`, s.now().UnixMilli(), serverID)
}

func (s *Service) runHistorySchedule(ctx context.Context, serverID int64, timeZone string) (runErr error) {
	imp, err := s.CreatePull(ctx, serverID, Options{TimeZone: timeZone, Since: s.now().Add(-7 * 24 * time.Hour).UnixMilli()}, "system")
	if err != nil {
		return err
	}
	importID := imp.ID
	defer func() {
		if runErr != nil && !s.isActive(importID) {
			// Failed staging/mapping must not exhaust the open-import limit.
			_ = s.Delete(context.WithoutCancel(ctx), importID)
		}
	}()
	imp, err = s.waitSchedule(ctx, imp.ID, StatusReady)
	if err != nil {
		return err
	}
	if err = s.removeUnsettled(ctx, imp.ID, s.activePairs(serverID)); err != nil {
		return err
	}
	p, err := s.Preview(ctx, imp.ID, func(int64) bool { return true })
	if err != nil {
		return err
	}
	if len(p.Servers) == 0 {
		return s.Delete(ctx, imp.ID)
	}
	if p.UsersTruncated {
		return fmt.Errorf("automatic history import has too many users for exact mapping")
	}
	m := Mapping{DuplicateWindowMinutes: 5, SkipProbableDuplicates: true, DefaultUserAction: ActionSkip}
	for _, v := range p.Servers {
		id := serverID
		m.Servers = append(m.Servers, ServerDecision{ServerKey: v.ServerKey, TargetServerID: &id})
	}
	for _, u := range p.Users {
		matched := false
		for _, c := range u.Candidates {
			if c.Match == "id" && c.RemoteID == u.UserID {
				id := c.MediaUserID
				m.Users = append(m.Users, UserDecision{ServerKey: u.ServerKey, UserKey: u.UserKey, Action: ActionMap, MediaUserID: &id})
				matched = true
				break
			}
		}
		if !matched {
			// A server pull supplies the media server's own user id. Creating a
			// previously unseen user preserves attribution without using a
			// name-only match.
			m.Users = append(m.Users, UserDecision{ServerKey: u.ServerKey, UserKey: u.UserKey, Action: ActionCreate})
		}
	}
	if err = s.SetMapping(ctx, imp.ID, m, func(int64) bool { return true }); err != nil {
		return err
	}
	if err = s.removeUnsettled(ctx, imp.ID, s.activePairs(serverID)); err != nil {
		return err
	}
	duplicates, err := s.Duplicates(ctx, imp.ID)
	if err != nil {
		return err
	}
	if duplicates.Checked == duplicates.Existing+duplicates.Probable {
		return s.Delete(ctx, imp.ID)
	}
	if err = s.Commit(ctx, imp.ID, func(int64) bool { return true }); err != nil {
		return err
	}
	_, err = s.waitSchedule(ctx, imp.ID, StatusCommitted)
	return err
}

func (s *Service) waitSchedule(ctx context.Context, id int64, want string) (*Import, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	for {
		x, err := s.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		if x.Status == want && !s.isActive(id) {
			return x, nil
		}
		if x.Status == StatusFailed || (want == StatusCommitted && x.Status == StatusReady && !s.isActive(id)) {
			return nil, fmt.Errorf("import %d: %s", id, x.Message)
		}
		select {
		case <-ctx.Done():
			// The scheduler owns this job. Cancelling it prevents a timed-out
			// provider request from keeping the single import slot occupied.
			_ = s.Cancel(id)
			return nil, ctx.Err()
		case <-t.C:
		}
	}
}

func (s *Service) activePairs(serverID int64) map[[2]string]bool {
	out := map[[2]string]bool{}
	if s.tracker == nil {
		return nil
	}
	found := false
	for _, snap := range s.tracker.Snapshots() {
		if snap.ServerID == serverID {
			found = true
			if snap.Status != "online" {
				return nil
			}
			for _, v := range snap.Sessions {
				if v.UserID == "" || v.Item.ID == "" {
					return nil
				}
				out[[2]string{normalizeID(v.UserID), v.Item.ID}] = true
			}
		}
	}
	if !found {
		return nil
	}
	return out
}

func normalizeID(v string) string { return strings.ToLower(strings.ReplaceAll(v, "-", "")) }

// removeUnsettled defers only the active user/item pair. Every run rereads
// the source, so removing it from this staging area cannot lose the record.
func (s *Service) removeUnsettled(ctx context.Context, id int64, active map[[2]string]bool) error {
	if active == nil {
		return fmt.Errorf("active session lacks a user or item id")
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT seq,user_id,item_id,data FROM import_rows WHERE import_id=?`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	var drop []int64
	for rows.Next() {
		var seq int64
		var user, item, data string
		if err := rows.Scan(&seq, &user, &item, &data); err != nil {
			return err
		}
		var h providers.HistoricalPlay
		if err := json.Unmarshal([]byte(data), &h); err != nil {
			return err
		}
		settled := s.now().Add(-2 * time.Minute)
		// Plex's watch history has no stop time: viewedAt is a completed-watch
		// event, not an in-progress session. It needs a short settling period.
		// Other sources without a stop time still fail closed.
		unsettled := h.Source == "plex-history" && h.StartedAt.After(settled) ||
			h.Source != "plex-history" && (h.StoppedAt.IsZero() || h.StoppedAt.After(settled))
		if active[[2]string{normalizeID(user), item}] || unsettled {
			drop = append(drop, seq)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, seq := range drop {
		if _, err := s.db.W.ExecContext(ctx, `DELETE FROM import_rows WHERE import_id=? AND seq=?`, id, seq); err != nil {
			return err
		}
	}
	return nil
}
