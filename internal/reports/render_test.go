package reports

import "testing"

func TestMovieTitleDoesNotRepeatTheYear(t *testing.T) {
	y := 2025
	for _, tc := range []struct {
		title string
		year  *int
		want  string
	}{
		{"Late Arrival", &y, "Late Arrival (2025)"},
		{"Late Arrival (2025)", &y, "Late Arrival (2025)"},
		{"Late Arrival", nil, "Late Arrival"},
	} {
		if got := movieTitle(tc.title, tc.year); got != tc.want {
			t.Errorf("movieTitle(%q) = %q, want %q", tc.title, got, tc.want)
		}
	}
}
