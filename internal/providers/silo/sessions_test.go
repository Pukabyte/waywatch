package silo

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func ptr[T any](v T) *T { return &v }

func TestSessionsMapping(t *testing.T) {
	_, srv := newFakeSilo(t)
	p := newTestProvider(t, srv, testKey)
	// The direct-play session's last progress report: no extrapolation.
	p.now = func() time.Time { return time.Date(2026, 12, 14, 20, 31, 10, 250e6, time.UTC) }
	got, err := p.Sessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d sessions", len(got))
	}

	direct := providers.Session{
		ID:            "00000000-0000-4000-8000-000000000101",
		UserID:        "2",
		UserName:      "viewer-one",
		ProfileName:   "Viewer One",
		DeviceID:      "device-example-0001",
		DeviceName:    "android_tv",
		Client:        "Example Client",
		ClientVersion: "1.2.3",
		RemoteAddress: "192.0.2.10",
		IsRemote:      ptr(false), // stream_location local
		LastActivity:  time.Date(2026, 12, 14, 20, 31, 10, 250e6, time.UTC),
		Item: providers.MediaItem{
			ID:          "movie-tmdb-900001",
			Type:        providers.ItemMovie,
			Title:       "Example Movie",
			DurationMS:  7260 * 1000,
			ImageItemID: "movie-tmdb-900001",
		},
		State:      providers.StatePlaying,
		PositionMS: 1865500,
		PositionAt: time.Date(2026, 12, 14, 20, 31, 10, 250e6, time.UTC),
		Method:     providers.MethodDirectPlay,
		Source: providers.StreamInfo{
			Container:     "mkv",
			VideoCodec:    "hevc",
			AudioCodec:    "eac3",
			Height:        1080,
			Bitrate:       18_500_000,
			AudioChannels: 6,
		},
		Output: &providers.StreamInfo{
			Container:     "mkv",
			VideoCodec:    "hevc",
			AudioCodec:    "eac3",
			Height:        1080,
			Bitrate:       18_500_000,
			AudioChannels: 6,
		},
		SubtitleBurnIn: ptr(false),
	}
	if !reflect.DeepEqual(got[0], direct) {
		t.Errorf("direct play:\n got %+v\nwant %+v", got[0], direct)
		if got[0].Output != nil {
			t.Errorf("output: %+v", *got[0].Output)
		}
	}

	transcode := providers.Session{
		ID:            "00000000-0000-4000-8000-000000000102",
		UserID:        "3",
		UserName:      "viewer-two",
		ProfileName:   "Viewer Two",
		DeviceID:      "device-example-0002",
		DeviceName:    "web",
		Client:        "Example Web",
		ClientVersion: "2.0.0",
		RemoteAddress: "198.51.100.20",
		IsRemote:      ptr(true), // stream_location remote
		LastActivity:  time.Date(2026, 12, 14, 20, 31, 8, 0, time.UTC),
		Item: providers.MediaItem{
			ID:            "episode-tvdb-900002",
			Type:          providers.ItemEpisode,
			Title:         "Example Episode",
			SeriesTitle:   "Example Series",
			SeasonNumber:  ptr(1),
			EpisodeNumber: ptr(3),
			DurationMS:    2880 * 1000,
			ImageItemID:   "episode-tvdb-900002",
		},
		State:      providers.StatePaused,
		PositionMS: 512000,
		PositionAt: time.Date(2026, 12, 14, 20, 30, 40, 0, time.UTC),
		Method:     providers.MethodTranscode,
		Source: providers.StreamInfo{
			Container:     "mkv",
			VideoCodec:    "hevc",
			AudioCodec:    "truehd",
			Height:        2160,
			Bitrate:       42_000_000,
			HDR:           "HDR", // inferred from tone mapping
			AudioChannels: 8,
			SubtitleCodec: "hdmv_pgs_subtitle",
		},
		Output: &providers.StreamInfo{
			Container:     "fmp4",
			VideoCodec:    "h264",
			AudioCodec:    "aac",
			Height:        1080,
			Bitrate:       8_000_000,
			HDR:           "SDR",
			AudioChannels: 2,
		},
		Transcode: &providers.TranscodeInfo{
			VideoDecision: "transcode",
			AudioDecision: "transcode",
			Reasons:       []string{"dynamic_range_unsupported", "bandwidth_limit", "subtitle_burn_in", "audio_codec_unsupported"},
			HWAccel:       "vaapi",
		},
		SubtitleBurnIn: ptr(true),
	}
	if !reflect.DeepEqual(got[1], transcode) {
		t.Errorf("transcode:\n got %+v\nwant %+v", got[1], transcode)
		if got[1].Output != nil && got[1].Transcode != nil {
			t.Errorf("output: %+v transcode: %+v", *got[1].Output, *got[1].Transcode)
		}
	}
	// Silo exposes no transcoder speed: it must never be invented.
	if tr := got[1].Transcode; tr.Speed != nil || tr.Framerate != nil || tr.Progress != nil {
		t.Error("transcode speed reported")
	}
}

func TestPositionNotExtrapolated(t *testing.T) {
	upd := time.Date(2026, 12, 14, 20, 0, 0, 0, time.UTC)
	s := playbackSession{SessionID: "x", PositionSeconds: 100, PositionUpdatedAt: &upd, FileDuration: ptr(130.0)}
	got := mapSession(s)
	if got.PositionMS != 100_000 {
		t.Errorf("position: %d", got.PositionMS)
	}
	if !got.PositionAt.Equal(upd) {
		t.Errorf("position_at: %v", got.PositionAt)
	}
	s.PositionSeconds = 500
	if got := position(s); got != 130_000 {
		t.Errorf("capped by duration: %d", got)
	}
	s.PositionSeconds = -3
	if got := position(s); got != 0 {
		t.Errorf("negative: %d", got)
	}
	if got := mapSession(playbackSession{SessionID: "y"}); !got.PositionAt.IsZero() {
		t.Errorf("missing position_updated_at must stay zero: %v", got.PositionAt)
	}
}

func TestMethodMapping(t *testing.T) {
	cases := map[string]providers.PlayMethod{
		"direct":        providers.MethodDirectPlay,
		"remux":         providers.MethodDirectStream,
		"direct_stream": providers.MethodDirectStream,
		"transcode":     providers.MethodTranscode,
		"":              providers.MethodUnknown,
		"something":     providers.MethodUnknown,
	}
	for in, want := range cases {
		if got := mapMethod(in); got != want {
			t.Errorf("mapMethod(%q) = %q, want %q", in, got, want)
		}
	}
	// effective_play_method wins over the raw method.
	s := mapSession(playbackSession{SessionID: "x", PlayMethod: "remux", EffectivePlayMethod: "direct_stream", VideoDecision: "remux", AudioDecision: "transcode"})
	if s.Method != providers.MethodDirectStream || s.Transcode == nil || s.Transcode.VideoDecision != "copy" || s.Transcode.AudioDecision != "transcode" {
		t.Errorf("session = %+v / %+v", s, s.Transcode)
	}
}

func TestItemTypeMapping(t *testing.T) {
	cases := map[string]providers.ItemType{
		"movie": providers.ItemMovie, "episode": providers.ItemEpisode, "audiobook": providers.ItemAudiobook,
		"ebook": providers.ItemOther, "manga": providers.ItemOther, "podcast": providers.ItemOther, "": providers.ItemOther,
	}
	for in, want := range cases {
		if got := mapItemType(in); got != want {
			t.Errorf("mapItemType(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsRemoteFallback(t *testing.T) {
	cases := []struct {
		loc, ip string
		want    *bool
	}{
		{"remote", "10.0.0.1", ptr(true)},
		{"local", "203.0.113.5", ptr(false)},
		{"", "192.168.1.20", ptr(false)},
		{"", "127.0.0.1", ptr(false)},
		{"", "100.64.1.1", ptr(false)},
		{"", "fd00::1", ptr(false)},
		{"", "203.0.113.5", ptr(true)},
		{"", "", nil},
	}
	for _, c := range cases {
		got := isRemote(c.loc, c.ip)
		if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("isRemote(%q, %q) = %v", c.loc, c.ip, got)
		}
	}
}

func TestJellyfinProtocolSubtitleUnknown(t *testing.T) {
	s := mapSession(playbackSession{SessionID: "x", PlayMethod: "direct", IsJellyfinClient: true})
	if s.SubtitleBurnIn != nil {
		t.Errorf("SubtitleBurnIn = %v, want unknown", *s.SubtitleBurnIn)
	}
}

func TestDisplayDecodesEscapedClientNames(t *testing.T) {
	for in, want := range map[string]string{"Plezy%20Linux": "Plezy Linux", "Plain": "Plain", "100%": "100%", "50% off": "50% off", "Jellyfin+for+Android+TV": "Jellyfin for Android TV", "C++": "C++"} {
		if got := display(in); got != want {
			t.Errorf("display(%q) = %q, want %q", in, got, want)
		}
	}
}
