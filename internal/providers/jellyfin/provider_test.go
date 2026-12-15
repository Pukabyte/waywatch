package jellyfin

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func TestRegistered(t *testing.T) {
	for _, r := range providers.Registered() {
		if r.Kind == providers.KindJellyfin {
			if r.Name != "Jellyfin" || r.Priority != 10 || r.New == nil || r.Identify == nil {
				t.Fatalf("registration = %+v", r)
			}
			return
		}
	}
	t.Fatal("jellyfin not registered")
}

func TestNewRequiresHTTPClient(t *testing.T) {
	if _, err := New(providers.Config{BaseURL: "http://x"}); err == nil {
		t.Fatal("expected error without HTTP client")
	}
}

func TestAuthHeaderFormat(t *testing.T) {
	got := authHeader("abc", "Waywatch", "dev-1", "0.1.0")
	want := `MediaBrowser Token="abc", Client="Waywatch", Device="Waywatch", DeviceId="dev-1", Version="0.1.0"`
	if got != want {
		t.Fatalf("header\n got %s\nwant %s", got, want)
	}
	// Values are URL-decoded by the server; quotes and commas must not break the list.
	if h := authHeader(`a"b,c`, "", "d", ""); !strings.Contains(h, `Token="a%22b%2Cc"`) || strings.Contains(h, "Version") {
		t.Fatalf("escaping: %s", h)
	}
}

func TestInfoAndAuth(t *testing.T) {
	fs := newFakeServer(t)
	fs.fixture("GET /System/Info", "system_info.json")
	ctx := context.Background()

	p := newTestProvider(t, fs, testKey)
	info, err := p.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := providers.ServerInfo{ID: "f3a1c2d4e5b6478899aabbccddeeff00", Name: "example-jellyfin", Version: "12.4.0", Product: "Jellyfin"}
	if info != want {
		t.Fatalf("info = %+v, want %+v", info, want)
	}
	reqs := fs.requests("GET", "/System/Info")
	if len(reqs) != 1 || !strings.HasPrefix(reqs[0].Auth, `MediaBrowser Token="`+testKey+`"`) ||
		!strings.Contains(reqs[0].Auth, `DeviceId="`+testDeviceID+`"`) {
		t.Fatalf("auth header not sent correctly: %+v", reqs)
	}

	// A request without the header is refused by the server...
	resp, err := fs.srv.Client().Get(fs.srv.URL + "/System/Info")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d", resp.StatusCode)
	}

	// ...and a wrong key is classified as unauthorized without echoing the key.
	bad := newTestProvider(t, fs, "wrong-key-value")
	_, err = bad.Info(ctx)
	if providers.KindOf(err) != providers.ErrUnauthorized {
		t.Fatalf("err = %v, want unauthorized", err)
	}
	if strings.Contains(err.Error(), "wrong-key-value") {
		t.Fatalf("error leaks key: %v", err)
	}
}

func TestInfoRejectsWrongShape(t *testing.T) {
	fs := newFakeServer(t)
	fs.json("GET /System/Info", `{"hello":"world"}`)
	_, err := newTestProvider(t, fs, testKey).Info(context.Background())
	if providers.KindOf(err) != providers.ErrProtocol {
		t.Fatalf("err = %v, want protocol", err)
	}
}

func TestIdentify(t *testing.T) {
	ctx := context.Background()

	t.Run("jellyfin", func(t *testing.T) {
		fs := newFakeServer(t)
		fs.fixture("GET /System/Info/Public", "system_info_public.json")
		info, ok, err := Identify(ctx, fs.srv.Client(), fs.srv.URL)
		if err != nil || !ok {
			t.Fatalf("ok=%v err=%v", ok, err)
		}
		if info.Product != "Jellyfin" || info.Version != "12.4.0" || info.Name != "example-jellyfin" || info.ID != "f3a1c2d4e5b6478899aabbccddeeff00" {
			t.Fatalf("info = %+v", info)
		}
		if r := fs.requests("GET", "/System/Info/Public"); len(r) != 1 || r[0].Auth != "" {
			t.Fatalf("identify must be unauthenticated: %+v", r)
		}
	})

	t.Run("startup camelCase", func(t *testing.T) {
		fs := newFakeServer(t)
		fs.json("GET /System/Info/Public", `{"serverName":"x","version":"12.4.0","productName":"Jellyfin Server","id":"ab","startupWizardCompleted":false}`)
		if _, ok, err := Identify(ctx, fs.srv.Client(), fs.srv.URL); err != nil || !ok {
			t.Fatalf("ok=%v err=%v", ok, err)
		}
	})

	t.Run("emby", func(t *testing.T) {
		// Emby's PublicSystemInfo: WanAddress, 4-part version, no ProductName.
		fs := newFakeServer(t)
		fs.json("GET /System/Info/Public", `{"LocalAddress":"http://192.0.2.10:8096","LocalAddresses":["http://192.0.2.10:8096"],
			"WanAddress":"https://198.51.100.20:8920","RemoteAddresses":["https://198.51.100.20:8920"],
			"ServerName":"Example Emby","Version":"4.10.3.0","Id":"0f1e2d3c4b5a69788796a5b4c3d2e1f0"}`)
		_, ok, err := Identify(ctx, fs.srv.Client(), fs.srv.URL)
		if ok || err != nil {
			t.Fatalf("emby matched: ok=%v err=%v", ok, err)
		}
	})

	t.Run("not found", func(t *testing.T) {
		fs := newFakeServer(t)
		_, ok, err := Identify(ctx, fs.srv.Client(), fs.srv.URL)
		if ok || providers.KindOf(err) != providers.ErrNotFound {
			t.Fatalf("ok=%v err=%v", ok, err)
		}
	})
}

func TestTicksToMS(t *testing.T) {
	cases := map[int64]int64{0: 0, 10_000: 1, 10_000_000: 1000, 18_000_000_000: 1_800_000, 76_800_000_000: 7_680_000, 9_999: 0}
	for in, want := range cases {
		if got := ticksToMS(in); got != want {
			t.Errorf("ticksToMS(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestSessions(t *testing.T) {
	fs := newFakeServer(t)
	fs.fixture("GET /Sessions", "sessions.json")
	p := newTestProvider(t, fs, testKey)

	got, err := p.Sessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r := fs.requests("GET", "/Sessions"); len(r) != 1 || r[0].Query != "activeWithinSeconds=1800" {
		t.Fatalf("query = %+v", r)
	}
	// The third fixture session (Waywatch's own idle API-key socket) is excluded.
	if len(got) != 2 {
		t.Fatalf("got %d sessions, want 2: %+v", len(got), got)
	}

	direct := providers.Session{
		ID:            "5e5510a0000040008000000000000001",
		UserID:        "a11ce000000040008000000000000001",
		UserName:      "alice",
		DeviceID:      "web-device-0001",
		DeviceName:    "Firefox",
		Client:        "Jellyfin Web",
		ClientVersion: "12.4.0",
		RemoteAddress: "192.168.1.50",
		IsRemote:      ptr(false),
		LastActivity:  time.Date(2026, 12, 14, 20, 31, 5, 441209300, time.UTC),
		Item: providers.MediaItem{
			ID:          "0b1ec70000004000800000000000a001",
			Type:        providers.ItemMovie,
			Title:       "Example Movie",
			Year:        ptr(2024),
			DurationMS:  7_680_000,
			ImageItemID: "0b1ec70000004000800000000000a001",
			AddedAt:     time.Date(2026, 3, 2, 11, 15, 42, 0, time.UTC),
		},
		State:      providers.StatePlaying,
		PositionMS: 1_800_000,
		Method:     providers.MethodDirectPlay,
		Source: providers.StreamInfo{
			Container:     "mkv",
			VideoCodec:    "h264",
			AudioCodec:    "aac",
			Width:         1920,
			Height:        1080,
			Bitrate:       9_500_000 + 256_000,
			Framerate:     23.976025,
			HDR:           "SDR",
			AudioChannels: 2,
		},
	}
	if !reflect.DeepEqual(got[0], direct) {
		t.Errorf("direct play session\n got %s\nwant %s", dump(got[0]), dump(direct))
	}

	speed := 61.2 / 23.976025
	transcode := providers.Session{
		ID:            "5e5510a0000040008000000000000002",
		UserID:        "b0b00000000040008000000000000002",
		UserName:      "bob",
		DeviceID:      "android-tv-device-0002",
		DeviceName:    "Living Room TV",
		Client:        "Android TV",
		ClientVersion: "0.19.4",
		RemoteAddress: "203.0.113.24",
		IsRemote:      ptr(true),
		LastActivity:  time.Date(2026, 12, 14, 20, 31, 2, 0, time.UTC),
		Item: providers.MediaItem{
			ID:            "e9150de0000040008000000000000b05",
			Type:          providers.ItemEpisode,
			Title:         "The Example Episode",
			SeriesTitle:   "Example Show",
			SeasonNumber:  ptr(2),
			EpisodeNumber: ptr(5),
			Year:          ptr(2025),
			DurationMS:    3_180_000,
			ImageItemID:   "5e41e500000040008000000000000b00", // series poster
			AddedAt:       time.Date(2026, 11, 20, 2, 4, 11, 0, time.UTC),
		},
		State:      providers.StatePlaying,
		PositionMS: 600_000,
		Method:     providers.MethodTranscode,
		Source: providers.StreamInfo{
			Container:     "mkv",
			VideoCodec:    "hevc",
			AudioCodec:    "eac3",
			Width:         3840,
			Height:        2160,
			Bitrate:       38_000_000 + 640_000,
			Framerate:     23.976025,
			HDR:           "HDR10",
			AudioChannels: 6,
		},
		Output: &providers.StreamInfo{
			Container:     "ts",
			VideoCodec:    "h264",
			AudioCodec:    "aac",
			Width:         1920,
			Height:        1080,
			Bitrate:       12_000_000,
			AudioChannels: 2,
		},
		Transcode: &providers.TranscodeInfo{
			VideoDecision: "transcode",
			AudioDecision: "transcode",
			Reasons:       []string{"VideoCodecNotSupported", "AudioCodecNotSupported", "VideoRangeTypeNotSupported"},
			HWAccel:       "vaapi",
			Framerate:     ptr(61.2),
			Speed:         &speed,
			Progress:      ptr(18.4),
		},
	}
	if !reflect.DeepEqual(got[1], transcode) {
		t.Errorf("transcode session\n got %s\nwant %s", dump(got[1]), dump(transcode))
	}
}

func dump(v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}

// TestSessionVariants covers mapping branches the fixture does not: pause,
// remux refinement, audio-only remux, "none" hardware acceleration, legacy
// string TranscodeReasons, subtitle selection and burn-in.
func TestSessionVariants(t *testing.T) {
	const raw = `[
	{"Id":"s1","UserId":"u1","DeviceId":"d1","RemoteEndPoint":"100.70.1.2",
	 "PlayState":{"PositionTicks":12345678,"IsPaused":true,"AudioStreamIndex":2,"SubtitleStreamIndex":3,"PlayMethod":"Transcode"},
	 "NowPlayingItem":{"Id":"i1","Name":"Clip","Type":"MusicVideo","Container":"mp4",
	   "MediaStreams":[
	     {"Type":"Video","Index":0,"Codec":"hevc","Width":1920,"Height":1080,"VideoRangeType":"DOVIWithHDR10","RealFrameRate":25},
	     {"Type":"Audio","Index":1,"Codec":"aac","Channels":2,"IsDefault":true},
	     {"Type":"Audio","Index":2,"Codec":"truehd","Channels":8},
	     {"Type":"Subtitle","Index":3,"Codec":"PGSSUB","DeliveryMethod":"Encode"}]},
	 "TranscodingInfo":{"VideoCodec":"hevc","AudioCodec":"truehd","Container":"mp4","IsVideoDirect":true,"IsAudioDirect":true,
	   "HardwareAccelerationType":"none","TranscodeReasons":"ContainerNotSupported, SubtitleCodecNotSupported"}},
	{"Id":"s2","UserId":"u2","DeviceId":"d2","RemoteEndPoint":"::1",
	 "PlayState":{"PositionTicks":0,"PlayMethod":"Transcode"},
	 "NowPlayingItem":{"Id":"i2","Name":"Track","Type":"Audio","AlbumId":"al1","AlbumPrimaryImageTag":"t",
	   "MediaStreams":[{"Type":"Audio","Index":0,"Codec":"flac","Channels":2}]},
	 "TranscodingInfo":{"Container":"mp4","IsVideoDirect":false,"IsAudioDirect":true}},
	{"Id":"s3","UserId":"00000000000000000000000000000000","DeviceId":"` + testDeviceID + `",
	 "NowPlayingItem":{"Id":"i3","Type":"Movie"}}
	]`
	var dtos []sessionDTO
	if err := json.Unmarshal([]byte(raw), &dtos); err != nil {
		t.Fatal(err)
	}
	p := &Provider{deviceID: testDeviceID}
	got := p.mapSessions(dtos)
	if len(got) != 2 {
		t.Fatalf("got %d sessions, want 2 (own session excluded)", len(got))
	}

	s := got[0]
	if s.State != providers.StatePaused || s.PositionMS != 1234 {
		t.Errorf("state=%s pos=%d", s.State, s.PositionMS)
	}
	if s.Method != providers.MethodDirectStream {
		t.Errorf("all-copy transcode should be direct_stream, got %s", s.Method)
	}
	if s.IsRemote != nil {
		t.Errorf("CGNAT address should be unknown, got %v", *s.IsRemote)
	}
	if s.Item.Type != providers.ItemVideo || s.Source.HDR != "DOVI" || s.Source.Framerate != 25 {
		t.Errorf("item/source: %+v %+v", s.Item, s.Source)
	}
	if s.Source.AudioCodec != "truehd" || s.Source.AudioChannels != 8 || s.Source.SubtitleCodec != "PGSSUB" {
		t.Errorf("selected streams by PlayState index: %+v", s.Source)
	}
	if s.SubtitleBurnIn == nil || !*s.SubtitleBurnIn {
		t.Errorf("burn-in should be true when DeliveryMethod=Encode")
	}
	tc := s.Transcode
	if tc == nil || tc.VideoDecision != "copy" || tc.AudioDecision != "copy" || tc.HWAccel != "" ||
		!reflect.DeepEqual(tc.Reasons, []string{"ContainerNotSupported", "SubtitleCodecNotSupported"}) ||
		tc.Speed != nil || tc.Framerate != nil {
		t.Errorf("transcode: %+v", tc)
	}
	if s.Output == nil || s.Output.Framerate != 25 || s.Output.HDR != "DOVI" || s.Output.Width != 1920 {
		t.Errorf("copied video output should inherit source: %+v", s.Output)
	}

	a := got[1]
	if a.Method != providers.MethodDirectStream || a.Transcode.VideoDecision != "" || a.Transcode.AudioDecision != "copy" {
		t.Errorf("audio-only remux: method=%s transcode=%+v", a.Method, a.Transcode)
	}
	if a.IsRemote == nil || *a.IsRemote || a.Item.Type != providers.ItemTrack || a.Item.ImageItemID != "al1" {
		t.Errorf("audio session: %+v", a)
	}
	if a.State != providers.StatePlaying || a.SubtitleBurnIn != nil || a.Output.VideoCodec != "" {
		t.Errorf("audio session state/burn-in/output: %+v", a)
	}
}

func TestHDRLabel(t *testing.T) {
	cases := []struct {
		s    streamDTO
		want string
	}{
		{streamDTO{VideoRangeType: "SDR"}, "SDR"},
		{streamDTO{VideoRangeType: "HDR10"}, "HDR10"},
		{streamDTO{VideoRangeType: "HDR10Plus"}, "HDR10+"},
		{streamDTO{VideoRangeType: "HLG"}, "HLG"},
		{streamDTO{VideoRangeType: "DOVI"}, "DOVI"},
		{streamDTO{VideoRangeType: "DOVIWithELHDR10Plus"}, "DOVI"},
		{streamDTO{VideoRangeType: "DOVIInvalid"}, "DOVIInvalid"},
		{streamDTO{VideoRangeType: "SomethingNew"}, "SomethingNew"},
		{streamDTO{VideoRangeType: "Unknown", VideoRange: "HDR", ColorTransfer: "arib-std-b67"}, "HLG"},
		{streamDTO{VideoRange: "HDR", ColorTransfer: "smpte2084"}, "HDR10"},
		{streamDTO{VideoRange: "HDR"}, "HDR"},
		{streamDTO{}, ""},
	}
	for _, c := range cases {
		if got := hdrLabel(&c.s); got != c.want {
			t.Errorf("hdrLabel(%+v) = %q, want %q", c.s, got, c.want)
		}
	}
}

func TestMapItemType(t *testing.T) {
	cases := map[string]providers.ItemType{
		"Movie": providers.ItemMovie, "Episode": providers.ItemEpisode, "Audio": providers.ItemTrack,
		"AudioBook": providers.ItemAudiobook, "TvChannel": providers.ItemLiveTV, "LiveTvProgram": providers.ItemLiveTV,
		"Video": providers.ItemVideo, "MusicVideo": providers.ItemVideo, "Book": providers.ItemOther, "": providers.ItemOther,
	}
	for in, want := range cases {
		if got := mapItemType(in); got != want {
			t.Errorf("mapItemType(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestDetectCapabilities(t *testing.T) {
	const reporting = `[{"Name":"Playback Reporting","Version":"19.0.0.0","Id":"5c53438191a343cb907a35aa02eb9d2c","Status":"Active","CanUninstall":true,"HasImage":true}]`
	cases := []struct {
		name         string
		version      string
		plugins      string // "" = endpoint fails with 500
		wantRealtime providers.Support
		wantHistory  providers.Support
	}{
		{"12.4 with plugin", "12.4.0", reporting, providers.SupportNative, providers.SupportPlugin},
		{"10.11 without plugin", "10.11.11", `[]`, providers.SupportNative, providers.SupportPluginAbsent},
		{"10.10 polling only", "10.10.7", `[]`, providers.SupportUnavailable, providers.SupportPluginAbsent},
		{"plugin probe fails", "12.0.0", "", providers.SupportNative, providers.SupportUnknown},
		{"unparseable version", "banana", `[]`, providers.SupportUnknown, providers.SupportPluginAbsent},
		{"plugin disabled", "12.4.0", strings.Replace(reporting, "Active", "Disabled", 1), providers.SupportNative, providers.SupportPluginAbsent},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fs := newFakeServer(t)
			fs.json("GET /System/Info", `{"ServerName":"x","Version":"`+c.version+`","ProductName":"Jellyfin Server","Id":"abc"}`)
			if c.plugins != "" {
				fs.json("GET /Plugins", c.plugins)
			} else {
				fs.handle("GET /Plugins", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "boom", 500) })
			}
			caps, err := newTestProvider(t, fs, testKey).DetectCapabilities(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if got := caps[providers.CapRealtimeEvents].Support; got != c.wantRealtime {
				t.Errorf("realtime = %s, want %s", got, c.wantRealtime)
			}
			if got := caps[providers.CapHistoryImport].Support; got != c.wantHistory {
				t.Errorf("history = %s, want %s", got, c.wantHistory)
			}
			if c.wantRealtime == providers.SupportUnavailable && !strings.Contains(caps[providers.CapRealtimeEvents].Note, "10.11") {
				t.Errorf("realtime note should explain the version requirement: %q", caps[providers.CapRealtimeEvents].Note)
			}
			for cp, want := range map[providers.Capability]providers.Support{
				providers.CapSessions:        providers.SupportNative,
				providers.CapRemoteAddress:   providers.SupportNative,
				providers.CapHWAccelInfo:     providers.SupportNative,
				providers.CapTranscodeSpeed:  providers.SupportNative,
				providers.CapActivityLog:     providers.SupportNative,
				providers.CapUserManagement:  providers.SupportNative,
				providers.CapClientBuffering: providers.SupportUnavailable,
			} {
				if got := caps[cp].Support; got != want {
					t.Errorf("%s = %s, want %s", cp, got, want)
				}
			}
			for _, cp := range providers.AllCapabilities {
				if _, ok := caps[cp]; !ok {
					t.Errorf("capability %s not reported", cp)
				}
			}
		})
	}
}

func TestDetectCapabilitiesUnauthorized(t *testing.T) {
	fs := newFakeServer(t)
	fs.fixture("GET /System/Info", "system_info.json")
	_, err := newTestProvider(t, fs, "nope").DetectCapabilities(context.Background())
	if providers.KindOf(err) != providers.ErrUnauthorized {
		t.Fatalf("err = %v", err)
	}
}
