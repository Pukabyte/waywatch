package providers

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// TaskTrigger is one rule for when a maintenance task starts.
type TaskTrigger struct {
	Kind      string        // daily, weekly, interval, startup; anything else is shown as "Other"
	TimeOfDay string        // "03:00", for daily and weekly
	Day       string        // "Sunday", for weekly
	Interval  time.Duration // for interval
}

// DescribeSchedule puts the triggers of a task into words, such as
// "Every day at 03:00, at startup".
func DescribeSchedule(ts []TaskTrigger) string {
	if len(ts) == 0 {
		return "Only when started by hand"
	}
	parts := make([]string, 0, len(ts))
	for _, t := range ts {
		at := ""
		if t.TimeOfDay != "" {
			at = " at " + t.TimeOfDay
		}
		switch t.Kind {
		case "daily":
			parts = append(parts, "every day"+at)
		case "weekly":
			day := t.Day
			if day == "" {
				day = "week"
			}
			parts = append(parts, "every "+day+at)
		case "interval":
			parts = append(parts, "every "+everyInterval(t.Interval))
		case "startup":
			parts = append(parts, "at startup")
		default:
			parts = append(parts, "other")
		}
	}
	s := strings.Join(parts, ", ")
	return strings.ToUpper(s[:1]) + s[1:]
}

func everyInterval(d time.Duration) string {
	unit := func(n time.Duration, word string) string {
		if n == 1 {
			return word
		}
		return fmt.Sprintf("%d %ss", n, word)
	}
	switch {
	case d <= 0:
		return "so often"
	case d%(24*time.Hour) == 0:
		return unit(d/(24*time.Hour), "day")
	case d%time.Hour == 0:
		return unit(d/time.Hour, "hour")
	case d >= time.Minute:
		return unit(d.Round(time.Minute)/time.Minute, "minute")
	}
	return unit(max(d.Round(time.Second)/time.Second, 1), "second")
}

// MediaBrowserTrigger is a task trigger as Emby and Jellyfin report it.
type MediaBrowserTrigger struct {
	Type           string `json:"Type"`
	TimeOfDayTicks int64  `json:"TimeOfDayTicks"`
	IntervalTicks  int64  `json:"IntervalTicks"`
	DayOfWeek      string `json:"DayOfWeek"`
}

// MediaBrowserSchedule describes the triggers of an Emby or Jellyfin task.
func MediaBrowserSchedule(in []MediaBrowserTrigger) string {
	const tick = 100 * time.Nanosecond
	out := make([]TaskTrigger, 0, len(in))
	for _, t := range in {
		m := int(time.Duration(t.TimeOfDayTicks) * tick / time.Minute)
		out = append(out, TaskTrigger{
			Kind:      strings.TrimSuffix(strings.ToLower(t.Type), "trigger"),
			TimeOfDay: fmt.Sprintf("%02d:%02d", m/60, m%60),
			Day:       t.DayOfWeek,
			Interval:  time.Duration(t.IntervalTicks) * tick,
		})
	}
	return DescribeSchedule(out)
}

// ActivitySeverity maps the log levels of the servers to info, warning or error.
func ActivitySeverity(level string) string {
	switch strings.ToLower(level) {
	case "warn", "warning":
		return "warning"
	case "error", "fatal", "critical":
		return "error"
	}
	return "info"
}

// OffsetCursor reads a cursor that is a plain offset ("" is the start).
func OffsetCursor(cursor string) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(cursor)
	if err != nil || n < 0 {
		return 0, &Error{Kind: ErrProtocol, Op: "activity log", Err: fmt.Errorf("invalid cursor")}
	}
	return n, nil
}

// NextOffset returns the cursor after a page of n entries at offset, or ""
// when that was the last page. total is 0 when the server did not report it.
func NextOffset(offset, n, limit, total int) string {
	if n == 0 || n < limit && total == 0 || total > 0 && offset+n >= total {
		return ""
	}
	return strconv.Itoa(offset + n)
}
