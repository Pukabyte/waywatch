package imports

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

const genericSource = "csv"

// CSVOptions configure the generic CSV parser. Columns maps a field name
// (see GenericFields) to a header in the file.
type CSVOptions struct {
	Delimiter    string            `json:"delimiter"`     // ",", ";", "\t" or "|"
	TimeFormat   string            `json:"time_format"`   // rfc3339, local, unix_s, unix_ms
	DurationUnit string            `json:"duration_unit"` // s, ms, min
	Columns      map[string]string `json:"columns"`
}

// GenericField is a value the generic CSV parser can read.
type GenericField struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	Kind     string `json:"kind"` // time, duration, int, text
	Required bool   `json:"required,omitempty"`
	Help     string `json:"help,omitempty"`
}

// GenericFields lists the mappable fields in display order.
var GenericFields = []GenericField{
	{Name: "started_at", Label: "Start time", Kind: "time", Required: true},
	{Name: "stopped_at", Label: "Stop time", Kind: "time"},
	{Name: "watched", Label: "Watched time", Kind: "duration", Help: "Time spent playing, without pauses."},
	{Name: "paused", Label: "Paused time", Kind: "duration"},
	{Name: "media_duration", Label: "Media length", Kind: "duration"},
	{Name: "end_position", Label: "Stop position", Kind: "duration"},
	{Name: "user_id", Label: "User id", Kind: "text", Help: "The media server's own user id, if the file has it."},
	{Name: "user_name", Label: "User name", Kind: "text"},
	{Name: "title", Label: "Title", Kind: "text", Help: "Required unless an item id is mapped."},
	{Name: "item_id", Label: "Item id", Kind: "text", Help: "The media server's item id; improves duplicate detection."},
	{Name: "series_title", Label: "Series", Kind: "text"},
	{Name: "season", Label: "Season number", Kind: "int"},
	{Name: "episode", Label: "Episode number", Kind: "int"},
	{Name: "year", Label: "Year", Kind: "int"},
	{Name: "item_type", Label: "Media type", Kind: "text", Help: "movie, episode, track, audiobook, video or live TV."},
	{Name: "client", Label: "Client app", Kind: "text"},
	{Name: "device", Label: "Device", Kind: "text"},
	{Name: "play_method", Label: "Play method", Kind: "text", Help: "Direct play, direct stream or transcode."},
	{Name: "ip_address", Label: "Client address", Kind: "text"},
	{Name: "server", Label: "Server", Kind: "text", Help: "Only for files that span several servers."},
	{Name: "source_id", Label: "Row id", Kind: "text", Help: "A unique id per row; makes re-imports of the same file skip known rows."},
}

var genericFieldByName = func() map[string]GenericField {
	m := map[string]GenericField{}
	for _, f := range GenericFields {
		m[f.Name] = f
	}
	return m
}()

// ValidateCSV checks generic CSV options.
func (o *CSVOptions) Validate() error {
	if o == nil {
		return errors.New("map the CSV columns first")
	}
	if _, err := delimiterRune(o.Delimiter); err != nil {
		return err
	}
	switch o.TimeFormat {
	case "rfc3339", "local", "unix_s", "unix_ms":
	default:
		return errors.New("time_format must be rfc3339, local, unix_s or unix_ms")
	}
	switch o.DurationUnit {
	case "s", "ms", "min":
	default:
		return errors.New("duration_unit must be s, ms or min")
	}
	for f, col := range o.Columns {
		if _, ok := genericFieldByName[f]; !ok {
			return fmt.Errorf("unknown field %q", truncate(f, 40))
		}
		if len(col) > 200 {
			return errors.New("column name is too long")
		}
	}
	if o.Columns["started_at"] == "" {
		return errors.New("map a column to the start time")
	}
	if o.Columns["title"] == "" && o.Columns["item_id"] == "" {
		return errors.New("map a column to the title or the item id")
	}
	return nil
}

func delimiterRune(d string) (rune, error) {
	switch d {
	case ",", "":
		return ',', nil
	case ";":
		return ';', nil
	case "\t", "tab":
		return '\t', nil
	case "|":
		return '|', nil
	}
	return 0, errors.New("delimiter must be comma, semicolon, tab or |")
}

func newCSVReader(r io.Reader, delim rune) *csv.Reader {
	cr := csv.NewReader(r)
	cr.Comma = delim
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	cr.ReuseRecord = true
	return cr
}

func parseGenericCSV(ctx context.Context, r io.Reader, opt Options, loc *time.Location, s sink) error {
	o := opt.CSV
	if err := o.Validate(); err != nil {
		return err
	}
	delim, _ := delimiterRune(o.Delimiter)
	cr := newCSVReader(r, delim)
	header, err := cr.Read()
	if err != nil {
		return fmt.Errorf("read header: %w", err)
	}
	idx := map[string]int{}
	for i, h := range header {
		h = strings.TrimSpace(strings.TrimPrefix(h, "\ufeff"))
		if _, dup := idx[h]; !dup {
			idx[h] = i
		}
	}
	cols := map[string]int{}
	for field, name := range o.Columns {
		if name == "" {
			continue
		}
		i, ok := idx[name]
		if !ok {
			return fmt.Errorf("column %q is not in the file's header", truncate(name, 60))
		}
		cols[field] = i
	}
	line := 1
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			return nil
		}
		line++
		where := "line " + strconv.Itoa(line)
		if err != nil {
			var pe *csv.ParseError
			if errors.As(err, &pe) {
				s.rowErr(where, pe.Err.Error())
				continue
			}
			return err
		}
		get := func(f string) string {
			i, ok := cols[f]
			if !ok || i >= len(rec) {
				return ""
			}
			v := strings.TrimSpace(rec[i])
			if len(v) > maxFieldBytes {
				v = v[:maxFieldBytes]
			}
			return v
		}
		h, err := genericRow(get, o, loc)
		if err != nil {
			s.rowErr(where, err.Error())
			continue
		}
		if err := s.emit(h); err != nil {
			return err
		}
	}
}

func genericRow(get func(string) string, o *CSVOptions, loc *time.Location) (providers.HistoricalPlay, error) {
	var h providers.HistoricalPlay
	var err error
	if h.StartedAt, err = parseCSVTime(get("started_at"), o.TimeFormat, loc); err != nil {
		return h, fmt.Errorf("start time: %w", err)
	}
	if v := get("stopped_at"); v != "" {
		if h.StoppedAt, err = parseCSVTime(v, o.TimeFormat, loc); err != nil {
			return h, fmt.Errorf("stop time: %w", err)
		}
	}
	dur := func(f string) (*int64, error) {
		v := get(f)
		if v == "" {
			return nil, nil
		}
		ms, err := parseCSVDuration(v, o.DurationUnit)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", genericFieldByName[f].Label, err)
		}
		return &ms, nil
	}
	var watched, media *int64
	if watched, err = dur("watched"); err != nil {
		return h, err
	}
	if h.PausedMS, err = dur("paused"); err != nil {
		return h, err
	}
	if media, err = dur("media_duration"); err != nil {
		return h, err
	}
	if h.EndPositionMS, err = dur("end_position"); err != nil {
		return h, err
	}
	switch {
	case watched != nil:
		h.WatchedMS = *watched
	case !h.StoppedAt.IsZero():
		// No watched column: wall-clock time minus pauses, flagged as derived.
		w := h.StoppedAt.Sub(h.StartedAt).Milliseconds()
		if h.PausedMS != nil {
			w -= *h.PausedMS
		}
		h.WatchedMS, h.WatchedApprox = max(w, 0), true
	}
	if media != nil {
		h.Item.DurationMS = *media
	}
	num := func(f string) (*int, error) {
		v := get(f)
		if v == "" {
			return nil, nil
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			return nil, fmt.Errorf("%s is not a whole number", genericFieldByName[f].Label)
		}
		return &n, nil
	}
	if h.Item.SeasonNumber, err = num("season"); err != nil {
		return h, err
	}
	if h.Item.EpisodeNumber, err = num("episode"); err != nil {
		return h, err
	}
	if h.Item.Year, err = num("year"); err != nil {
		return h, err
	}
	h.UserID, h.UserName = get("user_id"), get("user_name")
	h.Item.ID, h.Item.Title, h.Item.SeriesTitle = get("item_id"), get("title"), get("series_title")
	h.Item.Type = genericItemType(get("item_type"), h.Item.SeriesTitle != "" || h.Item.EpisodeNumber != nil)
	h.Client, h.DeviceName, h.RemoteAddress = get("client"), get("device"), get("ip_address")
	h.Method = genericMethod(get("play_method"))
	h.ServerKey, h.ServerName = get("server"), get("server")
	h.Source = genericSource
	if id := get("source_id"); id != "" {
		h.SourceID = id
		h.Key = "csv:id:" + id
	} else {
		sum := sha256.Sum256([]byte(strings.Join([]string{strconv.FormatInt(h.StartedAt.UnixMilli(), 10), h.UserID, h.UserName, h.Item.ID, h.Item.Title, h.ServerKey}, "\x1f")))
		h.Key = "csv:" + hex.EncodeToString(sum[:12])
	}
	return h, nil
}

var csvLocalLayouts = []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04", "2006-01-02T15:04", "2006/01/02 15:04:05", "2006/01/02 15:04"}

func parseCSVTime(v, format string, loc *time.Location) (time.Time, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}, errors.New("empty")
	}
	switch format {
	case "rfc3339":
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05Z07:00"} {
			if t, err := time.Parse(layout, v); err == nil {
				return t, nil
			}
		}
		return time.Time{}, fmt.Errorf("%q is not an RFC 3339 time with a time zone", truncate(v, 40))
	case "local":
		if loc == nil {
			loc = time.UTC
		}
		for _, layout := range csvLocalLayouts {
			if t, err := time.ParseInLocation(layout, v, loc); err == nil {
				return t, nil
			}
		}
		return time.Time{}, fmt.Errorf("%q is not a YYYY-MM-DD HH:MM[:SS] time", truncate(v, 40))
	case "unix_s", "unix_ms":
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || math.Abs(f) > 1e15 {
			return time.Time{}, fmt.Errorf("%q is not a Unix timestamp", truncate(v, 40))
		}
		if format == "unix_s" {
			return time.UnixMilli(int64(math.Round(f * 1000))).UTC(), nil
		}
		return time.UnixMilli(int64(math.Round(f))).UTC(), nil
	}
	return time.Time{}, errors.New("unknown time format")
}

// parseCSVDuration accepts a number in unit, or H:MM:SS / MM:SS.
func parseCSVDuration(v, unit string) (int64, error) {
	v = strings.TrimSpace(v)
	if strings.Contains(v, ":") {
		parts := strings.Split(v, ":")
		if len(parts) > 3 {
			return 0, fmt.Errorf("%q is not a duration", truncate(v, 30))
		}
		var total float64
		for _, p := range parts {
			n, err := strconv.ParseFloat(p, 64)
			if err != nil || n < 0 {
				return 0, fmt.Errorf("%q is not a duration", truncate(v, 30))
			}
			total = total*60 + n
		}
		return int64(math.Round(total * 1000)), nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f < 0 || math.IsNaN(f) || math.IsInf(f, 0) || f > 1e13 {
		return 0, fmt.Errorf("%q is not a duration", truncate(v, 30))
	}
	switch unit {
	case "ms":
		return int64(math.Round(f)), nil
	case "min":
		return int64(math.Round(f * 60_000)), nil
	}
	return int64(math.Round(f * 1000)), nil
}

func genericItemType(v string, episodic bool) providers.ItemType {
	switch strings.ToLower(strings.ReplaceAll(strings.TrimSpace(v), " ", "")) {
	case "movie", "film":
		return providers.ItemMovie
	case "episode", "tv", "show", "series":
		return providers.ItemEpisode
	case "track", "audio", "music", "song":
		return providers.ItemTrack
	case "audiobook":
		return providers.ItemAudiobook
	case "video", "musicvideo":
		return providers.ItemVideo
	case "livetv", "live", "tvchannel":
		return providers.ItemLiveTV
	case "":
		if episodic {
			return providers.ItemEpisode
		}
	}
	return providers.ItemOther
}

func genericMethod(v string) providers.PlayMethod {
	switch strings.ToLower(strings.NewReplacer(" ", "", "_", "", "-", "").Replace(v)) {
	case "directplay", "direct":
		return providers.MethodDirectPlay
	case "directstream", "remux", "copy":
		return providers.MethodDirectStream
	case "transcode", "transcoding":
		return providers.MethodTranscode
	}
	return providers.MethodUnknown
}

// Sniff is the start of an uploaded delimited file, for column mapping.
type Sniff struct {
	Delimiter string     `json:"delimiter"`
	Columns   []string   `json:"columns"`
	Sample    [][]string `json:"sample"`
}

// sniffCSV reads the header and up to five rows from the first 64 KiB. An
// empty delimiter is detected from the header line.
func sniffCSV(r io.Reader, delimiter string) (Sniff, error) {
	buf := make([]byte, 64<<10)
	n, err := io.ReadFull(r, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return Sniff{}, err
	}
	buf = buf[:n]
	if delimiter == "" {
		first := buf
		if i := strings.IndexByte(string(buf), '\n'); i >= 0 {
			first = buf[:i]
		}
		best, bestN := ",", -1
		for _, d := range []string{",", ";", "\t", "|"} {
			if c := strings.Count(string(first), d); c > bestN {
				best, bestN = d, c
			}
		}
		delimiter = best
	}
	d, err := delimiterRune(delimiter)
	if err != nil {
		return Sniff{}, err
	}
	cr := newCSVReader(bufio.NewReader(strings.NewReader(string(buf))), d)
	cr.ReuseRecord = false
	out := Sniff{Delimiter: delimiter, Sample: [][]string{}}
	for i := 0; i < 6; i++ {
		rec, err := cr.Read()
		if err != nil {
			break
		}
		for j := range rec {
			rec[j] = clean(strings.TrimPrefix(rec[j], "\ufeff"), 200)
		}
		if i == 0 {
			out.Columns = rec
		} else {
			out.Sample = append(out.Sample, rec)
		}
	}
	if len(out.Columns) == 0 {
		return out, errors.New("the file has no header row")
	}
	if len(out.Columns) > 200 {
		out.Columns = out.Columns[:200]
	}
	if !utf8.ValidString(strings.Join(out.Columns, "")) {
		return out, errors.New("the header is not UTF-8 text")
	}
	return out, nil
}
