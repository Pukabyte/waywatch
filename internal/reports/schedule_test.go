package reports

import (
	"strings"
	"testing"
	"time"
)

func mustZone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := LoadZone(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestScheduleNext(t *testing.T) {
	berlin := mustZone(t, "Europe/Berlin")
	cases := []struct {
		name  string
		s     Schedule
		after time.Time
		want  time.Time
	}{
		{"daily later today", Schedule{Frequency: Daily, Time: "08:00", Timezone: "Europe/Berlin"},
			time.Date(2026, 12, 14, 7, 0, 0, 0, berlin), time.Date(2026, 12, 14, 8, 0, 0, 0, berlin)},
		{"daily exactly now is next day", Schedule{Frequency: Daily, Time: "08:00", Timezone: "Europe/Berlin"},
			time.Date(2026, 12, 14, 8, 0, 0, 0, berlin), time.Date(2026, 12, 15, 8, 0, 0, 0, berlin)},
		{"weekly monday", Schedule{Frequency: Weekly, Time: "09:30", Weekday: 1, Timezone: "Europe/Berlin"},
			time.Date(2026, 12, 16, 12, 0, 0, 0, berlin), time.Date(2026, 12, 21, 9, 30, 0, 0, berlin)}, // Wed -> next Mon
		{"weekly sunday", Schedule{Frequency: Weekly, Time: "20:00", Weekday: 7, Timezone: "UTC"},
			time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 20, 20, 0, 0, 0, time.UTC)},
		{"monthly next month", Schedule{Frequency: Monthly, Time: "06:00", DayOfMonth: 1, Timezone: "UTC"},
			time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 6, 0, 0, 0, time.UTC)},
		{"monthly later this month", Schedule{Frequency: Monthly, Time: "06:00", DayOfMonth: 28, Timezone: "UTC"},
			time.Date(2027, 2, 3, 0, 0, 0, 0, time.UTC), time.Date(2027, 2, 28, 6, 0, 0, 0, time.UTC)},
		// 2026-03-29: Berlin jumps from 02:00 to 03:00; 02:30 does not exist.
		{"dst gap", Schedule{Frequency: Daily, Time: "02:30", Timezone: "Europe/Berlin"},
			time.Date(2026, 3, 29, 0, 0, 0, 0, berlin), time.Date(2026, 3, 29, 3, 30, 0, 0, berlin)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.s.Next(c.after); !got.Equal(c.want) {
				t.Fatalf("Next(%s) = %s, want %s", c.after, got, c.want)
			}
		})
	}
}

func TestPeriodFor(t *testing.T) {
	ny := mustZone(t, "America/New_York")
	// Monday 4 Jan 2027, 08:00 New York.
	at := time.Date(2027, 1, 4, 8, 0, 0, 0, ny)
	day := PeriodFor(PreviousDay, at, ny)
	if !day.From.Equal(time.Date(2027, 1, 3, 0, 0, 0, 0, ny)) || !day.To.Equal(time.Date(2027, 1, 4, 0, 0, 0, 0, ny)) {
		t.Fatalf("day = %+v", day)
	}
	week := PeriodFor(PreviousWeek, at, ny)
	if !week.From.Equal(time.Date(2026, 12, 28, 0, 0, 0, 0, ny)) || !week.To.Equal(time.Date(2027, 1, 4, 0, 0, 0, 0, ny)) {
		t.Fatalf("week = %+v", week)
	}
	if week.Label != "Mon 28 Dec 2026 – Sun 3 Jan 2027" {
		t.Fatalf("week label %q", week.Label)
	}
	month := PeriodFor(PreviousMonth, at, ny)
	if !month.From.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, ny)) || !month.To.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, ny)) || month.Label != "December 2026" {
		t.Fatalf("month = %+v", month)
	}
	if prev := month.previous(ny); !prev.From.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, ny)) || !prev.To.Equal(month.From) {
		t.Fatalf("previous month = %+v", prev)
	}
	// A week containing a DST change is still 7 calendar days.
	berlin := mustZone(t, "Europe/Berlin")
	w := PeriodFor(PreviousWeek, time.Date(2026, 3, 31, 9, 0, 0, 0, berlin), berlin)
	if w.To.Sub(w.From) != 7*24*time.Hour-time.Hour {
		t.Fatalf("dst week length = %s", w.To.Sub(w.From))
	}
}

func TestInputNormalize(t *testing.T) {
	ok := Input{Name: " Weekly ", Sections: []Section{SecSummary, SecSummary, SecTopUsers}, Schedule: Schedule{Frequency: Weekly}, ChannelIDs: []int64{1}}
	if err := ok.normalize(); err != nil {
		t.Fatal(err)
	}
	if ok.Name != "Weekly" || len(ok.Sections) != 2 || ok.Range != PreviousWeek || ok.Schedule.Weekday != 1 || ok.Schedule.Time != "08:00" ||
		ok.Schedule.Timezone != "UTC" || ok.TopN != defaultTopN || !*ok.Enabled {
		t.Fatalf("normalized = %+v", ok)
	}
	off := false
	bad := []struct {
		in   Input
		want string
	}{
		{Input{Sections: []Section{SecSummary}}, "name"},
		{Input{Name: "x"}, "section"},
		{Input{Name: "x", Sections: []Section{"nope"}}, "unknown section"},
		{Input{Name: "x", Sections: []Section{SecSummary}, Schedule: Schedule{Frequency: "hourly"}}, "frequency"},
		{Input{Name: "x", Sections: []Section{SecSummary}, Schedule: Schedule{Time: "25:00"}}, "time"},
		{Input{Name: "x", Sections: []Section{SecSummary}, Schedule: Schedule{Frequency: Monthly, DayOfMonth: 31}}, "day_of_month"},
		{Input{Name: "x", Sections: []Section{SecSummary}, Schedule: Schedule{Timezone: "Local"}}, "timezone"},
		{Input{Name: "x", Sections: []Section{SecSummary}, Schedule: Schedule{Timezone: "Mars/Olympus"}}, "timezone"},
		{Input{Name: "x", Sections: []Section{SecSummary}, TopN: 99, ChannelIDs: []int64{1}}, "top_n"},
		{Input{Name: "x", Sections: []Section{SecSummary}}, "channel"},
		{Input{Name: "x", Sections: []Section{SecSummary}, Enabled: &off, ServerIDs: []int64{}}, "server"},
		{Input{Name: "x", Sections: []Section{SecSummary}, Enabled: &off, Branding: Branding{Title: "a\x00b"}}, "control"},
		{Input{Name: "x", Sections: []Section{SecSummary}, Enabled: &off, Range: "last_year"}, "range"},
	}
	for _, c := range bad {
		err := c.in.normalize()
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("normalize(%+v) = %v, want error containing %q", c.in, err, c.want)
		}
	}
	// Disabled reports need no channel.
	keep := Input{Name: "x", Sections: []Section{SecSummary}, Enabled: &off}
	if err := keep.normalize(); err != nil {
		t.Fatal(err)
	}
}

func TestFormatting(t *testing.T) {
	cases := [][2]string{
		{fmtInt(1234567), "1,234,567"},
		{fmtDuration(31*3600000 + 20*60000), "31h 20m"},
		{fmtDuration(45 * 60000), "45m"},
		{fmtBytes(12_345_678_901), "12.3 GB"},
		{fmtBytes(999), "999 B"},
		{fmtPct(pctOf(1, 3)), "33%"},
		{fmtPct(pctOf(1, 1000)), "<1%"},
		{fmtPct(pctOf(0, 0)), "–"},
		{fmtDelta(12, 10, false), "+2 (+20%)"},
		{fmtDelta(5, 10, false), "−5 (−50%)"},
		{fmtDelta(3, 0, false), "+3 (none before)"},
		{fmtDelta(4, 4, false), "no change"},
		{humanize("ContainerBitrateExceedsLimit"), "Container bitrate exceeds limit"},
		{humanize("video_codec_not_supported"), "Video codec not supported"},
		{csvSafe("=cmd()"), "'=cmd()"},
		{csvSafe("ok"), "ok"},
	}
	for _, c := range cases {
		if got, want := c[0], c[1]; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if s := fileSlug("Weekly report: Home/Ünï!"); s != "weekly-report-home-n" {
		t.Errorf("slug %q", s)
	}
}
