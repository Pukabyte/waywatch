package diagnostics

import "github.com/TaakoOfficial/waywatch/internal/retention"

// Transcoder samples and endpoint test results are pruned by age by the
// retention job. RunEndpoint keeps at most Options.ResultsPerEndpoint
// results per endpoint on its own.
func init() {
	retention.Register(retention.Policy{
		Key:         "diag_play_samples",
		Label:       "Transcoder samples",
		Description: "Per-play transcoder measurements (speed, lead, CPU, hardware acceleration) used for the findings in a play's diagnosis. The plays themselves are not affected; older plays are diagnosed without these measurements.",
		Group:       "Diagnostics",
		Unit:        "plays",
		DefaultDays: 180,
		Note:        "The age is the last time the play was sampled. Samples are also removed with their play.",
		Table:       "diag_play_samples",
		Column:      "last_ts",
	})
	retention.Register(retention.Policy{
		Key:         "diag_endpoint_results",
		Label:       "Endpoint test results",
		Description: "The stored result of each endpoint test run. The endpoints themselves are not affected.",
		Group:       "Diagnostics",
		Unit:        "results",
		DefaultDays: 90,
		Note:        "Each endpoint also keeps only its newest 50 results, whatever the period.",
		Table:       "diag_endpoint_results",
		Column:      "ts",
	})
	retention.Register(retention.Policy{
		Key:         "diag_comparisons",
		Label:       "Endpoint comparisons",
		Description: "Stored endpoint group comparisons (CDN, origin, proxy side by side) and the per-endpoint numbers behind the trend charts and the CDN degradation alerts. The groups and endpoints are not affected.",
		Group:       "Diagnostics",
		Unit:        "comparisons",
		DefaultDays: 90,
		Note:        "Each group also keeps only its newest 500 comparisons, whatever the period. Degradation alerts look at the newest 20.",
		Table:       "diag_comparisons",
		Column:      "ts",
	})
}
