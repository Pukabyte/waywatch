package api

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/database"
)

// HistoryRow is one play as returned by the API.
type HistoryRow struct {
	ID               int64           `json:"id"`
	ServerID         int64           `json:"server_id"`
	ServerName       string          `json:"server_name"`
	Provider         string          `json:"provider"`
	MediaUserID      *int64          `json:"media_user_id"`
	UserName         string          `json:"user_name"`
	ProfileName      string          `json:"profile_name,omitempty"`
	ItemID           string          `json:"item_id"`
	ItemType         string          `json:"item_type"`
	Title            string          `json:"title"`
	SeriesTitle      string          `json:"series_title"`
	SeasonNumber     *int64          `json:"season_number"`
	EpisodeNumber    *int64          `json:"episode_number"`
	Year             *int64          `json:"year"`
	Client           string          `json:"client"`
	DeviceName       string          `json:"device_name"`
	IPAddress        string          `json:"ip_address,omitempty"`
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
	EstBytes         *int64          `json:"est_bytes"`
	State            string          `json:"state"`
	Outcome          *string         `json:"outcome"`
	EndReason        string          `json:"end_reason"`
	Source           string          `json:"source"`
}

const historyCols = `p.id,p.server_id,s.name,s.provider,p.media_user_id,p.user_name,p.profile_name,p.item_remote_id,p.item_type,p.title,p.series_title,
	p.season_number,p.episode_number,p.year,p.client,p.device_name,p.ip_address,p.started_at,p.stopped_at,p.media_duration_ms,
	p.watched_ms,p.paused_ms,p.completion_pct,p.play_method,p.video_decision,p.audio_decision,p.transcode_reasons,
	p.source_width,p.source_height,p.stream_width,p.stream_height,p.source_video_codec,p.stream_video_codec,p.est_bytes,p.state,p.outcome,p.end_reason,p.source`

// scanHistory reads one row; ip turns the stored address into what the
// caller may see (see Server.ipView).
func scanHistory(rows *sql.Rows, ip func(string) string) (HistoryRow, error) {
	var h HistoryRow
	var reasons string
	var sw, sh, ow, oh sql.NullInt64
	err := rows.Scan(&h.ID, &h.ServerID, &h.ServerName, &h.Provider, &h.MediaUserID, &h.UserName, &h.ProfileName, &h.ItemID, &h.ItemType, &h.Title,
		&h.SeriesTitle, &h.SeasonNumber, &h.EpisodeNumber, &h.Year, &h.Client, &h.DeviceName, &h.IPAddress, &h.StartedAt, &h.StoppedAt,
		&h.DurationMS, &h.WatchedMS, &h.PausedMS, &h.CompletionPct, &h.PlayMethod, &h.VideoDecision, &h.AudioDecision, &reasons,
		&sw, &sh, &ow, &oh, &h.SourceVideoCodec, &h.StreamVideoCodec, &h.EstBytes, &h.State, &h.Outcome, &h.EndReason, &h.Source)
	if err != nil {
		return h, err
	}
	h.TranscodeReasons = json.RawMessage(reasons)
	h.SourceResolution = resolution(sw, sh)
	h.StreamResolution = resolution(ow, oh)
	h.IPAddress = ip(h.IPAddress)
	return h, nil
}

// resolution labels a frame size the way users talk about it (by height,
// widened for cinema aspect ratios).
func resolution(w, h sql.NullInt64) string {
	if !h.Valid || h.Int64 <= 0 {
		return ""
	}
	width, height := w.Int64, h.Int64
	switch {
	case width >= 3800 || height >= 2000:
		return "4K"
	case width >= 1900 || height >= 1000:
		return "1080p"
	case width >= 1260 || height >= 700:
		return "720p"
	case height >= 560:
		return "576p"
	case height >= 470:
		return "480p"
	default:
		return "SD"
	}
}

// historyFilter builds the WHERE clause shared by listing and export.
func historyFilter(r *http.Request, p *auth.Principal) (string, []any, error) {
	where, args, state, err := historyConditions(r, p)
	if err != nil {
		return "", nil, err
	}
	where = append(where, state)
	return strings.Join(where, " AND "), args, nil
}

// Which plays a history request covers, by state.
const (
	statesFinished = "p.state='ended'"  // finished plays that count (the default)
	statesActive   = "p.state<>'short'" // include_active=1: those and active ones
	statesShort    = "p.state='short'"  // short=1: attempts too short to count
)

// historyConditions returns the filter conditions apart from the state, and
// the condition on the state.
func historyConditions(r *http.Request, p *auth.Principal) ([]string, []any, string, error) {
	q := r.URL.Query()
	where := []string{}
	args := []any{}
	if p.ServerScope != nil {
		if len(p.ServerScope) == 0 {
			where = append(where, "0")
		} else {
			ph := strings.TrimSuffix(strings.Repeat("?,", len(p.ServerScope)), ",")
			where = append(where, "p.server_id IN ("+ph+")")
			for _, id := range p.ServerScope {
				args = append(args, id)
			}
		}
	}
	intParam := func(name, clause string) error {
		if v := q.Get(name); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return badRequest("invalid " + name)
			}
			where = append(where, clause)
			args = append(args, n)
		}
		return nil
	}
	for _, f := range []struct{ name, clause string }{
		{"server_id", "p.server_id=?"},
		{"user_id", "p.media_user_id=?"},
		// Every account linked to a person, or carrying a label or group.
		{"person_id", "p.media_user_id IN (SELECT id FROM media_users WHERE person_id=?)"},
		{"label_id", "p.media_user_id IN (SELECT media_user_id FROM media_user_labels WHERE label_id=?)"},
		{"from", "p.started_at>=?"},
		{"to", "p.started_at<?"},
	} {
		if err := intParam(f.name, f.clause); err != nil {
			return nil, nil, "", err
		}
	}
	if v := q.Get("provider"); v != "" {
		where = append(where, "s.provider=?")
		args = append(args, v)
	}
	if v := q.Get("method"); v != "" {
		where = append(where, "p.play_method=?")
		args = append(args, v)
	}
	if v := q.Get("type"); v != "" {
		where = append(where, "p.item_type=?")
		args = append(args, v)
	}
	if v := q.Get("outcome"); v != "" {
		where = append(where, "p.outcome=?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(q.Get("q")); v != "" {
		if len(v) > 100 {
			return nil, nil, "", badRequest("search text is too long")
		}
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(v) + "%"
		cond := `(p.title LIKE ? ESCAPE '\' OR p.series_title LIKE ? ESCAPE '\' OR p.user_name LIKE ? ESCAPE '\' OR p.device_name LIKE ? ESCAPE '\')`
		if m := database.TrigramMatch(v); m != "" {
			// The trigram index (plays_search) narrows the candidates; the
			// LIKE condition still decides, so results are unchanged. Plays
			// not indexed yet wait in plays_search_queue and are always
			// candidates.
			cond = `p.id IN (SELECT rowid FROM plays_search WHERE plays_search MATCH ? UNION ALL SELECT id FROM plays_search_queue) AND ` + cond
			args = append(args, m)
		}
		where = append(where, cond)
		args = append(args, like, like, like, like)
	}
	if q.Get("user_id") != "" {
		// A user's plays are best found through the user's index; keep
		// SQLite off the method, type and outcome indexes (a unary + does
		// not change the value).
		for i, w := range where {
			switch w {
			case "p.play_method=?", "p.item_type=?", "p.outcome=?":
				where[i] = "+" + w
			}
		}
	}
	state := statesFinished
	if q.Get("short") == "1" {
		state = statesShort
	} else if q.Get("include_active") == "1" {
		state = statesActive
	}
	return where, args, state, nil
}

// filteredOnEnum reports whether the conditions filter on play method,
// media type or outcome without a user: finished plays matching those are
// counted from their partial indexes (plays_ended_method, _type,
// _outcome). With a user filter the user's index is far more selective.
func filteredOnEnum(where []string) bool {
	enum := false
	for _, w := range where {
		switch w {
		case "p.media_user_id=?":
			return false
		case "p.play_method=?", "p.item_type=?", "p.outcome=?":
			enum = true
		}
	}
	return enum
}

// noIndex disables index use for the indexed columns of the history
// filters (a unary + does not change the value).
var noIndex = strings.NewReplacer("p.server_id", "+p.server_id", "p.media_user_id", "+p.media_user_id", "p.started_at", "+p.started_at")

// historyCount counts the plays matching the list filters. Finished plays
// are counted as all matching plays minus the active and short ones, and with
// include_active as all minus the short ones: both counts can then come from
// an index (the ones to leave out from plays_active, the rest from the
// started_at, server or user index when those are the only filters) instead
// of reading every row to check its state. state is NOT NULL, so the result
// is the same. Servers are joined only for the provider filter;
// every play has a server (foreign key).
func historyCount(r *http.Request, p *auth.Principal, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (int64, error) {
	if p.ServerScope != nil && len(p.ServerScope) == 0 {
		return 0, nil // may see no server; a named index has no plan for a filter that is never true
	}
	where, args, state, err := historyConditions(r, p)
	if err != nil {
		return 0, err
	}
	join := ""
	for _, w := range where {
		if strings.Contains(w, "s.provider") {
			join = ` JOIN servers s ON s.id=p.server_id`
			break
		}
	}
	cond := strings.Join(where, " AND ")
	all := `SELECT COUNT(*) FROM plays p` + join
	if cond != "" {
		all += ` WHERE ` + cond
	}
	var n int64
	if state == statesShort || filteredOnEnum(where) {
		glue := ` WHERE `
		if cond != "" {
			glue = ` AND `
		}
		err := db.QueryRowContext(r.Context(), all+glue+state, args...).Scan(&n)
		return n, err
	}
	// Only plays_active holds just these few plays. Left to choose, SQLite
	// reads a larger index of every play, so the index is named.
	except := `SELECT COUNT(*) FROM plays p INDEXED BY plays_active` + join + ` WHERE p.state<>'ended'`
	if state == statesActive {
		except += ` AND ` + statesShort
	}
	if cond != "" {
		except += ` AND ` + noIndex.Replace(cond)
	}
	err = db.QueryRowContext(r.Context(), `SELECT (`+all+`) - (`+except+`)`, append(append([]any{}, args...), args...)...).Scan(&n)
	return n, err
}

// searchPage reads every play matching where (a text search through the
// plays_search index) once, keeping its id and sort keys, and returns how
// many there are and the ids of the requested page in order.
func searchPage(r *http.Request, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, where string, args []any, sortBy string, limit, offset int) (int64, []int64, error) {
	join := ""
	if strings.Contains(where, "s.provider") {
		join = ` JOIN servers s ON s.id=p.server_id`
	}
	rows, err := db.QueryContext(r.Context(), `SELECT p.id, p.started_at, p.watched_ms FROM plays p`+join+` WHERE `+where, args...)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	type match struct{ id, started, watched int64 }
	var all []match
	for rows.Next() {
		var m match
		if err := rows.Scan(&m.id, &m.started, &m.watched); err != nil {
			return 0, nil, err
		}
		all = append(all, m)
	}
	if err := rows.Err(); err != nil {
		return 0, nil, err
	}
	key := func(m match) int64 { return m.started }
	desc := true
	switch sortBy {
	case "started_asc":
		desc = false
	case "watched_desc":
		key = func(m match) int64 { return m.watched }
	case "watched_asc":
		key = func(m match) int64 { return m.watched }
		desc = false
	}
	slices.SortFunc(all, func(a, b match) int {
		c := cmp.Compare(key(a), key(b))
		if c == 0 {
			c = cmp.Compare(a.id, b.id)
		}
		if desc {
			return -c
		}
		return c
	})
	ids := []int64{}
	for i := offset; i < len(all) && i < offset+limit; i++ {
		ids = append(ids, all[i].id)
	}
	return int64(len(all)), ids, nil
}

func (s *Server) listHistory(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	where, args, err := historyFilter(r, p)
	if err != nil {
		return err
	}
	limit := clampInt(r.URL.Query().Get("limit"), 50, 1, 500)
	offset := clampInt(r.URL.Query().Get("offset"), 0, 0, 1_000_000)
	order := "p.started_at DESC, p.id DESC"
	switch r.URL.Query().Get("sort") {
	case "started_asc":
		order = "p.started_at ASC, p.id ASC"
	case "watched_desc":
		order = "p.watched_ms DESC, p.id DESC"
	case "watched_asc":
		order = "p.watched_ms ASC, p.id ASC"
	}
	var total int64
	pageQ, pageArgs := `SELECT `+historyCols+` FROM plays p JOIN servers s ON s.id=p.server_id WHERE `+where+
		` ORDER BY `+order+` LIMIT ? OFFSET ?`, append(args, limit, offset)
	if database.TrigramMatch(strings.TrimSpace(r.URL.Query().Get("q"))) != "" {
		// Indexed text search: one pass over the matches gives both the
		// total and the page, instead of reading every match twice.
		var ids []int64
		if total, ids, err = searchPage(r, s.DB.R, where, args, r.URL.Query().Get("sort"), limit, offset); err != nil {
			return err
		}
		pageQ, pageArgs = `SELECT `+historyCols+` FROM plays p JOIN servers s ON s.id=p.server_id WHERE p.id IN (`+
			strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`) ORDER BY `+order, nil
		if len(ids) == 0 {
			pageQ = `SELECT ` + historyCols + ` FROM plays p JOIN servers s ON s.id=p.server_id WHERE 0`
		}
		for _, id := range ids {
			pageArgs = append(pageArgs, id)
		}
	} else if total, err = historyCount(r, p, s.DB.R); err != nil {
		return err
	}
	rows, err := s.DB.R.QueryContext(r.Context(), pageQ, pageArgs...)
	if err != nil {
		return err
	}
	defer rows.Close()
	ip := s.ipView(r)
	out := []HistoryRow{}
	for rows.Next() {
		h, err := scanHistory(rows, ip)
		if err != nil {
			return err
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ok(w, map[string]any{"total": total, "limit": limit, "offset": offset, "items": out})
}

func (s *Server) getHistory(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	p := principal(r)
	rows, err := s.DB.R.QueryContext(r.Context(), `SELECT `+historyCols+` FROM plays p JOIN servers s ON s.id=p.server_id WHERE p.id=?`, id)
	if err != nil {
		return err
	}
	var h HistoryRow
	found := false
	for rows.Next() {
		if h, err = scanHistory(rows, s.ipView(r)); err != nil {
			rows.Close()
			return err
		}
		found = true
	}
	rows.Close()
	if !found || !p.CanServer(h.ServerID) {
		return notFound("Play not found.")
	}
	evRows, err := s.DB.R.QueryContext(r.Context(), `SELECT ts,kind,position_ms,details FROM play_events WHERE play_id=? ORDER BY ts,id`, id)
	if err != nil {
		return err
	}
	defer evRows.Close()
	type ev struct {
		TS         int64           `json:"ts"`
		Kind       string          `json:"kind"`
		PositionMS *int64          `json:"position_ms"`
		Details    json.RawMessage `json:"details"`
	}
	evs := []ev{}
	for evRows.Next() {
		var e ev
		var d string
		if err := evRows.Scan(&e.TS, &e.Kind, &e.PositionMS, &d); err != nil {
			return err
		}
		e.Details = json.RawMessage(d)
		evs = append(evs, e)
	}
	return ok(w, map[string]any{"play": h, "events": evs})
}

func (s *Server) deleteHistory(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	p := principal(r)
	var serverID int64
	var title string
	err = s.DB.R.QueryRowContext(r.Context(), `SELECT server_id,title FROM plays WHERE id=?`, id).Scan(&serverID, &title)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !p.CanServer(serverID)) {
		return notFound("Play not found.")
	}
	if err != nil {
		return err
	}
	if _, err := s.DB.W.ExecContext(r.Context(), `DELETE FROM plays WHERE id=? AND state IN ('ended','short')`, id); err != nil {
		return err
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "history.deleted", strconv.FormatInt(id, 10), map[string]any{"title": title, "server_id": serverID})
	return ok(w, map[string]bool{"ok": true})
}

// exportHistory streams matching history as CSV or JSON (format=csv|json).
func (s *Server) exportHistory(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	where, args, err := historyFilter(r, p)
	if err != nil {
		return err
	}
	format := r.URL.Query().Get("format")
	if format != "csv" && format != "json" {
		return badRequest("format must be csv or json")
	}
	rows, err := s.DB.R.QueryContext(r.Context(), `SELECT `+historyCols+` FROM plays p JOIN servers s ON s.id=p.server_id WHERE `+where+` ORDER BY p.started_at, p.id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	ip := s.ipView(r)
	name := "waywatch-history-" + time.Now().UTC().Format("20060102-150405")
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "history.exported", format, map[string]any{"query": r.URL.RawQuery})
	if format == "json" {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.json"`)
		enc := json.NewEncoder(w)
		_, _ = w.Write([]byte(`{"format":"waywatch.history.v1","exported_at":"` + time.Now().UTC().Format(time.RFC3339) + `","items":[`))
		first := true
		for rows.Next() {
			h, err := scanHistory(rows, ip)
			if err != nil {
				return err
			}
			if !first {
				_, _ = w.Write([]byte(","))
			}
			first = false
			if err := enc.Encode(h); err != nil {
				return nil
			}
		}
		_, _ = w.Write([]byte("]}\n"))
		return rows.Err()
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"id", "server", "provider", "user", "type", "title", "series", "season", "episode", "year", "client", "device", "ip_address",
		"started_at_utc", "stopped_at_utc", "media_duration_s", "watched_s", "paused_s", "completion_pct", "play_method", "video_decision", "audio_decision",
		"transcode_reasons", "source_resolution", "stream_resolution", "source_video_codec", "stream_video_codec", "estimated_bytes", "outcome", "end_reason", "source", "profile"})
	for rows.Next() {
		h, err := scanHistory(rows, ip)
		if err != nil {
			return err
		}
		// Every text column goes through csvSafe: besides names and titles,
		// codecs, decisions and reasons come from the media server or from
		// an imported file, so none of them can be trusted not to start with
		// a formula character. The importer undoes the guard on every column.
		_ = cw.Write([]string{
			fmt.Sprint(h.ID), csvSafe(h.ServerName), csvSafe(h.Provider), csvSafe(h.UserName), csvSafe(h.ItemType), csvSafe(h.Title), csvSafe(h.SeriesTitle),
			optInt(h.SeasonNumber), optInt(h.EpisodeNumber), optInt(h.Year), csvSafe(h.Client), csvSafe(h.DeviceName), csvSafe(h.IPAddress),
			isoMS(&h.StartedAt), isoMS(h.StoppedAt), optSec(h.DurationMS), fmt.Sprint(h.WatchedMS / 1000), fmt.Sprint(h.PausedMS / 1000),
			optFloat(h.CompletionPct), csvSafe(h.PlayMethod), csvSafe(h.VideoDecision), csvSafe(h.AudioDecision), csvSafe(string(h.TranscodeReasons)), csvSafe(h.SourceResolution),
			csvSafe(h.StreamResolution), csvSafe(h.SourceVideoCodec), csvSafe(h.StreamVideoCodec), optInt(h.EstBytes), csvSafe(optStr(h.Outcome)), csvSafe(h.EndReason), csvSafe(h.Source), csvSafe(h.ProfileName),
		})
	}
	cw.Flush()
	return rows.Err()
}

// csvSafe neutralizes spreadsheet formula injection in user-controlled text.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func optInt(p *int64) string {
	if p == nil {
		return ""
	}
	return strconv.FormatInt(*p, 10)
}

func optSec(p *int64) string {
	if p == nil {
		return ""
	}
	return strconv.FormatInt(*p/1000, 10)
}

func optFloat(p *float64) string {
	if p == nil {
		return ""
	}
	return strconv.FormatFloat(*p, 'f', 1, 64)
}

func optStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func isoMS(p *int64) string {
	if p == nil {
		return ""
	}
	return time.UnixMilli(*p).UTC().Format(time.RFC3339)
}
