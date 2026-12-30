package library

import (
	"fmt"
	"strings"
	"time"
)

// Window is a daily span of local time in which complete passes may run. The
// zero value is always open. A span may wrap midnight (22:00-06:00).
type Window struct{ start, end int } // minutes after midnight; start == end means always open

// ParseWindow reads "HH:MM-HH:MM". An empty string is an always-open window.
func ParseWindow(s string) (Window, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Window{}, nil
	}
	a, b, ok := strings.Cut(s, "-")
	if !ok {
		return Window{}, fmt.Errorf("window %q: want HH:MM-HH:MM", s)
	}
	start, err := time.Parse("15:04", strings.TrimSpace(a))
	if err != nil {
		return Window{}, fmt.Errorf("window %q: %w", s, err)
	}
	end, err := time.Parse("15:04", strings.TrimSpace(b))
	if err != nil {
		return Window{}, fmt.Errorf("window %q: %w", s, err)
	}
	return Window{start.Hour()*60 + start.Minute(), end.Hour()*60 + end.Minute()}, nil
}

// Open reports whether t, in its own location, lies inside the window.
func (w Window) Open(t time.Time) bool {
	if w.start == w.end {
		return true
	}
	m := t.Hour()*60 + t.Minute()
	if w.start < w.end {
		return m >= w.start && m < w.end
	}
	return m >= w.start || m < w.end
}
