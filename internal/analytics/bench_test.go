package analytics

import (
	"context"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/benchdata"
)

// Benchmarks run against a synthetic dataset (internal/benchdata), sized by
// WAYWATCH_BENCH_PLAYS (default 100 000 plays). See docs/performance.md.

type benchRange struct {
	name string
	days int
}

var benchRanges = []benchRange{{"30d", 30}, {"365d", 365}, {"all", 5 * 365}}

func benchService(b *testing.B) (*Service, time.Time) {
	b.Helper()
	db, res := benchdata.Open(b, benchdata.DefaultSpec(benchdata.PlaysFromEnv(100000)), false)
	return New(db), res.NowTime()
}

func benchFilter(now time.Time, days int) Filter {
	return Filter{From: now.AddDate(0, 0, -days), To: now, Loc: time.UTC}
}

func BenchmarkSummary(b *testing.B) {
	s, now := benchService(b)
	for _, r := range benchRanges {
		b.Run(r.name, func(b *testing.B) {
			f := benchFilter(now, r.days)
			for b.Loop() {
				if _, err := s.Summary(context.Background(), f); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkTimeseries(b *testing.B) {
	s, now := benchService(b)
	for _, c := range []struct {
		name, bucket string
		days         int
	}{{"30d-day", "day", 30}, {"365d-day", "day", 365}, {"365d-week", "week", 365}, {"7d-hour", "hour", 7}} {
		b.Run(c.name, func(b *testing.B) {
			f := benchFilter(now, c.days)
			for b.Loop() {
				if _, err := s.Timeseries(context.Background(), f, c.bucket); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkBreakdown(b *testing.B) {
	s, now := benchService(b)
	dims := []string{"user", "server", "client", "device", "method", "video_codec", "hour_of_day", "transcode_reason", "stream_resolution"}
	for _, d := range dims {
		for _, r := range []benchRange{{"30d", 30}, {"365d", 365}} {
			b.Run(d+"/"+r.name, func(b *testing.B) {
				f := benchFilter(now, r.days)
				for b.Loop() {
					if _, err := s.Breakdown(context.Background(), f, d, 10); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

func BenchmarkTop(b *testing.B) {
	s, now := benchService(b)
	for _, k := range []string{"movie", "show", "episode", "track"} {
		for _, r := range []benchRange{{"30d", 30}, {"365d", 365}} {
			b.Run(k+"/"+r.name, func(b *testing.B) {
				f := benchFilter(now, r.days)
				for b.Loop() {
					if _, err := s.Top(context.Background(), f, k, TopByPlays, 10); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

func BenchmarkConcurrency(b *testing.B) {
	s, now := benchService(b)
	for _, c := range []struct {
		name, bucket string
		days         int
	}{{"7d-hour", "hour", 7}, {"30d-day", "day", 30}, {"365d-day", "day", 365}} {
		b.Run(c.name, func(b *testing.B) {
			f := benchFilter(now, c.days)
			for b.Loop() {
				if _, err := s.Concurrency(context.Background(), f, c.bucket); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkAvailability(b *testing.B) {
	s, now := benchService(b)
	f := benchFilter(now, 30)
	for b.Loop() {
		if _, err := s.Availability(context.Background(), f); err != nil {
			b.Fatal(err)
		}
	}
}
