package reports

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// fmtInt formats n with thousands separators.
func fmtInt(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// fmtDuration renders milliseconds as "31h 20m", "45m" or "0m".
func fmtDuration(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	d := time.Duration(ms) * time.Millisecond
	h := int64(d.Hours())
	m := int64(d.Minutes()) % 60
	if h > 0 {
		return fmt.Sprintf("%sh %02dm", fmtInt(h), m)
	}
	return fmt.Sprintf("%dm", m)
}

// fmtBytes renders a byte count with decimal (SI) units.
func fmtBytes(b int64) string {
	if b < 1000 {
		return fmt.Sprintf("%d B", b)
	}
	units := []string{"kB", "MB", "GB", "TB", "PB"}
	v := float64(b)
	i := -1
	for v >= 1000 && i < len(units)-1 {
		v /= 1000
		i++
	}
	if v >= 100 {
		return fmt.Sprintf("%.0f %s", v, units[i])
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

// pctOf returns part/total as a percentage, or -1 when total is 0.
func pctOf(part, total int64) float64 {
	if total <= 0 {
		return -1
	}
	return float64(part) / float64(total) * 100
}

// fmtPct renders a percentage; negative means "not available".
func fmtPct(v float64) string {
	switch {
	case v < 0 || math.IsNaN(v):
		return "–"
	case v > 0 && v < 0.5:
		return "<1%"
	case v >= 99.95 && v < 100:
		return "99.9%"
	case v < 10 && v != math.Trunc(v):
		return fmt.Sprintf("%.1f%%", v)
	}
	return fmt.Sprintf("%.0f%%", v)
}

// fmtUptime keeps one decimal place, which matters for availability.
func fmtUptime(v *float64) string {
	if v == nil {
		return "no checks"
	}
	if *v >= 99.95 && *v < 100 {
		return "99.9%"
	}
	return fmt.Sprintf("%.1f%%", *v)
}

// fmtDelta compares cur with prev: "+5 (+12%)", "−3 (−20%)", "no change"
// or "new" when there was nothing before.
func fmtDelta(cur, prev int64, dur bool) string {
	if cur == prev {
		return "no change"
	}
	diff := cur - prev
	sign := "+"
	if diff < 0 {
		sign = "−"
		diff = -diff
	}
	v := fmtInt(diff)
	if dur {
		v = fmtDuration(diff)
	}
	if prev <= 0 {
		return sign + v + " (none before)"
	}
	return fmt.Sprintf("%s%s (%s%.0f%%)", sign, v, sign, math.Abs(float64(cur-prev))/float64(prev)*100)
}

func fmtMbps(v *float64) string {
	if v == nil {
		return "–"
	}
	return fmt.Sprintf("%.1f Mbit/s", *v)
}

func fmtLatency(v *float64) string {
	if v == nil {
		return "–"
	}
	return fmt.Sprintf("%.0f ms", *v)
}

// methodLabel names a playback method.
func methodLabel(m string) string {
	switch m {
	case "direct_play":
		return "Direct play"
	case "direct_stream":
		return "Direct stream"
	case "transcode":
		return "Transcode"
	}
	return "Unknown"
}

// humanize turns snake_case or CamelCase identifiers (transcode reasons)
// into words.
func humanize(s string) string {
	if s == "" {
		return s
	}
	s = strings.ReplaceAll(s, "_", " ")
	var b strings.Builder
	prevLower := false
	for _, r := range s {
		isUpper := r >= 'A' && r <= 'Z'
		if isUpper && prevLower {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
		prevLower = r >= 'a' && r <= 'z'
	}
	out := strings.ToLower(b.String())
	return strings.ToUpper(out[:1]) + out[1:]
}

// csvSafe neutralizes spreadsheet formula injection in user-controlled
// text (titles, user names, client names).
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
