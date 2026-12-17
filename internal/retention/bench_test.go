package retention

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/benchdata"
)

// BenchmarkPrunePlays measures one retention run that deletes the oldest
// year of a three-year synthetic history (internal/benchdata,
// WAYWATCH_BENCH_PLAYS plays, default 100 000), with their event timelines
// and diagnostics samples (foreign key cascades). Every iteration works on
// a fresh copy of the dataset; copying is not timed.
func BenchmarkPrunePlays(b *testing.B) {
	spec := benchdata.DefaultSpec(benchdata.PlaysFromEnv(100000))
	var deleted int64
	for b.Loop() {
		b.StopTimer()
		db, res := benchdata.Open(b, spec, true)
		m := NewManager(db, slog.New(slog.NewTextHandler(io.Discard, nil)))
		m.BatchPause = 0
		m.Now = res.NowTime
		p, _ := Lookup("plays")
		b.StartTimer()
		r := m.prune(context.Background(), p, 2*365)
		if r.Error != "" {
			b.Fatal(r.Error)
		}
		deleted = r.Affected
		b.StopTimer()
		db.Close()
		b.StartTimer()
	}
	b.ReportMetric(float64(deleted), "plays_deleted")
}
