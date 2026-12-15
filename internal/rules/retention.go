package rules

import "github.com/TaakoOfficial/waywatch/internal/retention"

// The activity log is pruned by age by the retention job; the engine caps
// it at logMaxRows entries on its own.
func init() {
	retention.Register(retention.Policy{
		Key:         "rule_events",
		Label:       "Rule activity log",
		Description: "Every rule match, dry run, action and failure shown in the rules activity log. Rules themselves are not affected.",
		Group:       "Automation",
		Unit:        "entries",
		DefaultDays: 30,
		Note:        "The log also keeps at most 20 000 entries; the oldest are removed hourly, whatever the period.",
		Table:       "rule_events",
		Column:      "ts",
	})
}
