package api

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/analytics"
	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/people"
)

// statsFilter parses from/to (Unix ms), server_id and tz (IANA). Defaults to
// the last 30 days. Ranges are limited to 5 years.
func statsFilter(r *http.Request) (analytics.Filter, error) {
	q := r.URL.Query()
	f := analytics.Filter{ServerScope: principal(r).ServerScope, Loc: time.UTC}
	if tz := q.Get("tz"); tz != "" {
		loc, err := time.LoadLocation(tz)
		if err != nil {
			return f, badRequest("unknown time zone")
		}
		f.Loc = loc
	}
	now := time.Now()
	f.To = now
	f.From = now.AddDate(0, 0, -30)
	if v := q.Get("from"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return f, badRequest("invalid from")
		}
		f.From = time.UnixMilli(n)
	}
	if v := q.Get("to"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return f, badRequest("invalid to")
		}
		f.To = time.UnixMilli(n)
	}
	if !f.From.Before(f.To) {
		return f, badRequest("from must be before to")
	}
	if f.To.Sub(f.From) > 5*366*24*time.Hour {
		return f, badRequest("range is limited to 5 years")
	}
	if v := q.Get("server_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			return f, badRequest("invalid server_id")
		}
		f.ServerID = n
	}
	return f, nil
}

func analyticsErr(err error) error {
	if errors.Is(err, analytics.ErrBadRequest) {
		return badRequest(strings.TrimPrefix(err.Error(), "bad request: "))
	}
	return err
}

func (s *Server) statsSummary(w http.ResponseWriter, r *http.Request) error {
	f, err := statsFilter(r)
	if err != nil {
		return err
	}
	sum, err := s.Analytics.Summary(r.Context(), f)
	if err != nil {
		return err
	}
	return ok(w, sum)
}

func (s *Server) statsTimeseries(w http.ResponseWriter, r *http.Request) error {
	f, err := statsFilter(r)
	if err != nil {
		return err
	}
	bucket := r.URL.Query().Get("bucket")
	if bucket == "" {
		bucket = "day"
	}
	pts, err := s.Analytics.Timeseries(r.Context(), f, bucket)
	if err != nil {
		return analyticsErr(err)
	}
	return ok(w, map[string]any{"bucket": bucket, "points": pts})
}

func (s *Server) statsBreakdown(w http.ResponseWriter, r *http.Request) error {
	f, err := statsFilter(r)
	if err != nil {
		return err
	}
	dim := r.URL.Query().Get("dimension")
	items, err := s.Analytics.Breakdown(r.Context(), f, dim, clampInt(r.URL.Query().Get("limit"), 10, 1, 100))
	if err != nil {
		return analyticsErr(err)
	}
	return ok(w, map[string]any{"dimension": dim, "items": items})
}

func (s *Server) statsTop(w http.ResponseWriter, r *http.Request) error {
	f, err := statsFilter(r)
	if err != nil {
		return err
	}
	items, err := s.Analytics.Top(r.Context(), f, r.URL.Query().Get("kind"), cmp.Or(r.URL.Query().Get("sort"), analytics.TopByPlays), clampInt(r.URL.Query().Get("limit"), 10, 1, 100))
	if err != nil {
		return analyticsErr(err)
	}
	return ok(w, map[string]any{"items": items})
}

func (s *Server) statsConcurrency(w http.ResponseWriter, r *http.Request) error {
	f, err := statsFilter(r)
	if err != nil {
		return err
	}
	bucket := r.URL.Query().Get("bucket")
	if bucket == "" {
		bucket = "day"
	}
	pts, err := s.Analytics.Concurrency(r.Context(), f, bucket)
	if err != nil {
		return analyticsErr(err)
	}
	return ok(w, map[string]any{"bucket": bucket, "points": pts})
}

// scopeClause restricts a server_id column to the principal's scope.
func scopeClause(p *auth.Principal, col string) (string, []any) {
	if p.ServerScope == nil {
		return "1=1", nil
	}
	if len(p.ServerScope) == 0 {
		return "0", nil
	}
	args := make([]any, len(p.ServerScope))
	for i, id := range p.ServerScope {
		args[i] = id
	}
	return col + " IN (" + strings.TrimSuffix(strings.Repeat("?,", len(p.ServerScope)), ",") + ")", args
}

// MediaUser is a media server account with aggregates.
type MediaUser struct {
	ID             int64   `json:"id"`
	ServerID       int64   `json:"server_id"`
	ServerName     string  `json:"server_name"`
	Provider       string  `json:"provider"`
	RemoteID       string  `json:"remote_id"`
	Name           string  `json:"name"`
	IsAdmin        bool    `json:"is_admin"`
	IsDisabled     bool    `json:"is_disabled"`
	PersonID       *int64  `json:"person_id"`
	PersonName     *string `json:"person_name"`
	Plays          int64   `json:"plays"`
	WatchedMS      int64   `json:"watched_ms"`
	LastActivityAt *int64  `json:"last_activity_at"`
	FirstSeenAt    int64   `json:"first_seen_at"`
	WHMCSClientID  *int64  `json:"whmcs_client_id"`
	// Labels and groups of the account; omitted when it has none.
	Labels []people.LabelRef `json:"labels,omitempty"`
}

const mediaUserColumns = `SELECT u.id,u.server_id,s.name,s.provider,u.remote_id,u.name,u.is_admin,u.is_disabled,u.person_id,
	(SELECT display_name FROM people WHERE id=u.person_id),
	(SELECT COUNT(*) FROM plays p WHERE p.media_user_id=u.id AND p.state='ended'),
	(SELECT COALESCE(SUM(watched_ms),0) FROM plays p WHERE p.media_user_id=u.id AND p.state='ended'),
	u.last_activity_at,u.first_seen_at,u.whmcs_client_id`

const mediaUserSelect = mediaUserColumns + ` FROM media_users u JOIN servers s ON s.id=u.server_id`

func scanMediaUser(row interface{ Scan(...any) error }) (MediaUser, error) {
	var u MediaUser
	err := row.Scan(&u.ID, &u.ServerID, &u.ServerName, &u.Provider, &u.RemoteID, &u.Name, &u.IsAdmin, &u.IsDisabled, &u.PersonID,
		&u.PersonName, &u.Plays, &u.WatchedMS, &u.LastActivityAt, &u.FirstSeenAt, &u.WHMCSClientID)
	return u, err
}

// userOrder returns the ORDER BY columns of a user list sort. Alone, name is
// ascending and the others descending.
func userOrder(sort string) (string, error) {
	name, dir, hasDir := strings.Cut(strings.Replace(sort, "first_seen", "first", 1), "_")
	if !hasDir {
		dir = "desc"
		if name == "name" {
			dir = "asc"
		}
	}
	col, ok := map[string]string{"": "COALESCE(u.last_activity_at,0)", "activity": "COALESCE(u.last_activity_at,0)", "plays": "COALESCE(t.plays,0)",
		"watched": "COALESCE(t.watched,0)", "name": "u.name COLLATE NOCASE", "first": "u.first_seen_at"}[name]
	if !ok || (dir != "asc" && dir != "desc") {
		return "", badRequest("sort must be activity, plays, watched, name or first_seen, optionally with _asc or _desc, or match")
	}
	return col + " " + strings.ToUpper(dir) + ", u.name, u.id", nil
}

// likeEscaper makes text literal in a LIKE pattern with ESCAPE '\'.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	where, args := scopeClause(p, "u.server_id")
	if v := r.URL.Query().Get("server_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return badRequest("invalid server_id")
		}
		where += " AND u.server_id=?"
		args = append(args, n)
	}
	if v := strings.TrimSpace(r.URL.Query().Get("q")); v != "" {
		client, _ := strconv.ParseInt(v, 10, 64) // also a WHMCS client ID
		where += ` AND (u.name LIKE ? ESCAPE '\' OR u.whmcs_client_id=?`
		like := "%" + likeEscaper.Replace(v) + "%"
		args = append(args, like, client)
		if p.Can(auth.PermUsersManage) { // addresses are searched only for callers who may see them
			where += ` OR u.email LIKE ? ESCAPE '\'`
			args = append(args, like)
		}
		where += ")"
	}
	if id, set, err := parseID(r, "person_id"); err != nil {
		return err
	} else if set {
		where += " AND u.person_id=?"
		args = append(args, id)
	}
	if id, set, err := parseID(r, "label_id"); err != nil {
		return err
	} else if set {
		where += " AND u.id IN (SELECT media_user_id FROM media_user_labels WHERE label_id=?)"
		args = append(args, id)
	}
	switch r.URL.Query().Get("linked") {
	case "":
	case "1":
		where += " AND u.person_id IS NOT NULL"
	case "0":
		where += " AND u.person_id IS NULL"
	default:
		return badRequest("linked must be 0 or 1")
	}
	var total int64
	if err := s.DB.R.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM media_users u WHERE `+where, args...).Scan(&total); err != nil {
		return err
	}
	limit := clampInt(r.URL.Query().Get("limit"), 50, 1, 500)
	offset := clampInt(r.URL.Query().Get("offset"), 0, 0, 1_000_000)
	// The page of users is chosen first so the per-user play totals are
	// computed for that page only, not for every user before sorting (with
	// a million plays that took seconds; docs/performance.md). Sorting by
	// plays or watched time needs every total, added up in one pass over the
	// plays_ended_user index.
	sortBy := r.URL.Query().Get("sort")
	var closest string // orders names equal to q first, then those starting with it
	if sortBy == "match" {
		sortBy = ""
		q := likeEscaper.Replace(strings.TrimSpace(r.URL.Query().Get("q")))
		closest = `(u.name LIKE ? ESCAPE '\') + (u.name LIKE ? ESCAPE '\') DESC, `
		args = append([]any{q, q + "%"}, args...)
	}
	order, err := userOrder(sortBy)
	if err != nil {
		return err
	}
	order = closest + order
	from := `media_users u`
	if strings.Contains(order, "t.") {
		from += ` LEFT JOIN (SELECT media_user_id, COUNT(*) AS plays, SUM(watched_ms) AS watched FROM plays WHERE state='ended' GROUP BY media_user_id) t
			ON t.media_user_id=u.id`
	}
	rows, err := s.DB.R.QueryContext(r.Context(), mediaUserColumns+` FROM (SELECT u.*, ROW_NUMBER() OVER (ORDER BY `+order+`) AS pos FROM `+from+
		` WHERE `+where+` ORDER BY pos LIMIT ? OFFSET ?) u JOIN servers s ON s.id=u.server_id ORDER BY u.pos`, append(args, limit, offset)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []MediaUser{}
	for rows.Next() {
		u, err := scanMediaUser(rows)
		if err != nil {
			return err
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := s.attachLabels(r.Context(), out); err != nil {
		return err
	}
	return ok(w, map[string]any{"total": total, "items": out})
}

func (s *Server) getUser(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	p := principal(r)
	u, err := scanMediaUser(s.DB.R.QueryRowContext(r.Context(), mediaUserSelect+` WHERE u.id=?`, id))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !p.CanServer(u.ServerID)) {
		return notFound("User not found.")
	}
	if err != nil {
		return err
	}
	ctx := r.Context()
	var st struct {
		Plays        int64    `json:"plays"`
		WatchedMS    int64    `json:"watched_ms"`
		TranscodePct *float64 `json:"transcode_pct"`
		EstBytes     int64    `json:"est_bytes"`
		Completed    int64    `json:"completed"`
		ShortPlays   int64    `json:"short_plays"` // attempts too short to count as a play
	}
	type dev struct {
		Name   string `json:"name"`
		Client string `json:"client"`
		Plays  int64  `json:"plays"`
	}
	type cl struct {
		Label string `json:"label"`
		Plays int64  `json:"plays"`
	}
	// The totals, devices and clients come from one read of the user's plays:
	// a busy account has tens of thousands of them.
	rows, err := s.DB.R.QueryContext(ctx, `SELECT device_name, client, COUNT(*), COALESCE(SUM(watched_ms),0), COALESCE(SUM(play_method='transcode'),0),
		COALESCE(SUM(est_bytes),0), COALESCE(SUM(outcome='completed'),0) FROM plays WHERE media_user_id=? AND state='ended' GROUP BY device_name, client`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	var transcodes int64
	byDevice, byClient := map[string]dev{}, map[string]int64{}
	for rows.Next() {
		var name, client string
		var plays, watched, tc, bytes, completed int64
		if err := rows.Scan(&name, &client, &plays, &watched, &tc, &bytes, &completed); err != nil {
			return err
		}
		st.Plays += plays
		st.WatchedMS += watched
		st.EstBytes += bytes
		st.Completed += completed
		transcodes += tc
		d := byDevice[name]
		byDevice[name] = dev{name, max(d.Client, client), d.Plays + plays}
		byClient[client] += plays
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := s.DB.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM plays WHERE media_user_id=? AND state='short'`, id).Scan(&st.ShortPlays); err != nil {
		return err
	}
	if st.Plays > 0 {
		v := float64(transcodes) / float64(st.Plays) * 100
		st.TranscodePct = &v
	}
	devices := slices.SortedFunc(maps.Values(byDevice), func(a, b dev) int { return cmp.Or(cmp.Compare(b.Plays, a.Plays), cmp.Compare(a.Name, b.Name)) })
	devices = append([]dev{}, devices[:min(len(devices), 10)]...)
	clients := []cl{}
	for label, plays := range byClient {
		clients = append(clients, cl{label, plays})
	}
	slices.SortFunc(clients, func(a, b cl) int { return cmp.Or(cmp.Compare(b.Plays, a.Plays), cmp.Compare(a.Label, b.Label)) })
	clients = clients[:min(len(clients), 10)]
	recent := []HistoryRow{}
	rows, err = s.DB.R.QueryContext(ctx, `SELECT `+historyCols+` FROM plays p JOIN servers s ON s.id=p.server_id WHERE p.media_user_id=? AND p.state='ended'
		ORDER BY p.started_at DESC LIMIT 20`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	ip := s.ipView(r)
	for rows.Next() {
		h, err := scanHistory(rows, ip)
		if err != nil {
			return err
		}
		recent = append(recent, h)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	one := []MediaUser{u}
	if err := s.attachLabels(ctx, one); err != nil {
		return err
	}
	u = one[0]
	if u.Labels == nil {
		u.Labels = []people.LabelRef{}
	}
	// The linked person as this caller may see it: only accounts on servers
	// in scope, and totals combined over those accounts only.
	var person *people.Person
	if u.PersonID != nil {
		person, err = s.peopleStore().Get(ctx, *u.PersonID, p.ServerScope)
		if err != nil && !errors.Is(err, people.ErrNotFound) {
			return err
		}
	}
	emails, err := s.visibleEmails(r, id)
	if err != nil {
		return err
	}
	whmcs, err := s.peopleStore().WHMCSClientLink(ctx)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"user": u, "whmcs_link": whmcs, "emails": emails, "stats": st, "devices": devices, "clients": clients, "recent": recent,
		"person": person, "management": s.userManagement(ctx, u.ServerID, u.IsAdmin)})
}

// attachLabels fills the labels of a page of users.
func (s *Server) attachLabels(ctx context.Context, users []MediaUser) error {
	ids := make([]int64, len(users))
	for i, u := range users {
		ids[i] = u.ID
	}
	m, err := s.peopleStore().UserLabels(ctx, ids)
	if err != nil {
		return err
	}
	for i := range users {
		users[i].Labels = m[users[i].ID]
	}
	return nil
}

func (s *Server) listLibraries(w http.ResponseWriter, r *http.Request) error {
	where, args := scopeClause(principal(r), "l.server_id")
	if v := r.URL.Query().Get("server_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return badRequest("invalid server_id")
		}
		where += " AND l.server_id=?"
		args = append(args, n)
	}
	rows, err := s.DB.R.QueryContext(r.Context(), `SELECT l.id,l.server_id,s.name,l.remote_id,l.name,l.kind,l.item_count,l.updated_at
		FROM libraries l JOIN servers s ON s.id=l.server_id WHERE `+where+` ORDER BY s.name, l.name`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	type lib struct {
		ID         int64  `json:"id"`
		ServerID   int64  `json:"server_id"`
		ServerName string `json:"server_name"`
		RemoteID   string `json:"remote_id"`
		Name       string `json:"name"`
		Kind       string `json:"kind"`
		ItemCount  *int64 `json:"item_count"`
		UpdatedAt  int64  `json:"updated_at"`
	}
	out := []lib{}
	for rows.Next() {
		var l lib
		if err := rows.Scan(&l.ID, &l.ServerID, &l.ServerName, &l.RemoteID, &l.Name, &l.Kind, &l.ItemCount, &l.UpdatedAt); err != nil {
			return err
		}
		out = append(out, l)
	}
	return ok(w, map[string]any{"items": out})
}

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) error {
	where, args := scopeClause(principal(r), "d.server_id")
	if v := r.URL.Query().Get("server_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return badRequest("invalid server_id")
		}
		where += " AND d.server_id=?"
		args = append(args, n)
	}
	rows, err := s.DB.R.QueryContext(r.Context(), `SELECT d.id,d.server_id,s.name,d.remote_id,d.name,d.client,d.app_version,d.last_user_id,COALESCE(u.name,''),
		d.first_seen_at,d.last_seen_at,(SELECT COUNT(*) FROM plays p WHERE p.device_id=d.id AND p.state='ended')
		FROM devices d JOIN servers s ON s.id=d.server_id LEFT JOIN media_users u ON u.id=d.last_user_id
		WHERE `+where+` ORDER BY d.last_seen_at DESC LIMIT 5000`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	type device struct {
		ID           int64  `json:"id"`
		ServerID     int64  `json:"server_id"`
		ServerName   string `json:"server_name"`
		RemoteID     string `json:"remote_id"`
		Name         string `json:"name"`
		Client       string `json:"client"`
		AppVersion   string `json:"app_version"`
		LastUserID   *int64 `json:"last_user_id"`
		LastUserName string `json:"last_user_name"`
		FirstSeenAt  int64  `json:"first_seen_at"`
		LastSeenAt   int64  `json:"last_seen_at"`
		Plays        int64  `json:"plays"`
	}
	out := []device{}
	for rows.Next() {
		var d device
		if err := rows.Scan(&d.ID, &d.ServerID, &d.ServerName, &d.RemoteID, &d.Name, &d.Client, &d.AppVersion, &d.LastUserID, &d.LastUserName,
			&d.FirstSeenAt, &d.LastSeenAt, &d.Plays); err != nil {
			return err
		}
		out = append(out, d)
	}
	return ok(w, map[string]any{"items": out})
}
