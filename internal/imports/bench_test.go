package imports

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/benchdata"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

// syntheticExport writes a Waywatch JSON history export with n synthetic
// plays (made-up titles and users) for one source server.
func syntheticExport(n int, end time.Time) []byte {
	var buf bytes.Buffer
	buf.WriteString(`{"format":"waywatch.history.v1","exported_at":"` + end.UTC().Format(time.RFC3339) + `","items":[`)
	enc := json.NewEncoder(&buf)
	for i := 0; i < n; i++ {
		if i > 0 {
			buf.WriteByte(',')
		}
		start := end.Add(-time.Duration(n-i) * 17 * time.Minute).UnixMilli()
		stop := start + 40*60000
		outcome := "completed"
		_ = enc.Encode(map[string]any{
			"id": i + 1, "server_name": "Synthetic import source", "provider": "jellyfin", "user_name": "import-user-" + strconv.Itoa(i%150),
			"item_id": "imp-item-" + strconv.Itoa(i%900), "item_type": "movie", "title": "Synthetic Imported Film " + strconv.Itoa(i%900),
			"series_title": "", "client": "Jellyfin Web", "device_name": "Firefox", "ip_address": "",
			"started_at": start, "stopped_at": stop, "media_duration_ms": 45 * 60000, "watched_ms": 40 * 60000, "paused_ms": 0,
			"completion_pct": 88.9, "play_method": "direct_play", "video_decision": "direct", "audio_decision": "direct",
			"transcode_reasons": []string{}, "source_resolution": "1080p", "stream_resolution": "1080p", "source_video_codec": "h264",
			"stream_video_codec": "h264", "state": "ended", "outcome": outcome, "end_reason": "stopped", "source": "live",
		})
	}
	buf.WriteString("]}\n")
	return buf.Bytes()
}

// BenchmarkCommit measures committing a staged import of
// WAYWATCH_BENCH_IMPORT_ROWS synthetic plays (default 20 000) into a
// database that already holds a synthetic history (WAYWATCH_BENCH_PLAYS,
// default 100 000), with probable-duplicate detection on. Upload, analysis
// and mapping are not timed.
func BenchmarkCommit(b *testing.B) {
	rows := 20000
	if v, err := strconv.Atoi(os.Getenv("WAYWATCH_BENCH_IMPORT_ROWS")); err == nil && v > 0 {
		rows = v
	}
	spec := benchdata.DefaultSpec(benchdata.PlaysFromEnv(100000))
	for b.Loop() {
		b.StopTimer()
		ctx, cancel := context.WithCancel(context.Background())
		db, res := benchdata.Open(b, spec, true)
		box, _ := security.NewSecretBox(make([]byte, 32))
		svc := NewService(db, servers.NewStore(db, box), b.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err := svc.Start(ctx); err != nil {
			b.Fatal(err)
		}
		imp, err := svc.CreateUpload(ctx, KindWaywatchJSON, "synthetic.json", bytes.NewReader(syntheticExport(rows, res.NowTime())), "bench")
		if err != nil {
			b.Fatal(err)
		}
		if err := svc.Analyze(ctx, imp.ID, Options{}); err != nil {
			b.Fatal(err)
		}
		waitStatus(b, svc, imp.ID, StatusReady)
		target := res.ServerIDs[0]
		m := Mapping{Servers: []ServerDecision{{ServerKey: "jellyfin:Synthetic import source", TargetServerID: &target}},
			DefaultUserAction: ActionUnlinked, DuplicateWindowMinutes: 5, SkipProbableDuplicates: true}
		if err := svc.SetMapping(ctx, imp.ID, m, func(int64) bool { return true }); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		if err := svc.Commit(ctx, imp.ID, func(int64) bool { return true }); err != nil {
			b.Fatal(err)
		}
		done := waitStatus(b, svc, imp.ID, StatusCommitted)
		b.StopTimer()
		if done.Summary.Staged != int64(rows) {
			b.Fatalf("staged %d of %d rows", done.Summary.Staged, rows)
		}
		cancel()
		svc.Wait()
		b.StartTimer()
	}
	b.ReportMetric(float64(rows), "rows")
}

func waitStatus(b *testing.B, svc *Service, id int64, status string) *Import {
	b.Helper()
	deadline := time.Now().Add(10 * time.Minute)
	for time.Now().Before(deadline) {
		imp, err := svc.Get(context.Background(), id)
		if err != nil {
			b.Fatal(err)
		}
		if imp.Status == status && !svc.isActive(id) {
			return imp
		}
		if imp.Status == StatusFailed {
			b.Fatalf("import failed: %s", imp.Message)
		}
		time.Sleep(5 * time.Millisecond)
	}
	b.Fatalf("import %d did not reach %s", id, status)
	return nil
}
