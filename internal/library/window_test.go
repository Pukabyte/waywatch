package library

import (
	"testing"
	"time"
)

func TestWindow(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 1, 1, h, m, 0, 0, time.UTC) }
	for _, c := range []struct {
		spec string
		t    time.Time
		open bool
	}{
		{"", at(12, 0), true},
		{"02:00-06:00", at(2, 0), true},
		{"02:00-06:00", at(5, 59), true},
		{"02:00-06:00", at(6, 0), false},
		{"02:00-06:00", at(1, 59), false},
		{"22:00-06:00", at(23, 30), true},
		{"22:00-06:00", at(3, 0), true},
		{"22:00-06:00", at(12, 0), false},
	} {
		w, err := ParseWindow(c.spec)
		if err != nil {
			t.Fatal(err)
		}
		if got := w.Open(c.t); got != c.open {
			t.Errorf("%q at %s: open=%v, want %v", c.spec, c.t.Format("15:04"), got, c.open)
		}
	}
	for _, bad := range []string{"2-6", "02:00", "25:00-06:00", "02:00-xx"} {
		if _, err := ParseWindow(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestNextLimit(t *testing.T) {
	for _, c := range []struct {
		cur, max int
		took     time.Duration
		want     int
	}{
		{200, 200, 5 * time.Second, 100},
		{30, 200, 20 * time.Second, 25},
		{25, 200, 20 * time.Second, 25},
		{100, 200, 100 * time.Millisecond, 150},
		{150, 200, 100 * time.Millisecond, 200},
		{100, 200, 2 * time.Second, 100},
		{2, 2, 5 * time.Second, 2}, // an explicit small size is never exceeded
	} {
		if got := nextLimit(c.cur, c.max, c.took); got != c.want {
			t.Errorf("nextLimit(%d, %d, %s) = %d, want %d", c.cur, c.max, c.took, got, c.want)
		}
	}
}
