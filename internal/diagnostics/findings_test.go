package diagnostics

import (
	"strings"
	"testing"
)

func bp(v bool) *bool        { return &v }
func i64(v int64) *int64     { return &v }
func f64(v float64) *float64 { return &v }

func basePlay() Play {
	return Play{ID: 1, ServerID: 1, ServerName: "Home", UserName: "alice", Title: "A Film", Client: "Web", DeviceName: "TV",
		StartedAt: 1_000_000, StoppedAt: i64(4_600_000), LastSeenAt: 4_600_000, State: "ended", Method: "direct_play", Source: "live"}
}

func find(fs []Finding, code string) *Finding {
	for i := range fs {
		if fs[i].Code == code {
			return &fs[i]
		}
	}
	return nil
}

func TestEveryFindingHasEvidenceAndConfidence(t *testing.T) {
	p := basePlay()
	p.Method, p.VideoDecision = "transcode", "transcode"
	p.Reasons = []string{"ContainerBitrateExceedsLimit", "VideoCodecNotSupported", "SubtitleCodecNotSupported", "DirectPlayError", "buffering"}
	p.SubtitleBurnIn = bp(true)
	p.EndReason = "server_offline"
	fs := AnalyzePlay(PlayInput{Play: p,
		Events:    []Event{{TS: 2_000_000, Kind: "stall_suspected"}, {TS: 2_100_000, Kind: "gap"}, {TS: 2_200_000, Kind: "method_change", Details: map[string]any{"from": "direct_play", "to": "transcode"}}},
		Checks:    []Check{{TS: 2_050_000, OK: false, Error: "timeout"}, {TS: 2_150_000, OK: true}},
		Samples:   &Samples{SpeedSamples: 10, SlowSamples: 8, MinSpeed: f64(0.4), SlowFirstTS: i64(1_900_000), SlowLastTS: i64(2_300_000)},
		Incidents: []IncidentRef{{ID: 3, Title: "Home is unreachable", StartedAt: 2_000_000}}})
	want := []string{"bitrate_limited", "client_unsupported_format", "direct_play_failed", "subtitle_burn_in", "adapted_for_buffering",
		"transcode_slow", "stall_suspected", "server_unreachable", "incident_overlap", "method_changed", "incomplete_observation"}
	for _, code := range want {
		if find(fs, code) == nil {
			t.Errorf("missing finding %s", code)
		}
	}
	for _, f := range fs {
		if len(f.Evidence) == 0 {
			t.Errorf("%s has no evidence", f.Code)
		}
		if f.Confidence != Confirmed && f.Confidence != Likely && f.Confidence != Suspected {
			t.Errorf("%s has confidence %q", f.Code, f.Confidence)
		}
	}
	// Sorted: problems first.
	if fs[0].Severity != SevProblem {
		t.Fatalf("first finding %s is %s", fs[0].Code, fs[0].Severity)
	}
}

func TestStallsAreNeverConfirmed(t *testing.T) {
	p := basePlay()
	fs := AnalyzePlay(PlayInput{Play: p, Events: []Event{{TS: 2_000_000, Kind: "stall_suspected", PositionMS: i64(60_000)}, {TS: 2_500_000, Kind: "stall_suspected"}}})
	f := find(fs, "stall_suspected")
	if f == nil || f.Confidence != Suspected {
		t.Fatalf("stall finding: %+v", f)
	}
	if !strings.Contains(f.Summary, "cannot confirm") {
		t.Fatalf("summary does not say it is unconfirmed: %q", f.Summary)
	}
	for _, f := range fs {
		if f.Category == CatBuffering && f.Confidence == Confirmed {
			t.Fatalf("buffering finding %s confirmed from server state", f.Code)
		}
	}
	// Nothing blames the client or the network without a reason code.
	if find(fs, "client_unsupported_format") != nil || find(fs, "bitrate_limited") != nil {
		t.Fatal("cause invented without evidence")
	}
}

func TestCleanPlayHasNoFindings(t *testing.T) {
	if fs := AnalyzePlay(PlayInput{Play: basePlay(), Checks: []Check{{TS: 2_000_000, OK: true}}}); len(fs) != 0 {
		t.Fatalf("findings for a clean play: %+v", fs)
	}
}

func TestTranscodeSpeedConfidence(t *testing.T) {
	p := basePlay()
	p.Method = "transcode"
	cases := []struct {
		name   string
		s      Samples
		stalls []Event
		conf   string
		sev    string
	}{
		{"single slow sample", Samples{SpeedSamples: 20, SlowSamples: 1}, nil, Suspected, SevInfo},
		{"some slow samples", Samples{SpeedSamples: 20, SlowSamples: 3}, nil, Suspected, SevWarning},
		{"mostly slow", Samples{SpeedSamples: 10, SlowSamples: 7}, nil, Likely, SevProblem},
		{"slow with stall", Samples{SpeedSamples: 20, SlowSamples: 3, SlowFirstTS: i64(2_000_000), SlowLastTS: i64(2_100_000)},
			[]Event{{TS: 2_050_000, Kind: "stall_suspected"}}, Likely, SevProblem},
		{"slow but far ahead", Samples{SpeedSamples: 10, SlowSamples: 9, MinLeadMS: i64(300_000)}, nil, Likely, SevInfo},
	}
	for _, c := range cases {
		s := c.s
		fs := AnalyzePlay(PlayInput{Play: p, Samples: &s, Events: c.stalls})
		f := find(fs, "transcode_slow")
		if f == nil || f.Confidence != c.conf || f.Severity != c.sev {
			t.Errorf("%s: %+v", c.name, f)
		}
	}
}

func TestReasonClassesCoverProviders(t *testing.T) {
	for code, want := range map[string]string{
		"ContainerBitrateExceedsLimit": rcBitrate, "bandwidth_limit": rcBitrate, "VIDEOCODECNOTSUPPORTED": rcCodec,
		"VideoRangeTypeNotSupported": rcCodec, "subtitle_burn_in": rcSubtitle, "direct_play_failed": rcDirectFail,
		"quality_selected": rcViewer, "SomethingNew": rcOther,
	} {
		if got := ReasonClass(code); got != want {
			t.Errorf("%s: %s, want %s", code, got, want)
		}
	}
}

func TestAggregateRepeatedStallsOnOneDevice(t *testing.T) {
	var rows []PlayRow
	dev1, dev2 := int64(1), int64(2)
	for i := 0; i < 8; i++ {
		p := basePlay()
		p.ID = int64(i + 1)
		p.DeviceID, p.DeviceName = &dev1, "Bedroom TV"
		r := PlayRow{Play: p}
		if i < 5 {
			r.Stalls = 2
		}
		rows = append(rows, r)
	}
	for i := 0; i < 10; i++ {
		p := basePlay()
		p.ID = int64(100 + i)
		p.DeviceID, p.DeviceName = &dev2, "Phone"
		rows = append(rows, PlayRow{Play: p})
	}
	// Compatibility transcodes for one client.
	for i := 0; i < 3; i++ {
		p := basePlay()
		p.ID = int64(200 + i)
		p.Client, p.Method, p.VideoDecision = "Old TV App", "transcode", "transcode"
		p.Reasons = []string{"VideoCodecNotSupported"}
		p.SourceVideoCodec = "hevc"
		rows = append(rows, PlayRow{Play: p})
	}
	fs := AnalyzeAggregate(rows, []ServerAvailability{{ServerID: 1, ServerName: "Home", Checks: 100, Failed: 3}})
	f := find(fs, "repeated_stalls_device")
	if f == nil || f.Confidence != Suspected || len(f.PlayIDs) != 5 || !strings.Contains(f.Title, "Bedroom TV") {
		t.Fatalf("repeated stalls: %+v", f)
	}
	if !strings.Contains(f.Summary, "much less often") || !strings.Contains(f.Summary, "not confirmed") {
		t.Fatalf("summary: %q", f.Summary)
	}
	if c := find(fs, "client_unsupported_formats"); c == nil || c.Confidence != Confirmed || !strings.Contains(c.Title, "Old TV App") {
		t.Fatalf("compat: %+v", c)
	}
	if a := find(fs, "server_unreachable_window"); a == nil || a.Confidence != Confirmed {
		t.Fatalf("availability: %+v", a)
	}
	// Below the thresholds nothing is reported.
	if fs := AnalyzeAggregate(rows[8:18], nil); len(fs) != 0 {
		t.Fatalf("clean plays: %+v", fs)
	}
}
