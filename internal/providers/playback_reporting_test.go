package providers

import (
	"testing"
	"time"
)

func TestParsePlaybackReportingTime(t *testing.T) {
	loc := time.FixedZone("UTC+2", 2*3600)
	cases := []struct {
		in   string
		want time.Time
	}{
		{"2026-01-02 20:15:42.1234567", time.Date(2026, 1, 2, 18, 15, 42, 123456700, time.UTC)},
		{"2026-01-02 20:15:42", time.Date(2026, 1, 2, 18, 15, 42, 0, time.UTC)},
		{"2026-01-02T20:15", time.Date(2026, 1, 2, 18, 15, 0, 0, time.UTC)},
		{"2026-01-02 20:15:42Z", time.Date(2026, 1, 2, 20, 15, 42, 0, time.UTC)},
		{"2026-01-02 20:15:42.5-05:00", time.Date(2026, 1, 3, 1, 15, 42, 500000000, time.UTC)},
	}
	for _, c := range cases {
		got, err := ParsePlaybackReportingTime(c.in, loc)
		if err != nil || !got.Equal(c.want) {
			t.Errorf("%q: got %v, %v; want %v", c.in, got.UTC(), err, c.want)
		}
	}
	if _, err := ParsePlaybackReportingTime("yesterday", loc); err == nil {
		t.Error("expected an error")
	}
}

func TestPlaybackReportingRowJellyfin(t *testing.T) {
	r := PlaybackReportingRow{DateCreated: "2026-01-02 20:15:42.1234567", UserID: "u1", ItemID: "i1", ItemType: "Episode",
		ItemName: "Show - With - Dashes - s01e02 - Title - Part 1", PlaybackMethod: "Transcode (v:direct a:aac)", PlayDuration: "2412"}
	h, err := r.Play(PRJellyfin, time.UTC, "src")
	if err != nil {
		t.Fatal(err)
	}
	if h.Item.SeriesTitle != "Show - With - Dashes" || h.Item.Title != "Title - Part 1" || *h.Item.SeasonNumber != 1 || *h.Item.EpisodeNumber != 2 {
		t.Errorf("item = %+v", h.Item)
	}
	if h.Transcode.VideoDecision != "copy" || h.Transcode.AudioDecision != "transcode" || h.Output.VideoCodec != "" || h.Output.AudioCodec != "aac" {
		t.Errorf("transcode = %+v %+v", h.Transcode, h.Output)
	}
	if h.WatchedMS != 2_412_000 || h.PausedMS != nil || !h.StoppedAt.IsZero() || h.RemoteAddress != "" {
		t.Errorf("jellyfin timing = %+v", h)
	}
	for _, bad := range []PlaybackReportingRow{
		{DateCreated: "2026-01-02 20:15:42", UserID: "", ItemID: "i", PlayDuration: "1"},
		{DateCreated: "2026-01-02 20:15:42", UserID: "u", ItemID: "i", PlayDuration: "-5"},
		{DateCreated: "2026-01-02 20:15:42", UserID: "u", ItemID: "i", PlayDuration: "x"},
		{DateCreated: "2026-01-02 20:15:42", UserID: "u", ItemID: "i", PlayDuration: "5", HasPause: true, PauseDuration: "x"},
	} {
		if _, err := bad.Play(PREmby, time.UTC, "src"); err == nil {
			t.Errorf("row %+v: expected an error", bad)
		}
	}
}

func TestPlaybackReportingMethod(t *testing.T) {
	for in, want := range map[string]PlayMethod{
		"DirectPlay": MethodDirectPlay, "DirectStream": MethodDirectStream, "Transcode": MethodTranscode,
		"Transcode (v:h264 a:direct)": MethodTranscode, "na": MethodUnknown, "": MethodUnknown,
	} {
		if got, _, _ := playbackReportingMethod(in); got != want {
			t.Errorf("%q = %s, want %s", in, got, want)
		}
	}
}

func FuzzPlaybackReportingRow(f *testing.F) {
	f.Add("2026-01-02 20:15:42.1234567", "Episode", "A - s01e01 - B", "Transcode (v:h264 a:direct)", "60", "5")
	f.Add("2026-01-02T20:15:42Z", "Movie", "", "DirectPlay", "0", "")
	f.Fuzz(func(t *testing.T, date, typ, name, method, played, paused string) {
		r := PlaybackReportingRow{DateCreated: date, UserID: "u", ItemID: "i", ItemType: typ, ItemName: name,
			PlaybackMethod: method, PlayDuration: played, PauseDuration: paused, HasPause: paused != ""}
		for _, fl := range []PlaybackReportingFlavor{PRJellyfin, PREmby} {
			h, err := r.Play(fl, time.UTC, "fuzz")
			if err != nil {
				continue
			}
			if h.WatchedMS < 0 || (h.PausedMS != nil && *h.PausedMS < 0) || h.Key == "" {
				t.Fatalf("invalid play %+v", h)
			}
		}
	})
}
