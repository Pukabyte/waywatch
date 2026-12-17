package promtext

import (
	"strings"
	"testing"
)

// FuzzParse feeds arbitrary text to the parser used on responses from
// external services. It must not panic, must honour the sample bound and
// must only return names and labels that are valid.
func FuzzParse(f *testing.F) {
	for _, s := range []string{
		"# HELP up Up.\n# TYPE up gauge\nup{job=\"a\"} 1\n",
		"x_total{a=\"\\\"\\n\\\\\"} +Inf 123\n",
		"# TYPE x counter\nx 1\nx 2\n",
		"a{b=\"c\",} NaN\n", "{} 1\n", "a{=\"\"} 1\n", "a 1e999999\n",
	} {
		f.Add(s, false)
		f.Add(s, true)
	}
	f.Fuzz(func(t *testing.T, in string, strict bool) {
		samples, _, err := Parse(strings.NewReader(in), strict, 50)
		if err != nil {
			return
		}
		if len(samples) > 50 {
			t.Fatalf("%d samples, bound is 50", len(samples))
		}
		for _, s := range samples {
			if !ValidMetricName(s.Name) {
				t.Fatalf("invalid metric name %q accepted", s.Name)
			}
			for _, l := range s.Labels {
				if !labelName.MatchString(l.Name) {
					t.Fatalf("invalid label name %q accepted", l.Name)
				}
			}
		}
	})
}
