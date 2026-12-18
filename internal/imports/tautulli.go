package imports

// Tautulli history (github.com/Tautulli/Tautulli, GPL-3.0; nothing is copied
// from it). The format is the documented response of Tautulli's API command
// get_history (docs.tautulli.com/api-reference#get_history, see
// docs/research/import-formats.md §a.8):
//
//	{"response": {"result": "success", "message": null,
//	              "data": {"recordsTotal": N, "data": [ {row}, ... ]}}}
//
// The reader also accepts the inner {"recordsTotal":…, "data":[…]} object or
// a bare array of rows, so a file saved from any of those levels works. Rows
// are read as a stream.
//
// Row fields used: row_id (or id), started, stopped, date (epoch seconds),
// play_duration (or duration, older versions) and paused_counter (seconds),
// user_id, user, friendly_name, rating_key, media_type, title,
// grandparent_title, parent_title, media_index, parent_media_index, year,
// section_id, transcode_decision, product, player, platform, machine_id,
// ip_address, location, percent_complete, watched_status, group_count,
// state, live, guid.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

const tautulliSource = "tautulli"

// tautulliServerKey is the single source server of a Tautulli file: the API
// response does not name the Plex server.
const tautulliServerKey = "tautulli"

func parseTautulli(ctx context.Context, r io.Reader, _ Options, _ *time.Location, s sink) error {
	br := bufio.NewReaderSize(r, 64<<10)
	if _, err := firstNonSpace(br); err != nil {
		return fmt.Errorf("empty file: %w", err)
	}
	dec := json.NewDecoder(br)
	dec.UseNumber()
	t := &tautulliParser{ctx: ctx, s: s}
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("not a Tautulli history file: %w", err)
	}
	switch tok {
	case json.Delim('['):
		err = t.rows(dec)
	case json.Delim('{'):
		err = t.object(dec, 0)
	default:
		return errors.New("not a Tautulli history file: expected the JSON response of get_history")
	}
	if err != nil {
		return err
	}
	if !t.sawRows {
		return errors.New("not a Tautulli history file: no history rows (\"data\" array) found")
	}
	if t.grouped > 0 {
		s.notef("%d rows were grouped by Tautulli (several consecutive plays of one item shown as one). Export with grouping=0 to import each play separately.", t.grouped)
	}
	if t.active > 0 {
		s.notef("Skipped %d plays that were still in progress when the file was saved.", t.active)
	}
	if t.status != "" && t.status != "success" {
		s.notef("Tautulli reported result %q for this response.", truncate(t.status, 40))
	}
	return nil
}

type tautulliParser struct {
	ctx     context.Context
	s       sink
	sawRows bool
	grouped int
	active  int
	n       int
	status  string
}

// object walks a JSON object (its opening brace already read) looking for
// the history rows: the "data" key holding an array, possibly nested under
// "response" and "data" objects.
func (t *tautulliParser) object(dec *json.Decoder, depth int) error {
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		key, _ := tok.(string)
		v, err := dec.Token()
		if err != nil {
			return err
		}
		switch {
		case v == json.Delim('{') && (key == "response" || key == "data") && depth < 3:
			if err := t.object(dec, depth+1); err != nil {
				return err
			}
		case v == json.Delim('[') && key == "data":
			if err := t.rows(dec); err != nil {
				return err
			}
		case v == json.Delim('{') || v == json.Delim('['):
			if err := skipRest(dec); err != nil {
				return err
			}
		case key == "result" && depth <= 1:
			if s, ok := v.(string); ok {
				t.status = s
			}
		}
	}
	_, err := dec.Token() // closing brace
	return err
}

// skipRest consumes the remainder of an object or array whose opening
// delimiter was already read.
func skipRest(dec *json.Decoder) error {
	depth := 1
	for depth > 0 {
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
	}
	return nil
}

// rows reads history rows; the opening bracket was already read.
func (t *tautulliParser) rows(dec *json.Decoder) error {
	t.sawRows = true
	for dec.More() {
		if err := t.ctx.Err(); err != nil {
			return err
		}
		t.n++
		var row map[string]json.RawMessage
		if err := dec.Decode(&row); err != nil {
			return fmt.Errorf("row %d: %w", t.n, err)
		}
		h, skip, err := t.play(row)
		where := "row " + strconv.Itoa(t.n)
		switch {
		case skip:
			continue
		case err != nil:
			t.s.rowErr(where, err.Error())
			continue
		}
		if err := t.s.emit(h); err != nil {
			return err
		}
	}
	_, err := dec.Token() // closing bracket
	return err
}

type tRow map[string]json.RawMessage

func (r tRow) str(k string) string { return jsRow(r).str(k) }

func (r tRow) num(k string) (float64, bool) {
	s := strings.TrimSpace(r.str(k))
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func (r tRow) int(k string) (int64, bool) {
	v, ok := r.num(k)
	if !ok || math.Abs(v) > 1e15 {
		return 0, false
	}
	return int64(v), true
}

func (r tRow) optInt(k string) *int {
	v, ok := r.int(k)
	if !ok {
		return nil
	}
	n := int(v)
	return &n
}

var tautulliMethods = map[string]providers.PlayMethod{
	"direct play": providers.MethodDirectPlay, "copy": providers.MethodDirectStream, "transcode": providers.MethodTranscode,
}

// play maps one get_history row. skip is true for rows that are not plays
// to import (still in progress).
func (t *tautulliParser) play(raw map[string]json.RawMessage) (providers.HistoricalPlay, bool, error) {
	r := tRow(raw)
	if st := r.str("state"); st != "" {
		t.active++
		return providers.HistoricalPlay{}, true, nil
	}
	id := firstNonEmptyStr(r.str("row_id"), r.str("id"))
	if id == "" {
		return providers.HistoricalPlay{}, false, errors.New("missing row_id")
	}
	started, ok := r.int("started")
	if !ok || started <= 0 {
		if started, ok = r.int("date"); !ok || started <= 0 {
			return providers.HistoricalPlay{}, false, errors.New("missing started")
		}
	}
	played, ok := r.int("play_duration")
	if !ok {
		played, ok = r.int("duration")
	}
	if !ok || played < 0 {
		return providers.HistoricalPlay{}, false, errors.New("missing or invalid play_duration")
	}
	h := providers.HistoricalPlay{
		Key:           "tautulli:" + id,
		SourceID:      id,
		Source:        tautulliSource,
		ServerKey:     tautulliServerKey,
		ServerName:    "Tautulli (Plex)",
		UserID:        r.str("user_id"),
		UserName:      firstNonEmptyStr(r.str("user"), r.str("friendly_name")),
		Client:        r.str("product"),
		DeviceID:      r.str("machine_id"),
		DeviceName:    r.str("player"),
		RemoteAddress: r.str("ip_address"),
		Method:        tautulliMethods[strings.ToLower(r.str("transcode_decision"))],
		StartedAt:     time.Unix(started, 0).UTC(),
		WatchedMS:     played * 1000,
	}
	if h.Method == "" {
		h.Method = providers.MethodUnknown
	}
	if stopped, ok := r.int("stopped"); ok && stopped > 0 {
		h.StoppedAt = time.Unix(stopped, 0).UTC()
	}
	if p, ok := r.int("paused_counter"); ok && p >= 0 {
		h.PausedMS = ptrInt64(p * 1000)
	}
	if pc, ok := r.num("percent_complete"); ok && pc >= 0 && pc <= 100 {
		h.CompletionPct = &pc
	}
	if ws, ok := r.num("watched_status"); ok {
		done := ws >= 1
		h.Completed = &done
	}

	// Item.
	h.Item.ID = r.str("rating_key")
	h.Item.Title = r.str("title")
	h.Item.LibraryID = r.str("section_id")
	h.Item.Year = r.optInt("year")
	live, _ := r.int("live")
	switch mt := strings.ToLower(r.str("media_type")); {
	case live == 1 || mt == "live":
		h.Item.Type = providers.ItemLiveTV
	case mt == "movie":
		h.Item.Type = providers.ItemMovie
	case mt == "episode":
		h.Item.Type = providers.ItemEpisode
		h.Item.SeriesTitle = r.str("grandparent_title")
		h.Item.SeasonNumber = r.optInt("parent_media_index")
		h.Item.EpisodeNumber = r.optInt("media_index")
	case mt == "track":
		h.Item.Type = providers.ItemTrack
		h.Item.SeriesTitle = r.str("grandparent_title") // the artist
	case mt == "clip":
		h.Item.Type = providers.ItemVideo
	default:
		h.Item.Type = providers.ItemOther
	}
	if h.Item.Title == "" {
		h.Item.Title = r.str("full_title")
	}

	extra := map[string]string{}
	for _, k := range []string{"friendly_name", "platform", "location", "guid", "relayed", "secure"} {
		if v := r.str(k); v != "" {
			extra["tautulli_"+k] = truncate(v, 200)
		}
	}
	if gc, ok := r.int("group_count"); ok && gc > 1 {
		t.grouped++
		extra["tautulli_group_count"] = strconv.FormatInt(gc, 10)
	}
	if len(extra) > 0 {
		h.Extra = extra
	}
	return h, false, nil
}

func firstNonEmptyStr(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}
