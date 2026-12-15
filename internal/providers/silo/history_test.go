package silo

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func TestImportHistory(t *testing.T) {
	f, srv := newFakeSilo(t)
	page1 := fixture(t, "admin_playback_history.synthesized.json")
	page2 := []byte(`{"items":[{"session_id":"ps_02","user_id":"3","username":"viewer-two","media_item_id":"movie-a","media_title":"Older Movie","media_type":"movie",
		"started_at":"2026-12-13T10:00:00Z","ended_at":"2026-12-13T10:30:00Z","completed":false,"end_position_seconds":1500,"duration_seconds":null,
		"measured":false,"played_seconds":null,"paused_seconds":60,"play_method":"direct","adaptation_reasons":[]},
		{"session_id":"","started_at":"2026-12-13T09:00:00Z","play_method":"direct"}],"page":{"has_more":false}}`)
	var sinceSeen string
	f.routes["/api/v2/admin/playback-history"] = func(w http.ResponseWriter, r *http.Request) {
		sinceSeen = r.URL.Query().Get("started_after")
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("cursor") == "c2" {
			_, _ = w.Write(page2)
			return
		}
		_, _ = w.Write(page1)
	}
	p := newTestProvider(t, srv, testKey)
	var got []providers.HistoricalPlay
	skipped := 0
	opts := providers.HistoryImportOptions{Since: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), RowError: func(string, error) { skipped++ }}
	if err := p.ImportHistory(context.Background(), opts, func(h providers.HistoricalPlay) error { got = append(got, h); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || skipped != 1 || sinceSeen != "2026-12-01T00:00:00Z" {
		t.Fatalf("plays=%d skipped=%d since=%q", len(got), skipped, sinceSeen)
	}
	a := got[0]
	if a.Key != "silo:ps_01" || a.WatchedMS != 2_820_500 || a.WatchedApprox || *a.PausedMS != 120_000 || *a.EndPositionMS != 2_880_000 {
		t.Errorf("measured play = %+v", a)
	}
	if a.Item.DurationMS != 2_940_000 || a.Item.SeriesTitle != "A Series" || a.Completed == nil || !*a.Completed {
		t.Errorf("item = %+v completed=%v", a.Item, a.Completed)
	}
	if a.Method != providers.MethodTranscode || a.Transcode.AudioDecision != "copy" || a.Transcode.HWAccel != "vaapi" ||
		a.SourceMedia.HDR != "HDR10" || a.SourceMedia.Height != 2160 || a.Output.Bitrate != 8_000_000 || a.Output.AudioCodec != "" {
		t.Errorf("stream = %+v / %+v / %+v", a.Transcode, a.SourceMedia, a.Output)
	}
	if a.Extra["profile"] != "Kids" || a.RemoteAddress != "192.0.2.10" {
		t.Errorf("extra = %v", a.Extra)
	}
	b := got[1]
	// Not measured: wall clock (30 min) minus recorded pauses (1 min), flagged.
	if !b.WatchedApprox || b.WatchedMS != 29*60*1000 || b.Item.DurationMS != 0 || b.SourceMedia != nil {
		t.Errorf("unmeasured play = %+v", b)
	}
}

func TestImportHistoryForbidden(t *testing.T) {
	f, srv := newFakeSilo(t)
	f.forbidden["/api/v2/admin/playback-history"] = true
	err := newTestProvider(t, srv, testKey).ImportHistory(context.Background(), providers.HistoryImportOptions{}, func(providers.HistoricalPlay) error { return nil })
	if providers.KindOf(err) != providers.ErrUnauthorized {
		t.Fatalf("err = %v", err)
	}
}
