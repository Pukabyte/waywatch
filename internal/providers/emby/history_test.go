package emby

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func TestImportHistoryPlaybackReporting(t *testing.T) {
	f := newFake(t)
	f.json("GET", "/Users/Query", fixture(t, "users_query.synthesized.json"))
	f.json("POST", "/user_usage_stats/submit_custom_query", fixture(t, "playback_reporting_query.synthesized.json"))
	p := f.provider(t, testKey)

	var got []providers.HistoricalPlay
	var rowErrs []string
	opts := providers.HistoryImportOptions{Location: time.UTC, RowError: func(row string, err error) { rowErrs = append(rowErrs, row+": "+err.Error()) }}
	if err := p.ImportHistory(context.Background(), opts, func(h providers.HistoricalPlay) error { got = append(got, h); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(rowErrs) != 1 || !strings.HasPrefix(rowErrs[0], "rowid 12") {
		t.Fatalf("plays=%d rowErrs=%v", len(got), rowErrs)
	}
	m := got[0]
	// Emby's PlayDuration includes pauses: watched = 6120 - 420 s.
	if m.WatchedMS != 5700_000 || m.PausedMS == nil || *m.PausedMS != 420_000 {
		t.Errorf("watched=%d paused=%v", m.WatchedMS, m.PausedMS)
	}
	if !m.StopDerived || !m.StoppedAt.Equal(m.StartedAt.Add(6120*time.Second)) {
		t.Errorf("stop = %v derived=%v", m.StoppedAt, m.StopDerived)
	}
	if m.RemoteAddress != "198.51.100.42" || m.UserName != "alice" || m.Source != prSource {
		t.Errorf("movie = %+v", m)
	}
	if m.Transcode == nil || m.Transcode.VideoDecision != "transcode" || m.Transcode.AudioDecision != "copy" ||
		len(m.Transcode.Reasons) != 2 || m.Transcode.Reasons[0] != "ContainerNotSupported" {
		t.Errorf("transcode = %+v", m.Transcode)
	}
	if got[1].Item.SeriesTitle != "Example Show" || *got[1].Item.EpisodeNumber != 10 {
		t.Errorf("episode = %+v", got[1].Item)
	}
	var body providers.PlaybackReportingRequest
	f.mu.Lock()
	_ = json.Unmarshal(f.bodies["POST /emby/user_usage_stats/submit_custom_query"], &body)
	f.mu.Unlock()
	if !strings.Contains(body.CustomQueryString, "PauseDuration") {
		t.Errorf("query = %q", body.CustomQueryString)
	}
}

func TestImportHistoryFallsBackToBaseColumns(t *testing.T) {
	f := newFake(t)
	f.json("GET", "/Users/Query", fixture(t, "users_query.synthesized.json"))
	var queries []string
	f.handle("POST", "/user_usage_stats/submit_custom_query", func(w http.ResponseWriter, _ *http.Request) {
		var req providers.PlaybackReportingRequest
		f.mu.Lock() // the fake has already read the body
		_ = json.Unmarshal(f.bodies["POST /emby/user_usage_stats/submit_custom_query"], &req)
		f.mu.Unlock()
		queries = append(queries, req.CustomQueryString)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(req.CustomQueryString, "PauseDuration") {
			_, _ = w.Write([]byte(`{"colums":[],"results":[],"message":"Error Running Query</br>no such column: PauseDuration"}`))
			return
		}
		_, _ = w.Write([]byte(`{"colums":["rowid","DateCreated","UserId","ItemId","ItemType","ItemName","PlaybackMethod","ClientName","DeviceName","PlayDuration"],
			"results":[["1","2026-01-01 10:00:00","11111111111111111111111111111111","5","Movie","M","DirectPlay","c","d","600"]],"message":""}`))
	})
	var got []providers.HistoricalPlay
	err := f.provider(t, testKey).ImportHistory(context.Background(), providers.HistoryImportOptions{}, func(h providers.HistoricalPlay) error { got = append(got, h); return nil })
	if err != nil || len(got) != 1 || len(queries) != 2 {
		t.Fatalf("err=%v got=%d queries=%d", err, len(got), len(queries))
	}
	if got[0].PausedMS != nil || !got[0].WatchedApprox {
		t.Errorf("without PauseDuration, watched time includes pauses and must be marked approximate: %+v", got[0])
	}
}

func TestImportHistoryPluginMissing(t *testing.T) {
	f := newFake(t)
	f.json("GET", "/Users/Query", fixture(t, "users_query.synthesized.json"))
	err := f.provider(t, testKey).ImportHistory(context.Background(), providers.HistoryImportOptions{}, func(providers.HistoricalPlay) error { return nil })
	if providers.KindOf(err) != providers.ErrUnsupported {
		t.Fatalf("err = %v", err)
	}
}
