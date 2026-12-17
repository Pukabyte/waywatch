package sessions

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/benchdata"
	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// benchSessions builds n concurrent synthetic sessions (distinct users,
// devices and items) at the given tick (10 s apart).
func benchSessions(n, tick int) []providers.Session {
	out := make([]providers.Session, n)
	for i := range out {
		id := strconv.Itoa(i)
		s := providers.Session{
			ID: "sess-" + id, UserID: "user-" + strconv.Itoa(i%200), UserName: "bench-user-" + id, DeviceID: "dev-" + id,
			DeviceName: "Synthetic device", Client: "Jellyfin Web", ClientVersion: "10.10.7", RemoteAddress: "10.0.0." + strconv.Itoa(i%250),
			Item: providers.MediaItem{ID: "item-" + id, Type: providers.ItemEpisode, Title: "Episode " + id, SeriesTitle: "Synthetic Series",
				DurationMS: 3_600_000, LibraryID: "lib"},
			State:      providers.StatePlaying,
			PositionMS: int64(tick) * 10_000,
			Method:     providers.MethodDirectPlay,
			Source:     providers.StreamInfo{Container: "mkv", VideoCodec: "h264", AudioCodec: "aac", Width: 1920, Height: 1080, Bitrate: 8_000_000},
		}
		if i%4 == 0 {
			s.Method = providers.MethodTranscode
			s.Output = &providers.StreamInfo{VideoCodec: "h264", AudioCodec: "aac", Width: 1280, Height: 720, Bitrate: 4_000_000}
			s.Transcode = &providers.TranscodeInfo{VideoDecision: "transcode", AudioDecision: "copy", Reasons: []string{"ContainerBitrateExceedsLimit"}}
		}
		if i%10 == 3 && tick%6 == 3 {
			s.State = providers.StatePaused
		}
		out[i] = s
	}
	return out
}

// BenchmarkMachineObserve measures the pure state machine for one poll of
// a server with n concurrent sessions in steady state.
func BenchmarkMachineObserve(b *testing.B) {
	for _, n := range []int{1, 10, 100, 500} {
		b.Run(fmt.Sprintf("sessions=%d", n), func(b *testing.B) {
			m := NewMachine(1, DefaultConfig())
			base := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
			// Pre-build snapshots so the benchmark measures Observe only.
			const ticks = 64
			snaps := make([][]providers.Session, ticks)
			for t := range snaps {
				snaps[t] = benchSessions(n, t)
			}
			m.Observe(base, snaps[0])
			tick := 1
			for b.Loop() {
				// Wrap positions forward so plays keep advancing.
				m.Observe(base.Add(time.Duration(tick)*10*time.Second), shift(snaps[tick%ticks], tick))
				tick++
			}
		})
	}
}

// shift moves every position to tick (the prebuilt snapshots repeat).
func shift(s []providers.Session, tick int) []providers.Session {
	for i := range s {
		s[i].PositionMS = int64(tick) * 10_000
	}
	return s
}

// BenchmarkPollPersist measures one tracker poll end to end apart from the
// provider request: Observe plus the single write transaction (Store.Apply)
// for n concurrent sessions, on a database that already holds a synthetic
// history (WAYWATCH_BENCH_PLAYS, default 100 000 plays).
func BenchmarkPollPersist(b *testing.B) {
	for _, n := range []int{10, 100, 500} {
		b.Run(fmt.Sprintf("sessions=%d", n), func(b *testing.B) {
			db, res := benchdata.Open(b, benchdata.DefaultSpec(benchdata.PlaysFromEnv(100000)), true)
			st := NewStore(db)
			ctx := context.Background()
			m := NewMachine(res.ServerIDs[0], DefaultConfig())
			base := res.NowTime()
			if err := st.Apply(ctx, res.ServerIDs[0], m.Observe(base, benchSessions(n, 0))); err != nil {
				b.Fatal(err)
			}
			tick := 1
			for b.Loop() {
				ch := m.Observe(base.Add(time.Duration(tick)*10*time.Second), benchSessions(n, tick))
				if err := st.Apply(ctx, res.ServerIDs[0], ch); err != nil {
					b.Fatal(err)
				}
				tick++
			}
			b.ReportMetric(float64(b.Elapsed().Microseconds())/float64(b.N)/float64(n), "µs/session")
		})
	}
}
