package incidents

import (
	"context"
	"database/sql"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/retention"
)

// The tables owned by this package are pruned by the retention job.
func init() {
	retention.Register(retention.Policy{
		Key:         "incidents",
		Label:       "Resolved incidents",
		Description: "Incidents with their affected servers and timeline, counted from when they were resolved. Open incidents are never pruned.",
		Group:       "Incidents",
		Unit:        "incidents",
		DefaultDays: 365,
		MinDays:     uptimeDays,
		Note:        "The public status page can list resolved incidents from the last 90 days, so at least 90 days are kept.",
		Table:       "incidents",
		Column:      "resolved_at",
		Where:       "status = 'resolved'",
	})
	retention.Register(retention.Policy{
		Key:         "maintenance_windows",
		Label:       "Maintenance windows",
		Description: "Maintenance windows, counted from when they ended. Current and upcoming windows are never pruned.",
		Group:       "Incidents",
		Unit:        "windows",
		DefaultDays: 365,
		MinDays:     uptimeDays,
		Note:        "Uptime for the last 90 days excludes maintenance time, so at least 90 days are kept.",
		Table:       "maintenance_windows",
		Column:      "ends_at",
	})
	retention.Register(retention.Policy{
		Key:         "uptime_daily",
		Label:       "Daily uptime history",
		Description: "One availability summary per server per UTC day, computed from the reachability checks.",
		Group:       "Incidents",
		DefaultDays: 400,
		MinDays:     uptimeDays,
		Note:        "The uptime pages and the status page show the last 90 days, so at least 90 days are kept.",
		Count:       countUptimeDays,
		Prune:       pruneUptimeDays,
	})
}

// uptimeDays is how many days the uptime views, the uptime backfill and the
// status page history look back; none of the tables is pruned sooner.
const uptimeDays = 90

// uptimeCutoffDay converts a cutoff to the UTC day form uptime_daily uses.
func uptimeCutoffDay(cutoff int64) string {
	return time.UnixMilli(cutoff).UTC().Format(dayLayout)
}

func countUptimeDays(ctx context.Context, db *sql.DB, cutoff int64) (int64, error) {
	var n int64
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM uptime_daily WHERE day < ?`, uptimeCutoffDay(cutoff)).Scan(&n)
	return n, err
}

func pruneUptimeDays(ctx context.Context, db *sql.DB, cutoff int64, limit int) (int64, error) {
	res, err := db.ExecContext(ctx, `DELETE FROM uptime_daily WHERE rowid IN (SELECT rowid FROM uptime_daily WHERE day < ? LIMIT ?)`,
		uptimeCutoffDay(cutoff), limit)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
