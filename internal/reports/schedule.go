package reports

import (
	"time"
)

// Next returns the first scheduled time strictly after t. Times are local
// to the schedule's time zone. A time that does not exist on a daylight
// saving change day (for example 02:30 when clocks jump from 02:00 to
// 03:00) runs at the equivalent instant after the jump; a time that occurs
// twice runs once, at the first occurrence.
func (s Schedule) Next(t time.Time) time.Time {
	loc, err := LoadZone(s.Timezone)
	if err != nil {
		loc = time.UTC
	}
	hh, mm, err := parseClock(s.Time)
	if err != nil {
		hh, mm = 8, 0
	}
	lt := t.In(loc)
	// Walk forward day by day from the day before t (in case of a DST
	// shift), checking each candidate. At most ~62 days for monthly.
	day := time.Date(lt.Year(), lt.Month(), lt.Day()-1, 0, 0, 0, 0, loc)
	for i := 0; i < 400; i++ {
		d := time.Date(day.Year(), day.Month(), day.Day()+i, 0, 0, 0, 0, loc)
		if !s.matchesDay(d) {
			continue
		}
		c := time.Date(d.Year(), d.Month(), d.Day(), hh, mm, 0, 0, loc)
		if c.After(t) {
			return c
		}
	}
	return t.Add(24 * time.Hour) // unreachable with a valid schedule
}

func (s Schedule) matchesDay(d time.Time) bool {
	switch s.Frequency {
	case Weekly:
		wd := int(d.Weekday()) // Sunday = 0
		if wd == 0 {
			wd = 7
		}
		return wd == s.Weekday
	case Monthly:
		return d.Day() == s.DayOfMonth
	}
	return true
}

// Period is the time range a report covers.
type Period struct {
	From     time.Time `json:"from"`
	To       time.Time `json:"to"` // exclusive
	Timezone string    `json:"timezone"`
	Kind     RangeKind `json:"kind"`
	Label    string    `json:"label"`
}

// PeriodFor returns the calendar period of kind that ends at or before at,
// in loc: the previous day, the previous Monday–Sunday week, or the
// previous month.
func PeriodFor(kind RangeKind, at time.Time, loc *time.Location) Period {
	lt := at.In(loc)
	today := time.Date(lt.Year(), lt.Month(), lt.Day(), 0, 0, 0, 0, loc)
	var from, to time.Time
	switch kind {
	case PreviousWeek:
		wd := (int(today.Weekday()) + 6) % 7 // Monday = 0
		to = time.Date(today.Year(), today.Month(), today.Day()-wd, 0, 0, 0, 0, loc)
		from = time.Date(to.Year(), to.Month(), to.Day()-7, 0, 0, 0, 0, loc)
	case PreviousMonth:
		to = time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, loc)
		from = time.Date(to.Year(), to.Month()-1, 1, 0, 0, 0, 0, loc)
	default:
		kind = PreviousDay
		to = today
		from = time.Date(today.Year(), today.Month(), today.Day()-1, 0, 0, 0, 0, loc)
	}
	return Period{From: from, To: to, Timezone: loc.String(), Kind: kind, Label: periodLabel(kind, from, to)}
}

// previous returns the period of the same kind just before p.
func (p Period) previous(loc *time.Location) Period {
	return PeriodFor(p.Kind, p.From, loc)
}

func periodLabel(kind RangeKind, from, to time.Time) string {
	last := to.AddDate(0, 0, -1)
	switch kind {
	case PreviousWeek:
		if from.Year() != last.Year() {
			return from.Format("Mon 2 Jan 2006") + " – " + last.Format("Mon 2 Jan 2006")
		}
		return from.Format("Mon 2 Jan") + " – " + last.Format("Mon 2 Jan 2006")
	case PreviousMonth:
		return from.Format("January 2006")
	}
	return from.Format("Monday 2 January 2006")
}

// trendBucket picks the trend granularity for a period.
func trendBucket(kind RangeKind) string {
	if kind == PreviousDay {
		return "hour"
	}
	return "day"
}
