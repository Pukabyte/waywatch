package infra

import (
	"context"
	"database/sql"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/retention"
)

// retentionDays converts a retention constant to whole days.
func retentionDays(d time.Duration) int { return int(d / (24 * time.Hour)) }

func init() {
	// The raw and 5-minute tiers feed the downsampler and the query
	// resolution choice, so their periods are fixed and this package prunes
	// them every hour (see Prune).
	retention.Register(retention.Policy{
		Key:         "infra_metrics_raw",
		Label:       "Host metrics: raw samples",
		Description: "Every sample reported by monitoring agents, used for the last few hours of each chart and for the latest values.",
		Group:       "Infrastructure",
		Unit:        "samples",
		DefaultDays: retentionDays(RawRetention),
		Fixed:       true,
		OwnerPrunes: true,
		Note:        "Kept 24 hours and removed hourly by the infrastructure service, after they are rolled up into 5-minute averages.",
	})
	retention.Register(retention.Policy{
		Key:         "infra_metrics_5m",
		Label:       "Host metrics: 5-minute averages",
		Description: "Average, minimum and maximum of each metric per 5 minutes, used for charts of up to a few days.",
		Group:       "Infrastructure",
		Unit:        "rows",
		DefaultDays: retentionDays(FiveMinRetention),
		Fixed:       true,
		OwnerPrunes: true,
		Note:        "Kept 8 days and removed hourly by the infrastructure service, after they are rolled up into hourly averages.",
	})
	retention.Register(retention.Policy{
		Key:         "infra_metrics_hourly",
		Label:       "Host metrics: hourly averages",
		Description: "Average, minimum and maximum of each metric per hour, used for long-range charts.",
		Group:       "Infrastructure",
		Unit:        "rows",
		DefaultDays: retentionDays(HourlyRetention),
		MinDays:     retentionDays(FiveMinRetention),
		MaxDays:     retentionDays(HourlyRetention),
		Note:        "Charts cover at most 90 days, and ranges longer than the 5-minute averages need these rows, so 8 to 90 days can be chosen.",
		Count:       countHourlyMetrics,
		Prune:       pruneHourlyMetrics,
	})
	retention.Register(retention.Policy{
		Key:         "infra_probe_results",
		Label:       "Remote probe results",
		Description: "The result of every remote probe check run by every probe agent.",
		Group:       "Infrastructure",
		Unit:        "results",
		DefaultDays: retentionDays(ResultRetention),
		Note:        "Check status uses the last day of results.",
		Table:       "infra_probe_results",
		Column:      "ts",
	})
	retention.Register(retention.Policy{
		Key:         "infra_enrollments",
		Label:       "Expired enrollment tokens",
		Description: "Agent enrollment tokens, used or not, counted from when they expired. Enrolled agents are not affected.",
		Group:       "Infrastructure",
		Unit:        "tokens",
		DefaultDays: 7,
		Table:       "infra_enrollments",
		Column:      "expires_at",
	})
}

// infra_metrics has no rowid, so batches are selected by primary key.
func countHourlyMetrics(ctx context.Context, db *sql.DB, cutoff int64) (int64, error) {
	var n int64
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM infra_metrics WHERE res = 3600 AND ts < ?`, cutoff).Scan(&n)
	return n, err
}

func pruneHourlyMetrics(ctx context.Context, db *sql.DB, cutoff int64, limit int) (int64, error) {
	res, err := db.ExecContext(ctx, `DELETE FROM infra_metrics WHERE (agent_id, res, metric, label, ts) IN
		(SELECT agent_id, res, metric, label, ts FROM infra_metrics WHERE res = 3600 AND ts < ? LIMIT ?)`, cutoff, limit)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
