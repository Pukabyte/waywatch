// Package reports builds, schedules and delivers Waywatch's scheduled
// reports: periodic summaries of activity, popular content, playback quality,
// estimated bandwidth, server availability and recently added media.
//
// Report data comes from the analytics queries (internal/analytics), the
// server checks Waywatch records itself and, for recently added media, from
// the media servers' own APIs. Reports are rendered as a self-contained HTML
// document (inline styles, no scripts, no remote resources), a plain-text
// summary, CSV and JSON, and delivered through the notification channels of
// internal/notify.
package reports

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Section identifies one part of a report.
type Section string

// Report sections.
const (
	SecSummary       Section = "summary"
	SecTrend         Section = "trend"
	SecTopMovies     Section = "top_movies"
	SecTopShows      Section = "top_shows"
	SecTopUsers      Section = "top_users"
	SecTopClients    Section = "top_clients"
	SecQuality       Section = "playback_quality"
	SecBandwidth     Section = "bandwidth"
	SecAvailability  Section = "availability"
	SecRecentlyAdded Section = "recently_added"
)

// SectionInfo describes a section for the API and the UI.
type SectionInfo struct {
	ID          Section `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	// Note explains limits, for example that a figure is an estimate.
	Note string `json:"note,omitempty"`
}

// Sections lists every section in its default order.
var Sections = []SectionInfo{
	{SecSummary, "Activity summary", "Plays, watch time, active users, completion and peak concurrent streams, compared with the period before.", ""},
	{SecTrend, "Plays and watch time trend", "Plays and watch time per hour (daily reports) or per day.", ""},
	{SecTopMovies, "Most-watched movies", "Movies with the most plays.", ""},
	{SecTopShows, "Most-watched shows", "Series with the most episode plays.", ""},
	{SecTopUsers, "Top users", "Media server users with the most plays.", ""},
	{SecTopClients, "Top clients and devices", "Client apps and devices with the most plays.", ""},
	{SecQuality, "Playback quality", "Direct play, direct stream and transcode shares, transcode reasons and delivered resolution.", ""},
	{SecBandwidth, "Estimated bandwidth", "Estimated data delivered per server.", "An estimate from the bitrate each server reports multiplied by watch time, not a network measurement."},
	{SecAvailability, "Server availability", "Share of Waywatch's own polls that reached each server.", "Measures reachability from Waywatch, not from viewers."},
	{SecRecentlyAdded, "Recently added", "Movies and episodes added to each server during the period, from library tracking once a server has completed a library sync, otherwise read from the server when the report is built.", "Without library tracking this needs the recently added capability; servers that offer neither are listed with the reason, and only the newest 200 items per server are checked."},
}

func validSection(s Section) bool {
	for _, x := range Sections {
		if x.ID == s {
			return true
		}
	}
	return false
}

// Frequency is how often a report is sent.
type Frequency string

// Frequencies.
const (
	Daily   Frequency = "daily"
	Weekly  Frequency = "weekly"
	Monthly Frequency = "monthly"
)

// RangeKind is the period a report covers, relative to when it runs.
type RangeKind string

// Ranges. Periods are calendar periods in the schedule's time zone; weeks
// run Monday to Sunday.
const (
	PreviousDay   RangeKind = "previous_day"
	PreviousWeek  RangeKind = "previous_week"
	PreviousMonth RangeKind = "previous_month"
)

// Schedule says when a report runs.
type Schedule struct {
	Frequency Frequency `json:"frequency"`
	// Time is the local time of day, HH:MM (24 h).
	Time string `json:"time"`
	// Weekday is the ISO weekday for weekly reports: 1 = Monday … 7 = Sunday.
	Weekday int `json:"weekday,omitempty"`
	// DayOfMonth is 1–28 for monthly reports, so every month has it.
	DayOfMonth int `json:"day_of_month,omitempty"`
	// Timezone is an IANA name; it also decides day boundaries and buckets.
	Timezone string `json:"timezone"`
}

// Branding customizes the rendered report.
type Branding struct {
	// Title is the heading and email subject; empty uses the report name.
	Title string `json:"title"`
	// Footer is optional plain text shown at the bottom.
	Footer string `json:"footer"`
	// ShowLogo includes the Waywatch logo in the header.
	ShowLogo bool `json:"show_logo"`
	// ShowPosters adds a small poster next to each movie and series in the
	// Recently added section. Posters are read from the media server when the
	// report is built and are sent inline (email) or embedded (previews and
	// downloads); channels without inline images ignore them.
	ShowPosters bool `json:"show_posters"`
}

// ChannelRef names a delivery channel without any of its settings.
type ChannelRef struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Enabled bool   `json:"enabled"`
}

// Report is a stored report definition.
type Report struct {
	ID         int64        `json:"id"`
	Name       string       `json:"name"`
	Enabled    bool         `json:"enabled"`
	Sections   []Section    `json:"sections"`
	ServerIDs  []int64      `json:"server_ids"` // nil = every server
	Schedule   Schedule     `json:"schedule"`
	Range      RangeKind    `json:"range"`
	TopN       int          `json:"top_n"`
	Branding   Branding     `json:"branding"`
	ChannelIDs []int64      `json:"channel_ids"`
	Channels   []ChannelRef `json:"channels"`
	NextRunAt  *int64       `json:"next_run_at"`
	LastRunAt  *int64       `json:"last_run_at"`
	LastRun    *Run         `json:"last_run"`
	CreatedAt  int64        `json:"created_at"`
	UpdatedAt  int64        `json:"updated_at"`
}

// Input creates or replaces a report.
type Input struct {
	Name       string    `json:"name"`
	Enabled    *bool     `json:"enabled"`
	Sections   []Section `json:"sections"`
	ServerIDs  []int64   `json:"server_ids"`
	Schedule   Schedule  `json:"schedule"`
	Range      RangeKind `json:"range"`
	TopN       int       `json:"top_n"`
	Branding   Branding  `json:"branding"`
	ChannelIDs []int64   `json:"channel_ids"`
}

// Limits.
const (
	MaxReports      = 50
	maxChannels     = 20
	maxServers      = 100
	defaultTopN     = 10
	minTopN         = 3
	maxTopN         = 25
	maxNameLen      = 100
	maxTitleLen     = 120
	maxFooterLen    = 500
	defaultTimezone = "UTC"
)

// ValidationError is a user-facing input error.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(format, a...)} }

// Errors.
var (
	ErrNotFound    = errors.New("report not found")
	ErrRunNotFound = errors.New("report run not found")
	ErrBusy        = errors.New("this report is already running")
)

func parseClock(s string) (hour, minute int, err error) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, 0, fmt.Errorf("%q is not a HH:MM time", s)
	}
	return t.Hour(), t.Minute(), nil
}

// LoadZone resolves an IANA time zone name; "Local" is refused because it
// depends on the host.
func LoadZone(tz string) (*time.Location, error) {
	if tz == "" {
		tz = defaultTimezone
	}
	if tz == "Local" || len(tz) > 64 {
		return nil, fmt.Errorf("unknown IANA time zone %q", tz)
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("unknown IANA time zone %q", tz)
	}
	return loc, nil
}

func defaultRange(f Frequency) RangeKind {
	switch f {
	case Weekly:
		return PreviousWeek
	case Monthly:
		return PreviousMonth
	}
	return PreviousDay
}

// normalizeSchedule validates s and fills defaults.
func normalizeSchedule(s *Schedule) error {
	switch s.Frequency {
	case Daily, Weekly, Monthly:
	case "":
		s.Frequency = Daily
	default:
		return invalid("schedule.frequency must be daily, weekly or monthly")
	}
	if s.Time == "" {
		s.Time = "08:00"
	}
	if _, _, err := parseClock(s.Time); err != nil {
		return invalid("schedule.time: %v", err)
	}
	switch s.Frequency {
	case Weekly:
		if s.Weekday == 0 {
			s.Weekday = 1
		}
		if s.Weekday < 1 || s.Weekday > 7 {
			return invalid("schedule.weekday must be 1 (Monday) to 7 (Sunday)")
		}
		s.DayOfMonth = 0
	case Monthly:
		if s.DayOfMonth == 0 {
			s.DayOfMonth = 1
		}
		if s.DayOfMonth < 1 || s.DayOfMonth > 28 {
			return invalid("schedule.day_of_month must be between 1 and 28")
		}
		s.Weekday = 0
	default:
		s.Weekday, s.DayOfMonth = 0, 0
	}
	if s.Timezone == "" {
		s.Timezone = defaultTimezone
	}
	if _, err := LoadZone(s.Timezone); err != nil {
		return invalid("schedule.timezone: %v", err)
	}
	return nil
}

// cleanText trims s and rejects control characters (newlines allowed when
// multiline is true).
func cleanText(field, s string, max int, multiline bool) (string, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if len([]rune(s)) > max {
		return "", invalid("%s: at most %d characters", field, max)
	}
	for _, r := range s {
		if r == '\n' && multiline {
			continue
		}
		if unicode.IsControl(r) {
			return "", invalid("%s contains control characters", field)
		}
	}
	return s, nil
}

// normalize validates in and fills defaults. It does not check that servers
// and channels exist; the store does that.
func (in *Input) normalize() error {
	var err error
	if in.Name, err = cleanText("name", in.Name, maxNameLen, false); err != nil {
		return err
	}
	if in.Name == "" {
		return invalid("name is required")
	}
	if len(in.Sections) == 0 {
		return invalid("choose at least one section")
	}
	seen := map[Section]bool{}
	secs := make([]Section, 0, len(in.Sections))
	for _, s := range in.Sections {
		if !validSection(s) {
			return invalid("unknown section %q", s)
		}
		if !seen[s] {
			seen[s] = true
			secs = append(secs, s)
		}
	}
	in.Sections = secs
	if in.ServerIDs != nil {
		if in.ServerIDs, err = cleanIDs("server_ids", in.ServerIDs, maxServers); err != nil {
			return err
		}
		if len(in.ServerIDs) == 0 {
			return invalid("server_ids: choose at least one server, or null for every server")
		}
	}
	if err := normalizeSchedule(&in.Schedule); err != nil {
		return err
	}
	switch in.Range {
	case "":
		in.Range = defaultRange(in.Schedule.Frequency)
	case PreviousDay, PreviousWeek, PreviousMonth:
	default:
		return invalid("range must be previous_day, previous_week or previous_month")
	}
	if in.TopN == 0 {
		in.TopN = defaultTopN
	}
	if in.TopN < minTopN || in.TopN > maxTopN {
		return invalid("top_n must be between %d and %d", minTopN, maxTopN)
	}
	if in.Branding.Title, err = cleanText("branding.title", in.Branding.Title, maxTitleLen, false); err != nil {
		return err
	}
	if in.Branding.Footer, err = cleanText("branding.footer", in.Branding.Footer, maxFooterLen, true); err != nil {
		return err
	}
	if in.ChannelIDs, err = cleanIDs("channel_ids", in.ChannelIDs, maxChannels); err != nil {
		return err
	}
	if in.Enabled == nil {
		t := true
		in.Enabled = &t
	}
	if *in.Enabled && len(in.ChannelIDs) == 0 {
		return invalid("a scheduled report needs at least one channel; turn the schedule off to keep the report for previews and downloads only")
	}
	return nil
}

func cleanIDs(field string, ids []int64, max int) ([]int64, error) {
	out := []int64{}
	for _, id := range ids {
		if id <= 0 {
			return nil, invalid("%s: invalid id %d", field, id)
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	if len(out) > max {
		return nil, invalid("%s: at most %d", field, max)
	}
	return out, nil
}

// input converts a stored report back to an Input (for previews and runs).
func (r *Report) input() Input {
	en := r.Enabled
	return Input{Name: r.Name, Enabled: &en, Sections: r.Sections, ServerIDs: r.ServerIDs, Schedule: r.Schedule,
		Range: r.Range, TopN: r.TopN, Branding: r.Branding, ChannelIDs: r.ChannelIDs}
}

// title is the heading: the branding title, else the report name.
func (in *Input) title() string {
	if in.Branding.Title != "" {
		return in.Branding.Title
	}
	return in.Name
}

func (in *Input) has(s Section) bool { return slices.Contains(in.Sections, s) }
