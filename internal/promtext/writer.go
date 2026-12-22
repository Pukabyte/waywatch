package promtext

import (
	"io"
	"math"
	"strconv"
	"strings"
)

// Exposition collects metric families and writes them in the text format.
// Families are written in the order they were added, each with its HELP and
// TYPE lines followed by all of its samples. Families without samples are
// omitted.
type Exposition struct {
	fams  []*Fam
	index map[string]*Fam
}

// Fam is one metric family being built.
type Fam struct {
	name, typ, help string
	samples         []sample
}

type sample struct {
	name   string
	labels []Label
	value  float64
}

// NewExposition creates an empty exposition.
func NewExposition() *Exposition { return &Exposition{index: map[string]*Fam{}} }

// Family returns the family name, creating it with the given type and help
// text on first use. It panics on an invalid name or a type mismatch, which
// are programming errors.
func (e *Exposition) Family(name, typ, help string) *Fam {
	if f, ok := e.index[name]; ok {
		if f.typ != typ {
			panic("promtext: family " + name + " redeclared as " + typ)
		}
		return f
	}
	if !ValidMetricName(name) {
		panic("promtext: invalid metric name " + name)
	}
	if typ == "counter" && !strings.HasSuffix(name, "_total") {
		panic("promtext: counter " + name + " must end in _total")
	}
	f := &Fam{name: name, typ: typ, help: help}
	e.fams = append(e.fams, f)
	e.index[name] = f
	return f
}

// Gauge is shorthand for Family(name, "gauge", help).
func (e *Exposition) Gauge(name, help string) *Fam { return e.Family(name, "gauge", help) }

// Counter is shorthand for Family(name, "counter", help).
func (e *Exposition) Counter(name, help string) *Fam { return e.Family(name, "counter", help) }

// Add appends a sample. labels alternate name, value.
func (f *Fam) Add(v float64, labels ...string) {
	if len(labels)%2 != 0 {
		panic("promtext: odd number of label arguments for " + f.name)
	}
	ls := make([]Label, 0, len(labels)/2)
	for i := 0; i < len(labels); i += 2 {
		if !ValidLabelName(labels[i]) {
			panic("promtext: invalid label name " + labels[i])
		}
		ls = append(ls, Label{labels[i], labels[i+1]})
	}
	f.samples = append(f.samples, sample{labels: ls, value: v})
}

// AddLabels appends a sample with prepared labels.
func (f *Fam) AddLabels(v float64, labels []Label) {
	f.samples = append(f.samples, sample{labels: append([]Label(nil), labels...), value: v})
}

// AddHistogram appends one complete histogram series. buckets are cumulative
// counts for the matching finite bounds; the +Inf bucket is derived from
// count. labels alternate name, value and are copied before adding le.
func (f *Fam) AddHistogram(sum float64, count uint64, bounds []float64, buckets []uint64, labels ...string) {
	if f.typ != "histogram" {
		panic("promtext: AddHistogram on " + f.typ)
	}
	if len(bounds) != len(buckets) {
		panic("promtext: histogram bounds and buckets differ")
	}
	base := labelsOf(f.name, labels)
	for i, bound := range bounds {
		ls := append(append([]Label(nil), base...), Label{"le", FormatValue(bound)})
		f.samples = append(f.samples, sample{name: f.name + "_bucket", labels: ls, value: float64(buckets[i])})
	}
	inf := append(append([]Label(nil), base...), Label{"le", "+Inf"})
	f.samples = append(f.samples, sample{name: f.name + "_bucket", labels: inf, value: float64(count)})
	f.samples = append(f.samples, sample{name: f.name + "_sum", labels: base, value: sum})
	f.samples = append(f.samples, sample{name: f.name + "_count", labels: base, value: float64(count)})
}

func labelsOf(name string, labels []string) []Label {
	if len(labels)%2 != 0 {
		panic("promtext: odd number of label arguments for " + name)
	}
	ls := make([]Label, 0, len(labels)/2)
	for i := 0; i < len(labels); i += 2 {
		if !ValidLabelName(labels[i]) {
			panic("promtext: invalid label name " + labels[i])
		}
		ls = append(ls, Label{labels[i], labels[i+1]})
	}
	return ls
}

// WriteTo writes the exposition.
func (e *Exposition) WriteTo(w io.Writer) (int64, error) {
	var b strings.Builder
	for _, f := range e.fams {
		if len(f.samples) == 0 {
			continue
		}
		b.WriteString("# HELP ")
		b.WriteString(f.name)
		b.WriteByte(' ')
		b.WriteString(escapeHelp(f.help))
		b.WriteString("\n# TYPE ")
		b.WriteString(f.name)
		b.WriteByte(' ')
		b.WriteString(f.typ)
		b.WriteByte('\n')
		for _, s := range f.samples {
			name := s.name
			if name == "" {
				name = f.name
			}
			b.WriteString(name)
			if len(s.labels) > 0 {
				b.WriteByte('{')
				for i, l := range s.labels {
					if i > 0 {
						b.WriteByte(',')
					}
					b.WriteString(l.Name)
					b.WriteString(`="`)
					b.WriteString(escapeLabel(l.Value))
					b.WriteByte('"')
				}
				b.WriteByte('}')
			}
			b.WriteByte(' ')
			b.WriteString(FormatValue(s.value))
			b.WriteByte('\n')
		}
	}
	n, err := io.WriteString(w, b.String())
	return int64(n), err
}

// FormatValue formats a sample value.
func FormatValue(v float64) string {
	switch {
	case math.IsNaN(v):
		return "NaN"
	case math.IsInf(v, 1):
		return "+Inf"
	case math.IsInf(v, -1):
		return "-Inf"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
var helpEscaper = strings.NewReplacer(`\`, `\\`, "\n", `\n`)

func escapeLabel(s string) string { return labelEscaper.Replace(strings.ToValidUTF8(s, "�")) }
func escapeHelp(s string) string  { return helpEscaper.Replace(strings.ToValidUTF8(s, "�")) }
