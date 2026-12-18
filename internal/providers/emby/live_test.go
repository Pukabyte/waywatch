package emby

import (
	"context"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// The live_*.json fixtures are GET /Sessions and GET /System/Info responses
// captured from Emby Server 4.10.3.0 on Windows while scripts/livecheck played
// the test clips (docs/research/live-verification.md). Identifiers are
// replaced with stable fake values; everything else is as the server sent it.

func liveSessions(t *testing.T, name string) []providers.Session {
	t.Helper()
	f := newFake(t)
	f.json("GET", "/Sessions", fixture(t, name))
	ss, err := f.provider(t, testKey).Sessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 1 {
		t.Fatalf("got %d sessions, want only the player: %+v", len(ss), ss)
	}
	return ss
}

func TestLiveDirectPlaySession(t *testing.T) {
	s := liveSessions(t, "live_sessions_directplay.json")[0]
	if s.UserName != "viewer" || s.Client != "Livecheck Player" || s.DeviceName != "Livecheck Device" ||
		s.DeviceID != "livecheck-player-0000000000000001" || s.ClientVersion != "1.0.0" {
		t.Errorf("identity: %+v", s)
	}
	if s.State != providers.StatePaused || s.Method != providers.MethodDirectPlay || s.PositionMS != 1000 {
		t.Errorf("state/method/position = %s %s %d", s.State, s.Method, s.PositionMS)
	}
	if s.RemoteAddress != "127.0.0.1" || s.IsRemote == nil || *s.IsRemote {
		t.Errorf("remote = %q %v", s.RemoteAddress, s.IsRemote)
	}
	// 4.10.3 sends MediaStreams in NowPlayingItem and no PlayState.MediaSource.
	want := providers.StreamInfo{Container: "mp4", VideoCodec: "h264", AudioCodec: "aac", Width: 1920, Height: 1080,
		Framerate: 24, HDR: "SDR", AudioChannels: 2}
	got := s.Source
	got.Bitrate = 0
	if got != want {
		t.Errorf("source:\n got %+v\nwant %+v", got, want)
	}
	if s.Transcode != nil || s.Output != nil {
		t.Errorf("direct play has transcode details")
	}
	if s.Item.ID != "10" || s.Item.Type != providers.ItemMovie || s.Item.Title != "Test Pattern" || s.Item.DurationMS != 40_000 {
		t.Errorf("item: %+v", s.Item)
	}
}

func TestLiveTranscodeSession(t *testing.T) {
	s := liveSessions(t, "live_sessions_transcode.json")[0]
	if s.Method != providers.MethodTranscode || s.State != providers.StatePlaying {
		t.Errorf("method/state = %s %s", s.Method, s.State)
	}
	want := providers.StreamInfo{Container: "mkv", VideoCodec: "hevc", AudioCodec: "ac3", Width: 3840, Height: 2160,
		Framerate: 24, HDR: "HDR10", AudioChannels: 6}
	got := s.Source
	got.Bitrate = 0
	if got != want {
		t.Errorf("source:\n got %+v\nwant %+v", got, want)
	}
	// TranscodingInfo.AudioChannels is 6 here although ffmpeg ran with -ac 2:
	// the output channel count is unknown.
	wantOut := &providers.StreamInfo{Container: "ts", VideoCodec: "h264", AudioCodec: "aac", Width: 720, Height: 405, Bitrate: 1_500_000}
	if !reflect.DeepEqual(s.Output, wantOut) {
		t.Errorf("output:\n got %+v\nwant %+v", s.Output, wantOut)
	}
	tr := s.Transcode
	if tr == nil || tr.VideoDecision != "transcode" || tr.AudioDecision != "transcode" || tr.HWAccel != "" {
		t.Fatalf("transcode: %+v", tr)
	}
	if !reflect.DeepEqual(tr.Reasons, []string{"ContainerBitrateExceedsLimit", "DirectPlayError"}) {
		t.Errorf("reasons = %v", tr.Reasons)
	}
	// 4.10.3 sends CurrentCpuUsage and no ProcessStatistics.
	if tr.CPUUsage == nil || *tr.CPUUsage < 23.6 || *tr.CPUUsage > 23.7 {
		t.Errorf("cpu = %v", tr.CPUUsage)
	}
	if tr.Progress == nil {
		t.Errorf("progress = nil")
	}
	if s.SubtitleBurnIn == nil || *s.SubtitleBurnIn {
		t.Errorf("burn-in = %v, want false (pipeline reported, no burn-in step)", s.SubtitleBurnIn)
	}
}

func TestLiveSystemInfo(t *testing.T) {
	f := newFake(t)
	f.json("GET", "/System/Info", fixture(t, "live_system_info.json"))
	info, err := f.provider(t, testKey).Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.Version != "4.10.3.0" || info.Product != "Emby Server" || info.Name != "LIVECHECK-HOST" {
		t.Errorf("info = %+v", info)
	}
}

func TestLivePublicInfoIdentifies(t *testing.T) {
	// GET /emby/System/Info/Public, as Emby 4.10.3 answered without credentials.
	raw := []byte(`{"LocalAddresses":[],"RemoteAddresses":[],"ServerName":"LIVECHECK-HOST","Version":"4.10.3.0","Id":"e2c9ff671d7e56df4f47d9a6b04c4057"}`)
	f := newFake(t)
	f.raw["/emby/System/Info/Public"] = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	}
	info, ok, err := Identify(context.Background(), f.srv.Client(), f.srv.URL)
	if err != nil || !ok || info.Version != "4.10.3.0" {
		t.Fatalf("Identify = %+v %v %v", info, ok, err)
	}
}

func TestLiveImportHistory(t *testing.T) {
	f := newFake(t)
	f.json("GET", "/Users/Query", fixture(t, "live_users_query.json"))
	f.json("POST", "/user_usage_stats/submit_custom_query", fixture(t, "live_playback_reporting_query.json"))
	var got []providers.HistoricalPlay
	var rowErrs []string
	opts := providers.HistoryImportOptions{Location: time.UTC, RowError: func(row string, err error) { rowErrs = append(rowErrs, row) }}
	if err := f.provider(t, testKey).ImportHistory(context.Background(), opts, func(h providers.HistoricalPlay) error {
		got = append(got, h)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || len(rowErrs) != 0 {
		t.Fatalf("plays=%d rowErrs=%v", len(got), rowErrs)
	}
	dp := got[0]
	if dp.UserName != "viewer" || dp.Method != providers.MethodDirectPlay || dp.WatchedMS != 1000 ||
		dp.PausedMS == nil || *dp.PausedMS != 3000 || dp.Transcode != nil || dp.RemoteAddress != "127.0.0.1" {
		t.Errorf("direct play row = %+v", dp)
	}
	if !dp.StartedAt.Equal(time.Date(2026, 12, 17, 18, 38, 12, 771307900, time.UTC)) {
		t.Errorf("started = %v", dp.StartedAt)
	}
	tc := got[1]
	if tc.Method != providers.MethodTranscode || tc.Transcode == nil || tc.Transcode.VideoDecision != "transcode" ||
		!reflect.DeepEqual(tc.Transcode.Reasons, []string{"ContainerBitrateExceedsLimit", "DirectPlayError"}) ||
		tc.Output == nil || tc.Output.VideoCodec != "h264" || tc.Output.AudioCodec != "aac" {
		t.Errorf("transcode row = %+v %+v", tc, tc.Transcode)
	}
}

// live_library_items.json is GET /Items for the Movies library of the test
// server (Emby 4.10.3.0, 2026-12-18), with paths moved under /media. It
// shows that MediaSources is honoured in Fields and that /Items answers a
// dashboard API key without a user id.
func TestLiveLibraryItems(t *testing.T) {
	f := newFake(t)
	f.json("GET", "/Library/VirtualFolders/Query", []byte(`{"Items":[{"Name":"Movies","CollectionType":"movies","ItemId":"3","Id":"3"}],"TotalRecordCount":1}`))
	f.json("GET", "/Items", fixture(t, "live_library_items.json"))
	page, err := f.provider(t, testKey).LibraryItems(context.Background(), providers.LibraryItemsRequest{LibraryID: "3", Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 || page.Total == nil || *page.Total != 2 || page.Next != "" {
		t.Fatalf("items = %d, total = %v, next = %q", len(page.Items), page.Total, page.Next)
	}
	hdr, mp4 := page.Items[0], page.Items[1]
	if hdr.ID != "11" || hdr.Container != "mkv" || hdr.VideoCodec != "hevc" || hdr.HDR != "HDR10" || hdr.Width != 640 ||
		hdr.SizeBytes == nil || *hdr.SizeBytes != 1099650 || hdr.RuntimeMS != 8021 || !reflect.DeepEqual(hdr.AudioCodecs, []string{"aac", "ac3"}) {
		t.Errorf("hdr item: %+v", hdr)
	}
	// Without online metadata Emby 4.10.3 reported no ProductionYear.
	if mp4.ID != "12" || mp4.Container != "mp4" || mp4.HDR != "SDR" || mp4.SizeBytes == nil || *mp4.SizeBytes != 885434 || mp4.Year != nil {
		t.Errorf("mp4 item: %+v", mp4)
	}
}
