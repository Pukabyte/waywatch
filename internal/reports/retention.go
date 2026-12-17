package reports

import "github.com/TaakoOfficial/waywatch/internal/retention"

// Report run history is pruned by age by the retention job; finishRun keeps
// at most runsPerReport runs of each report on its own.
func init() {
	retention.Register(retention.Policy{
		Key:         "report_runs",
		Label:       "Report run history",
		Description: "One entry per scheduled, manual or skipped report run, with its status, error and per-channel delivery results. The reports themselves are not affected.",
		Group:       "Reports",
		Unit:        "runs",
		DefaultDays: 180,
		Note:        "Each report also keeps only its newest 100 runs, whatever the period.",
		Table:       "report_runs",
		Column:      "started_at",
	})
}
