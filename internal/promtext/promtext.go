// Package promtext reads and writes the Prometheus text exposition format
// (version 0.0.4):
// https://prometheus.io/docs/instrumenting/exposition_formats/#text-based-format
//
// The writer is used by the /metrics endpoint; the strict parser validates
// that output in tests and reads Uptime Kuma's /metrics endpoint.
package promtext

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ContentType is the media type of the text format.
const ContentType = "text/plain; version=0.0.4; charset=utf-8"

// Label is one label pair.
type Label struct{ Name, Value string }

// Sample is one parsed sample line.
type Sample struct {
	Name   string
	Labels []Label
	Value  float64
}

// Label returns the value of label name ("" when absent).
func (s Sample) Label(name string) string {
	for _, l := range s.Labels {
		if l.Name == name {
			return l.Value
		}
	}
	return ""
}

// Family is the metadata of one metric family.
type Family struct {
	Name, Help, Type string
}

var (
	metricName = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*$`)
	labelName  = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
)

// ValidMetricName reports whether s is a legal metric name.
func ValidMetricName(s string) bool { return metricName.MatchString(s) }

// ValidLabelName reports whether s is a legal label name.
func ValidLabelName(s string) bool { return labelName.MatchString(s) && !strings.HasPrefix(s, "__") }

// MaxLine bounds the length of one line read by Parse.
const MaxLine = 64 << 10

// Parse reads the text format. In strict mode it also enforces what the
// format requires of a well-formed exposition: one HELP and TYPE per family
// before its samples, known types, no duplicate series, families not split,
// and counter names ending in _total. maxSamples bounds the result.
func Parse(r io.Reader, strict bool, maxSamples int) ([]Sample, map[string]Family, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), MaxLine)
	fams := map[string]Family{}
	var out []Sample
	seen := map[string]bool{}
	done := map[string]bool{} // families whose samples have ended
	current := ""
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			fields := strings.SplitN(strings.TrimSpace(line[1:]), " ", 3)
			if len(fields) < 2 || (fields[0] != "HELP" && fields[0] != "TYPE") {
				continue // comment
			}
			name := fields[1]
			if !ValidMetricName(name) {
				return nil, nil, fmt.Errorf("line %d: invalid metric name %q", lineNo, name)
			}
			f := fams[name]
			f.Name = name
			rest := ""
			if len(fields) == 3 {
				rest = fields[2]
			}
			if fields[0] == "HELP" {
				if strict && f.Help != "" {
					return nil, nil, fmt.Errorf("line %d: second HELP for %s", lineNo, name)
				}
				f.Help = unescapeHelp(rest)
			} else {
				if strict && f.Type != "" {
					return nil, nil, fmt.Errorf("line %d: second TYPE for %s", lineNo, name)
				}
				if !slices.Contains([]string{"counter", "gauge", "histogram", "summary", "untyped"}, rest) {
					return nil, nil, fmt.Errorf("line %d: unknown type %q", lineNo, rest)
				}
				if strict && rest == "counter" && !strings.HasSuffix(name, "_total") {
					return nil, nil, fmt.Errorf("line %d: counter %s should end in _total", lineNo, name)
				}
				f.Type = rest
			}
			if strict && done[name] {
				return nil, nil, fmt.Errorf("line %d: metadata for %s after its samples", lineNo, name)
			}
			fams[name] = f
			continue
		}
		s, err := parseSample(line)
		if err != nil {
			return nil, nil, fmt.Errorf("line %d: %w", lineNo, err)
		}
		if strict {
			fam := familyOf(s.Name, fams)
			f, ok := fams[fam]
			if !ok || f.Type == "" || f.Help == "" {
				return nil, nil, fmt.Errorf("line %d: sample %s without HELP and TYPE", lineNo, s.Name)
			}
			if fam != current {
				if done[fam] {
					return nil, nil, fmt.Errorf("line %d: family %s is split", lineNo, fam)
				}
				if current != "" {
					done[current] = true
				}
				current = fam
			}
			key := seriesKey(s)
			if seen[key] {
				return nil, nil, fmt.Errorf("line %d: duplicate series %s", lineNo, key)
			}
			seen[key] = true
		}
		if maxSamples > 0 && len(out) >= maxSamples {
			return nil, nil, fmt.Errorf("more than %d samples", maxSamples)
		}
		out = append(out, s)
	}
	if err := sc.Err(); err != nil {
		return nil, nil, err
	}
	return out, fams, nil
}

// familyOf maps histogram/summary sample names to their family.
func familyOf(name string, fams map[string]Family) string {
	if _, ok := fams[name]; ok {
		return name
	}
	for _, suf := range []string{"_bucket", "_sum", "_count"} {
		if base, ok := strings.CutSuffix(name, suf); ok {
			if f, ok := fams[base]; ok && (f.Type == "histogram" || f.Type == "summary") {
				return base
			}
		}
	}
	return name
}

func seriesKey(s Sample) string {
	ls := append([]Label(nil), s.Labels...)
	slices.SortFunc(ls, func(a, b Label) int { return strings.Compare(a.Name, b.Name) })
	var b strings.Builder
	b.WriteString(s.Name)
	for _, l := range ls {
		b.WriteString("|" + l.Name + "=" + l.Value)
	}
	return b.String()
}

func parseSample(line string) (Sample, error) {
	var s Sample
	i := 0
	for i < len(line) && line[i] != '{' && line[i] != ' ' && line[i] != '\t' {
		i++
	}
	s.Name = line[:i]
	if !ValidMetricName(s.Name) {
		return s, fmt.Errorf("invalid metric name %q", s.Name)
	}
	if i < len(line) && line[i] == '{' {
		i++
		names := map[string]bool{}
		for {
			for i < len(line) && line[i] == ' ' {
				i++
			}
			if i < len(line) && line[i] == '}' {
				i++
				break
			}
			j := i
			for j < len(line) && line[j] != '=' {
				j++
			}
			if j >= len(line) {
				return s, errors.New("unterminated label set")
			}
			name := strings.TrimSpace(line[i:j])
			if !labelName.MatchString(name) {
				return s, fmt.Errorf("invalid label name %q", name)
			}
			if names[name] {
				return s, fmt.Errorf("duplicate label %q", name)
			}
			names[name] = true
			i = j + 1
			if i >= len(line) || line[i] != '"' {
				return s, errors.New("label value must be quoted")
			}
			i++
			var v strings.Builder
			closed := false
			for i < len(line) {
				c := line[i]
				if c == '\\' {
					if i+1 >= len(line) {
						return s, errors.New("dangling escape")
					}
					switch line[i+1] {
					case '\\':
						v.WriteByte('\\')
					case '"':
						v.WriteByte('"')
					case 'n':
						v.WriteByte('\n')
					default:
						return s, fmt.Errorf("invalid escape \\%c", line[i+1])
					}
					i += 2
					continue
				}
				if c == '"' {
					closed = true
					i++
					break
				}
				v.WriteByte(c)
				i++
			}
			if !closed {
				return s, errors.New("unterminated label value")
			}
			s.Labels = append(s.Labels, Label{name, v.String()})
			for i < len(line) && line[i] == ' ' {
				i++
			}
			if i < len(line) && line[i] == ',' {
				i++
			}
		}
	}
	rest := strings.Fields(line[i:])
	if len(rest) < 1 || len(rest) > 2 {
		return s, errors.New("expected a value and an optional timestamp")
	}
	v, err := ParseValue(rest[0])
	if err != nil {
		return s, err
	}
	s.Value = v
	if len(rest) == 2 {
		if _, err := strconv.ParseInt(rest[1], 10, 64); err != nil {
			return s, fmt.Errorf("invalid timestamp %q", rest[1])
		}
	}
	return s, nil
}

// ParseValue parses a sample value, including NaN and ±Inf.
func ParseValue(s string) (float64, error) {
	switch s {
	case "NaN":
		return math.NaN(), nil
	case "+Inf":
		return math.Inf(1), nil
	case "-Inf":
		return math.Inf(-1), nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid value %q", s)
	}
	return v, nil
}

func unescapeHelp(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case '\\':
				b.WriteByte('\\')
				i++
				continue
			case 'n':
				b.WriteByte('\n')
				i++
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
