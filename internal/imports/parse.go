package imports

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// Options are the parse settings chosen before analysis.
type Options struct {
	// TimeZone is the IANA zone of the media server host, for sources that
	// store local times without an offset.
	TimeZone string `json:"time_zone,omitempty"`
	// Since (Unix ms) limits a server pull to newer plays. 0 = everything.
	Since int64 `json:"since,omitempty"`
	// CSV configures the generic CSV parser.
	CSV *CSVOptions `json:"csv,omitempty"`
}

// sink receives parsed rows. emit returning an error stops the parse.
type sink struct {
	emit   func(providers.HistoricalPlay) error
	rowErr func(row, msg string)
	// note records a file-level remark for the preview (may be nil).
	note func(string)
}

func (s sink) notef(format string, args ...any) {
	if s.note != nil {
		s.note(fmt.Sprintf(format, args...))
	}
}

type parseFunc func(ctx context.Context, r io.Reader, opt Options, loc *time.Location, s sink) error

func parserFor(k Kind) (parseFunc, error) {
	switch k {
	case KindWaywatchJSON:
		return parseWaywatchJSON, nil
	case KindWaywatchCSV:
		return parseWaywatchCSV, nil
	case KindJellystat:
		return parseJellystat, nil
	case KindPlaybackReporting:
		return parsePlaybackReportingTSV, nil
	case KindGenericCSV:
		return parseGenericCSV, nil
	case KindTautulli:
		return parseTautulli, nil
	}
	return nil, fmt.Errorf("no file parser for %q", k)
}

// Bounds that keep a malformed file from exhausting memory.
const (
	maxLineBytes  = 16 << 20 // one JSONL or TSV line
	maxFieldBytes = 64 << 10 // one CSV field kept as text
	maxRowErrors  = 200      // row errors kept for the preview
	maxLookup     = 500_000  // Jellystat item enrichment entries
)

// Earliest and latest acceptable start times.
var earliest = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// validate checks a parsed play before it is staged.
func validate(h *providers.HistoricalPlay, now time.Time) error {
	switch {
	case h.Key == "":
		return errors.New("no identifying key")
	case h.StartedAt.IsZero():
		return errors.New("no start time")
	case h.StartedAt.Before(earliest):
		return fmt.Errorf("start time %s is before 2000", h.StartedAt.UTC().Format(time.RFC3339))
	case h.StartedAt.After(now.Add(24 * time.Hour)):
		return fmt.Errorf("start time %s is in the future", h.StartedAt.UTC().Format(time.RFC3339))
	case !h.StoppedAt.IsZero() && h.StoppedAt.Before(h.StartedAt):
		return errors.New("stop time is before the start time")
	case h.WatchedMS < 0:
		return errors.New("negative watched time")
	case h.WatchedMS > 7*24*3600*1000:
		return errors.New("watched time is longer than a week")
	case h.PausedMS != nil && *h.PausedMS < 0:
		return errors.New("negative paused time")
	case h.Item.DurationMS < 0:
		return errors.New("negative media duration")
	case h.Item.Title == "" && h.Item.ID == "":
		return errors.New("no title or item id")
	}
	if h.Method == "" {
		h.Method = providers.MethodUnknown
	}
	h.Item.Title = clean(h.Item.Title, 500)
	h.Item.SeriesTitle = clean(h.Item.SeriesTitle, 500)
	h.UserName = clean(h.UserName, 200)
	h.Client = clean(h.Client, 200)
	h.DeviceName = clean(h.DeviceName, 200)
	return nil
}

// clean trims, bounds and repairs text so it is safe to store and display.
func clean(s string, n int) string {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	s = strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' {
			return -1
		}
		return r
	}, s)
	if len(s) > n {
		s = s[:n]
		for !utf8.ValidString(s) && len(s) > 0 {
			s = s[:len(s)-1]
		}
	}
	return s
}

// lineReader yields lines of at most maxLineBytes, without the line ending.
type lineReader struct {
	sc   *bufio.Scanner
	line int64
}

func newLineReader(r io.Reader) *lineReader {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), maxLineBytes)
	return &lineReader{sc: sc}
}

func (l *lineReader) next() (string, bool) {
	if !l.sc.Scan() {
		return "", false
	}
	l.line++
	return strings.TrimSuffix(l.sc.Text(), "\r"), true
}

func (l *lineReader) err() error {
	if errors.Is(l.sc.Err(), bufio.ErrTooLong) {
		return fmt.Errorf("line %d is longer than %d MiB", l.line+1, maxLineBytes>>20)
	}
	return l.sc.Err()
}

// skipJSONValue consumes the next JSON value from dec without keeping it.
func skipJSONValue(dec *json.Decoder) error {
	depth := 0
	for {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		if d, ok := t.(json.Delim); ok {
			switch d {
			case '{', '[':
				depth++
			case '}', ']':
				depth--
			}
		}
		if depth == 0 {
			return nil
		}
	}
}

// expectDelim reads the next token and checks it is the delimiter want.
func expectDelim(dec *json.Decoder, want json.Delim) error {
	t, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := t.(json.Delim); !ok || d != want {
		return fmt.Errorf("expected %q, found %v", want, t)
	}
	return nil
}

func ptrInt64(v int64) *int64 { return &v }

// countingReader tracks bytes read, for progress.
type countingReader struct {
	r io.Reader
	n *atomic.Int64
}

func (c countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err
}
