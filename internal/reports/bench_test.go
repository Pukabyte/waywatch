package reports

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/analytics"
	"github.com/TaakoOfficial/waywatch/internal/benchdata"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

// BenchmarkBuild builds a report with every database-backed section (all
// but recently added, which asks the media servers) and renders it as HTML,
// against a synthetic dataset (internal/benchdata, WAYWATCH_BENCH_PLAYS
// plays, default 100 000).
func BenchmarkBuild(b *testing.B) {
	db, res := benchdata.Open(b, benchdata.DefaultSpec(benchdata.PlaysFromEnv(100000)), false)
	box, _ := security.NewSecretBox(make([]byte, 32))
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := New(db, analytics.New(db), servers.NewStore(db, box), fakeSource{}, nil, log, Options{Tick: time.Hour})
	var secs []Section
	for _, s := range Sections {
		if s.ID != SecRecentlyAdded {
			secs = append(secs, s.ID)
		}
	}
	for _, c := range []struct {
		name string
		kind RangeKind
		freq Frequency
	}{{"weekly", PreviousWeek, Weekly}, {"monthly", PreviousMonth, Monthly}} {
		b.Run(c.name, func(b *testing.B) {
			off := false
			in := Input{Name: "Bench", Enabled: &off, Sections: secs, Schedule: Schedule{Frequency: c.freq, Timezone: "UTC"}, Range: c.kind}
			p := PeriodFor(c.kind, res.NowTime(), time.UTC)
			for b.Loop() {
				d, err := svc.Build(context.Background(), in, p, nil)
				if err != nil {
					b.Fatal(err)
				}
				if _, err := RenderHTML(d, LogoCID); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
