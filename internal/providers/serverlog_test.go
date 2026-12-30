package providers

import (
	"testing"
	"time"
)

func TestDescribeSchedule(t *testing.T) {
	for _, c := range []struct {
		in   []TaskTrigger
		want string
	}{
		{nil, "Only when started by hand"},
		{[]TaskTrigger{{Kind: "interval", Interval: 24 * time.Hour}}, "Every day"},
		{[]TaskTrigger{{Kind: "interval", Interval: 90 * time.Minute}}, "Every 90 minutes"},
		{[]TaskTrigger{{Kind: "weekly", Day: "Sunday", TimeOfDay: "02:30"}, {Kind: "startup"}}, "Every Sunday at 02:30, at startup"},
		{[]TaskTrigger{{Kind: "systemevent"}}, "Other"},
	} {
		if got := DescribeSchedule(c.in); got != c.want {
			t.Errorf("DescribeSchedule(%+v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestNextOffset(t *testing.T) {
	for _, c := range []struct {
		offset, n, limit, total int
		want                    string
	}{
		{0, 50, 50, 120, "50"},
		{100, 20, 50, 120, ""},
		{0, 50, 50, 0, "50"}, // no total: a full page may have more
		{50, 20, 50, 0, ""},
		{50, 0, 50, 120, ""},
	} {
		if got := NextOffset(c.offset, c.n, c.limit, c.total); got != c.want {
			t.Errorf("NextOffset(%+v) = %q, want %q", c, got, c.want)
		}
	}
}
