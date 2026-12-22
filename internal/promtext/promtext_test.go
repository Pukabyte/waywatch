package promtext

import (
	"math"
	"strings"
	"testing"
)

func TestWriterEscapesAndParsesBack(t *testing.T) {
	e := NewExposition()
	g := e.Gauge("x_info", "Help with a backslash \\ and\na newline")
	g.Add(1, "name", "quote \" back\\slash\nnewline", "bad_utf8", "a\xffb")
	e.Counter("x_total", "Counter").Add(math.Inf(1))
	e.Gauge("x_empty", "Never written")
	e.Gauge("x_nan", "NaN").Add(math.NaN())
	var b strings.Builder
	if _, err := e.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if strings.Contains(out, "x_empty") {
		t.Fatal("families without samples must be omitted")
	}
	want := `x_info{name="quote \" back\\slash\nnewline",bad_utf8="a` + "\uFFFD" + `b"} 1`
	if !strings.Contains(out, want) {
		t.Fatalf("escaping:\n%s", out)
	}
	if !strings.Contains(out, "# HELP x_info Help with a backslash \\\\ and\\na newline\n") {
		t.Fatalf("help escaping:\n%s", out)
	}
	samples, fams, err := Parse(strings.NewReader(out), true, 0)
	if err != nil {
		t.Fatalf("strict parse: %v\n%s", err, out)
	}
	if len(samples) != 3 || fams["x_total"].Type != "counter" {
		t.Fatalf("samples %v fams %v", samples, fams)
	}
	if samples[0].Label("name") != "quote \" back\\slash\nnewline" {
		t.Fatalf("round trip %q", samples[0].Label("name"))
	}
	if !math.IsInf(samples[1].Value, 1) || !math.IsNaN(samples[2].Value) {
		t.Fatalf("special values %v", samples)
	}
}

func TestWriterRejectsMisuse(t *testing.T) {
	for name, f := range map[string]func(){
		"counter without _total": func() { NewExposition().Counter("x", "h") },
		"bad metric name":        func() { NewExposition().Gauge("1x", "h") },
		"bad label name":         func() { NewExposition().Gauge("x", "h").Add(1, "a-b", "v") },
		"odd labels":             func() { NewExposition().Gauge("x", "h").Add(1, "a") },
		"type change": func() {
			e := NewExposition()
			e.Gauge("x_total", "h")
			e.Counter("x_total", "h")
		},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: expected a panic", name)
				}
			}()
			f()
		}()
	}
}

func TestHistogramWritesStrictPrometheusSeries(t *testing.T) {
	e := NewExposition()
	e.Family("x_seconds", "histogram", "Histogram").AddHistogram(.13, 3, []float64{.05, .1}, []uint64{1, 2}, "source", "api")
	var b strings.Builder
	if _, err := e.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	samples, families, err := Parse(strings.NewReader(b.String()), true, 0)
	if err != nil {
		t.Fatalf("strict parse: %v\n%s", err, b.String())
	}
	if families["x_seconds"].Type != "histogram" || len(samples) != 5 {
		t.Fatalf("families=%v samples=%v", families, samples)
	}
	if samples[2].Name != "x_seconds_bucket" || samples[2].Label("le") != "+Inf" || samples[2].Value != 3 {
		t.Fatalf("infinite bucket=%+v", samples[2])
	}
}

func TestStrictParserRejectsMalformedExpositions(t *testing.T) {
	bad := map[string]string{
		"no metadata":     "x 1\n",
		"duplicate":       "# HELP x h\n# TYPE x gauge\nx{a=\"1\"} 1\nx{a=\"1\"} 2\n",
		"split family":    "# HELP x h\n# TYPE x gauge\nx 1\n# HELP y h\n# TYPE y gauge\ny 1\nx{a=\"2\"} 1\n",
		"counter name":    "# HELP x h\n# TYPE x counter\nx 1\n",
		"unquoted label":  "# HELP x h\n# TYPE x gauge\nx{a=1} 1\n",
		"bad escape":      "# HELP x h\n# TYPE x gauge\nx{a=\"\\t\"} 1\n",
		"bad value":       "# HELP x h\n# TYPE x gauge\nx one\n",
		"unknown type":    "# HELP x h\n# TYPE x thing\nx 1\n",
		"duplicate label": "# HELP x h\n# TYPE x gauge\nx{a=\"1\",a=\"2\"} 1\n",
	}
	for name, in := range bad {
		if _, _, err := Parse(strings.NewReader(in), true, 0); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Lenient mode reads third-party output with timestamps and no metadata.
	s, _, err := Parse(strings.NewReader("# a comment\nup{job=\"x\"} 1 1700000000000\n"), false, 0)
	if err != nil || len(s) != 1 || s[0].Label("job") != "x" {
		t.Fatalf("lenient: %v %v", s, err)
	}
	if _, _, err := Parse(strings.NewReader("a 1\nb 2\nc 3\n"), false, 2); err == nil {
		t.Fatal("sample limit not enforced")
	}
}
