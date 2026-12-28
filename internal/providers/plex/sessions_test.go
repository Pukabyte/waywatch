package plex

import (
	"context"
	"net/http"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func sessionByID(t *testing.T, ss []providers.Session, id string) providers.Session {
	t.Helper()
	for _, s := range ss {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("session %q not found in %d sessions", id, len(ss))
	return providers.Session{}
}

func TestSessionsDirectPlayMovie(t *testing.T) {
	_, srv := newFakePlex(t)
	ss, err := newTestProvider(t, srv, testToken).Sessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 5 {
		t.Fatalf("got %d sessions", len(ss))
	}
	s := sessionByID(t, ss, "sess-direct-1")
	if s.UserID != "1" || s.UserName != "owner" || s.DeviceID != "client-livingroom" || s.DeviceName != "Living Room" ||
		s.Client != "Plex HTPC for Mac" || s.ClientVersion != "1.58.0.106-d213ced1" || s.RemoteAddress != "192.168.1.40" {
		t.Errorf("identity fields = %+v", s)
	}
	if s.IsRemote == nil || *s.IsRemote {
		t.Error("lan session reported remote")
	}
	if s.State != providers.StatePlaying || s.PositionMS != 120000 || s.Method != providers.MethodDirectPlay {
		t.Errorf("state=%s pos=%d method=%s", s.State, s.PositionMS, s.Method)
	}
	if s.Item.ID != "3001" || s.Item.Type != providers.ItemMovie || s.Item.Title != "Quiet Orbit" || s.Item.Year == nil || *s.Item.Year != 2024 ||
		s.Item.DurationMS != 6000000 || s.Item.LibraryID != "1" || s.Item.ImageItemID != "3001" {
		t.Errorf("item = %+v", s.Item)
	}
	want := providers.StreamInfo{Container: "mkv", VideoCodec: "h264", AudioCodec: "aac", Width: 1920, Height: 1080, Bitrate: 9_000_000, Framerate: 24, HDR: "SDR", AudioChannels: 2}
	if s.Source != want {
		t.Errorf("source = %+v", s.Source)
	}
	if s.Output == nil || *s.Output != want || s.Transcode != nil || s.SubtitleBurnIn != nil {
		t.Errorf("direct play has output %+v transcode %+v burn %v", s.Output, s.Transcode, s.SubtitleBurnIn)
	}

	// Source and output have the same observed data for direct play, but must
	// remain independently mutable by callers.
	s.Output.VideoCodec = "changed"
	if s.Source.VideoCodec != "h264" {
		t.Errorf("mutating output changed source: %+v", s.Source)
	}
	if s.Release != "1080p.WEB-DL.H.264-GRP" {
		t.Errorf("release = %q", s.Release)
	}
}

func TestSessionsDirectPlaySparseOutput(t *testing.T) {
	_, srv := newFakePlex(t)
	ss, err := newTestProvider(t, srv, testToken).Sessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s := sessionByID(t, ss, "sess-direct-sparse-5")
	want := providers.StreamInfo{Container: "mp4"}
	if s.Method != providers.MethodDirectPlay || s.Source != want {
		t.Errorf("method=%s source=%+v", s.Method, s.Source)
	}
	if s.Output == nil || *s.Output != want {
		t.Errorf("output = %+v, want %+v", s.Output, want)
	}
}

func TestSessionsTranscodeEpisode(t *testing.T) {
	f, srv := newFakePlex(t)
	p := newTestProvider(t, srv, testToken)
	ss, err := p.Sessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s := sessionByID(t, ss, "sess-transcode-2")
	if s.Method != providers.MethodTranscode {
		t.Fatalf("method = %s", s.Method)
	}
	if s.State != providers.StatePlaying {
		t.Errorf("buffering state = %s, want playing", s.State)
	}
	if s.IsRemote == nil || !*s.IsRemote || s.RemoteAddress != "198.51.100.20" {
		t.Errorf("remote = %v %q", s.IsRemote, s.RemoteAddress)
	}
	if s.UserID != "8008135" || s.PositionMS != 600000 {
		t.Errorf("user %q pos %d", s.UserID, s.PositionMS)
	}
	it := s.Item
	if it.Type != providers.ItemEpisode || it.SeriesTitle != "Harbour Lights" || it.SeasonNumber == nil || *it.SeasonNumber != 2 ||
		it.EpisodeNumber == nil || *it.EpisodeNumber != 3 || it.ImageItemID != "3980" || it.LibraryID != "2" {
		t.Errorf("item = %+v", it)
	}
	// Source from /library/metadata (matching Media id 221632, not the 1080p version).
	wantSrc := providers.StreamInfo{Container: "mkv", VideoCodec: "hevc", AudioCodec: "eac3", Width: 3840, Height: 2160, Bitrate: 18_500_000, Framerate: 23.976, HDR: "HDR10", AudioChannels: 6, SubtitleCodec: "pgs"}
	if s.Source != wantSrc {
		t.Errorf("source = %+v", s.Source)
	}
	wantOut := providers.StreamInfo{Container: "mpegts", VideoCodec: "h264", AudioCodec: "aac", Width: 1280, Height: 720, Bitrate: 4_000_000, Framerate: 23.976, AudioChannels: 2, SubtitleCodec: "pgs"}
	if s.Output == nil || *s.Output != wantOut {
		t.Errorf("output = %+v", s.Output)
	}
	tc := s.Transcode
	if tc == nil || tc.VideoDecision != "transcode" || tc.AudioDecision != "transcode" || tc.HWAccel != "qsv" ||
		tc.Speed == nil || *tc.Speed != 2.4 || tc.Progress == nil || *tc.Progress != 12.5 || len(tc.Reasons) != 0 {
		t.Errorf("transcode = %+v", tc)
	}
	if s.SubtitleBurnIn == nil || !*s.SubtitleBurnIn {
		t.Error("burned subtitles not reported")
	}
	// The source lookup is cached across polls.
	if _, err := p.Sessions(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := f.count("/library/metadata/4001"); n != 1 {
		t.Errorf("metadata fetched %d times, want 1", n)
	}
	if s.Release != "WEBDL-2160p][EAC3 Atmos 5.1]" {
		t.Errorf("release = %q", s.Release)
	}
}

func TestSessionsMusicAndDirectStream(t *testing.T) {
	_, srv := newFakePlex(t)
	ss, err := newTestProvider(t, srv, testToken).Sessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	m := sessionByID(t, ss, "sess-music-3")
	if m.Item.Type != providers.ItemTrack || m.Item.SeriesTitle != "The Gulls" || m.Item.ImageItemID != "7000" || m.Item.LibraryID != "3" {
		t.Errorf("track item = %+v", m.Item)
	}
	if m.State != providers.StatePaused || m.Method != providers.MethodDirectPlay || m.UserID != "8008135" {
		t.Errorf("track session = %+v", m)
	}
	if m.Source.AudioCodec != "flac" || m.Source.Bitrate != 1_000_000 || m.Source.VideoCodec != "" {
		t.Errorf("track source = %+v", m.Source)
	}
	if m.IsRemote == nil || *m.IsRemote {
		t.Error("lan music session reported remote")
	}

	d := sessionByID(t, ss, "sess-copy-4")
	if d.Method != providers.MethodDirectStream {
		t.Fatalf("copy method = %s", d.Method)
	}
	if d.IsRemote != nil {
		t.Errorf("no location and no local flag must leave IsRemote unknown, got %v", *d.IsRemote)
	}
	if d.Transcode == nil || d.Transcode.VideoDecision != "copy" || d.Transcode.Speed == nil || *d.Transcode.Speed != 18.5 || d.Transcode.HWAccel != "" {
		t.Errorf("transcode = %+v", d.Transcode)
	}
	// No metadata route for 3002: the source falls back to the transcoder's source codecs.
	if d.Source.VideoCodec != "h264" || d.Source.AudioCodec != "aac" || d.Source.Width != 0 {
		t.Errorf("source = %+v", d.Source)
	}
}

func TestSessionsForbidden(t *testing.T) {
	f, srv := newFakePlex(t)
	f.forbidden["/status/sessions"] = true
	_, err := newTestProvider(t, srv, testToken).Sessions(context.Background())
	if providers.KindOf(err) != providers.ErrUnauthorized || statusOf(err) != http.StatusForbidden {
		t.Fatalf("err = %v", err)
	}
}

func TestPlayMethod(t *testing.T) {
	str := func(typ int64, dec string) streamDTO { return streamDTO{StreamType: flexInt(typ), Decision: dec} }
	cases := []struct {
		name string
		part *partDTO
		tc   *transcodeDTO
		want providers.PlayMethod
	}{
		{"directplay", &partDTO{Decision: "directplay"}, nil, providers.MethodDirectPlay},
		{"video transcode", &partDTO{Decision: "transcode", Stream: []streamDTO{str(1, "transcode"), str(2, "copy")}}, nil, providers.MethodTranscode},
		{"audio only transcode", &partDTO{Decision: "transcode", Stream: []streamDTO{str(1, "copy"), str(2, "transcode")}}, nil, providers.MethodTranscode},
		{"all copy", &partDTO{Decision: "transcode", Stream: []streamDTO{str(1, "copy"), str(2, "copy")}}, nil, providers.MethodDirectStream},
		{"transcode session fallback", &partDTO{Decision: "transcode"}, &transcodeDTO{VideoDecision: "copy", AudioDecision: "transcode"}, providers.MethodTranscode},
		{"no stream decisions", &partDTO{Decision: "transcode"}, nil, providers.MethodUnknown},
		{"no part", nil, nil, providers.MethodUnknown},
		{"none", &partDTO{Decision: "none"}, nil, providers.MethodUnknown},
	}
	for _, c := range cases {
		if got := playMethod(c.part, c.tc); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestDynamicRangeAndTypes(t *testing.T) {
	for trc, want := range map[string]string{"smpte2084": "HDR10", "arib-std-b67": "HLG", "bt709": "SDR", "": "", "weird": ""} {
		if got := dynamicRange(trc); got != want {
			t.Errorf("dynamicRange(%q) = %q", trc, got)
		}
	}
	for _, c := range []struct {
		typ, sub string
		live     bool
		want     providers.ItemType
	}{
		{"movie", "", false, providers.ItemMovie},
		{"movie", "clip", false, providers.ItemVideo},
		{"episode", "", false, providers.ItemEpisode},
		{"episode", "", true, providers.ItemLiveTV},
		{"track", "", false, providers.ItemTrack},
		{"track", "podcast", false, providers.ItemOther},
		{"clip", "", false, providers.ItemVideo},
		{"photo", "", false, providers.ItemOther},
	} {
		if got := itemType(c.typ, c.sub, c.live); got != c.want {
			t.Errorf("itemType(%q,%q,%v) = %s", c.typ, c.sub, c.live, got)
		}
	}
	for st, want := range map[string]providers.PlayState{"playing": providers.StatePlaying, "buffering": providers.StatePlaying, "paused": providers.StatePaused, "stopped": providers.StateUnknown} {
		if got := mapState(st); got != want {
			t.Errorf("mapState(%q) = %s", st, got)
		}
	}
}

func TestSourceCacheBounded(t *testing.T) {
	_, srv := newFakePlex(t)
	p := newTestProvider(t, srv, testToken)
	p.srcMu.Lock()
	for i := range maxSourceCache {
		p.srcCache[itoa(i)] = sourceEntry{at: p.now()}
	}
	p.srcMu.Unlock()
	if m, _ := p.sourceMedia(context.Background(), "4001", sourceTTL); len(m) != 2 {
		t.Fatalf("media = %d", len(m))
	}
	if len(p.srcCache) > maxSourceCache {
		t.Fatalf("cache grew to %d", len(p.srcCache))
	}
}
