package imports

// Jellystat v1 backups (github.com/CyferShepard/Jellystat, MIT; format read
// from backend/classes/backup.js and routes/backup.js, see
// docs/research/import-formats.md §b):
//
//   - JSONL (1.1.12+): one object per line, either
//     {"type":"table","table":"<name>"} or
//     {"type":"row","table":"<name>","data":{...}}.
//   - Legacy JSON: [ {"<table>": [ {...}, ... ]}, ... ].
//
// Rows are full PostgreSQL rows serialized by node-postgres: timestamps are
// ISO-8601 strings and bigints are strings. Only jf_playback_activity becomes
// plays; jf_library_items and jf_library_episodes, when they appear earlier
// in the file, add item types, runtimes and episode numbers.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

const jellystatSource = "jellystat"

const (
	tableActivity = "jf_playback_activity"
	tableItems    = "jf_library_items"
	tableEpisodes = "jf_library_episodes"
)

type jsRow map[string]json.RawMessage

func (r jsRow) str(k string) string {
	v, ok := r[k]
	if !ok || len(v) == 0 || string(v) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(v, &s) == nil {
		return s
	}
	var n json.Number
	if json.Unmarshal(v, &n) == nil {
		return n.String()
	}
	return ""
}

func (r jsRow) int(k string) (int64, bool) {
	s := strings.TrimSpace(r.str(k))
	if s == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		f, ferr := strconv.ParseFloat(s, 64)
		if ferr != nil {
			return 0, false
		}
		n = int64(f)
	}
	return n, true
}

func (r jsRow) bool(k string) bool {
	var b bool
	_ = json.Unmarshal(r[k], &b)
	return b
}

type jsItem struct {
	typ        string
	runtimeMS  int64
	year       *int
	index      *int
	seasonIdx  *int
	seriesName string
}

type jellystatParser struct {
	ctx      context.Context
	s        sink
	items    map[string]jsItem // jf_library_items by Id, jf_library_episodes by EpisodeId
	full     bool              // items reached maxLookup
	ignored  map[string]int
	sawTable bool
}

func parseJellystat(ctx context.Context, r io.Reader, _ Options, _ *time.Location, s sink) error {
	br := bufio.NewReaderSize(r, 64<<10)
	first, err := firstNonSpace(br)
	if err != nil {
		return fmt.Errorf("empty file: %w", err)
	}
	p := &jellystatParser{ctx: ctx, s: s, items: map[string]jsItem{}, ignored: map[string]int{}}
	switch first {
	case '{':
		err = p.jsonl(br)
	case '[':
		err = p.legacy(br)
	default:
		return errors.New("not a Jellystat backup: expected JSON lines or a JSON array")
	}
	if err != nil {
		return err
	}
	if !p.sawTable {
		return errors.New("not a Jellystat backup: no tables found")
	}
	if len(p.ignored) > 0 {
		names := make([]string, 0, len(p.ignored))
		for t := range p.ignored {
			names = append(names, t)
		}
		sort.Strings(names)
		s.notef("Skipped tables that hold no plays: %s.", strings.Join(names, ", "))
	}
	if p.full {
		s.notef("The backup lists more than %d library items; later items were not used to add types and runtimes.", maxLookup)
	}
	if len(p.items) == 0 {
		s.notef("The backup has no library item tables, so item types and runtimes are unknown.")
	}
	return nil
}

func firstNonSpace(br *bufio.Reader) (byte, error) {
	for {
		b, err := br.ReadByte()
		if err != nil {
			return 0, err
		}
		switch b {
		case ' ', '\t', '\r', '\n':
			continue
		case 0xEF: // UTF-8 byte order mark
			_, _ = br.Discard(2)
			continue
		}
		return b, br.UnreadByte()
	}
}

func (p *jellystatParser) jsonl(r io.Reader) error {
	lr := newLineReader(r)
	current := ""
	for {
		line, ok := lr.next()
		if !ok {
			return lr.err()
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		if err := p.ctx.Err(); err != nil {
			return err
		}
		var rec struct {
			Type  string `json:"type"`
			Table string `json:"table"`
			Data  jsRow  `json:"data"`
		}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			p.s.rowErr("line "+strconv.FormatInt(lr.line, 10), "not valid JSON")
			continue
		}
		switch rec.Type {
		case "table":
			current = rec.Table
			p.sawTable = true
		case "row":
			if rec.Table != current {
				p.s.rowErr("line "+strconv.FormatInt(lr.line, 10), "row of table "+truncate(rec.Table, 40)+" outside its table section")
				continue
			}
			if err := p.row(rec.Table, rec.Data, "line "+strconv.FormatInt(lr.line, 10)); err != nil {
				return err
			}
		default:
			p.s.rowErr("line "+strconv.FormatInt(lr.line, 10), "unknown record type")
		}
	}
}

func (p *jellystatParser) legacy(r io.Reader) error {
	dec := json.NewDecoder(r)
	if err := expectDelim(dec, '['); err != nil {
		return err
	}
	for dec.More() {
		if err := expectDelim(dec, '{'); err != nil {
			return fmt.Errorf("not a Jellystat backup: %w", err)
		}
		for dec.More() {
			t, err := dec.Token()
			if err != nil {
				return err
			}
			table, _ := t.(string)
			p.sawTable = true
			if table != tableActivity && table != tableItems && table != tableEpisodes {
				p.ignored[table]++
				if err := skipJSONValue(dec); err != nil {
					return err
				}
				continue
			}
			if err := expectDelim(dec, '['); err != nil {
				return err
			}
			n := 0
			for dec.More() {
				if err := p.ctx.Err(); err != nil {
					return err
				}
				n++
				var row jsRow
				if err := dec.Decode(&row); err != nil {
					return fmt.Errorf("%s row %d: %w", table, n, err)
				}
				if err := p.row(table, row, table+" row "+strconv.Itoa(n)); err != nil {
					return err
				}
			}
			if err := expectDelim(dec, ']'); err != nil {
				return err
			}
		}
		if err := expectDelim(dec, '}'); err != nil {
			return err
		}
	}
	return expectDelim(dec, ']')
}

func optInt(r jsRow, k string) *int {
	n, ok := r.int(k)
	if !ok {
		return nil
	}
	v := int(n)
	return &v
}

func (p *jellystatParser) row(table string, r jsRow, where string) error {
	switch table {
	case tableItems:
		if id := r.str("Id"); id != "" && !p.full {
			it := jsItem{typ: r.str("Type"), year: optInt(r, "ProductionYear")}
			if t, ok := r.int("RunTimeTicks"); ok && t > 0 {
				it.runtimeMS = t / 10_000
			}
			p.remember(id, it)
		}
		return nil
	case tableEpisodes:
		if id := r.str("EpisodeId"); id != "" && !p.full {
			it := jsItem{typ: "Episode", year: optInt(r, "ProductionYear"), index: optInt(r, "IndexNumber"),
				seasonIdx: optInt(r, "ParentIndexNumber"), seriesName: r.str("SeriesName")}
			if t, ok := r.int("RunTimeTicks"); ok && t > 0 {
				it.runtimeMS = t / 10_000
			}
			p.remember(id, it)
		}
		return nil
	case tableActivity:
		h, err := p.play(r)
		if err != nil {
			p.s.rowErr(where, err.Error())
			return nil
		}
		return p.s.emit(h)
	}
	p.ignored[table]++
	return nil
}

func (p *jellystatParser) remember(id string, it jsItem) {
	if len(p.items) >= maxLookup {
		p.full = true
		return
	}
	p.items[id] = it
}

// parseJellystatTime accepts node-postgres JSON timestamps and PostgreSQL text.
func parseJellystatTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999Z07", "2006-01-02T15:04:05.999999999"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized timestamp %q", truncate(s, 40))
}

var jellystatMethods = map[string]providers.PlayMethod{
	"directplay": providers.MethodDirectPlay, "directstream": providers.MethodDirectStream, "transcode": providers.MethodTranscode,
}

func (p *jellystatParser) play(r jsRow) (providers.HistoricalPlay, error) {
	id := r.str("Id")
	if id == "" {
		return providers.HistoricalPlay{}, errors.New("missing Id")
	}
	inserted, err := parseJellystatTime(r.str("ActivityDateInserted"))
	if err != nil {
		return providers.HistoricalPlay{}, fmt.Errorf("ActivityDateInserted: %w", err)
	}
	played, ok := r.int("PlaybackDuration")
	if !ok || played < 0 {
		return providers.HistoricalPlay{}, errors.New("missing or invalid PlaybackDuration")
	}
	h := providers.HistoricalPlay{
		Key:           "jellystat:" + id,
		SourceID:      id,
		Source:        jellystatSource,
		ServerKey:     r.str("ServerId"),
		UserID:        r.str("UserId"),
		UserName:      r.str("UserName"),
		Client:        r.str("Client"),
		ClientVersion: r.str("ApplicationVersion"),
		DeviceID:      r.str("DeviceId"),
		DeviceName:    r.str("DeviceName"),
		RemoteAddress: r.str("RemoteEndPoint"),
		Method:        jellystatMethods[strings.ToLower(r.str("PlayMethod"))],
		WatchedMS:     played * 1000,
		StartApprox:   true,
	}
	if h.Method == "" {
		h.Method = providers.MethodUnknown
	}
	if r.bool("imported") {
		// Copied from Playback Reporting: the timestamp is the plugin's
		// DateCreated (about when playback started); the end is unknown.
		h.StartedAt = inserted
		h.Extra = map[string]string{"jellystat_imported": "playback_reporting"}
	} else {
		// Live rows store the time of the last update or stop. The start is
		// derived from the played time, so it is early if the play paused.
		h.StoppedAt = inserted
		h.StartedAt = inserted.Add(-time.Duration(played) * time.Second)
	}

	// Item: NowPlayingItemId is the series for episodes; EpisodeId is the episode.
	h.Item.Title = r.str("NowPlayingItemName")
	if ep := r.str("EpisodeId"); ep != "" {
		h.Item.ID = ep
		h.Item.Type = providers.ItemEpisode
		h.Item.SeriesTitle = r.str("SeriesName")
	} else {
		h.Item.ID = r.str("NowPlayingItemId")
	}
	if it, ok := p.items[h.Item.ID]; ok {
		if h.Item.Type == "" {
			h.Item.Type = jellyfinItemType(it.typ)
		}
		h.Item.DurationMS = it.runtimeMS
		h.Item.Year = it.year
		h.Item.EpisodeNumber, h.Item.SeasonNumber = it.index, it.seasonIdx
		if h.Item.SeriesTitle == "" {
			h.Item.SeriesTitle = it.seriesName
		}
	}
	if h.Item.Type == "" {
		h.Item.Type = providers.ItemOther // the activity row has no item type
	}

	var ps struct {
		PositionTicks *int64 `json:"PositionTicks"`
	}
	if json.Unmarshal(r["PlayState"], &ps) == nil && ps.PositionTicks != nil && *ps.PositionTicks >= 0 {
		h.EndPositionMS = ptrInt64(*ps.PositionTicks / 10_000)
	}
	h.Transcode, h.Output = jellystatTranscode(r["TranscodingInfo"])
	h.SourceMedia = jellystatStreams(r["MediaStreams"])
	if c := r.str("OriginalContainer"); c != "" {
		if h.SourceMedia == nil {
			h.SourceMedia = &providers.StreamInfo{}
		}
		h.SourceMedia.Container = c
	}
	return h, nil
}

func jellyfinItemType(t string) providers.ItemType {
	switch strings.ToLower(t) {
	case "movie":
		return providers.ItemMovie
	case "episode":
		return providers.ItemEpisode
	case "audio":
		return providers.ItemTrack
	case "audiobook":
		return providers.ItemAudiobook
	case "video", "musicvideo", "trailer":
		return providers.ItemVideo
	case "tvchannel", "livetvchannel", "livetvprogram":
		return providers.ItemLiveTV
	}
	return providers.ItemOther
}

// jellystatTranscode reads Jellyfin's TranscodingInfo object as stored by Jellystat.
func jellystatTranscode(raw json.RawMessage) (*providers.TranscodeInfo, *providers.StreamInfo) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var ti struct {
		VideoCodec               string          `json:"VideoCodec"`
		AudioCodec               string          `json:"AudioCodec"`
		Container                string          `json:"Container"`
		IsVideoDirect            *bool           `json:"IsVideoDirect"`
		IsAudioDirect            *bool           `json:"IsAudioDirect"`
		Bitrate                  *int64          `json:"Bitrate"`
		Width                    *int            `json:"Width"`
		Height                   *int            `json:"Height"`
		AudioChannels            *int            `json:"AudioChannels"`
		HardwareAccelerationType string          `json:"HardwareAccelerationType"`
		TranscodeReasons         json.RawMessage `json:"TranscodeReasons"`
	}
	if json.Unmarshal(raw, &ti) != nil {
		return nil, nil
	}
	t := &providers.TranscodeInfo{HWAccel: strings.ToLower(ti.HardwareAccelerationType)}
	if strings.EqualFold(t.HWAccel, "none") {
		t.HWAccel = ""
	}
	if ti.IsVideoDirect != nil {
		t.VideoDecision = map[bool]string{true: "copy", false: "transcode"}[*ti.IsVideoDirect]
	}
	if ti.IsAudioDirect != nil {
		t.AudioDecision = map[bool]string{true: "copy", false: "transcode"}[*ti.IsAudioDirect]
	}
	var list []string
	if json.Unmarshal(ti.TranscodeReasons, &list) != nil {
		var s string
		if json.Unmarshal(ti.TranscodeReasons, &s) == nil && s != "" {
			for _, x := range strings.Split(s, ",") {
				if x = strings.TrimSpace(x); x != "" {
					list = append(list, x)
				}
			}
		}
	}
	t.Reasons = list
	out := &providers.StreamInfo{Container: ti.Container, VideoCodec: ti.VideoCodec, AudioCodec: ti.AudioCodec}
	if ti.Width != nil && *ti.Width > 0 {
		out.Width = *ti.Width
	}
	if ti.Height != nil && *ti.Height > 0 {
		out.Height = *ti.Height
	}
	if ti.Bitrate != nil && *ti.Bitrate > 0 {
		out.Bitrate = *ti.Bitrate
	}
	if ti.AudioChannels != nil && *ti.AudioChannels > 0 {
		out.AudioChannels = *ti.AudioChannels
	}
	if *out == (providers.StreamInfo{}) {
		out = nil
	}
	if t.VideoDecision == "" && t.AudioDecision == "" && len(t.Reasons) == 0 && t.HWAccel == "" {
		t = nil
	}
	return t, out
}

// jellystatStreams takes the first video and audio stream of the item's
// MediaStreams as the source media.
func jellystatStreams(raw json.RawMessage) *providers.StreamInfo {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var streams []struct {
		Type           string `json:"Type"`
		Codec          string `json:"Codec"`
		Width          *int   `json:"Width"`
		Height         *int   `json:"Height"`
		BitRate        *int64 `json:"BitRate"`
		Channels       *int   `json:"Channels"`
		VideoRangeType string `json:"VideoRangeType"`
	}
	if json.Unmarshal(raw, &streams) != nil {
		return nil
	}
	src := providers.StreamInfo{}
	var video, audio bool
	for _, st := range streams {
		switch {
		case strings.EqualFold(st.Type, "Video") && !video:
			video = true
			src.VideoCodec = st.Codec
			if st.Width != nil && *st.Width > 0 {
				src.Width = *st.Width
			}
			if st.Height != nil && *st.Height > 0 {
				src.Height = *st.Height
			}
			if st.VideoRangeType != "" && !strings.EqualFold(st.VideoRangeType, "unknown") {
				src.HDR = st.VideoRangeType
			}
		case strings.EqualFold(st.Type, "Audio") && !audio:
			audio = true
			src.AudioCodec = st.Codec
			if st.Channels != nil && *st.Channels > 0 {
				src.AudioChannels = *st.Channels
			}
		}
	}
	if src == (providers.StreamInfo{}) {
		return nil
	}
	return &src
}
