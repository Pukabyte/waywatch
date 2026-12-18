package jellyfin

import (
	"context"
	"reflect"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// The live_*.json fixtures are GET /Sessions and GET /System/Info responses
// captured from Jellyfin 12.4.0 on Windows while scripts/livecheck played the
// test clips (docs/research/live-verification.md). Identifiers are replaced
// with stable fake values; everything else is as the server sent it.

func liveSessions(t *testing.T, name string) []providers.Session {
	t.Helper()
	fs := newFakeServer(t)
	fs.fixture("GET /Sessions", name)
	p := newTestProvider(t, fs, testKey)
	ss, err := p.Sessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 1 {
		t.Fatalf("got %d sessions, want only the player (idle API-key and setup sessions excluded): %+v", len(ss), ss)
	}
	return ss
}

func TestLiveDirectPlaySession(t *testing.T) {
	s := liveSessions(t, "live_sessions_directplay.json")[0]
	if s.UserName != "viewer" || s.Client != "Livecheck Player" || s.DeviceName != "Livecheck Device" ||
		s.DeviceID != "livecheck-player-0000000000000001" || s.ClientVersion != "1.0.0" {
		t.Errorf("identity: %+v", s)
	}
	if s.State != providers.StatePlaying || s.Method != providers.MethodDirectPlay || s.PositionMS != 2000 {
		t.Errorf("state/method/position = %s %s %d", s.State, s.Method, s.PositionMS)
	}
	if s.RemoteAddress != "127.0.0.1" || s.IsRemote == nil || *s.IsRemote {
		t.Errorf("remote = %q %v", s.RemoteAddress, s.IsRemote)
	}
	// Jellyfin reports an MP4's container as ffprobe's demuxer list.
	want := providers.StreamInfo{Container: "mp4", VideoCodec: "h264", AudioCodec: "aac", Width: 1920, Height: 1080,
		Framerate: 24, HDR: "SDR", AudioChannels: 2}
	got := s.Source
	got.Bitrate = 0 // depends on the encoded clip
	if got != want {
		t.Errorf("source:\n got %+v\nwant %+v", got, want)
	}
	if s.Transcode != nil || s.Output != nil {
		t.Errorf("direct play has transcode details: %+v %+v", s.Transcode, s.Output)
	}
	if s.Item.Type != providers.ItemMovie || s.Item.DurationMS != 40_000 || s.Item.ImageItemID != s.Item.ID {
		t.Errorf("item: %+v", s.Item)
	}
}

func TestLiveTranscodeSession(t *testing.T) {
	s := liveSessions(t, "live_sessions_transcode.json")[0]
	if s.Method != providers.MethodTranscode {
		t.Errorf("method = %s", s.Method)
	}
	// The second audio track (index 2, AC-3 5.1) was selected.
	want := providers.StreamInfo{Container: "mkv", VideoCodec: "hevc", AudioCodec: "ac3", Width: 3840, Height: 2160,
		Framerate: 24, HDR: "HDR10", AudioChannels: 6}
	got := s.Source
	got.Bitrate = 0
	if got != want {
		t.Errorf("source:\n got %+v\nwant %+v", got, want)
	}
	wantOut := &providers.StreamInfo{Container: "ts", VideoCodec: "h264", AudioCodec: "aac", Width: 1280, Height: 720,
		Bitrate: 1_372_000, AudioChannels: 2}
	if !reflect.DeepEqual(s.Output, wantOut) {
		t.Errorf("output:\n got %+v\nwant %+v", s.Output, wantOut)
	}
	tr := s.Transcode
	if tr == nil || tr.VideoDecision != "transcode" || tr.AudioDecision != "transcode" || tr.HWAccel != "" {
		t.Fatalf("transcode: %+v", tr)
	}
	if !reflect.DeepEqual(tr.Reasons, []string{"VideoCodecNotSupported", "AudioCodecNotSupported", "ContainerBitrateExceedsLimit"}) {
		t.Errorf("reasons = %v", tr.Reasons)
	}
	if tr.Framerate == nil || *tr.Framerate != 130 || tr.Speed == nil || *tr.Speed < 5.41 || *tr.Speed > 5.42 {
		t.Errorf("framerate/speed = %v %v, want 130 and 130/24", tr.Framerate, tr.Speed)
	}
	if tr.Progress == nil || *tr.Progress < 26 || *tr.Progress > 27 {
		t.Errorf("progress = %v", tr.Progress)
	}
	if s.SubtitleBurnIn != nil {
		t.Errorf("subtitles were off, burn-in = %v", *s.SubtitleBurnIn)
	}
}

func TestLiveAudioSession(t *testing.T) {
	s := liveSessions(t, "live_sessions_audio.json")[0]
	if s.Item.Type != providers.ItemTrack || s.Method != providers.MethodDirectPlay {
		t.Errorf("type/method = %s %s", s.Item.Type, s.Method)
	}
	if s.Source.Container != "mp3" || s.Source.AudioCodec != "mp3" || s.Source.VideoCodec != "" || s.Source.Width != 0 {
		t.Errorf("source: %+v", s.Source)
	}
}

func TestLiveSystemInfo(t *testing.T) {
	fs := newFakeServer(t)
	fs.fixture("GET /System/Info", "live_system_info.json")
	info, err := newTestProvider(t, fs, testKey).Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// 12.4 sends OperatingSystem and OperatingSystemDisplayName empty.
	if info.Version != "12.4.0" || info.Product != "Jellyfin" || info.Name != "LIVECHECK-HOST" || info.OperatingSystem != "" {
		t.Errorf("info = %+v", info)
	}
}

func TestContainerName(t *testing.T) {
	for _, c := range []struct{ in, path, want string }{
		{"mkv", `D:\media\a.mkv`, "mkv"},
		{"mov,mp4,m4a,3gp,3g2,mj2", `D:\media\a.mp4`, "mp4"},
		{"mov,mp4,m4a,3gp,3g2,mj2", "/media/a.M4A", "m4a"},
		{"mov,mp4,m4a,3gp,3g2,mj2", "", "mov"},
		{"mov,mp4,m4a,3gp,3g2,mj2", "/media/a.bin", "mov"},
		{"", "/media/a.mkv", ""},
	} {
		if got := containerName(c.in, c.path); got != c.want {
			t.Errorf("containerName(%q, %q) = %q, want %q", c.in, c.path, got, c.want)
		}
	}
}

func TestLiveImportHistory(t *testing.T) {
	fs := newFakeServer(t)
	fs.json("GET /Users", `[]`)
	fs.fixture("POST /user_usage_stats/submit_custom_query", "live_playback_reporting_query.json")
	var got []providers.HistoricalPlay
	err := newTestProvider(t, fs, testKey).ImportHistory(context.Background(), providers.HistoryImportOptions{},
		func(h providers.HistoricalPlay) error { got = append(got, h); return nil })
	if err != nil || len(got) != 3 {
		t.Fatalf("err=%v plays=%d", err, len(got))
	}
	// Jellyfin's PlayDuration counts playing seconds only; no stop time.
	if got[0].WatchedMS != 34_000 || got[0].PausedMS != nil || !got[0].StoppedAt.IsZero() || got[0].Method != providers.MethodDirectPlay {
		t.Errorf("direct play row = %+v", got[0])
	}
	if got[1].Method != providers.MethodTranscode || got[1].Output == nil || got[1].Output.VideoCodec != "h264" {
		t.Errorf("transcode row = %+v", got[1])
	}
	// The plugin names audio rows "<Artist> - <Track> (<Album>)".
	if got[2].Item.Type != providers.ItemTrack || got[2].Item.Title != "Livecheck Tones - Tone (Sine Album)" {
		t.Errorf("audio row = %+v", got[2].Item)
	}
}
