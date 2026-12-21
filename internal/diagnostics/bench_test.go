package diagnostics

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/benchdata"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

// Benchmarks against a synthetic dataset (internal/benchdata,
// WAYWATCH_BENCH_PLAYS plays, default 100 000).

func benchService(b *testing.B) (*Service, *benchdata.Result) {
	b.Helper()
	db, res := benchdata.Open(b, benchdata.DefaultSpec(benchdata.PlaysFromEnv(100000)), false)
	box, _ := security.NewSecretBox(make([]byte, 32))
	s := NewService(db, events.NewHub(), servers.NewStore(db, box), slog.New(slog.NewTextHandler(io.Discard, nil)), "bench", Options{})
	return s, res
}

func BenchmarkOverview(b *testing.B) {
	s, res := benchService(b)
	now := res.NowTime()
	for _, c := range []struct {
		name string
		days int
	}{{"1d", 1}, {"7d", 7}, {"30d", 30}} {
		b.Run(c.name, func(b *testing.B) {
			f := OverviewFilter{From: now.AddDate(0, 0, -c.days).UnixMilli(), To: now.UnixMilli()}
			var plays int
			for b.Loop() {
				ov, err := s.Overview(context.Background(), f)
				if err != nil {
					b.Fatal(err)
				}
				plays = ov.Summary.Plays
			}
			b.ReportMetric(float64(plays), "plays")
		})
	}
}

func BenchmarkDiagnosePlay(b *testing.B) {
	s, res := benchService(b)
	id := res.Plays / 2
	for b.Loop() {
		if _, err := s.DiagnosePlay(context.Background(), id, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkInsights(b *testing.B) {
	s, res := benchService(b)
	now := res.NowTime()
	for _, days := range []int{7, 30, 90} {
		b.Run(fmt.Sprintf("%dd", days), func(b *testing.B) {
			f := InsightsFilter{From: now.AddDate(0, 0, -days).UnixMilli(), To: now.UnixMilli()}
			var n int
			for b.Loop() {
				in, err := s.Insights(context.Background(), f)
				if err != nil {
					b.Fatal(err)
				}
				n = in.Summary.TranscodePlays
			}
			b.ReportMetric(float64(n), "transcodes")
		})
	}
}
