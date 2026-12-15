package reports

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/notify"
)

// Run statuses.
const (
	RunRunning = "running"
	RunSent    = "sent"    // every channel accepted the report
	RunPartial = "partial" // some channels failed
	RunFailed  = "failed"  // building failed or every channel failed
	RunSkipped = "skipped" // a scheduled time was missed while Waywatch was not running
)

// Run triggers.
const (
	TriggerSchedule = "schedule"
	TriggerManual   = "manual"
)

// Run is one row of a report's run history.
type Run struct {
	ID          int64                  `json:"id"`
	ReportID    int64                  `json:"report_id"`
	Trigger     string                 `json:"trigger"`
	Status      string                 `json:"status"`
	ScheduledAt *int64                 `json:"scheduled_at"`
	StartedAt   int64                  `json:"started_at"`
	FinishedAt  *int64                 `json:"finished_at"`
	DurationMS  *int64                 `json:"duration_ms"`
	RangeFrom   int64                  `json:"range_from"`
	RangeTo     int64                  `json:"range_to"`
	Timezone    string                 `json:"timezone"`
	Error       string                 `json:"error"`
	Deliveries  []notify.MessageResult `json:"deliveries"`
	Actor       string                 `json:"actor"`
}

// Retention of the run history.
const (
	runsPerReport = 100
	runMaxAge     = 180 * 24 * time.Hour
)

// store persists reports and runs.
type store struct{ db *database.DB }

const reportCols = `id,name,enabled,sections,server_ids,schedule,range_kind,top_n,branding,next_run_at,last_run_at,created_at,updated_at`

func scanReport(row interface{ Scan(...any) error }) (*Report, error) {
	var r Report
	var secs, sched, brand string
	var srv sql.NullString
	var next, last sql.NullInt64
	if err := row.Scan(&r.ID, &r.Name, &r.Enabled, &secs, &srv, &sched, &r.Range, &r.TopN, &brand, &next, &last, &r.CreatedAt, &r.UpdatedAt); err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(secs), &r.Sections)
	if r.Sections == nil {
		r.Sections = []Section{}
	}
	if srv.Valid {
		r.ServerIDs = []int64{}
		_ = json.Unmarshal([]byte(srv.String), &r.ServerIDs)
	}
	_ = json.Unmarshal([]byte(sched), &r.Schedule)
	_ = json.Unmarshal([]byte(brand), &r.Branding)
	if next.Valid {
		r.NextRunAt = &next.Int64
	}
	if last.Valid {
		r.LastRunAt = &last.Int64
	}
	r.ChannelIDs = []int64{}
	r.Channels = []ChannelRef{}
	return &r, nil
}

// attach loads channels and the latest run of each report.
func (s *store) attach(ctx context.Context, list []*Report) error {
	if len(list) == 0 {
		return nil
	}
	byID := map[int64]*Report{}
	for _, r := range list {
		byID[r.ID] = r
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT rc.report_id, c.id, c.name, c.kind, c.enabled FROM report_channels rc
		JOIN notification_channels c ON c.id=rc.channel_id ORDER BY c.name COLLATE NOCASE, c.id`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var rid int64
		var c ChannelRef
		if err := rows.Scan(&rid, &c.ID, &c.Name, &c.Kind, &c.Enabled); err != nil {
			rows.Close()
			return err
		}
		if r := byID[rid]; r != nil {
			r.ChannelIDs = append(r.ChannelIDs, c.ID)
			r.Channels = append(r.Channels, c)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	runs, err := s.query(ctx, `SELECT `+runCols+` FROM report_runs WHERE id IN (SELECT MAX(id) FROM report_runs GROUP BY report_id)`)
	if err != nil {
		return err
	}
	for _, run := range runs {
		if r := byID[run.ReportID]; r != nil {
			r.LastRun = run
		}
	}
	return nil
}

func (s *store) list(ctx context.Context) ([]*Report, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+reportCols+` FROM reports ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	out := []*Report{}
	for rows.Next() {
		r, err := scanReport(rows)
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
	return out, s.attach(ctx, out)
}

func (s *store) get(ctx context.Context, id int64) (*Report, error) {
	r, err := scanReport(s.db.R.QueryRowContext(ctx, `SELECT `+reportCols+` FROM reports WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return r, s.attach(ctx, []*Report{r})
}

func checkExist(ctx context.Context, tx *sql.Tx, table, field string, ids []int64) error {
	for _, id := range ids {
		var one int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM `+table+` WHERE id=?`, id).Scan(&one); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return invalid("%s: %d does not exist", field, id)
			}
			return err
		}
	}
	return nil
}

func (s *store) write(ctx context.Context, tx *sql.Tx, id int64, in *Input, next *int64, now int64) error {
	secs, _ := json.Marshal(in.Sections)
	sched, _ := json.Marshal(in.Schedule)
	brand, _ := json.Marshal(in.Branding)
	var srv any
	if in.ServerIDs != nil {
		b, _ := json.Marshal(in.ServerIDs)
		srv = string(b)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE reports SET name=?, enabled=?, sections=?, server_ids=?, schedule=?, range_kind=?, top_n=?, branding=?,
		next_run_at=?, updated_at=? WHERE id=?`, in.Name, *in.Enabled, string(secs), srv, string(sched), in.Range, in.TopN, string(brand),
		database.NullInt(next), now, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM report_channels WHERE report_id=?`, id); err != nil {
		return err
	}
	for _, c := range in.ChannelIDs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO report_channels(report_id,channel_id) VALUES(?,?)`, id, c); err != nil {
			return err
		}
	}
	return nil
}

func (s *store) create(ctx context.Context, in *Input, next *int64, now int64) (int64, error) {
	var id int64
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM reports`).Scan(&n); err != nil {
			return err
		}
		if n >= MaxReports {
			return invalid("at most %d reports", MaxReports)
		}
		if err := checkExist(ctx, tx, "servers", "server_ids", in.ServerIDs); err != nil {
			return err
		}
		if err := checkExist(ctx, tx, "notification_channels", "channel_ids", in.ChannelIDs); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO reports(name,range_kind,created_at,updated_at) VALUES(?,?,?,?)`, in.Name, in.Range, now, now)
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		return s.write(ctx, tx, id, in, next, now)
	})
	return id, err
}

func (s *store) update(ctx context.Context, id int64, in *Input, next *int64, now int64) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		var one int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM reports WHERE id=?`, id).Scan(&one); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if err := checkExist(ctx, tx, "servers", "server_ids", in.ServerIDs); err != nil {
			return err
		}
		if err := checkExist(ctx, tx, "notification_channels", "channel_ids", in.ChannelIDs); err != nil {
			return err
		}
		return s.write(ctx, tx, id, in, next, now)
	})
}

func (s *store) delete(ctx context.Context, id int64) error {
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM reports WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// due returns enabled reports whose next run is at or before now.
func (s *store) due(ctx context.Context, now int64) ([]*Report, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+reportCols+` FROM reports WHERE enabled=1 AND next_run_at IS NOT NULL AND next_run_at<=? ORDER BY next_run_at`, now)
	if err != nil {
		return nil, err
	}
	out := []*Report{}
	for rows.Next() {
		r, err := scanReport(rows)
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
	return out, s.attach(ctx, out)
}

// advance moves a report's next run forward if it still equals expected
// (so a concurrent edit wins).
func (s *store) advance(ctx context.Context, id, expected int64, next *int64) (bool, error) {
	res, err := s.db.W.ExecContext(ctx, `UPDATE reports SET next_run_at=? WHERE id=? AND next_run_at=?`, database.NullInt(next), id, expected)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// ---------------------------------------------------------------- runs

const runCols = `id,report_id,trigger,status,scheduled_at,started_at,finished_at,duration_ms,range_from,range_to,timezone,error,deliveries,actor`

func scanRun(row interface{ Scan(...any) error }) (*Run, error) {
	var r Run
	var sched, fin, dur sql.NullInt64
	var dels string
	if err := row.Scan(&r.ID, &r.ReportID, &r.Trigger, &r.Status, &sched, &r.StartedAt, &fin, &dur, &r.RangeFrom, &r.RangeTo,
		&r.Timezone, &r.Error, &dels, &r.Actor); err != nil {
		return nil, err
	}
	if sched.Valid {
		r.ScheduledAt = &sched.Int64
	}
	if fin.Valid {
		r.FinishedAt = &fin.Int64
	}
	if dur.Valid {
		r.DurationMS = &dur.Int64
	}
	_ = json.Unmarshal([]byte(dels), &r.Deliveries)
	if r.Deliveries == nil {
		r.Deliveries = []notify.MessageResult{}
	}
	return &r, nil
}

func (s *store) query(ctx context.Context, q string, args ...any) ([]*Run, error) {
	rows, err := s.db.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *store) runs(ctx context.Context, reportID int64, before int64, limit int) ([]*Run, error) {
	if limit <= 0 || limit > runsPerReport {
		limit = 50
	}
	q := `SELECT ` + runCols + ` FROM report_runs WHERE report_id=?`
	args := []any{reportID}
	if before > 0 {
		q += ` AND id<?`
		args = append(args, before)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	return s.query(ctx, q, append(args, limit)...)
}

func (s *store) run(ctx context.Context, reportID, runID int64) (*Run, error) {
	list, err := s.query(ctx, `SELECT `+runCols+` FROM report_runs WHERE report_id=? AND id=?`, reportID, runID)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrRunNotFound
	}
	return list[0], nil
}

func (s *store) startRun(ctx context.Context, r *Run) (int64, error) {
	dels, _ := json.Marshal(r.Deliveries)
	res, err := s.db.W.ExecContext(ctx, `INSERT INTO report_runs(report_id,trigger,status,scheduled_at,started_at,finished_at,duration_ms,range_from,range_to,timezone,error,deliveries,actor)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, r.ReportID, r.Trigger, r.Status, database.NullInt(r.ScheduledAt), r.StartedAt,
		database.NullInt(r.FinishedAt), database.NullInt(r.DurationMS), r.RangeFrom, r.RangeTo, r.Timezone, truncate(r.Error, 1000), string(dels), r.Actor)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *store) finishRun(ctx context.Context, r *Run) error {
	for i := range r.Deliveries {
		r.Deliveries[i].Error = truncate(r.Deliveries[i].Error, 500)
	}
	dels, _ := json.Marshal(r.Deliveries)
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE report_runs SET status=?, finished_at=?, duration_ms=?, error=?, deliveries=? WHERE id=?`,
			r.Status, database.NullInt(r.FinishedAt), database.NullInt(r.DurationMS), truncate(r.Error, 1000), string(dels), r.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE reports SET last_run_at=? WHERE id=?`, r.StartedAt, r.ReportID); err != nil {
			return err
		}
		// Keep the newest runsPerReport runs of this report.
		_, err := tx.ExecContext(ctx, `DELETE FROM report_runs WHERE report_id=? AND id <= (SELECT id FROM report_runs WHERE report_id=? ORDER BY id DESC LIMIT 1 OFFSET ?)`,
			r.ReportID, r.ReportID, runsPerReport)
		return err
	})
}

// prune applies the age limit to the run history.
func (s *store) prune(ctx context.Context, now time.Time) error {
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM report_runs WHERE started_at<?`, now.Add(-runMaxAge).UnixMilli())
	return err
}

// abandonRunning marks runs left running by a previous process.
func (s *store) abandonRunning(ctx context.Context, now int64) error {
	_, err := s.db.W.ExecContext(ctx, `UPDATE report_runs SET status='failed', error='Waywatch stopped before the run finished.', finished_at=? WHERE status='running'`, now)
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

// fileSlug makes a safe file name part from a report name.
func fileSlug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		default:
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
				dash = true
			}
		}
		if b.Len() >= 40 {
			break
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "report"
	}
	return out
}

// FileName is the download file name for a report and period.
func FileName(d *Data, ext string) string {
	return fmt.Sprintf("waywatch-%s-%s.%s", fileSlug(d.Name), d.Period.From.Format("2006-01-02"), ext)
}
