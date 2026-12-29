package retention

import (
	"context"
	"database/sql"
	"time"
)

// Built-in policies for the core tables. Defaults keep history, timelines,
// IP addresses, library snapshots and the audit log forever, so upgrading
// never deletes anything an administrator has not chosen to delete. Only
// high-volume operational data has a finite default.
func init() {
	Register(Policy{
		Key:         "plays",
		Label:       "Playback history",
		Description: "Finished plays, including their event timelines. Statistics are computed from these rows, so pruning them also removes them from statistics. Plays still in progress are never pruned.",
		Group:       "History",
		Unit:        "plays",
		Table:       "plays",
		Column:      "started_at",
		Where:       "state IN ('ended','short')",
	})
	Register(Policy{
		Key:         "short_plays",
		Label:       "Short play attempts",
		Description: "Plays that were watched for less than the minimum and are not counted. Can be removed earlier than the playback history; the rule for unusually many plays needs those of its window.",
		Group:       "History",
		Unit:        "attempts",
		Table:       "plays",
		Column:      "started_at",
		Where:       "state = 'short'",
	})
	Register(Policy{
		Key:         "play_events",
		Label:       "Playback event timelines",
		Description: "The pause, resume, seek and stop timeline shown in a play's details. Can be trimmed earlier than the plays themselves; totals such as watch time are kept on the play.",
		Group:       "History",
		Unit:        "events",
		Table:       "play_events",
		Column:      "ts",
	})
	Register(Policy{
		Key:         "ip_addresses",
		Label:       "IP addresses",
		Description: "Client IP addresses on plays, and the sign-in addresses in the audit log and on sign-in sessions. Expired addresses are blanked; the plays and log entries are kept.",
		Group:       "Privacy",
		Unit:        "addresses",
		Action:      "clear",
		Count:       countIPs,
		Prune:       clearIPs,
	})
	Register(Policy{
		Key:         "server_checks",
		Label:       "Server reachability checks",
		Description: "One row per poll of each media server, used for the uptime summary on the Servers page.",
		Group:       "Monitoring",
		DefaultDays: 90,
		Note:        "The uptime summary looks back at most 90 days, so older checks are not shown anywhere.",
		Table:       "server_checks",
		Column:      "ts",
	})
	Register(Policy{
		Key:         "library_snapshots",
		Label:       "Library size snapshots",
		Description: "One item count per library per day, used for library growth.",
		Group:       "Monitoring",
		Count:       countSnapshots,
		Prune:       pruneSnapshots,
	})
	Register(Policy{
		Key:         "audit_log",
		Label:       "Audit log",
		Description: "Administrative actions: sign-ins, configuration changes, deletions and exports.",
		Group:       "Security",
		MinDays:     30,
		Table:       "audit_log",
		Column:      "ts",
	})
	Register(Policy{
		Key:         "notification_deliveries",
		Label:       "Notification delivery log",
		Description: "Every notification decision: sent, failed, suppressed or dropped.",
		Group:       "Notifications",
		DefaultDays: 30,
		MaxDays:     30,
		Note:        "The notification engine also prunes this log every hour to at most 30 days and 10 000 entries.",
		Table:       "notification_deliveries",
		Column:      "ts",
	})
	Register(Policy{
		Key:         "notifications_inapp",
		Label:       "In-app notifications",
		Description: "Notifications shown in the Waywatch inbox, with their read state.",
		Group:       "Notifications",
		DefaultDays: 90,
		MaxDays:     90,
		Note:        "The notification engine also prunes the inbox every hour to at most 90 days and 2 000 notifications.",
		Table:       "notifications_inapp",
		Column:      "ts",
	})
	Register(Policy{
		Key:         "auth_sessions",
		Label:       "Sign-in sessions",
		Description: "Browser sign-ins, with the address and browser they came from.",
		Group:       "Security",
		Unit:        "sessions",
		DefaultDays: 30,
		Fixed:       true,
		Note:        "A sign-in lasts at most 30 days, or 7 days without use. Expired sign-ins are removed every hour.",
		Count: func(ctx context.Context, db *sql.DB, _ int64) (int64, error) {
			var n int64
			err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM auth_sessions WHERE expires_at < ?`, time.Now().UnixMilli()).Scan(&n)
			return n, err
		},
		Prune: func(ctx context.Context, db *sql.DB, _ int64, limit int) (int64, error) {
			return execCount(ctx, db, `DELETE FROM auth_sessions WHERE id IN (SELECT id FROM auth_sessions WHERE expires_at < ? LIMIT ?)`,
				time.Now().UnixMilli(), limit)
		},
	})
}

func countIPs(ctx context.Context, db *sql.DB, cutoff int64) (int64, error) {
	var n int64
	err := db.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM plays WHERE ip_address <> '' AND started_at < ? AND state IN ('ended','short')) +
		(SELECT COUNT(*) FROM audit_log WHERE ip <> '' AND ts < ?) +
		(SELECT COUNT(*) FROM auth_sessions WHERE ip <> '' AND created_at < ?)`, cutoff, cutoff, cutoff).Scan(&n)
	return n, err
}

// clearIPs blanks expired addresses, plays first, then the audit log, then
// sign-in sessions, within one batch limit.
func clearIPs(ctx context.Context, db *sql.DB, cutoff int64, limit int) (int64, error) {
	stmts := []string{
		`UPDATE plays SET ip_address = '' WHERE id IN (SELECT id FROM plays WHERE ip_address <> '' AND started_at < ? AND state IN ('ended','short') LIMIT ?)`,
		`UPDATE audit_log SET ip = '' WHERE id IN (SELECT id FROM audit_log WHERE ip <> '' AND ts < ? LIMIT ?)`,
		`UPDATE auth_sessions SET ip = '' WHERE id IN (SELECT id FROM auth_sessions WHERE ip <> '' AND created_at < ? LIMIT ?)`,
	}
	var total int64
	for _, q := range stmts {
		left := limit - int(total)
		if left <= 0 {
			break
		}
		n, err := execCount(ctx, db, q, cutoff, left)
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

// snapshotDay converts a cutoff to the YYYY-MM-DD form library_snapshots uses.
func snapshotDay(cutoff int64) string {
	return time.UnixMilli(cutoff).UTC().Format("2006-01-02")
}

func countSnapshots(ctx context.Context, db *sql.DB, cutoff int64) (int64, error) {
	var n int64
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM library_snapshots WHERE day < ?`, snapshotDay(cutoff)).Scan(&n)
	return n, err
}

func pruneSnapshots(ctx context.Context, db *sql.DB, cutoff int64, limit int) (int64, error) {
	return execCount(ctx, db, `DELETE FROM library_snapshots WHERE rowid IN (SELECT rowid FROM library_snapshots WHERE day < ? LIMIT ?)`,
		snapshotDay(cutoff), limit)
}
