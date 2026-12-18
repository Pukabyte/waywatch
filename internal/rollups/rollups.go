// Package rollups maintains pre-aggregated finished plays (migration 0020)
// so long-range statistics do not have to read every play.
//
// Rollups are derived data. Triggers on the plays table mark the UTC day of
// every finished play that is inserted, changed or deleted, whatever code
// does it (live plays ending, imports and their rollback, deletion, privacy
// requests, forgetting a user, retention pruning, removing a server). Refresh
// recomputes marked days from the plays, then the month rows built from
// them. Readers (internal/analytics) take rollups only for whole UTC days
// and months that are not marked, and read the plays for everything else:
// the edges of the requested range and any marked day. Results are
// therefore exact at all times, before, during and after a refresh.
//
// Rollups are kept per UTC hour (totals only), UTC day and UTC month.
// Statistics in other time zones still use them: a range or bucket
// boundary that is not on a UTC hour (zones with a 30 or 45 minute offset,
// or a range starting mid-hour) is read from the plays.
package rollups

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

// Lengths of the UTC periods, in milliseconds.
const (
	Hour = int64(3_600_000)
	Day  = int64(86_400_000)
)

// Grains of play_rollups and play_rollup_dirty.
const (
	GrainDay   = 1
	GrainMonth = 2
)

// Dimensions stored in play_rollups. Each matches a grouping of the
// statistics queries in internal/analytics; key, label and extra are
// computed exactly as those queries compute them.
const (
	DimUser       = "user"              // COALESCE(media_user_id,0); user name or "Unknown user"
	DimClient     = "client"            // client; client or "Unknown"
	DimDevice     = "device"            // COALESCE(device_id,0); device name or "Unknown"
	DimMethod     = "method"            // play method
	DimItemType   = "item_type"         // item type
	DimVideoCodec = "video_codec"       // source video codec; codec or "Unknown"
	DimOutcome    = "outcome"           // COALESCE(outcome,''); COALESCE(outcome,'unknown')
	DimSourceRes  = "source_resolution" // ResolutionLabel of the source, or "Unknown"
	DimStreamRes  = "stream_resolution" // ResolutionLabel of what was delivered, or "Unknown"
	DimReason     = "transcode_reason"  // transcode reasons of transcoded plays
	DimShow       = "show"              // series title of episodes; label MAX(item_remote_id)
	// DimItemPrefix + item type (movie, episode, track): key item_remote_id,
	// label MAX(title), extra MAX(series_title).
	DimItemPrefix = "item:"
)

// MonthOnly reports whether dim is kept per month only. Users, devices,
// items and series have nearly as many values per day as plays, so day
// rows would be almost as large as the plays they summarize; for these,
// whole months come from rollups and the rest of a range from the plays.
func MonthOnly(dim string) bool {
	switch dim {
	case DimUser, DimDevice, DimShow, DimItemPrefix + "movie", DimItemPrefix + "episode", DimItemPrefix + "track":
		return true
	}
	return false
}

// ItemKinds are the item types with per-item rollups (top lists).
var ItemKinds = []string{"movie", "episode", "track"}

// Dims lists every dimension stored in play_rollups.
var Dims = []string{DimUser, DimClient, DimDevice, DimMethod, DimItemType, DimVideoCodec, DimOutcome,
	DimSourceRes, DimStreamRes, DimReason, DimShow, DimItemPrefix + "movie", DimItemPrefix + "episode", DimItemPrefix + "track"}

// DayStart is the start of the UTC day containing ms (ms >= 0). It is the
// same expression the triggers use.
func DayStart(ms int64) int64 { return ms - ms%Day }

// MonthStart is the start of the UTC month containing ms.
func MonthStart(ms int64) int64 {
	t := time.UnixMilli(ms).UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC).UnixMilli()
}

// NextMonth is the start of the UTC month after the one starting at m.
func NextMonth(m int64) int64 {
	return time.UnixMilli(m).UTC().AddDate(0, 1, 0).UnixMilli()
}

// ResolutionLabel names a frame size by its common label ("" when unknown).
func ResolutionLabel(w, h sql.NullInt64) string {
	if !h.Valid || h.Int64 <= 0 {
		return ""
	}
	width, height := w.Int64, h.Int64
	switch {
	case width >= 3800 || height >= 2000:
		return "4K"
	case width >= 1900 || height >= 1000:
		return "1080p"
	case width >= 1260 || height >= 700:
		return "720p"
	case height >= 560:
		return "576p"
	case height >= 470:
		return "480p"
	default:
		return "SD"
	}
}

// StreamResolution is the resolution delivered: the source's unless the
// play was transcoded.
func StreamResolution(method string, sw, sh, ow, oh sql.NullInt64) string {
	if method != "transcode" {
		return ResolutionLabel(sw, sh)
	}
	return ResolutionLabel(ow, oh)
}

// TranscodeReasons parses a play's transcode_reasons column the way the
// statistics always have: anything that is not a JSON list of strings
// yields what json.Unmarshal manages to read.
func TranscodeReasons(raw string) []string {
	var rs []string
	_ = json.Unmarshal([]byte(raw), &rs)
	return rs
}

// Refresh brings every marked day, then every marked complete month, up to
// date. It works in short write transactions so polls are not held up, and
// returns how many days and months it recomputed. now decides which months
// are complete: the current month is left to day rows until it ends.
// It first indexes the plays queued for history search (IndexSearch).
func Refresh(ctx context.Context, db *database.DB, now time.Time) (int, error) {
	if _, err := IndexSearch(ctx, db); err != nil {
		return 0, err
	}
	total := 0
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, err := refreshDays(ctx, db)
		total += n
		if err != nil || n == 0 {
			if err != nil {
				return total, err
			}
			break
		}
	}
	cur := MonthStart(now.UnixMilli())
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		done, err := refreshMonth(ctx, db, cur)
		if err != nil {
			return total, err
		}
		if !done {
			return total, nil
		}
		total++
	}
}

// daysPerTx bounds one write transaction; a day of a large server takes a
// few milliseconds to recompute.
const (
	daysPerTx   = 16
	txTimeLimit = 50 * time.Millisecond
)

func refreshDays(ctx context.Context, db *database.DB) (int, error) {
	n := 0
	err := db.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		n, err = RefreshDays(ctx, tx, daysPerTx)
		return err
	})
	return n, err
}

// RefreshDays recomputes up to limit marked days inside tx (stopping early
// after txTimeLimit) and marks their months. It returns how many it did.
// Refresh is the normal entry point; this one exists for tests that need
// a partly refreshed database.
func RefreshDays(ctx context.Context, tx *sql.Tx, limit int) (int, error) {
	rows, err := tx.QueryContext(ctx, `SELECT start FROM play_rollup_dirty WHERE grain=? ORDER BY start LIMIT ?`, GrainDay, limit)
	if err != nil {
		return 0, err
	}
	var days []int64
	for rows.Next() {
		var d int64
		if err := rows.Scan(&d); err != nil {
			rows.Close()
			return 0, err
		}
		days = append(days, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	start := time.Now()
	w, err := newWriter(ctx, tx)
	if err != nil {
		return 0, err
	}
	defer w.close()
	n := 0
	for _, d := range days {
		if d >= 0 && d%Day == 0 {
			if err := w.recomputeDay(d); err != nil {
				return n, fmt.Errorf("rollups: day %d: %w", d, err)
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO play_rollup_dirty(grain,start) VALUES(?,?)`, GrainMonth, MonthStart(d)); err != nil {
				return n, err
			}
		}
		// Marks that are not day starts (plays before 1970) are never
		// read from rollups; just drop them.
		if _, err := tx.ExecContext(ctx, `DELETE FROM play_rollup_dirty WHERE grain=? AND start=?`, GrainDay, d); err != nil {
			return n, err
		}
		n++
		if time.Since(start) > txTimeLimit {
			break
		}
	}
	return n, nil
}

// refreshMonth recomputes one marked month that has ended and has no
// marked day, from its day rows. It reports whether it found one.
func refreshMonth(ctx context.Context, db *database.DB, current int64) (bool, error) {
	found := false
	err := db.Tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT start FROM play_rollup_dirty WHERE grain=? AND start<? ORDER BY start`, GrainMonth, current)
		if err != nil {
			return err
		}
		var months []int64
		for rows.Next() {
			var m int64
			if err := rows.Scan(&m); err != nil {
				rows.Close()
				return err
			}
			months = append(months, m)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		m := int64(-1)
		for _, c := range months {
			var dirtyDays int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM play_rollup_dirty WHERE grain=? AND start>=? AND start<?`,
				GrainDay, c, NextMonth(c)).Scan(&dirtyDays); err != nil {
				return err
			}
			if dirtyDays == 0 {
				m = c
				break
			}
		}
		if m < 0 {
			return nil
		}
		found = true
		end := NextMonth(m)
		for _, dim := range Dims {
			if MonthOnly(dim) {
				continue
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM play_rollups WHERE dim=? AND grain=? AND start=?`, dim, GrainMonth, m); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO play_rollups(dim,grain,start,server_id,key,label,extra,plays,watched_ms)
				SELECT dim, ?, ?, server_id, key, MAX(label), MAX(extra), SUM(plays), SUM(watched_ms)
				FROM play_rollups WHERE dim=? AND grain=? AND start>=? AND start<? GROUP BY server_id, key`,
				GrainMonth, m, dim, GrainDay, m, end); err != nil {
				return err
			}
		}
		// Dimensions without day rows are aggregated from the month's plays.
		w, err := newWriter(ctx, tx)
		if err != nil {
			return err
		}
		defer w.close()
		if err := w.recompute(m, end, GrainMonth, false); err != nil {
			return fmt.Errorf("rollups: month %d: %w", m, err)
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM play_rollup_dirty WHERE grain=? AND start=?`, GrainMonth, m)
		return err
	})
	return found, err
}
