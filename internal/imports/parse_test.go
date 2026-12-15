package imports

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

type parsed struct {
	plays  []providers.HistoricalPlay
	errs   []RowError
	notes  []string
	result error
}

func parseWith(t testing.TB, k Kind, data []byte, opt Options, loc *time.Location) parsed {
	t.Helper()
	fn, err := parserFor(k)
	if err != nil {
		t.Fatal(err)
	}
	var p parsed
	s := sink{
		emit:   func(h providers.HistoricalPlay) error { p.plays = append(p.plays, h); return nil },
		rowErr: func(row, msg string) { p.errs = append(p.errs, RowError{Row: row, Message: msg}) },
		note:   func(n string) { p.notes = append(p.notes, n) },
	}
	p.result = fn(context.Background(), bytes.NewReader(data), opt, loc, s)
	return p
}

func readFile(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func byKey(t *testing.T, plays []providers.HistoricalPlay, key string) providers.HistoricalPlay {
	t.Helper()
	for _, h := range plays {
		if h.Key == key {
			return h
		}
	}
	t.Fatalf("no play with key %q", key)
	return providers.HistoricalPlay{}
}

func TestJellystatJSONL(t *testing.T) {
	p := parseWith(t, KindJellystat, readFile(t, "jellystat_backup.synthesized.jsonl"), Options{}, nil)
	if p.result != nil {
		t.Fatal(p.result)
	}
	// 5 activity rows (one repeated) and one non-JSON line; the bad date and
	// the garbage line are row errors, the repeat is left to the stager.
	if len(p.plays) != 4 || len(p.errs) != 2 {
		t.Fatalf("plays=%d errs=%v", len(p.plays), p.errs)
	}
	if !strings.Contains(strings.Join(p.notes, " "), "jf_libraries, jf_users") {
		t.Errorf("notes %v", p.notes)
	}

	ep := byKey(t, p.plays, "jellystat:0b7c1e9e-2f6a-4c55-9d3e-1a2b3c4d5e6f")
	stop := time.Date(2026, 1, 2, 21, 0, 12, 0, time.UTC)
	if !ep.StoppedAt.Equal(stop) || !ep.StartedAt.Equal(stop.Add(-2412*time.Second)) || !ep.StartApprox {
		t.Errorf("times %v %v approx=%v", ep.StartedAt, ep.StoppedAt, ep.StartApprox)
	}
	if ep.WatchedMS != 2_412_000 || ep.Method != providers.MethodDirectPlay {
		t.Errorf("watched %d method %s", ep.WatchedMS, ep.Method)
	}
	if ep.Item.ID != "e0000000000000000000000000000001" || ep.Item.Type != providers.ItemEpisode || ep.Item.SeriesTitle != "Example Show" {
		t.Errorf("item %+v", ep.Item)
	}
	if ep.Item.DurationMS != 3_000_000 || ep.Item.EpisodeNumber == nil || *ep.Item.EpisodeNumber != 1 || *ep.Item.SeasonNumber != 1 {
		t.Errorf("enrichment %+v", ep.Item)
	}
	if ep.EndPositionMS == nil || *ep.EndPositionMS != 2_850_000 {
		t.Errorf("end position %v", ep.EndPositionMS)
	}
	if ep.SourceMedia == nil || ep.SourceMedia.VideoCodec != "hevc" || ep.SourceMedia.HDR != "HDR10" || ep.SourceMedia.Container != "mkv" {
		t.Errorf("source %+v", ep.SourceMedia)
	}
	if ep.Transcode != nil || ep.Output != nil {
		t.Errorf("direct play must not report transcode data: %+v %+v", ep.Transcode, ep.Output)
	}
	if ep.PausedMS != nil || ep.Completed != nil {
		t.Error("Jellystat records neither pauses nor completion")
	}

	tr := byKey(t, p.plays, "jellystat:1a2b3c4d-0000-4000-8000-000000000002")
	if tr.Method != providers.MethodTranscode || tr.Transcode == nil || tr.Transcode.VideoDecision != "transcode" || tr.Transcode.HWAccel != "vaapi" || len(tr.Transcode.Reasons) != 2 {
		t.Errorf("transcode %+v", tr.Transcode)
	}
	if tr.Output == nil || tr.Output.VideoCodec != "h264" || tr.Output.Height != 1080 || tr.Output.Bitrate != 8_000_000 {
		t.Errorf("output %+v", tr.Output)
	}
	if tr.Item.Type != providers.ItemMovie || tr.Item.DurationMS != 7_200_000 || tr.Item.Year == nil || *tr.Item.Year != 2024 {
		t.Errorf("movie %+v", tr.Item)
	}

	imp := byKey(t, p.plays, "jellystat:1201")
	if !imp.StartedAt.Equal(time.Date(2025, 11, 20, 18, 0, 20, 0, time.UTC)) || !imp.StoppedAt.IsZero() {
		t.Errorf("imported row times %v %v", imp.StartedAt, imp.StoppedAt)
	}
	if imp.Extra["jellystat_imported"] != "playback_reporting" || imp.RemoteAddress != "" {
		t.Errorf("imported row %+v", imp)
	}
}

func TestJellystatLegacy(t *testing.T) {
	p := parseWith(t, KindJellystat, readFile(t, "jellystat_backup_legacy.synthesized.json"), Options{}, nil)
	if p.result != nil {
		t.Fatal(p.result)
	}
	if len(p.plays) != 1 || len(p.errs) != 0 {
		t.Fatalf("plays=%d errs=%v", len(p.plays), p.errs)
	}
	h := p.plays[0]
	if h.Key != "jellystat:legacy-1" || h.Method != providers.MethodDirectStream || h.Item.Type != providers.ItemMovie || h.Item.DurationMS != 7_200_000 {
		t.Errorf("%+v", h)
	}
}

func TestJellystatRejectsOtherJSON(t *testing.T) {
	for _, in := range []string{``, `hello`, `{"format":"waywatch.history.v1"}`, `[]`, `[{"a":1}]x`} {
		p := parseWith(t, KindJellystat, []byte(in), Options{}, nil)
		if p.result == nil && len(p.plays) > 0 {
			t.Errorf("%q produced plays", in)
		}
		if p.result == nil && in != `[{"a":1}]x` {
			t.Errorf("%q: expected an error", in)
		}
	}
}

func TestPlaybackReportingTSV(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	p := parseWith(t, KindPlaybackReporting, readFile(t, "playback_reporting_backup.synthesized.tsv"), Options{TimeZone: "Europe/Berlin"}, loc)
	if p.result != nil {
		t.Fatal(p.result)
	}
	if len(p.plays) != 4 || len(p.errs) != 2 {
		t.Fatalf("plays=%d errs=%v", len(p.plays), p.errs)
	}
	if !strings.Contains(strings.Join(p.notes, " "), "mixes Jellyfin (3) and Emby (1)") {
		t.Errorf("notes %v", p.notes)
	}
	ep := p.plays[0]
	// 20:15 in Berlin (UTC+1 in January) is 19:15 UTC.
	if want := time.Date(2026, 1, 2, 19, 15, 42, 123456700, time.UTC); !ep.StartedAt.Equal(want) {
		t.Errorf("start %v want %v", ep.StartedAt, want)
	}
	if ep.Item.Type != providers.ItemEpisode || ep.Item.SeriesTitle != "Example Show" || ep.Item.Title != "Pilot" || ep.Method != providers.MethodTranscode {
		t.Errorf("episode %+v %s", ep.Item, ep.Method)
	}
	if ep.UserName != "" || ep.Source != "jellyfin-playback-reporting" || !ep.StoppedAt.IsZero() {
		t.Errorf("jellyfin row %+v", ep)
	}
	if p.plays[1].Key != p.plays[2].Key {
		t.Error("repeated rows must share a key so the stager can drop them")
	}
	emby := p.plays[3]
	if emby.Source != "emby-playback-reporting" || emby.RemoteAddress != "198.51.100.42" || emby.PausedMS == nil || *emby.PausedMS != 420_000 {
		t.Errorf("emby row %+v", emby)
	}
	if emby.WatchedMS != (6120-420)*1000 || emby.StoppedAt.Sub(emby.StartedAt) != 6120*time.Second || !emby.StopDerived {
		t.Errorf("emby durations watched=%d", emby.WatchedMS)
	}
	if emby.Transcode == nil || len(emby.Transcode.Reasons) != 2 {
		t.Errorf("emby transcode %+v", emby.Transcode)
	}
}

func genericOptions() *CSVOptions {
	return &CSVOptions{Delimiter: ";", TimeFormat: "local", DurationUnit: "min", Columns: map[string]string{
		"started_at": "When", "user_name": "Who", "title": "What", "series_title": "Show", "season": "S", "episode": "E",
		"watched": "Watched (min)", "item_type": "Kind", "play_method": "How", "source_id": "RowId",
	}}
}

func TestGenericCSV(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	p := parseWith(t, KindGenericCSV, readFile(t, "generic.synthesized.csv"), Options{TimeZone: "America/New_York", CSV: genericOptions()}, loc)
	if p.result != nil {
		t.Fatal(p.result)
	}
	if len(p.plays) != 3 || len(p.errs) != 1 || p.errs[0].Row != "line 4" {
		t.Fatalf("plays=%d errs=%v", len(p.plays), p.errs)
	}
	ep := p.plays[0]
	if ep.Key != "csv:id:r1" || !ep.StartedAt.Equal(time.Date(2026, 2, 2, 1, 0, 0, 0, time.UTC)) || ep.WatchedMS != 42*60_000 {
		t.Errorf("row 1 %+v", ep)
	}
	if ep.Item.Type != providers.ItemEpisode || *ep.Item.SeasonNumber != 1 || ep.Method != providers.MethodDirectPlay {
		t.Errorf("row 1 item %+v %s", ep.Item, ep.Method)
	}
	if ep.SourceMedia != nil || ep.Transcode != nil || !ep.StoppedAt.IsZero() || ep.PausedMS != nil {
		t.Error("columns that are not mapped must stay unknown")
	}
	if mv := p.plays[1]; mv.WatchedMS != 7_110_000 || mv.Item.Type != providers.ItemMovie || mv.Method != providers.MethodTranscode {
		t.Errorf("row 2 %+v", mv)
	}
	if last := p.plays[2]; last.Item.Title != "Title; with separator" || last.WatchedMS != 3_723_000 || last.Item.Type != providers.ItemOther {
		t.Errorf("row 4 %+v", last)
	}
}

func TestGenericCSVOptions(t *testing.T) {
	bad := []*CSVOptions{
		nil,
		{Delimiter: "x", TimeFormat: "local", DurationUnit: "s", Columns: map[string]string{"started_at": "a", "title": "b"}},
		{Delimiter: ",", TimeFormat: "excel", DurationUnit: "s", Columns: map[string]string{"started_at": "a", "title": "b"}},
		{Delimiter: ",", TimeFormat: "local", DurationUnit: "h", Columns: map[string]string{"started_at": "a", "title": "b"}},
		{Delimiter: ",", TimeFormat: "local", DurationUnit: "s", Columns: map[string]string{"title": "b"}},
		{Delimiter: ",", TimeFormat: "local", DurationUnit: "s", Columns: map[string]string{"started_at": "a"}},
		{Delimiter: ",", TimeFormat: "local", DurationUnit: "s", Columns: map[string]string{"started_at": "a", "title": "b", "password": "c"}},
	}
	for i, o := range bad {
		if o.Validate() == nil {
			t.Errorf("case %d accepted", i)
		}
	}
	p := parseWith(t, KindGenericCSV, []byte("a,b\n1,2\n"), Options{CSV: &CSVOptions{Delimiter: ",", TimeFormat: "unix_s", DurationUnit: "s",
		Columns: map[string]string{"started_at": "a", "title": "missing"}}}, nil)
	if p.result == nil || !strings.Contains(p.result.Error(), "missing") {
		t.Errorf("unknown header: %v", p.result)
	}
}

func TestParseCSVTimeAndDuration(t *testing.T) {
	if ts, err := parseCSVTime("1767225600", "unix_s", nil); err != nil || !ts.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("unix_s %v %v", ts, err)
	}
	if ts, err := parseCSVTime("2026-01-01T10:00:00+02:00", "rfc3339", nil); err != nil || ts.UTC().Hour() != 8 {
		t.Errorf("rfc3339 %v %v", ts, err)
	}
	if _, err := parseCSVTime("2026-01-01 10:00", "rfc3339", nil); err == nil {
		t.Error("rfc3339 needs an offset")
	}
	for _, in := range []string{"NaN", "Inf", "1e300"} {
		if _, err := parseCSVTime(in, "unix_ms", nil); err == nil {
			t.Errorf("%s accepted", in)
		}
	}
	cases := map[string]int64{"90": 90_000, "1:30": 90_000, "1:00:00": 3_600_000, "0.5": 500}
	for in, want := range cases {
		if got, err := parseCSVDuration(in, "s"); err != nil || got != want {
			t.Errorf("%s = %d %v, want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"-1", "1:2:3:4", "x", "1e20"} {
		if _, err := parseCSVDuration(in, "s"); err == nil {
			t.Errorf("%s accepted", in)
		}
	}
}

func TestSniffCSV(t *testing.T) {
	sn, err := sniffCSV(bytes.NewReader(readFile(t, "generic.synthesized.csv")), "")
	if err != nil {
		t.Fatal(err)
	}
	if sn.Delimiter != ";" || len(sn.Columns) != 10 || sn.Columns[6] != "Watched (min)" || len(sn.Sample) != 4 {
		t.Errorf("%+v", sn)
	}
	if _, err := sniffCSV(strings.NewReader(""), ""); err == nil {
		t.Error("empty file accepted")
	}
}

const waywatchJSONSample = `{"format":"waywatch.history.v1","exported_at":1767225600000,"items":[
{"id":7,"server_name":"Home","provider":"jellyfin","user_name":"alice","item_id":"abc","item_type":"episode","title":"Pilot",
 "series_title":"Example Show","season_number":1,"episode_number":1,"year":null,"client":"Jellyfin Web","device_name":"Firefox",
 "ip_address":"192.0.2.10","started_at":1767225600000,"stopped_at":1767228000000,"media_duration_ms":3000000,"watched_ms":2400000,
 "paused_ms":60000,"completion_pct":80.5,"play_method":"transcode","video_decision":"transcode","audio_decision":"copy",
 "transcode_reasons":["VideoCodecNotSupported"],"source_resolution":"4K","stream_resolution":"1080p","source_video_codec":"hevc",
 "stream_video_codec":"h264","state":"ended","outcome":"abandoned","end_reason":"stopped","source":"live","extra_field":{"ignored":[1,2]}},
{"id":8,"server_name":"Home","provider":"jellyfin","user_name":"bob","title":"Now","item_type":"movie","started_at":1767225600000,
 "watched_ms":1000,"paused_ms":0,"play_method":"direct_play","state":"playing"},
{"id":9,"server_name":"Home","provider":"jellyfin","user_name":"bob","title":"Odd","item_type":"movie","started_at":1767225600000,
 "watched_ms":1000,"paused_ms":0,"play_method":"teleport","state":"ended"}
]}`

func TestWaywatchJSON(t *testing.T) {
	p := parseWith(t, KindWaywatchJSON, []byte(waywatchJSONSample), Options{}, nil)
	if p.result != nil {
		t.Fatal(p.result)
	}
	if len(p.plays) != 1 || len(p.errs) != 2 {
		t.Fatalf("plays=%d errs=%v", len(p.plays), p.errs)
	}
	h := p.plays[0]
	if h.Key != "waywatch:jellyfin:Home:7" || h.ServerKey != "jellyfin:Home" || h.UserName != "alice" || h.RemoteAddress != "192.0.2.10" {
		t.Errorf("%+v", h)
	}
	if h.WatchedMS != 2_400_000 || *h.PausedMS != 60_000 || h.Outcome != "abandoned" || *h.CompletionPct != 80.5 {
		t.Errorf("numbers %+v", h)
	}
	if h.Transcode == nil || h.Transcode.AudioDecision != "copy" || h.Output.VideoCodec != "h264" || h.Extra["source_resolution"] != "4K" {
		t.Errorf("media %+v %+v %v", h.Transcode, h.Output, h.Extra)
	}
	if h.StartApprox || h.WatchedApprox {
		t.Error("Waywatch exports are exact")
	}

	for _, in := range []string{`{"items":[]}`, `{"format":"other","items":[]}`, `[]`, `{"items":[],"format":"waywatch.history.v1"}`} {
		if p := parseWith(t, KindWaywatchJSON, []byte(in), Options{}, nil); p.result == nil {
			t.Errorf("%s accepted", in)
		}
	}
}

func TestWaywatchCSV(t *testing.T) {
	csv := "id,server,provider,user,type,title,series,season,episode,year,client,device,ip_address,started_at_utc,stopped_at_utc,media_duration_s," +
		"watched_s,paused_s,completion_pct,play_method,video_decision,audio_decision,transcode_reasons,source_resolution,stream_resolution," +
		"source_video_codec,stream_video_codec,estimated_bytes,outcome,end_reason,source\n" +
		"12,Home,emby,'=alice,movie,'+Formula,,,,2024,Emby Web,Chrome,,2026-01-01T10:00:00Z,2026-01-01T12:00:00Z,7200,6900,60,95.8,direct_play,,,,,,,,,completed,stopped,live\n" +
		"x,Home,emby,bob,movie,Bad,,,,,,,,2026-01-01T10:00:00Z,,,10,0,,direct_play,,,,,,,,,,,\n"
	p := parseWith(t, KindWaywatchCSV, []byte(csv), Options{}, nil)
	if p.result != nil {
		t.Fatal(p.result)
	}
	if len(p.plays) != 1 || len(p.errs) != 1 || p.errs[0].Row != "line 3" {
		t.Fatalf("plays=%d errs=%v", len(p.plays), p.errs)
	}
	h := p.plays[0]
	if h.UserName != "=alice" || h.Item.Title != "+Formula" || h.Item.DurationMS != 7_200_000 || h.WatchedMS != 6_900_000 || h.Outcome != "completed" {
		t.Errorf("%+v", h)
	}
	if h.Transcode != nil || h.SourceMedia != nil {
		t.Error("empty columns must stay unknown")
	}
	if p := parseWith(t, KindWaywatchCSV, []byte("a,b\n1,2\n"), Options{}, nil); p.result == nil {
		t.Error("foreign CSV accepted")
	}
}

func TestValidate(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	ok := func() providers.HistoricalPlay {
		return providers.HistoricalPlay{Key: "k", StartedAt: now.Add(-time.Hour), Item: providers.MediaItem{Title: " A\x00 title "}}
	}
	h := ok()
	if err := validate(&h, now); err != nil || h.Item.Title != "A title" || h.Method != providers.MethodUnknown {
		t.Fatalf("%v %q %s", err, h.Item.Title, h.Method)
	}
	mods := []func(*providers.HistoricalPlay){
		func(h *providers.HistoricalPlay) { h.Key = "" },
		func(h *providers.HistoricalPlay) { h.StartedAt = time.Time{} },
		func(h *providers.HistoricalPlay) { h.StartedAt = time.Date(1999, 1, 1, 0, 0, 0, 0, time.UTC) },
		func(h *providers.HistoricalPlay) { h.StartedAt = now.Add(48 * time.Hour) },
		func(h *providers.HistoricalPlay) { h.StoppedAt = h.StartedAt.Add(-time.Second) },
		func(h *providers.HistoricalPlay) { h.WatchedMS = -1 },
		func(h *providers.HistoricalPlay) { h.WatchedMS = 8 * 24 * 3600 * 1000 },
		func(h *providers.HistoricalPlay) { h.PausedMS = ptrInt64(-5) },
		func(h *providers.HistoricalPlay) { h.Item.Title = "" },
	}
	for i, m := range mods {
		h := ok()
		m(&h)
		if validate(&h, now) == nil {
			t.Errorf("case %d accepted", i)
		}
	}
	if got := clean(strings.Repeat("é", 300), 501); len(got) != 500 {
		t.Errorf("clean cut a rune: %d", len(got))
	}
}

func TestParserStopsOnEmitError(t *testing.T) {
	fn, _ := parserFor(KindJellystat)
	calls := 0
	stop := context.Canceled
	err := fn(context.Background(), bytes.NewReader(readFile(t, "jellystat_backup.synthesized.jsonl")), Options{}, nil, sink{
		emit:   func(providers.HistoricalPlay) error { calls++; return stop },
		rowErr: func(string, string) {},
	})
	if err != stop || calls != 1 {
		t.Errorf("err=%v calls=%d", err, calls)
	}
}

// fuzzParse runs a parser on arbitrary input; it must not panic, and every
// play it emits must either pass or fail validation cleanly.
func fuzzParse(t *testing.T, k Kind, data []byte, opt Options) {
	fn, err := parserFor(k)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	emitted := 0
	_ = fn(context.Background(), bytes.NewReader(data), opt, time.UTC, sink{
		emit: func(h providers.HistoricalPlay) error {
			emitted++
			if h.Key == "" {
				t.Fatalf("play without key: %+v", h)
			}
			_ = validate(&h, now)
			return nil
		},
		rowErr: func(string, string) {},
		note:   func(string) {},
	})
	if emitted > len(data) {
		t.Fatalf("%d plays from %d bytes", emitted, len(data))
	}
}

func FuzzJellystat(f *testing.F) {
	f.Add(readFile(f, "jellystat_backup.synthesized.jsonl"))
	f.Add(readFile(f, "jellystat_backup_legacy.synthesized.json"))
	f.Add([]byte(`[{"jf_playback_activity":[{"Id":"1","ActivityDateInserted":"2026-01-01T00:00:00Z","PlaybackDuration":"5"}]}]`))
	f.Fuzz(func(t *testing.T, data []byte) { fuzzParse(t, KindJellystat, data, Options{}) })
}

func FuzzPlaybackReportingTSV(f *testing.F) {
	f.Add(readFile(f, "playback_reporting_backup.synthesized.tsv"))
	f.Fuzz(func(t *testing.T, data []byte) { fuzzParse(t, KindPlaybackReporting, data, Options{}) })
}

func FuzzWaywatchJSON(f *testing.F) {
	f.Add([]byte(waywatchJSONSample))
	f.Fuzz(func(t *testing.T, data []byte) { fuzzParse(t, KindWaywatchJSON, data, Options{}) })
}

func FuzzWaywatchCSV(f *testing.F) {
	f.Add([]byte("id,server,provider,user,type,title,started_at_utc,watched_s,play_method\n1,a,emby,u,movie,t,2026-01-01T00:00:00Z,5,direct_play\n"))
	f.Fuzz(func(t *testing.T, data []byte) { fuzzParse(t, KindWaywatchCSV, data, Options{}) })
}

func FuzzGenericCSV(f *testing.F) {
	f.Add(readFile(f, "generic.synthesized.csv"), "local", "min")
	f.Add([]byte("When;What\n1767225600;x\n"), "unix_s", "s")
	f.Fuzz(func(t *testing.T, data []byte, timeFormat, unit string) {
		o := genericOptions()
		o.TimeFormat, o.DurationUnit = timeFormat, unit
		fuzzParse(t, KindGenericCSV, data, Options{CSV: o})
		_, _ = sniffCSV(bytes.NewReader(data), "")
	})
}
