package jellyfin

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func TestImportHistoryPlaybackReporting(t *testing.T) {
	fs := newFakeServer(t)
	fs.fixture("GET /Users", "users.json")
	fs.fixture("POST /user_usage_stats/submit_custom_query", "playback_reporting_query.json")
	p := newTestProvider(t, fs, testKey)

	loc := time.FixedZone("UTC-8", -8*3600) // the fixture's server zone
	var got []providers.HistoricalPlay
	err := p.ImportHistory(context.Background(), providers.HistoryImportOptions{Location: loc}, func(h providers.HistoricalPlay) error {
		got = append(got, h)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d plays, want 3", len(got))
	}
	reqs := fs.requests("POST", "/user_usage_stats/submit_custom_query")
	if len(reqs) != 1 {
		t.Fatalf("custom query requests = %d, want 1 (a short page ends the read)", len(reqs))
	}
	var body providers.PlaybackReportingRequest
	if err := json.Unmarshal([]byte(reqs[0].Body), &body); err != nil {
		t.Fatal(err)
	}
	if body.ReplaceUserID || body.CustomQueryString == "" {
		t.Errorf("request body = %+v", body)
	}

	movie := got[0]
	if movie.UserName != "alice" || movie.Item.Type != providers.ItemMovie || movie.Method != providers.MethodDirectPlay {
		t.Errorf("movie = %+v", movie)
	}
	wantStart := time.Date(2026, 12, 14, 20, 1, 25, 441320200, time.UTC)
	if !movie.StartedAt.Equal(wantStart) || !movie.StartApprox {
		t.Errorf("start = %v (approx %v), want %v", movie.StartedAt.UTC(), movie.StartApprox, wantStart)
	}
	if movie.WatchedMS != 3695_000 || movie.PausedMS != nil || !movie.StoppedAt.IsZero() {
		t.Errorf("Jellyfin rows have no pause or stop data: watched %d paused %v stop %v", movie.WatchedMS, movie.PausedMS, movie.StoppedAt)
	}
	if movie.Key != "pr:2026-12-14 12:01:25.4413202|a11ce000000040008000000000000001|0b1ec70000004000800000000000a001" || movie.SourceID != "1201" {
		t.Errorf("key = %q source id = %q", movie.Key, movie.SourceID)
	}

	ep := got[1]
	if ep.Item.SeriesTitle != "Example Show" || ep.Item.Title != "The Example Episode" || *ep.Item.SeasonNumber != 2 || *ep.Item.EpisodeNumber != 5 {
		t.Errorf("episode item = %+v", ep.Item)
	}
	if ep.Method != providers.MethodTranscode || ep.Transcode == nil || ep.Transcode.VideoDecision != "transcode" || ep.Output.VideoCodec != "h264" || ep.Output.AudioCodec != "aac" {
		t.Errorf("episode transcode = %+v / %+v", ep.Transcode, ep.Output)
	}
	if got[2].Item.Type != providers.ItemTrack || got[2].Source != prSource {
		t.Errorf("track = %+v", got[2])
	}
}

func TestImportHistoryPluginMissing(t *testing.T) {
	fs := newFakeServer(t)
	fs.fixture("GET /Users", "users.json")
	p := newTestProvider(t, fs, testKey)
	err := p.ImportHistory(context.Background(), providers.HistoryImportOptions{}, func(providers.HistoricalPlay) error { return nil })
	if providers.KindOf(err) != providers.ErrUnsupported {
		t.Fatalf("err = %v, want unsupported", err)
	}
}

func TestImportHistoryQueryError(t *testing.T) {
	fs := newFakeServer(t)
	fs.fixture("GET /Users", "users.json")
	fs.json("POST /user_usage_stats/submit_custom_query", `{"colums":[],"results":[],"message":"Error Running Query</br>SQL logic error"}`)
	p := newTestProvider(t, fs, testKey)
	err := p.ImportHistory(context.Background(), providers.HistoryImportOptions{}, func(providers.HistoricalPlay) error { return nil })
	if providers.KindOf(err) != providers.ErrProtocol {
		t.Fatalf("err = %v, want protocol", err)
	}
}

func TestImportHistoryPaging(t *testing.T) {
	fs := newFakeServer(t)
	fs.json("GET /Users", `[]`)
	calls := 0
	fs.handle("POST /user_usage_stats/submit_custom_query", func(w http.ResponseWriter, r *http.Request) {
		calls++
		res := providers.PlaybackReportingResponse{Columns: []string{"rowid", "DateCreated", "UserId", "ItemId", "ItemType", "ItemName", "PlaybackMethod", "ClientName", "DeviceName", "PlayDuration"}}
		if calls == 1 {
			for i := range 2000 {
				res.Results = append(res.Results, []any{strconv.Itoa(i + 1), "2026-01-02 03:04:05", "u", "item" + strconv.Itoa(i), "Movie", "M", "DirectPlay", "c", "d", "60"})
			}
		}
		_ = json.NewEncoder(w).Encode(res)
	})
	p := newTestProvider(t, fs, testKey)
	n := 0
	err := p.ImportHistory(context.Background(), providers.HistoryImportOptions{Since: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}, func(providers.HistoricalPlay) error { n++; return nil })
	if err != nil || n != 2000 || calls != 2 {
		t.Fatalf("err=%v rows=%d calls=%d", err, n, calls)
	}
}
