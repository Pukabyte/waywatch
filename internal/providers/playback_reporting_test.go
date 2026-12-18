package providers

import (
	"context"
	"strings"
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

// lockedMessage is the plugin's message for a query that hit its write lock,
// as Jellyfin's Playback Reporting 19.0.0.0 returned it on Jellyfin 12.4
// (stack trace shortened).
const lockedMessage = "Error Running Query</br>database is locked<pre>SQLitePCL.pretty.SQLiteException: database is locked\n   at SQLitePCL.pretty.SQLiteException.Throw(...)</pre>"

func TestReadPlaybackReportingRetriesLockedDatabase(t *testing.T) {
	old := prBusyRetries
	prBusyRetries = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { prBusyRetries = old })

	cols := []string{"rowid", "DateCreated", "UserId", "ItemId", "ItemType", "ItemName", "PlaybackMethod", "ClientName", "DeviceName", "PlayDuration"}
	row := []string{"1", "2026-12-17 18:39:06.442372", "u1", "i1", "Movie", "Test Pattern (2024)", "DirectPlay", "Livecheck Player", "Livecheck Device", "34"}
	calls := 0
	q := func(_ context.Context, _ string) ([]string, [][]string, string, error) {
		calls++
		if calls == 1 {
			return nil, nil, lockedMessage, nil
		}
		return cols, [][]string{row}, "", nil
	}
	var got []HistoricalPlay
	err := ReadPlaybackReporting(context.Background(), q, PRJellyfin, "src", HistoryImportOptions{}, nil, func(h HistoricalPlay) error {
		got = append(got, h)
		return nil
	})
	if err != nil || len(got) != 1 || calls != 2 {
		t.Fatalf("err=%v plays=%d calls=%d, want one play after one retry", err, len(got), calls)
	}

	// A lock that never clears fails as a server error, with the plugin's
	// message but not its stack trace.
	calls = 0
	locked := func(_ context.Context, _ string) ([]string, [][]string, string, error) {
		calls++
		return nil, nil, lockedMessage, nil
	}
	err = ReadPlaybackReporting(context.Background(), locked, PRJellyfin, "src", HistoryImportOptions{}, nil, func(HistoricalPlay) error { return nil })
	if KindOf(err) != ErrServer || calls != 3 {
		t.Fatalf("err=%v calls=%d, want server_error after 3 attempts", err, calls)
	}
	if !strings.Contains(err.Error(), "database is locked") || strings.Contains(err.Error(), "SQLitePCL") {
		t.Errorf("error text = %q", err.Error())
	}

	// Other plugin errors are not retried.
	calls = 0
	bad := func(_ context.Context, _ string) ([]string, [][]string, string, error) {
		calls++
		return nil, nil, "Error Running Query</br>no such table: PlaybackActivity", nil
	}
	err = ReadPlaybackReporting(context.Background(), bad, PRJellyfin, "src", HistoryImportOptions{}, nil, func(HistoricalPlay) error { return nil })
	if KindOf(err) != ErrProtocol || calls != 1 {
		t.Fatalf("err=%v calls=%d, want one protocol error", err, calls)
	}
}
