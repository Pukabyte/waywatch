package imports

import "github.com/TaakoOfficial/waywatch/internal/retention"

// Unfinished imports are discarded by the service itself (see expire): it
// must skip the running job and remove the uploaded file as well.
func init() {
	retention.Register(retention.Policy{
		Key:         "import_staging",
		Label:       "Unfinished imports",
		Description: "The uploaded file and parsed rows of an import that was not committed. Committed plays and the import records themselves are not affected.",
		Group:       "History",
		Unit:        "imports",
		DefaultDays: int(stagingTTL.Hours() / 24),
		Fixed:       true,
		OwnerPrunes: true,
		Note:        "Discarded 24 hours after the import last changed; the import service checks every hour.",
	})
}
