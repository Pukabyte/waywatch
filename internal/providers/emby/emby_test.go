package emby

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

const (
	testKey    = "s3cr3t-API-key-0123456789"
	testDevice = "waywatch-device-0001"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fakeEmby is an httptest server that serves routes under /emby and enforces
// X-Emby-Token header auth the way Emby does.
type fakeEmby struct {
	t      *testing.T
	srv    *httptest.Server
	mu     sync.Mutex
	routes map[string]http.HandlerFunc // "METHOD /emby/path"
	reqs   []*http.Request
	bodies map[string][]byte
	// raw handles paths outside /emby (websocket, unprefixed identify).
	raw map[string]http.HandlerFunc
}

func newFake(t *testing.T) *fakeEmby {
	f := &fakeEmby{t: t, routes: map[string]http.HandlerFunc{}, bodies: map[string][]byte{}, raw: map[string]http.HandlerFunc{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeEmby) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.reqs = append(f.reqs, r)
	raw := f.raw[r.URL.Path]
	h := f.routes[r.Method+" "+r.URL.Path]
	f.mu.Unlock()
	if raw != nil {
		raw(w, r)
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/emby/") {
		http.NotFound(w, r)
		return
	}
	if r.URL.Query().Has("api_key") {
		f.t.Errorf("REST request %s carried api_key in the query string", r.URL.Path)
	}
	if r.Header.Get("X-Emby-Token") != testKey {
		http.Error(w, "Access token is invalid or expired.", http.StatusUnauthorized)
		return
	}
	if h == nil {
		http.NotFound(w, r)
		return
	}
	b, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.bodies[r.Method+" "+r.URL.Path] = b
	f.mu.Unlock()
	h(w, r)
}

func (f *fakeEmby) json(method, path string, body []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[method+" /emby"+path] = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}
}

func (f *fakeEmby) handle(method, path string, h http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[method+" /emby"+path] = h
}

func (f *fakeEmby) lastReq(method, path string) *http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.reqs) - 1; i >= 0; i-- {
		if f.reqs[i].Method == method && f.reqs[i].URL.Path == "/emby"+path {
			return f.reqs[i]
		}
	}
	return nil
}

func (f *fakeEmby) provider(t *testing.T, key string) *Provider {
	t.Helper()
	pr, err := New(providers.Config{
		ServerID:   1,
		BaseURL:    f.srv.URL,
		Credential: providers.Credential{APIKey: key},
		HTTP:       f.srv.Client(),
		ClientName: "Waywatch",
		DeviceID:   testDevice,
		Version:    "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	return pr.(*Provider)
}

func TestHeaderAuthAndUnauthorized(t *testing.T) {
	f := newFake(t)
	f.json("GET", "/System/Info", fixture(t, "system_info.synthesized.json"))

	info, err := f.provider(t, testKey).Info(context.Background())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	want := providers.ServerInfo{ID: "0f1e2d3c4b5a69788796a5b4c3d2e1f0", Name: "Example Emby", Version: "4.10.3.0", Product: "Emby Server", OperatingSystem: "Linux"}
	if info != want {
		t.Errorf("Info = %+v, want %+v", info, want)
	}
	if got := f.lastReq("GET", "/System/Info").Header.Get("X-Emby-Token"); got != testKey {
		t.Errorf("X-Emby-Token = %q", got)
	}

	const wrong = "wrong-key-999"
	_, err = f.provider(t, wrong).Info(context.Background())
	if providers.KindOf(err) != providers.ErrUnauthorized {
		t.Fatalf("wrong key: err = %v, want unauthorized", err)
	}
	if strings.Contains(err.Error(), wrong) {
		t.Errorf("error leaks the API key: %v", err)
	}
}

func TestBaseURLWithEmbySuffix(t *testing.T) {
	f := newFake(t)
	f.json("GET", "/System/Info", fixture(t, "system_info.synthesized.json"))
	pr, err := New(providers.Config{BaseURL: f.srv.URL + "/emby/", Credential: providers.Credential{APIKey: testKey}, HTTP: f.srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pr.Info(context.Background()); err != nil {
		t.Fatalf("Info with /emby base: %v", err)
	}
}

func TestInfoRejectsJellyfin(t *testing.T) {
	f := newFake(t)
	f.json("GET", "/System/Info", []byte(`{"ServerName":"x","Version":"10.11.0","Id":"abc","ProductName":"Jellyfin Server"}`))
	_, err := f.provider(t, testKey).Info(context.Background())
	if providers.KindOf(err) != providers.ErrWrongServer {
		t.Fatalf("err = %v, want wrong_product", err)
	}
}

func ptr[T any](v T) *T { return &v }

func approx(t *testing.T, name string, got *float64, want float64) {
	t.Helper()
	if got == nil {
		t.Errorf("%s = nil, want %v", name, want)
		return
	}
	if math.Abs(*got-want) > 0.01 {
		t.Errorf("%s = %v, want %v", name, *got, want)
	}
}

func mustTime(s string) time.Time {
	v, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		panic(err)
	}
	return v
}

// sessionsWithOwn returns the fixture plus a playing session that belongs to
// Waywatch's own device, which must be excluded.
func sessionsWithOwn(t *testing.T) []byte {
	var list []map[string]any
	if err := json.Unmarshal(fixture(t, "sessions.synthesized.json"), &list); err != nil {
		t.Fatal(err)
	}
	own := map[string]any{}
	for k, v := range list[0] {
		own[k] = v
	}
	own["Id"] = "aaaaaaaaaaaaaaaaaaaaaaaaaaaa0099"
	own["DeviceId"] = testDevice
	list = append(list, own)
	b, _ := json.Marshal(list)
	return b
}

func TestSessionsMapping(t *testing.T) {
	f := newFake(t)
	f.json("GET", "/Sessions", sessionsWithOwn(t))
	p := f.provider(t, testKey)

	got, err := p.Sessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d sessions, want 2 (idle and own session excluded): %+v", len(got), got)
	}

	// Direct play, HDR10 movie.
	dp := got[0]
	wantDP := providers.Session{
		ID:            "aaaaaaaaaaaaaaaaaaaaaaaaaaaa0001",
		UserID:        "11111111111111111111111111111111",
		UserName:      "alice",
		DeviceID:      "device-livingroom-0001",
		DeviceName:    "Living Room PC",
		Client:        "Emby Theater",
		ClientVersion: "3.0.20",
		RemoteAddress: "192.0.2.50",
		IsRemote:      ptr(true), // 192.0.2.0/24 is not a private range
		LastActivity:  mustTime("2026-12-14T18:30:12.1234567Z"),
		Item: providers.MediaItem{
			ID: "100001", Type: providers.ItemMovie, Title: "Example Movie", Year: ptr(2024),
			DurationMS: 7_200_000, ImageItemID: "100001", AddedAt: mustTime("2025-03-01T10:00:00Z"),
		},
		State:      providers.StatePlaying,
		PositionMS: 1_800_000,
		Method:     providers.MethodDirectPlay,
		Source: providers.StreamInfo{
			Container: "mkv", VideoCodec: "hevc", AudioCodec: "eac3", Width: 3840, Height: 2160,
			Bitrate: 27777777, Framerate: 23.976025, HDR: "HDR10", AudioChannels: 6,
		},
	}
	if !reflect.DeepEqual(dp, wantDP) {
		t.Errorf("direct play session:\n got %+v\nwant %+v", dp, wantDP)
	}

	// Hardware transcode with PGS burn-in, paused episode.
	tc := got[1]
	if tc.ID != "aaaaaaaaaaaaaaaaaaaaaaaaaaaa0002" || tc.UserName != "bob" || tc.Client != "Emby Web" ||
		tc.ClientVersion != "4.10.3.0" || tc.DeviceID != "device-browser-0002" || tc.DeviceName != "Firefox Windows" {
		t.Errorf("transcode identity fields wrong: %+v", tc)
	}
	if tc.RemoteAddress != "198.51.100.77" || tc.IsRemote == nil || !*tc.IsRemote {
		t.Errorf("remote = %q %v", tc.RemoteAddress, tc.IsRemote)
	}
	if !tc.LastActivity.Equal(mustTime("2026-12-14T18:31:40.7654321Z")) {
		t.Errorf("LastActivity = %v", tc.LastActivity)
	}
	if tc.State != providers.StatePaused || tc.PositionMS != 600_000 || tc.Method != providers.MethodTranscode {
		t.Errorf("state/pos/method = %s %d %s", tc.State, tc.PositionMS, tc.Method)
	}
	wantItem := providers.MediaItem{
		ID: "100002", Type: providers.ItemEpisode, Title: "Example Episode", SeriesTitle: "Example Series",
		SeasonNumber: ptr(2), EpisodeNumber: ptr(4), Year: ptr(2023), DurationMS: 2_640_000,
		ImageItemID: "300001", AddedAt: mustTime("2025-06-01T10:00:00Z"),
	}
	if !reflect.DeepEqual(tc.Item, wantItem) {
		t.Errorf("item:\n got %+v\nwant %+v", tc.Item, wantItem)
	}
	wantSrc := providers.StreamInfo{
		Container: "mkv", VideoCodec: "h264", AudioCodec: "dts", Width: 1920, Height: 1080, Bitrate: 12000000,
		Framerate: 23.976025, HDR: "SDR", AudioChannels: 6, SubtitleCodec: "PGSSUB",
	}
	if tc.Source != wantSrc {
		t.Errorf("source:\n got %+v\nwant %+v", tc.Source, wantSrc)
	}
	// TranscodingInfo.AudioChannels (6) repeats the source, not the output
	// (verified on Emby 4.10.3), so a re-encoded output's channels are unknown.
	wantOut := &providers.StreamInfo{Container: "ts", VideoCodec: "h264", AudioCodec: "aac", Width: 1920, Height: 1080, Bitrate: 8192000}
	if !reflect.DeepEqual(tc.Output, wantOut) {
		t.Errorf("output:\n got %+v\nwant %+v", tc.Output, wantOut)
	}
	tr := tc.Transcode
	if tr == nil {
		t.Fatal("Transcode = nil")
	}
	if tr.VideoDecision != "transcode" || tr.AudioDecision != "transcode" {
		t.Errorf("decisions = %q %q", tr.VideoDecision, tr.AudioDecision)
	}
	if !reflect.DeepEqual(tr.Reasons, []string{"AudioCodecNotSupported", "SubtitleCodecNotSupported"}) {
		t.Errorf("reasons = %v", tr.Reasons)
	}
	if tr.HWAccel != "QuickSync" { // fixture placeholder; checks the both-hardware, same-name path
		t.Errorf("HWAccel = %q", tr.HWAccel)
	}
	approx(t, "Framerate", tr.Framerate, 96.5)
	approx(t, "Progress", tr.Progress, 41.70) // 11010000000 / 26400000000
	approx(t, "CPUUsage", tr.CPUUsage, 12.5)
	if tr.Speed != nil {
		t.Errorf("Speed on first observation = %v, want nil", *tr.Speed)
	}
	if tc.SubtitleBurnIn == nil || !*tc.SubtitleBurnIn {
		t.Errorf("SubtitleBurnIn = %v, want true", tc.SubtitleBurnIn)
	}
}

func TestPausedOutputRetention(t *testing.T) {
	var all []sessionInfo
	if err := json.Unmarshal(fixture(t, "sessions.synthesized.json"), &all); err != nil {
		t.Fatal(err)
	}
	raw := all[1:2]
	p := newFake(t).provider(t, testKey)
	clock := mustTime("2026-12-20T12:00:00Z")
	p.now = func() time.Time { return clock }

	fresh := p.mapSessions(raw)
	if len(fresh) != 1 || fresh[0].Output == nil || fresh[0].OutputLastReported {
		t.Fatalf("fresh output = %+v", fresh)
	}
	paused := raw[0]
	paused.TranscodingInfo = nil
	retained := p.mapSessions([]sessionInfo{paused})[0]
	if retained.Output == nil || !retained.OutputLastReported || retained.Output.VideoCodec != "h264" {
		t.Fatalf("retained output = %+v", retained)
	}
	if retained.Transcode != nil || retained.SubtitleBurnIn != nil {
		t.Fatal("retained output also reused volatile transcode details")
	}
	emptyReport := paused
	emptyReport.TranscodingInfo = &transcodingInfo{}
	if got := p.mapSessions([]sessionInfo{emptyReport})[0]; got.Output == nil || !got.OutputLastReported {
		t.Fatal("empty delivered report did not retain last known details")
	}
	retained.Output.VideoCodec = "changed"
	if got := p.mapSessions([]sessionInfo{paused})[0]; got.Output == nil || got.Output.VideoCodec != "h264" {
		t.Fatalf("cache leaked mutable output: %+v", got.Output)
	}

	noPrior := newFake(t).provider(t, testKey)
	noPrior.now = p.now
	if got := noPrior.mapSessions([]sessionInfo{paused})[0]; got.Output != nil || got.OutputLastReported {
		t.Fatalf("missing prior report reused output: %+v", got)
	}

	if got := noPrior.mapSessions([]sessionInfo{emptyReport})[0]; got.Output != nil || got.OutputLastReported {
		t.Fatal("empty report fabricated delivered details")
	}

	changed := paused
	changed.PlayState.MediaSourceID = "other-source"
	if got := p.mapSessions([]sessionInfo{changed})[0]; got.Output != nil || got.OutputLastReported {
		t.Fatalf("changed identity reused output: %+v", got)
	}
	if got := p.mapSessions([]sessionInfo{paused})[0]; got.Output != nil || got.OutputLastReported {
		t.Fatalf("identity change left old cache: %+v", got)
	}

	// Refill, then make the retention expire and ensure it cannot return.
	p.mapSessions(raw)
	clock = clock.Add(outputRetentionTTL + time.Second)
	if got := p.mapSessions([]sessionInfo{paused})[0]; got.Output != nil || got.OutputLastReported {
		t.Fatalf("expired output retained: %+v", got)
	}

	// Refill, then resume without data; later pauses must not reuse it.
	clock = clock.Add(time.Second)
	p.mapSessions(raw)
	resumed := paused
	resumed.PlayState.IsPaused = false
	if got := p.mapSessions([]sessionInfo{resumed})[0]; got.Output != nil || got.OutputLastReported {
		t.Fatalf("resumed output retained: %+v", got)
	}
	if got := p.mapSessions([]sessionInfo{paused})[0]; got.Output != nil || got.OutputLastReported {
		t.Fatalf("resumed play cache survived: %+v", got)
	}

	// Unknown identity and vanished sessions invalidate cache conservatively.
	p.mapSessions(raw)
	unknown := paused
	unknown.PlayState.MediaSourceID = ""
	if got := p.mapSessions([]sessionInfo{unknown})[0]; got.Output != nil || got.OutputLastReported {
		t.Fatalf("unknown identity reused output: %+v", got)
	}
	if got := p.mapSessions([]sessionInfo{paused})[0]; got.Output != nil || got.OutputLastReported {
		t.Fatalf("unknown identity left cache: %+v", got)
	}
	p.mapSessions(raw)
	unknownSelection := paused
	unknownSelection.PlayState.AudioStreamIndex = nil
	if got := p.mapSessions([]sessionInfo{unknownSelection})[0]; got.Output != nil || got.OutputLastReported {
		t.Fatalf("unknown stream selection reused output: %+v", got)
	}
	if got := p.mapSessions([]sessionInfo{paused})[0]; got.Output != nil || got.OutputLastReported {
		t.Fatalf("unknown stream selection left cache: %+v", got)
	}
	p.mapSessions(raw)
	p.mapSessions(nil)
	if got := p.mapSessions([]sessionInfo{paused})[0]; got.Output != nil || got.OutputLastReported {
		t.Fatalf("vanished session cache survived: %+v", got)
	}
	p.mapSessions(raw)
	seeked := paused
	seeked.PlayState.PositionTicks += 31_000 * ticksPerMS
	if got := p.mapSessions([]sessionInfo{seeked})[0]; got.Output != nil || got.OutputLastReported {
		t.Fatalf("seeked play reused output: %+v", got)
	}
}

// A recorded Emby transcode without subtitles has no SubtitleStreamIndex.
func TestPausedOutputRetentionWithoutSubtitles(t *testing.T) {
	var all []sessionInfo
	if err := json.Unmarshal(fixture(t, "live_sessions_transcode.json"), &all); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(all, func(s sessionInfo) bool { return s.TranscodingInfo != nil })
	if i < 0 || all[i].PlayState.SubtitleStreamIndex != nil {
		t.Fatal("fixture no longer holds a transcode without a subtitle index")
	}
	p := newFake(t).provider(t, testKey)
	fresh := p.mapSessions(all[i : i+1])[0]
	paused := all[i]
	paused.PlayState.IsPaused = true
	paused.TranscodingInfo = nil
	got := p.mapSessions([]sessionInfo{paused})[0]
	if fresh.Output == nil || got.Output == nil || !got.OutputLastReported || *got.Output != *fresh.Output {
		t.Fatalf("retained output = %+v, want %+v", got.Output, fresh.Output)
	}
	// Turning subtitles on changes what is delivered.
	index := 3
	paused.PlayState.SubtitleStreamIndex = &index
	if got := p.mapSessions([]sessionInfo{paused})[0]; got.Output != nil || got.OutputLastReported {
		t.Fatalf("changed subtitles reused output: %+v", got)
	}
}

func TestPausedOutputRetentionConcurrentMapping(t *testing.T) {
	var all []sessionInfo
	if err := json.Unmarshal(fixture(t, "sessions.synthesized.json"), &all); err != nil {
		t.Fatal(err)
	}
	fresh := all[1:2]
	paused := fresh[0]
	paused.TranscodingInfo = nil
	p := newFake(t).provider(t, testKey)
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; n < 50; n++ {
				p.mapSessions(fresh)
				p.mapSessions([]sessionInfo{paused})
			}
		}()
	}
	wg.Wait()
}

func TestPausedOutputRetentionBounded(t *testing.T) {
	var all []sessionInfo
	if err := json.Unmarshal(fixture(t, "sessions.synthesized.json"), &all); err != nil {
		t.Fatal(err)
	}
	raw := make([]sessionInfo, maxOutputSamples+1)
	for i := range raw {
		raw[i] = all[1]
		raw[i].ID = fmt.Sprintf("session-%d", i)
	}
	p := newFake(t).provider(t, testKey)
	p.mapSessions(raw)
	if len(p.output) != maxOutputSamples {
		t.Fatalf("cache length = %d, want %d", len(p.output), maxOutputSamples)
	}
}

func TestTranscodeSpeedAcrossObservations(t *testing.T) {
	f := newFake(t)
	var list []map[string]any
	_ = json.Unmarshal(fixture(t, "sessions.synthesized.json"), &list)
	ti := list[1]["TranscodingInfo"].(map[string]any)
	pos := ti["TranscodingPositionTicks"].(float64)

	var body []byte
	f.handle("GET", "/Sessions", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(body) })
	p := f.provider(t, testKey)
	clock := mustTime("2026-12-14T18:00:00Z")
	p.now = func() time.Time { return clock }

	body, _ = json.Marshal(list)
	if _, err := p.Sessions(context.Background()); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(10 * time.Second)
	ti["TranscodingPositionTicks"] = pos + 40*1e7 // 40 s of content in 10 s
	body, _ = json.Marshal(list)
	got, err := p.Sessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	approx(t, "Speed", got[1].Transcode.Speed, 4.0)

	// A second observation a few milliseconds later (a WebSocket push followed
	// by the poll it triggers) repeats the speed instead of dropping it.
	clock = clock.Add(5 * time.Millisecond)
	ti["TranscodingPositionTicks"] = pos + 40*1e7 + 1e5
	body, _ = json.Marshal(list)
	got, _ = p.Sessions(context.Background())
	approx(t, "Speed right after", got[1].Transcode.Speed, 4.0)

	// The baseline stays at the older sample: 2 s later, 8 s more content.
	clock = clock.Add(2 * time.Second)
	ti["TranscodingPositionTicks"] = pos + 48*1e7
	body, _ = json.Marshal(list)
	got, _ = p.Sessions(context.Background())
	approx(t, "Speed from older baseline", got[1].Transcode.Speed, 8.0/(2.005))

	// A transcoder restart (start position moved) resets the baseline.
	clock = clock.Add(10 * time.Second)
	ti["TranscodingStartPositionTicks"] = 5e10
	body, _ = json.Marshal(list)
	got, _ = p.Sessions(context.Background())
	if got[1].Transcode.Speed != nil {
		t.Errorf("Speed after restart = %v, want nil", *got[1].Transcode.Speed)
	}
}

func TestHWAccelAndHDRVariants(t *testing.T) {
	cases := []struct {
		ti   transcodingInfo
		want string
	}{
		{transcodingInfo{}, ""},
		{transcodingInfo{VideoDecoderIsHardware: true, VideoEncoderIsHardware: true}, "hw decode+encode"},
		{transcodingInfo{VideoEncoderIsHardware: true}, "hw encode"},
		{transcodingInfo{VideoDecoderIsHardware: true, VideoDecoderHwAccel: "VAAPI"}, "VAAPI (decode only)"},
		{transcodingInfo{VideoDecoderIsHardware: true, VideoEncoderIsHardware: true, VideoDecoderHwAccel: "NVDEC", VideoEncoderHwAccel: "NVENC"}, "NVDEC decode + NVENC encode"},
	}
	for _, c := range cases {
		if got := hwAccel(&c.ti); got != c.want {
			t.Errorf("hwAccel(%+v) = %q, want %q", c.ti, got, c.want)
		}
	}
	hdr := map[mediaStream]string{
		{ExtendedVideoType: "Hdr10Plus"}:                   "HDR10+",
		{ExtendedVideoType: "DolbyVision"}:                 "DOVI",
		{ExtendedVideoType: "HyperLogGamma"}:               "HLG",
		{ExtendedVideoType: "None"}:                        "SDR",
		{ExtendedVideoType: "FutureHdr"}:                   "FutureHdr",
		{VideoRange: "SDR"}:                                "SDR",
		{VideoRange: "HDR", ColorTransfer: "arib-std-b67"}: "HLG",
		{VideoRange: "HDR", ColorTransfer: "smpte2084"}:    "HDR",
		{}: "",
	}
	for in, want := range hdr {
		if got := hdrOf(&in); got != want {
			t.Errorf("hdrOf(%+v) = %q, want %q", in, got, want)
		}
	}
}

func TestParseRemote(t *testing.T) {
	cases := []struct {
		in, addr string
		remote   *bool
	}{
		{"192.168.1.4", "192.168.1.4", ptr(false)},
		{"10.0.0.2:51515", "10.0.0.2", ptr(false)},
		{"[::1]:8096", "::1", ptr(false)},
		{"fe80::1%eth0", "fe80::1", ptr(false)},
		{"::ffff:172.16.0.9", "172.16.0.9", ptr(false)},
		{"8.8.8.8", "8.8.8.8", ptr(true)},
		{"2001:db8::5", "2001:db8::5", ptr(true)},
		{"not-an-ip", "not-an-ip", nil},
		{"", "", nil},
	}
	for _, c := range cases {
		addr, remote := parseRemote(c.in)
		if addr != c.addr || !reflect.DeepEqual(remote, c.remote) {
			t.Errorf("parseRemote(%q) = %q %v, want %q %v", c.in, addr, remote, c.addr, c.remote)
		}
	}
}

func TestItemTypes(t *testing.T) {
	m := map[string]providers.ItemType{
		"Movie": providers.ItemMovie, "Episode": providers.ItemEpisode, "Audio": providers.ItemTrack,
		"AudioBook": providers.ItemAudiobook, "TvChannel": providers.ItemLiveTV, "Video": providers.ItemVideo,
		"MusicVideo": providers.ItemVideo, "Trailer": providers.ItemOther, "": providers.ItemOther,
	}
	for in, want := range m {
		if got := mapItemType(in); got != want {
			t.Errorf("mapItemType(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestIdentify(t *testing.T) {
	ctx := context.Background()

	t.Run("emby public info", func(t *testing.T) {
		f := newFake(t)
		f.raw["/emby/System/Info/Public"] = func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Emby-Token") != "" {
				t.Error("Identify sent credentials")
			}
			_, _ = w.Write(fixture(t, "system_info_public.synthesized.json"))
		}
		info, ok, err := Identify(ctx, f.srv.Client(), f.srv.URL)
		if err != nil || !ok {
			t.Fatalf("Identify = %v %v", ok, err)
		}
		want := providers.ServerInfo{ID: "0f1e2d3c4b5a69788796a5b4c3d2e1f0", Name: "Example Emby", Version: "4.10.3.0", Product: "Emby Server"}
		if info != want {
			t.Errorf("info = %+v", info)
		}
	})

	t.Run("jellyfin public info rejected", func(t *testing.T) {
		jf, err := os.ReadFile(filepath.Join("..", "jellyfin", "testdata", "system_info_public.json"))
		if err != nil {
			t.Fatal(err)
		}
		f := newFake(t)
		// Jellyfin answers at both paths (it ignores unknown prefixes in some setups).
		serve := func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(jf) }
		f.raw["/emby/System/Info/Public"] = serve
		f.raw["/System/Info/Public"] = serve
		_, ok, err := Identify(ctx, f.srv.Client(), f.srv.URL)
		if ok || err != nil {
			t.Fatalf("Identify(jellyfin) = %v %v, want false nil", ok, err)
		}
		// Even a Jellyfin that reported a four-part 4.x version is rejected
		// because ProductName is present.
		jf = []byte(`{"ServerName":"x","Version":"4.10.3.0","Id":"abc","ProductName":"Jellyfin Server"}`)
		if _, ok, _ := Identify(ctx, f.srv.Client(), f.srv.URL); ok {
			t.Error("ProductName present but matched as Emby")
		}
	})

	t.Run("unprefixed fallback after 404", func(t *testing.T) {
		f := newFake(t)
		f.raw["/emby/System/Info/Public"] = http.NotFound
		f.raw["/System/Info/Public"] = func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(fixture(t, "system_info_public.synthesized.json"))
		}
		if _, ok, err := Identify(ctx, f.srv.Client(), f.srv.URL); !ok || err != nil {
			t.Fatalf("Identify = %v %v, want match via /System/Info/Public", ok, err)
		}
	})

	t.Run("401 is not an error", func(t *testing.T) {
		f := newFake(t)
		f.raw["/emby/System/Info/Public"] = func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}
		if _, ok, err := Identify(ctx, f.srv.Client(), f.srv.URL); ok || err != nil {
			t.Fatalf("Identify = %v %v, want false nil", ok, err)
		}
	})

	t.Run("unreachable is an error", func(t *testing.T) {
		f := newFake(t)
		url := f.srv.URL
		f.srv.Close()
		if _, ok, err := Identify(ctx, http.DefaultClient, url); ok || providers.KindOf(err) != providers.ErrUnreachable {
			t.Fatalf("Identify = %v %v, want unreachable", ok, err)
		}
	})

	t.Run("three-part version rejected", func(t *testing.T) {
		f := newFake(t)
		f.raw["/emby/System/Info/Public"] = func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"ServerName":"x","Version":"10.11.0","Id":"abc"}`))
		}
		if _, ok, _ := Identify(ctx, f.srv.Client(), f.srv.URL); ok {
			t.Error("three-part version matched as Emby")
		}
	})
}

func TestSendMessageUsesQueryParams(t *testing.T) {
	f := newFake(t)
	f.handle("POST", "/Sessions/sess 1/Message", func(w http.ResponseWriter, r *http.Request) {})
	p := f.provider(t, testKey)
	if err := p.SendMessage(context.Background(), "sess 1", "Waywatch", "Please stop", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	r := f.lastReq("POST", "/Sessions/sess 1/Message")
	q := r.URL.Query()
	if q.Get("Header") != "Waywatch" || q.Get("Text") != "Please stop" || q.Get("TimeoutMs") != "5000" {
		t.Errorf("query = %v", q)
	}
	if b := f.bodies["POST /emby/Sessions/sess 1/Message"]; len(b) != 0 {
		t.Errorf("message sent a body: %s", b)
	}

	// No timeout: TimeoutMs omitted; empty header falls back to the client name.
	if err := p.SendMessage(context.Background(), "sess 1", "", "hi", 0); err != nil {
		t.Fatal(err)
	}
	q = f.lastReq("POST", "/Sessions/sess 1/Message").URL.Query()
	if q.Has("TimeoutMs") || q.Get("Header") != "Waywatch" {
		t.Errorf("query = %v", q)
	}
}

func TestStopPlayback(t *testing.T) {
	f := newFake(t)
	f.handle("POST", "/Sessions/abc/Playing/Stop", func(w http.ResponseWriter, r *http.Request) {})
	if err := f.provider(t, testKey).StopPlayback(context.Background(), "abc"); err != nil {
		t.Fatal(err)
	}
	var body map[string]string
	if err := json.Unmarshal(f.bodies["POST /emby/Sessions/abc/Playing/Stop"], &body); err != nil || body["Command"] != "Stop" {
		t.Errorf("body = %v (%v)", body, err)
	}
	if ct := f.lastReq("POST", "/Sessions/abc/Playing/Stop").Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	// Unknown session -> classified 404.
	if err := f.provider(t, testKey).StopPlayback(context.Background(), "nope"); providers.KindOf(err) != providers.ErrNotFound {
		t.Errorf("err = %v", err)
	}
}

func capsServer(t *testing.T, version string, admin bool, plugins string) *Provider {
	f := newFake(t)
	var si map[string]any
	_ = json.Unmarshal(fixture(t, "system_info.synthesized.json"), &si)
	si["Version"] = version
	b, _ := json.Marshal(si)
	f.json("GET", "/System/Info", b)
	if admin {
		f.json("GET", "/Users/Query", fixture(t, "users_query.synthesized.json"))
	} else {
		f.handle("GET", "/Users/Query", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) })
	}
	if plugins != "" {
		f.json("GET", "/Plugins", []byte(plugins))
	}
	return f.provider(t, testKey)
}

func TestCapabilities(t *testing.T) {
	ctx := context.Background()
	withPR := `[{"Name":"Playback Reporting","Id":"9e6eb40f-9a1a-4ca1-a299-62b4d252453e","Version":"2.1.0.0"}]`

	caps, err := capsServer(t, "4.10.3.0", true, withPR).DetectCapabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(caps) != len(providers.AllCapabilities) {
		t.Errorf("capabilities not normalized: %d", len(caps))
	}
	for _, c := range []providers.Capability{providers.CapSessions, providers.CapRealtimeEvents, providers.CapTranscodeDetails,
		providers.CapHWAccelInfo, providers.CapStopPlayback, providers.CapSendMessage, providers.CapUsers,
		providers.CapUserManagement, providers.CapDevices, providers.CapScheduledTasks, providers.CapActivityLog, providers.CapLibraries, providers.CapImages} {
		if caps[c].Support != providers.SupportNative {
			t.Errorf("%s = %s, want native", c, caps[c].Support)
		}
	}
	if caps[providers.CapTranscodeDetails].Note != "" || caps[providers.CapSessions].Note != "" {
		t.Errorf("unexpected version notes on 4.10: %+v", caps[providers.CapTranscodeDetails])
	}
	if !strings.Contains(caps[providers.CapRealtimeEvents].Note, "4.10.3") || !strings.Contains(caps[providers.CapRealtimeEvents].Note, "polling remains the fallback") {
		t.Errorf("realtime note = %q", caps[providers.CapRealtimeEvents].Note)
	}
	if !strings.Contains(caps[providers.CapHWAccelInfo].Note, "Premiere") {
		t.Errorf("hw note should mention Premiere: %q", caps[providers.CapHWAccelInfo].Note)
	}
	if caps[providers.CapClientBuffering].Support != providers.SupportUnavailable {
		t.Errorf("client_buffering = %s", caps[providers.CapClientBuffering].Support)
	}
	if caps[providers.CapHistoryImport].Support != providers.SupportPlugin {
		t.Errorf("history_import = %+v", caps[providers.CapHistoryImport])
	}

	// Old server, no admin rights, plugin absent (wrapped list shape).
	caps, err = capsServer(t, "4.7.5.0", false, `{"Items":[{"Name":"Trakt","Id":"x"}]}`).DetectCapabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n := caps[providers.CapTranscodeDetails].Note; !strings.Contains(n, "4.8.0.80") {
		t.Errorf("transcode note on 4.7 = %q", n)
	}
	if n := caps[providers.CapSessions].Note; !strings.Contains(n, "4.8.0.80") {
		t.Errorf("sessions note on 4.7 = %q", n)
	}
	for _, c := range []providers.Capability{providers.CapUsers, providers.CapUserManagement, providers.CapDevices, providers.CapScheduledTasks, providers.CapActivityLog} {
		if caps[c].Support != providers.SupportUnavailable {
			t.Errorf("%s without admin = %s", c, caps[c].Support)
		}
	}
	if caps[providers.CapHistoryImport].Support != providers.SupportPluginAbsent {
		t.Errorf("history_import = %+v", caps[providers.CapHistoryImport])
	}

	// Boundary: exactly 4.8.0.80 is not "old"; plugins endpoint missing -> unknown.
	caps, _ = capsServer(t, "4.8.0.80", true, "").DetectCapabilities(ctx)
	if caps[providers.CapTranscodeDetails].Note != "" {
		t.Errorf("4.8.0.80 gated: %q", caps[providers.CapTranscodeDetails].Note)
	}
	if caps[providers.CapHistoryImport].Support != providers.SupportUnknown {
		t.Errorf("history_import with failing /Plugins = %+v", caps[providers.CapHistoryImport])
	}
}

func TestUsersAndDisable(t *testing.T) {
	f := newFake(t)
	f.json("GET", "/Users/Query", fixture(t, "users_query.synthesized.json"))
	p := f.provider(t, testKey)
	users, err := p.Users(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 3 || !users[0].IsAdmin || users[1].IsAdmin || !users[2].IsDisabled || users[0].Name != "alice" {
		t.Errorf("users = %+v", users)
	}
	if !users[0].LastLogin.Equal(mustTime("2026-12-14T16:55:00Z")) {
		t.Errorf("LastLogin = %v", users[0].LastLogin)
	}

	f.json("GET", "/Users/bob", []byte(`{"Id":"bob","Name":"bob","Policy":{"IsAdministrator":false,"IsDisabled":false,"SimultaneousStreamLimit":2,"FutureField":{"a":[1,2]}}}`))
	f.handle("POST", "/Users/bob/Policy", func(w http.ResponseWriter, r *http.Request) {})
	if err := p.SetUserDisabled(context.Background(), "bob", true); err != nil {
		t.Fatal(err)
	}
	var posted map[string]any
	if err := json.Unmarshal(f.bodies["POST /emby/Users/bob/Policy"], &posted); err != nil {
		t.Fatal(err)
	}
	if posted["IsDisabled"] != true || posted["SimultaneousStreamLimit"] != float64(2) || posted["FutureField"] == nil {
		t.Errorf("posted policy = %v", posted)
	}

	f.json("GET", "/Users/alice", []byte(`{"Id":"alice","Policy":{"IsAdministrator":true,"IsDisabled":false}}`))
	err = p.SetUserDisabled(context.Background(), "alice", true)
	if providers.KindOf(err) != providers.ErrUnsupported {
		t.Errorf("disabling admin: err = %v", err)
	}
	if f.lastReq("POST", "/Users/alice/Policy") != nil {
		t.Error("policy posted for an administrator")
	}

	f.json("GET", "/Users/nopolicy", []byte(`{"Id":"nopolicy"}`))
	if err := p.SetUserDisabled(context.Background(), "nopolicy", true); err == nil || f.lastReq("POST", "/Users/nopolicy/Policy") != nil {
		t.Errorf("missing policy must not be posted: %v", err)
	}
}

func TestDevicesLibrariesRecentTasksImages(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	p := f.provider(t, testKey)

	f.json("GET", "/Devices", []byte(`{"Items":[
		{"Id":"1","ReportedDeviceId":"dev-a","Name":"TV","AppName":"Emby for Android TV","AppVersion":"2.0","LastUserId":"u1","LastUserName":"alice","DateLastActivity":"2026-12-14T10:00:00.0000000Z","AccessToken":"leak-me"},
		{"Id":"2","ReportedDeviceId":"`+testDevice+`","Name":"Waywatch"}],"TotalRecordCount":2}`))
	devs, err := p.Devices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []providers.Device{{ID: "dev-a", Name: "TV", Client: "Emby for Android TV", AppVersion: "2.0", LastUserID: "u1", LastUserName: "alice", LastActivity: mustTime("2026-12-14T10:00:00Z")}}
	if !reflect.DeepEqual(devs, want) {
		t.Errorf("devices = %+v", devs)
	}
	if b, _ := json.Marshal(devs); strings.Contains(string(b), "leak-me") {
		t.Error("device token exposed")
	}

	f.json("GET", "/Library/VirtualFolders/Query", []byte(`{"Items":[
		{"Name":"Movies","CollectionType":"movies","ItemId":"lib1","Id":"lib1"},
		{"Name":"Shows","CollectionType":"tvshows","ItemId":"lib2"}],"TotalRecordCount":2}`))
	f.handle("GET", "/Items", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case q.Get("ParentId") == "lib1":
			_, _ = w.Write([]byte(`{"Items":[],"TotalRecordCount":42}`))
		case q.Get("ParentId") == "lib2":
			w.WriteHeader(http.StatusBadRequest)
		case q.Get("SortBy") == "DateCreated":
			if q.Get("Limit") != "5" || q.Get("SortOrder") != "Descending" {
				t.Errorf("recently added query = %v", q)
			}
			_, _ = w.Write([]byte(`{"Items":[{"Id":"e1","Name":"Ep","Type":"Episode","SeriesId":"s1","SeriesName":"Show","SeriesPrimaryImageTag":"t","IndexNumber":3,"ParentIndexNumber":1,"DateCreated":"2026-12-01T00:00:00.0000000Z"}],"TotalRecordCount":1}`))
		}
	})
	libs, err := p.Libraries(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(libs) != 2 || libs[0].Kind != "movies" || libs[0].ItemCount == nil || *libs[0].ItemCount != 42 ||
		libs[1].Kind != "tvshows" || libs[1].ItemCount != nil {
		t.Errorf("libraries = %+v", libs)
	}

	items, err := p.RecentlyAdded(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ImageItemID != "s1" || items[0].SeriesTitle != "Show" || *items[0].EpisodeNumber != 3 ||
		!items[0].AddedAt.Equal(mustTime("2026-12-01T00:00:00Z")) {
		t.Errorf("recent = %+v", items)
	}

	f.json("GET", "/ScheduledTasks", []byte(`[
		{"Id":"t1","Name":"Scan","Category":"Library","State":"Running","CurrentProgressPercentage":12.5,
		 "LastExecutionResult":{"StartTimeUtc":"2026-12-13T01:00:00.0000000Z","EndTimeUtc":"2026-12-13T01:05:00.0000000Z","Status":"Failed","ErrorMessage":"disk full"},
		 "Triggers":[{"Type":"DailyTrigger","TimeOfDayTicks":108000000000},{"Type":"StartupTrigger"}]},
		{"Id":"t2","Name":"Idle","State":"Idle","CurrentProgressPercentage":50}]`))
	tasks, err := p.ScheduledTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 2 || tasks[0].State != "running" || tasks[0].Progress == nil || *tasks[0].Progress != 12.5 ||
		tasks[0].LastStatus != "failed" || tasks[0].LastError != "disk full" || tasks[0].Schedule != "Every day at 03:00, at startup" || tasks[1].Progress != nil || tasks[1].State != "idle" {
		t.Errorf("tasks = %+v", tasks)
	}
	if q := f.lastReq("GET", "/ScheduledTasks").URL.Query(); q.Get("IsHidden") != "false" {
		t.Errorf("tasks query = %v", q)
	}

	f.handle("GET", "/Items/s1/Images/Primary", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("JPEG"))
	})
	f.handle("GET", "/Items/s1/Images/Backdrop/0", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
	})
	rc, ct, err := p.Image(ctx, "s1", "primary", 300)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if ct != "image/jpeg" || string(b) != "JPEG" {
		t.Errorf("image = %q %q", ct, b)
	}
	if q := f.lastReq("GET", "/Items/s1/Images/Primary").URL.Query(); q.Get("maxWidth") != "300" {
		t.Errorf("image query = %v", q)
	}
	if _, _, err := p.Image(ctx, "s1", "backdrop", 0); providers.KindOf(err) != providers.ErrProtocol {
		t.Errorf("non-image response: err = %v", err)
	}
	f.handle("GET", "/Items/s1/Images/Logo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
	})
	if rc, ct, err := p.Image(ctx, "s1", "logo", 0); err != nil || ct != "image/png" {
		t.Errorf("logo = %q, %v", ct, err)
	} else {
		rc.Close()
	}
	if _, _, err := p.Image(ctx, "s1", "disc", 0); providers.KindOf(err) != providers.ErrUnsupported {
		t.Errorf("unknown kind: err = %v", err)
	}
}

func TestVersionParsing(t *testing.T) {
	v, ok := parseVersion("4.8.0.79")
	if !ok || !v.less(minRecommended) {
		t.Errorf("4.8.0.79 should be below minimum")
	}
	v, _ = parseVersion("4.10.3.0")
	if v.less(minRecommended) {
		t.Errorf("4.10.3.0 should not be below minimum")
	}
	if _, ok := parseVersion("4.x"); ok {
		t.Error("parsed garbage")
	}
}

func TestEmbyTimeTolerance(t *testing.T) {
	var v struct {
		A, B, C, D embyTime
	}
	err := json.Unmarshal([]byte(`{"A":"2026-12-14T18:30:12.1234567Z","B":null,"C":"garbage","D":"0001-01-01T00:00:00.0000000Z"}`), &v)
	if err != nil {
		t.Fatal(err)
	}
	if v.A.IsZero() || !v.B.IsZero() || !v.C.IsZero() || !v.D.IsZero() {
		t.Errorf("times = %+v", v)
	}
}

func TestRedactNeverLeaksKey(t *testing.T) {
	p := &Provider{cfg: providers.Config{Credential: providers.Credential{APIKey: testKey}}}
	err := p.redact(&providers.Error{Kind: providers.ErrUnreachable, Op: wsOp, Err: errors.New("dial ws://h/embywebsocket?api_key=" + testKey)})
	if strings.Contains(err.Error(), testKey) || providers.KindOf(err) != providers.ErrUnreachable {
		t.Errorf("redact = %v", err)
	}
}

func TestUserEmailsFromConnect(t *testing.T) {
	f := newFake(t)
	f.json("GET", "/Users/Query", []byte(`{"Items":[{"Id":"a","Name":"al","ConnectUserName":"al@example.test"},{"Id":"b","Name":"bo","ConnectUserName":"bo_connect"},{"Id":"c","Name":"cy"}],"TotalRecordCount":3}`))
	got, err := f.provider(t, testKey).UserEmails(context.Background())
	if err != nil || len(got) != 1 || got["a"] != "al@example.test" {
		t.Fatalf("emails = %v %v", got, err)
	}
}

func TestActivityLog(t *testing.T) {
	f := newFake(t)
	f.json("GET", "/System/ActivityLog/Entries", []byte(`{"TotalRecordCount":3,"Items":[
		{"Id":9,"Name":"Failed login attempt from bob","ShortOverview":"203.0.113.7","Type":"user.authenticationfailed","Date":"2026-12-14T21:02:40.0000000Z","UserId":"u1","Severity":"Error"},
		{"Id":8,"Name":"Library scan finished","Overview":"12 items","Type":"library.scan","Date":"2026-12-14T21:00:00.0000000Z","Severity":"Info"}]}`))
	p := f.provider(t, testKey)
	page, err := p.ActivityLog(context.Background(), "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Entries) != 2 || page.Next != "2" || page.Entries[0].Severity != "error" || page.Entries[0].Detail != "203.0.113.7" ||
		page.Entries[0].UserID != "u1" || page.Entries[1].Detail != "12 items" || page.Entries[1].Severity != "info" {
		t.Errorf("page = %+v", page)
	}
	if _, err := p.ActivityLog(context.Background(), "2", 2); err != nil {
		t.Fatal(err)
	}
	if q := f.lastReq("GET", "/System/ActivityLog/Entries").URL.Query(); q.Get("StartIndex") != "2" || q.Get("Limit") != "2" {
		t.Errorf("query = %v", q)
	}
	if _, err := p.ActivityLog(context.Background(), "x", 2); err == nil {
		t.Error("a bad cursor was accepted")
	}
}
