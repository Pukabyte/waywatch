package metrics

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The example Grafana dashboard and docs/prometheus.md must stay in step:
// every metric the dashboard queries is documented in the metric reference,
// and the page links the dashboard.
func TestGrafanaDashboardMetricsAreDocumented(t *testing.T) {
	docs := filepath.Join("..", "..", "docs")
	dash, err := os.ReadFile(filepath.Join(docs, "grafana-dashboard.json"))
	if err != nil {
		t.Fatal(err)
	}
	prom, err := os.ReadFile(filepath.Join(docs, "prometheus.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prom), "grafana-dashboard.json") {
		t.Error("docs/prometheus.md does not link grafana-dashboard.json")
	}
	names := regexp.MustCompile(`waywatch_[a-z0-9_]+`).FindAllString(string(dash), -1)
	if len(names) == 0 {
		t.Fatal("no metrics found in the dashboard")
	}
	for _, n := range names {
		// Histogram-style suffixes and templated names are documented by their base.
		base := strings.TrimSuffix(strings.TrimSuffix(n, "_"), "_bucket")
		if !strings.Contains(string(prom), "`"+base) {
			t.Errorf("dashboard uses %s, which docs/prometheus.md does not document", n)
		}
	}
}
