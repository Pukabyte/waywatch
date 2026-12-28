package imports

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// waywatchFormat is the "format" value of Waywatch's JSON history export
// (internal/api/history_handlers.go, exportHistory).
const waywatchFormat = "waywatch.history.v1"

const waywatchSource = "waywatch-export"

// waywatchRow mirrors api.HistoryRow, the element of the export's "items".
type waywatchRow struct {
	ID               int64           `json:"id"`
	ServerName       string          `json:"server_name"`
	Provider         string          `json:"provider"`
	UserName         string          `json:"user_name"`
	ProfileName      string          `json:"profile_name"`
	ItemID           string          `json:"item_id"`
	ItemType         string          `json:"item_type"`
	Title            string          `json:"title"`
	SeriesTitle      string          `json:"series_title"`
	SeasonNumber     *int            `json:"season_number"`
	EpisodeNumber    *int            `json:"episode_number"`
	Year             *int            `json:"year"`
	Client           string          `json:"client"`
	DeviceName       string          `json:"device_name"`
	IPAddress        string          `json:"ip_address"`
	StartedAt        int64           `json:"started_at"`
	StoppedAt        *int64          `json:"stopped_at"`
	DurationMS       *int64          `json:"media_duration_ms"`
	WatchedMS        int64           `json:"watched_ms"`
	PausedMS         int64           `json:"paused_ms"`
	CompletionPct    *float64        `json:"completion_pct"`
	PlayMethod       string          `json:"play_method"`
	VideoDecision    string          `json:"video_decision"`
	AudioDecision    string          `json:"audio_decision"`
	TranscodeReasons json.RawMessage `json:"transcode_reasons"`
	SourceResolution string          `json:"source_resolution"`
	StreamResolution string          `json:"stream_resolution"`
	SourceVideoCodec string          `json:"source_video_codec"`
	StreamVideoCodec string          `json:"stream_video_codec"`
	State            string          `json:"state"`
	Outcome          *string         `json:"outcome"`
	EndReason        string          `json:"end_reason"`
	Source           string          `json:"source"`
}

var validOutcomes = map[string]bool{"completed": true, "abandoned": true, "interrupted": true, "estimated": true, "unknown": true}

var validMethods = map[string]providers.PlayMethod{
	"direct_play": providers.MethodDirectPlay, "direct_stream": providers.MethodDirectStream,
	"transcode": providers.MethodTranscode, "unknown": providers.MethodUnknown, "": providers.MethodUnknown,
}

var validItemTypes = map[string]providers.ItemType{
	"movie": providers.ItemMovie, "episode": providers.ItemEpisode, "track": providers.ItemTrack, "audiobook": providers.ItemAudiobook,
	"video": providers.ItemVideo, "livetv": providers.ItemLiveTV, "other": providers.ItemOther,
}

func (w waywatchRow) play() (providers.HistoricalPlay, error) {
	if w.ID <= 0 {
		return providers.HistoricalPlay{}, errors.New("missing play id")
	}
	if w.State != "" && w.State != "ended" {
		return providers.HistoricalPlay{}, errors.New("the play was still in progress when exported")
	}
	method, ok := validMethods[w.PlayMethod]
	if !ok {
		return providers.HistoricalPlay{}, fmt.Errorf("unknown play method %q", truncate(w.PlayMethod, 30))
	}
	itemType, ok := validItemTypes[w.ItemType]
	if !ok {
		itemType = providers.ItemOther
	}
	serverKey := strings.ToLower(w.Provider) + ":" + w.ServerName
	h := providers.HistoricalPlay{
		Key:        "waywatch:" + serverKey + ":" + strconv.FormatInt(w.ID, 10),
		SourceID:   strconv.FormatInt(w.ID, 10),
		Source:     waywatchSource,
		ServerKey:  serverKey,
		ServerName: w.ServerName,
		UserName:   w.UserName,
		Item: providers.MediaItem{
			ID: w.ItemID, Type: itemType, Title: w.Title, SeriesTitle: w.SeriesTitle,
			SeasonNumber: w.SeasonNumber, EpisodeNumber: w.EpisodeNumber, Year: w.Year,
		},
		Client:        w.Client,
		DeviceName:    w.DeviceName,
		RemoteAddress: w.IPAddress,
		Method:        method,
		StartedAt:     time.UnixMilli(w.StartedAt).UTC(),
		WatchedMS:     w.WatchedMS,
		PausedMS:      ptrInt64(w.PausedMS),
		CompletionPct: w.CompletionPct,
	}
	if w.StoppedAt != nil {
		h.StoppedAt = time.UnixMilli(*w.StoppedAt).UTC()
	}
	if w.DurationMS != nil && *w.DurationMS > 0 {
		h.Item.DurationMS = *w.DurationMS
	}
	if w.Outcome != nil && validOutcomes[*w.Outcome] {
		h.Outcome = *w.Outcome
	}
	var reasons []string
	if len(w.TranscodeReasons) > 0 {
		_ = json.Unmarshal(w.TranscodeReasons, &reasons)
	}
	if w.VideoDecision != "" || w.AudioDecision != "" || len(reasons) > 0 {
		h.Transcode = &providers.TranscodeInfo{VideoDecision: w.VideoDecision, AudioDecision: w.AudioDecision, Reasons: reasons}
	}
	if w.SourceVideoCodec != "" {
		h.SourceMedia = &providers.StreamInfo{VideoCodec: w.SourceVideoCodec}
	}
	if w.StreamVideoCodec != "" {
		h.Output = &providers.StreamInfo{VideoCodec: w.StreamVideoCodec}
	}
	extra := map[string]string{}
	if w.Source != "" && w.Source != "live" {
		extra["original_source"] = w.Source
	}
	if w.SourceResolution != "" {
		extra["source_resolution"] = w.SourceResolution
	}
	if w.StreamResolution != "" {
		extra["stream_resolution"] = w.StreamResolution
	}
	if w.ProfileName != "" {
		extra["profile"] = w.ProfileName
	}
	if w.EndReason != "" {
		extra["end_reason"] = w.EndReason
	}
	if len(extra) > 0 {
		h.Extra = extra
	}
	return h, nil
}

// parseWaywatchJSON streams {"format": "waywatch.history.v1", ..., "items": [...]}.
func parseWaywatchJSON(ctx context.Context, r io.Reader, _ Options, _ *time.Location, s sink) error {
	dec := json.NewDecoder(r)
	if err := expectDelim(dec, '{'); err != nil {
		return fmt.Errorf("not a Waywatch JSON export: %w", err)
	}
	formatOK := false
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		key, _ := t.(string)
		switch key {
		case "format":
			var f string
			if err := dec.Decode(&f); err != nil {
				return err
			}
			if f != waywatchFormat {
				return fmt.Errorf("unsupported export format %q (expected %s)", truncate(f, 40), waywatchFormat)
			}
			formatOK = true
		case "items":
			if !formatOK {
				return errors.New(`not a Waywatch JSON export: "format" must come before "items"`)
			}
			if err := expectDelim(dec, '['); err != nil {
				return err
			}
			n := 0
			for dec.More() {
				if err := ctx.Err(); err != nil {
					return err
				}
				n++
				var row waywatchRow
				if err := dec.Decode(&row); err != nil {
					return fmt.Errorf("item %d: %w", n, err)
				}
				h, err := row.play()
				if err != nil {
					s.rowErr("item "+strconv.Itoa(n), err.Error())
					continue
				}
				if err := s.emit(h); err != nil {
					return err
				}
			}
			if err := expectDelim(dec, ']'); err != nil {
				return err
			}
		default:
			if err := skipJSONValue(dec); err != nil {
				return err
			}
		}
	}
	if !formatOK {
		return errors.New(`not a Waywatch JSON export: no "format" field`)
	}
	return nil
}

// waywatchCSVColumns must all be present in a Waywatch CSV export header.
var waywatchCSVColumns = []string{"id", "server", "provider", "user", "type", "title", "started_at_utc", "watched_s", "play_method"}

// parseWaywatchCSV reads the CSV written by exportHistory.
func parseWaywatchCSV(ctx context.Context, r io.Reader, _ Options, _ *time.Location, s sink) error {
	cr := csv.NewReader(r)
	cr.ReuseRecord = true
	cr.FieldsPerRecord = -1
	header, err := cr.Read()
	if err != nil {
		return fmt.Errorf("read header: %w", err)
	}
	col := map[string]int{}
	for i, h := range header {
		col[strings.TrimPrefix(strings.TrimSpace(h), "\ufeff")] = i
	}
	for _, c := range waywatchCSVColumns {
		if _, ok := col[c]; !ok {
			return fmt.Errorf("not a Waywatch CSV export: column %q is missing", c)
		}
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
		if err != nil {
			var pe *csv.ParseError
			if errors.As(err, &pe) && !errors.Is(pe.Err, csv.ErrFieldCount) {
				return fmt.Errorf("line %d: %w", pe.Line, pe.Err)
			}
		}
		get := func(name string) string {
			i, ok := col[name]
			if !ok || i >= len(rec) {
				return ""
			}
			return unCSVSafe(rec[i])
		}
		row, err := waywatchCSVRow(get)
		if err == nil {
			var h providers.HistoricalPlay
			if h, err = row.play(); err == nil {
				if err := s.emit(h); err != nil {
					return err
				}
				continue
			}
		}
		s.rowErr("line "+strconv.Itoa(line), err.Error())
	}
}

func waywatchCSVRow(get func(string) string) (waywatchRow, error) {
	var w waywatchRow
	var err error
	if w.ID, err = strconv.ParseInt(get("id"), 10, 64); err != nil {
		return w, errors.New("invalid id")
	}
	started, err := time.Parse(time.RFC3339, get("started_at_utc"))
	if err != nil {
		return w, errors.New("invalid started_at_utc")
	}
	w.StartedAt = started.UnixMilli()
	if v := get("stopped_at_utc"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return w, errors.New("invalid stopped_at_utc")
		}
		ms := t.UnixMilli()
		w.StoppedAt = &ms
	}
	optInt := func(name string) (*int, error) {
		v := get(name)
		if v == "" {
			return nil, nil
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			return nil, fmt.Errorf("invalid %s", name)
		}
		return &n, nil
	}
	if w.SeasonNumber, err = optInt("season"); err != nil {
		return w, err
	}
	if w.EpisodeNumber, err = optInt("episode"); err != nil {
		return w, err
	}
	if w.Year, err = optInt("year"); err != nil {
		return w, err
	}
	secs := func(name string) (int64, bool, error) {
		v := get(name)
		if v == "" {
			return 0, false, nil
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return 0, false, fmt.Errorf("invalid %s", name)
		}
		return n * 1000, true, nil
	}
	var ok bool
	var d int64
	if d, ok, err = secs("media_duration_s"); err != nil {
		return w, err
	} else if ok {
		w.DurationMS = &d
	}
	if w.WatchedMS, _, err = secs("watched_s"); err != nil {
		return w, err
	}
	if w.PausedMS, _, err = secs("paused_s"); err != nil {
		return w, err
	}
	if v := get("completion_pct"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return w, errors.New("invalid completion_pct")
		}
		w.CompletionPct = &f
	}
	if v := get("outcome"); v != "" {
		w.Outcome = &v
	}
	w.ServerName, w.Provider, w.UserName, w.ProfileName = get("server"), get("provider"), get("user"), get("profile")
	w.ItemType, w.Title, w.SeriesTitle = get("type"), get("title"), get("series")
	w.Client, w.DeviceName, w.IPAddress = get("client"), get("device"), get("ip_address")
	w.PlayMethod, w.VideoDecision, w.AudioDecision = get("play_method"), get("video_decision"), get("audio_decision")
	if v := get("transcode_reasons"); v != "" {
		w.TranscodeReasons = json.RawMessage(v)
	}
	w.SourceResolution, w.StreamResolution = get("source_resolution"), get("stream_resolution")
	w.SourceVideoCodec, w.StreamVideoCodec = get("source_video_codec"), get("stream_video_codec")
	w.EndReason, w.Source = get("end_reason"), get("source")
	return w, nil
}

// unCSVSafe undoes the exporter's spreadsheet-formula guard, which prefixes
// text starting with = + - @ tab or CR with an apostrophe.
func unCSVSafe(s string) string {
	if len(s) > 1 && s[0] == '\'' && strings.ContainsRune("=+-@\t\r", rune(s[1])) {
		return s[1:]
	}
	return s
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
