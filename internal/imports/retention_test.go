package imports

import (
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/retention"
)

func TestStagingPolicyIsListed(t *testing.T) {
	p, ok := retention.Lookup("import_staging")
	if !ok || p.DefaultDays != 1 || !p.Fixed || !p.OwnerPrunes {
		t.Fatalf("import_staging policy = %+v, registered %v", p, ok)
	}
}
