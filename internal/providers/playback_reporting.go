package providers

// Playback Reporting is a server plugin that keeps one row per play in its
// own SQLite table, PlaybackActivity. Two independent builds exist:
//
//   - Jellyfin: github.com/jellyfin/jellyfin-plugin-playbackreporting
//   - Emby:     github.com/faush01/playback_reporting
//
// This file interprets that table from its documented layout (see
// docs/research/import-formats.md §c); no plugin code is used. It is shared by
// the Jellyfin and Emby adapters (read through the plugin's HTTP API) and by
// the file importer (the plugin's TSV backup).

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// PlaybackReportingFlavor selects the plugin build, whose columns differ in
// meaning.
type PlaybackReportingFlavor int

const (
	// PRJellyfin: PlayDuration counts only time spent playing; there is no
	// pause, address or transcode-reason column.
	PRJellyfin PlaybackReportingFlavor = iota
	// PREmby: PlayDuration is wall-clock time since the play was first seen
	// (pauses included) and PauseDuration holds the paused seconds.
	PREmby
)

// PlaybackReportingRow is one PlaybackActivity row, every cell as text.
type PlaybackReportingRow struct {
	RowID          string // SQLite rowid; empty in TSV backups
	DateCreated    string
	UserID         string
	ItemID         string
	ItemType       string
	ItemName       string
	PlaybackMethod string
	ClientName     string
	DeviceName     string
	PlayDuration   string
	// Emby only. HasPause is false when the column was absent.
	PauseDuration    string
	HasPause         bool
	RemoteAddress    string
	TranscodeReasons string
}

// PlaybackReportingKey is the dedupe key of a plugin row. The plugin itself
// treats (DateCreated, UserId, ItemId) as the row identity, and the same text
// appears in its database and its TSV backups, so a play read through the
// API and from a backup file gets the same key.
func PlaybackReportingKey(dateCreated, userID, itemID string) string {
	return "pr:" + strings.TrimSpace(dateCreated) + "|" + strings.TrimSpace(userID) + "|" + strings.TrimSpace(itemID)
}

// ParsePlaybackReportingTime parses DateCreated. The plugins write the
// server's local time without an offset ("2006-01-02 15:04:05.1234567"), so
// loc must be the media server host's zone. Values that carry an offset or
// "Z" are honoured as written.
func ParsePlaybackReportingTime(s string, loc *time.Location) (time.Time, error) {
	s = strings.TrimSpace(s)
	if loc == nil {
		loc = time.UTC
	}
	for _, layout := range []string{"2006-01-02 15:04:05Z07:00", "2006-01-02T15:04:05Z07:00"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04", "2006-01-02T15:04"} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized date %q", truncateText(s, 40))
}

var (
	prTranscodeSuffix = regexp.MustCompile(`\(v:([^ )]*)\s+a:([^ )]*)\)`)
	prEpisodeName     = regexp.MustCompile(`^(.*) - s(\d{1,4})e(\d{1,5}) - (.*)$`)
)

// Play converts the row. source labels the provenance, for example
// "jellyfin-playback-reporting".
func (r PlaybackReportingRow) Play(flavor PlaybackReportingFlavor, loc *time.Location, source string) (HistoricalPlay, error) {
	if strings.TrimSpace(r.UserID) == "" || strings.TrimSpace(r.ItemID) == "" {
		return HistoricalPlay{}, errors.New("missing user or item id")
	}
	started, err := ParsePlaybackReportingTime(r.DateCreated, loc)
	if err != nil {
		return HistoricalPlay{}, err
	}
	played, err := strconv.ParseInt(strings.TrimSpace(r.PlayDuration), 10, 64)
	if err != nil || played < 0 {
		return HistoricalPlay{}, fmt.Errorf("invalid PlayDuration %q", truncateText(r.PlayDuration, 20))
	}
	h := HistoricalPlay{
		Key:        PlaybackReportingKey(r.DateCreated, r.UserID, r.ItemID),
		SourceID:   strings.TrimSpace(r.RowID),
		Source:     source,
		UserID:     strings.TrimSpace(r.UserID),
		Client:     strings.TrimSpace(r.ClientName),
		DeviceName: strings.TrimSpace(r.DeviceName),
		// The plugins record a play when they first see it (Jellyfin waits
		// about 20 seconds), not the exact start.
		StartedAt:   started,
		StartApprox: true,
	}
	h.Item = playbackReportingItem(r.ItemID, r.ItemType, r.ItemName)
	h.Method, h.Transcode, h.Output = playbackReportingMethod(r.PlaybackMethod)

	switch flavor {
	case PREmby:
		// PlayDuration spans first sight to last sight, pauses included.
		h.StoppedAt = started.Add(time.Duration(played) * time.Second)
		h.StopDerived = true
		watched := played
		if r.HasPause {
			paused, err := strconv.ParseInt(strings.TrimSpace(r.PauseDuration), 10, 64)
			if err == nil && paused >= 0 {
				pms := paused * 1000
				h.PausedMS = &pms
				watched = max(played-paused, 0)
			} else if strings.TrimSpace(r.PauseDuration) != "" {
				return HistoricalPlay{}, fmt.Errorf("invalid PauseDuration %q", truncateText(r.PauseDuration, 20))
			} else {
				h.WatchedApprox = true // pauses unknown: wall-clock time
			}
		} else {
			h.WatchedApprox = true
		}
		h.WatchedMS = watched * 1000
		h.RemoteAddress = strings.TrimSpace(r.RemoteAddress)
		if reasons := strings.Fields(r.TranscodeReasons); len(reasons) > 0 {
			if h.Transcode == nil {
				h.Transcode = &TranscodeInfo{}
			}
			h.Transcode.Reasons = reasons
		}
	default:
		// Seconds actually playing; pauses and the stop time are unknown.
		h.WatchedMS = played * 1000
	}
	return h, nil
}

func playbackReportingItem(id, typ, name string) MediaItem {
	it := MediaItem{ID: strings.TrimSpace(id), Title: strings.TrimSpace(name)}
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "movie":
		it.Type = ItemMovie
	case "episode":
		it.Type = ItemEpisode
		// Episodes are written as "<Series> - sNNeNN - <Episode>".
		if m := prEpisodeName.FindStringSubmatch(it.Title); m != nil {
			season, _ := strconv.Atoi(m[2])
			episode, _ := strconv.Atoi(m[3])
			it.SeriesTitle, it.Title = strings.TrimSpace(m[1]), strings.TrimSpace(m[4])
			it.SeasonNumber, it.EpisodeNumber = &season, &episode
		}
	case "audio":
		it.Type = ItemTrack
	case "audiobook":
		it.Type = ItemAudiobook
	case "video", "musicvideo", "trailer":
		it.Type = ItemVideo
	case "tvchannel", "livetvchannel", "livetvprogram", "program":
		it.Type = ItemLiveTV
	default:
		it.Type = ItemOther
	}
	return it
}

// playbackReportingMethod parses "DirectPlay", "DirectStream", "na" or
// "Transcode (v:<codec|direct> a:<codec|direct>)".
func playbackReportingMethod(s string) (PlayMethod, *TranscodeInfo, *StreamInfo) {
	s = strings.TrimSpace(s)
	low := strings.ToLower(s)
	switch {
	case strings.HasPrefix(low, "directplay"):
		return MethodDirectPlay, nil, nil
	case strings.HasPrefix(low, "directstream"):
		return MethodDirectStream, nil, nil
	case strings.HasPrefix(low, "transcode"):
		m := prTranscodeSuffix.FindStringSubmatch(s)
		if m == nil {
			return MethodTranscode, nil, nil
		}
		ti := &TranscodeInfo{}
		out := &StreamInfo{}
		if strings.EqualFold(m[1], "direct") {
			ti.VideoDecision = "copy"
		} else if m[1] != "" {
			ti.VideoDecision = "transcode"
			out.VideoCodec = strings.ToLower(m[1])
		}
		if strings.EqualFold(m[2], "direct") {
			ti.AudioDecision = "copy"
		} else if m[2] != "" {
			ti.AudioDecision = "transcode"
			out.AudioCodec = strings.ToLower(m[2])
		}
		if out.VideoCodec == "" && out.AudioCodec == "" {
			out = nil
		}
		return MethodTranscode, ti, out
	}
	return MethodUnknown, nil, nil
}

// PlaybackReportingQuery runs one SQL statement through the plugin's
// POST user_usage_stats/submit_custom_query endpoint and returns the column
// names, the rows (all cells as text) and the plugin's message, which is
// non-empty when the query failed or returned nothing.
type PlaybackReportingQuery func(ctx context.Context, sql string) (cols []string, rows [][]string, message string, err error)

// PlaybackReportingRequest is the submit_custom_query body.
type PlaybackReportingRequest struct {
	CustomQueryString string `json:"CustomQueryString"`
	ReplaceUserID     bool   `json:"ReplaceUserId"`
}

// PlaybackReportingResponse is the submit_custom_query response. Both
// plugins spell the column key "colums" and render every cell as text.
type PlaybackReportingResponse struct {
	Columns []string `json:"colums"`
	Results [][]any  `json:"results"`
	Message string   `json:"message"`
}

// Rows returns the result cells as strings (null cells become "").
func (r PlaybackReportingResponse) Rows() [][]string {
	out := make([][]string, len(r.Results))
	for i, row := range r.Results {
		cells := make([]string, len(row))
		for j, v := range row {
			switch x := v.(type) {
			case nil:
			case string:
				cells[j] = x
			default:
				cells[j] = fmt.Sprint(x)
			}
		}
		out[i] = cells
	}
	return out
}

// prPageSize bounds each custom-query response (adapters cap bodies at 8 MiB).
const prPageSize = 2000

var prBaseColumns = []string{"rowid", "DateCreated", "UserId", "ItemId", "ItemType", "ItemName", "PlaybackMethod", "ClientName", "DeviceName", "PlayDuration"}

// ReadPlaybackReporting pages through PlaybackActivity by rowid and emits each
// row. names maps user ids to names (the table stores ids only); it may be
// nil. Rows that cannot be read are passed to opts.RowError and skipped.
func ReadPlaybackReporting(ctx context.Context, query PlaybackReportingQuery, flavor PlaybackReportingFlavor, source string,
	opts HistoryImportOptions, names map[string]string, emit func(HistoricalPlay) error) error {
	cols := prBaseColumns
	if flavor == PREmby {
		cols = append(append([]string{}, prBaseColumns...), "PauseDuration", "RemoteAddress", "TranscodeReasons")
	}
	loc := opts.Location
	if loc == nil {
		loc = time.UTC
	}
	since := ""
	if !opts.Since.IsZero() {
		// Same text layout as the stored values, so string comparison orders
		// correctly. Only digits and separators: no quoting concerns.
		since = opts.Since.In(loc).Format("2006-01-02 15:04:05")
	}
	var last int64 = -1
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		sql := "SELECT " + strings.Join(cols, ", ") + " FROM PlaybackActivity WHERE rowid > " + strconv.FormatInt(last, 10)
		if since != "" {
			sql += " AND DateCreated >= '" + since + "'"
		}
		sql += " ORDER BY rowid LIMIT " + strconv.Itoa(prPageSize)
		gotCols, rows, msg, err := queryWithRetry(ctx, query, sql)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			if isPRQueryError(msg) {
				// Older Emby databases may lack the newer columns.
				if flavor == PREmby && len(cols) > len(prBaseColumns) && strings.Contains(strings.ToLower(msg), "no such column") {
					cols = prBaseColumns
					continue
				}
				e := &Error{Kind: ErrProtocol, Op: "POST user_usage_stats/submit_custom_query",
					Err:  errors.New("the plugin could not run the query: " + prMessageText(msg)),
					Hint: "Playback Reporting rejected the query. Update or reinstall the plugin and try again."}
				if isPRBusy(msg) {
					e.Kind = ErrServer
					e.Hint = "The plugin's database stayed locked (it writes when playback starts and stops). Try the import again."
				}
				return e
			}
			return nil
		}
		idx := map[string]int{}
		for i, c := range gotCols {
			idx[strings.ToLower(c)] = i
		}
		cell := func(row []string, name string) (string, bool) {
			i, ok := idx[strings.ToLower(name)]
			if !ok || i >= len(row) {
				return "", false
			}
			return row[i], true
		}
		for _, row := range rows {
			rid, _ := cell(row, "rowid")
			n, err := strconv.ParseInt(strings.TrimSpace(rid), 10, 64)
			if err != nil {
				return &Error{Kind: ErrProtocol, Op: "POST user_usage_stats/submit_custom_query", Err: fmt.Errorf("row without a numeric rowid")}
			}
			if n <= last {
				return &Error{Kind: ErrProtocol, Op: "POST user_usage_stats/submit_custom_query", Err: fmt.Errorf("rows are not in rowid order")}
			}
			last = n
			r := PlaybackReportingRow{RowID: rid}
			r.DateCreated, _ = cell(row, "DateCreated")
			r.UserID, _ = cell(row, "UserId")
			r.ItemID, _ = cell(row, "ItemId")
			r.ItemType, _ = cell(row, "ItemType")
			r.ItemName, _ = cell(row, "ItemName")
			r.PlaybackMethod, _ = cell(row, "PlaybackMethod")
			r.ClientName, _ = cell(row, "ClientName")
			r.DeviceName, _ = cell(row, "DeviceName")
			r.PlayDuration, _ = cell(row, "PlayDuration")
			r.PauseDuration, r.HasPause = cell(row, "PauseDuration")
			r.RemoteAddress, _ = cell(row, "RemoteAddress")
			r.TranscodeReasons, _ = cell(row, "TranscodeReasons")
			h, err := r.Play(flavor, loc, source)
			if err != nil {
				if opts.RowError != nil {
					opts.RowError("rowid "+rid, err)
				}
				continue
			}
			if names != nil {
				h.UserName = names[h.UserID]
			}
			if err := emit(h); err != nil {
				return err
			}
		}
		if len(rows) < prPageSize {
			return nil
		}
	}
}

// prBusyRetries are the waits before retrying a query the plugin rejected
// because its database was locked.
var prBusyRetries = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second}

// queryWithRetry runs one query and retries it while the plugin reports a
// locked database. Jellyfin's plugin opens its SQLite file in rollback-journal
// mode and writes a row when playback starts or stops; a read at that moment
// fails with "database is locked" (seen on Jellyfin 12.4 with plugin 19.0.0.0).
func queryWithRetry(ctx context.Context, query PlaybackReportingQuery, sql string) ([]string, [][]string, string, error) {
	for attempt := 0; ; attempt++ {
		cols, rows, msg, err := query(ctx, sql)
		if err != nil || len(rows) > 0 || !isPRBusy(msg) || attempt >= len(prBusyRetries) {
			return cols, rows, msg, err
		}
		select {
		case <-ctx.Done():
			return nil, nil, "", ctx.Err()
		case <-time.After(prBusyRetries[attempt]):
		}
	}
}

// isPRBusy reports whether the plugin's error message is SQLite's lock error.
func isPRBusy(msg string) bool {
	if !isPRQueryError(msg) {
		return false
	}
	low := strings.ToLower(msg)
	return strings.Contains(low, "database is locked") || strings.Contains(low, "database table is locked") || strings.Contains(low, "busy")
}

// prMessageText returns the plugin's error message without its HTML and
// stack trace (Jellyfin's plugin appends "<pre>" + the exception).
func prMessageText(msg string) string {
	if i := strings.Index(msg, "<pre>"); i >= 0 {
		msg = msg[:i]
	}
	msg = strings.NewReplacer("</br>", " ", "<br>", " ", "<br/>", " ").Replace(msg)
	return truncateText(strings.Join(strings.Fields(msg), " "), 200)
}

// isPRQueryError reports whether the plugin's message describes a failure
// (as opposed to "Query executed, no data returned.").
func isPRQueryError(msg string) bool {
	return strings.HasPrefix(strings.TrimSpace(msg), "Error")
}

func truncateText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
