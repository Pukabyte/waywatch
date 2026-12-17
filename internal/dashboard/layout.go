package dashboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
)

// Item is one widget placed on a dashboard.
type Item struct {
	// Key identifies this placement; the same widget type may appear more
	// than once with different settings.
	Key      string         `json:"key"`
	Type     string         `json:"type"`
	Size     string         `json:"size"`
	Settings map[string]any `json:"settings,omitempty"`
}

// Layout is an ordered list of widgets. Order is reading order: left to
// right, top to bottom.
type Layout struct {
	Version int    `json:"version"`
	Widgets []Item `json:"widgets"`
}

// ValidationError is a layout the server refuses; Msg is safe to show.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error {
	return &ValidationError{Msg: fmt.Sprintf(format, a...)}
}

var keyPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// Parse decodes and validates a layout. Unknown fields, unknown widget
// types, unsupported sizes, unknown settings and out-of-range values are
// refused, as is a document larger than MaxBytes.
func Parse(raw []byte) (Layout, error) {
	if len(raw) > MaxBytes {
		return Layout{}, invalid("The layout is larger than %d bytes.", MaxBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	var l Layout
	if err := dec.Decode(&l); err != nil {
		return Layout{}, invalid("Invalid layout JSON: %v", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return Layout{}, invalid("Invalid layout JSON: unexpected data after the layout.")
	}
	if err := l.normalize(); err != nil {
		return Layout{}, err
	}
	return l, nil
}

// normalize validates l in place and converts setting values to their
// canonical types (int64 for numbers, string for enums).
func (l *Layout) normalize() error {
	if l.Version != LayoutVersion {
		return invalid("Unsupported layout version %d; expected %d.", l.Version, LayoutVersion)
	}
	if l.Widgets == nil {
		l.Widgets = []Item{}
	}
	if len(l.Widgets) > MaxWidgets {
		return invalid("A dashboard can hold at most %d widgets.", MaxWidgets)
	}
	seen := make(map[string]bool, len(l.Widgets))
	for i := range l.Widgets {
		w := &l.Widgets[i]
		if !keyPattern.MatchString(w.Key) {
			return invalid("Widget %d: the key must be 1 to 32 lowercase letters, digits or hyphens.", i+1)
		}
		if seen[w.Key] {
			return invalid("Widget %d: the key %q is used twice.", i+1, w.Key)
		}
		seen[w.Key] = true
		spec, ok := Catalog.Widgets[w.Type]
		if !ok {
			return invalid("Widget %d: unknown widget type %q.", i+1, w.Type)
		}
		if !slices.Contains(spec.Sizes, w.Size) {
			return invalid("Widget %d (%s): size %q is not supported; use one of %v.", i+1, w.Type, w.Size, spec.Sizes)
		}
		if len(w.Settings) == 0 {
			w.Settings = nil
			continue
		}
		for name, v := range w.Settings {
			st, ok := spec.Settings[name]
			if !ok {
				return invalid("Widget %d (%s): unknown setting %q.", i+1, w.Type, name)
			}
			cv, err := st.check(v)
			if err != nil {
				return invalid("Widget %d (%s): setting %q %s.", i+1, w.Type, name, err.Error())
			}
			w.Settings[name] = cv
		}
	}
	return nil
}

// check validates one setting value and returns it in canonical form.
func (s Setting) check(v any) (any, error) {
	switch s.Type {
	case SettingEnum:
		str, ok := v.(string)
		if !ok || !slices.Contains(s.Values, str) {
			return nil, fmt.Errorf("must be one of %v", s.Values)
		}
		return str, nil
	case SettingInt:
		n, ok := integer(v)
		if !ok || n < int64(s.Min) || n > int64(s.Max) {
			return nil, fmt.Errorf("must be a whole number from %d to %d", s.Min, s.Max)
		}
		return n, nil
	case SettingServer:
		n, ok := integer(v)
		if !ok || n <= 0 || n > 1<<53 {
			return nil, fmt.Errorf("must be a server id")
		}
		return n, nil
	}
	return nil, fmt.Errorf("has an unknown type")
}

// integer accepts whole JSON numbers only.
func integer(v any) (int64, bool) {
	switch n := v.(type) {
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return i, true
		}
		f, err := n.Float64()
		if err != nil || f != math.Trunc(f) || math.Abs(f) > 1<<53 {
			return 0, false
		}
		return int64(f), true
	case float64:
		if n != math.Trunc(n) || math.Abs(n) > 1<<53 {
			return 0, false
		}
		return int64(n), true
	case int64:
		return n, true
	case int:
		return int64(n), true
	}
	return 0, false
}

// Encode returns the canonical JSON of a validated layout.
func (l Layout) Encode() ([]byte, error) {
	b, err := json.Marshal(l)
	if err != nil {
		return nil, err
	}
	if len(b) > MaxBytes {
		return nil, invalid("The layout is larger than %d bytes.", MaxBytes)
	}
	return b, nil
}
