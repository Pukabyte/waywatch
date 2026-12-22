// Package requests joins the recent requests of a request manager (Seerr,
// Jellyseerr, Overseerr) with Waywatch's tracked library and play history:
// who asked for what, when it appeared in the library, and whether anybody
// (or somebody who looks like the requester) has watched it.
//
// Matching is by id first (TMDb, then TVDb, then IMDb) and only then by
// normalized title and year. Every entry says how it matched, and the
// requester is linked to media server users by name only as a hint: the two
// systems share no account identifier, so the link is never assumed.
package requests

import (
	"context"
	"database/sql"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/integrations"
)

// Match values say how a request was matched to library items.
const (
	MatchTMDb      = "tmdb"
	MatchTVDb      = "tvdb"
	MatchIMDb      = "imdb"
	MatchTitleYear = "title_year" // normalized title and year (TV: +-1 year)
	MatchTitle     = "title"      // normalized title only: the year was unknown on one side
	MatchNone      = "none"
)

// DefaultUnwatchedDays is the default age after which an available, unwatched
// request is reported as overdue.
const DefaultUnwatchedDays = 14

// seerrTimeout bounds listing the requests, and looking up their titles.
const seerrTimeout = 45 * time.Second

// BadRequestError reports an invalid query value.
type BadRequestError struct{ Msg string }

func (e *BadRequestError) Error() string { return e.Msg }

// Service builds the Requests view.
type Service struct {
	db  *database.DB
	mgr *integrations.Manager
	now func() time.Time
	ttl time.Duration

	mu    sync.Mutex
	cache map[cacheKey]cacheVal
}

type cacheKey struct {
	id    int64
	limit int
}

type cacheVal struct {
	at   time.Time
	reqs []integrations.SeerrRequest
}

// New creates a service. Seerr answers are reused for a minute so that
// reloading the page does not query it each time.
func New(db *database.DB, mgr *integrations.Manager) *Service {
	return &Service{db: db, mgr: mgr, now: time.Now, ttl: time.Minute, cache: map[cacheKey]cacheVal{}}
}

// Query selects what to return.
type Query struct {
	// Scope limits matching to these servers (nil = all).
	Scope         []int64
	IntegrationID int64 // 0 = every enabled Seerr integration
	Limit         int   // requests fetched per integration (default 100, max 200)
	UnwatchedDays int   // default DefaultUnwatchedDays
	// Filter is "", "all", "unwatched" (in the library, nobody watched it,
	// available for at least UnwatchedDays), "watched" or "waiting" (not in
	// the library yet).
	Filter string
}

// User is a media server user whose name equals one of the requester's
// names. It is a hint, never a confirmed link.
type User struct {
	ID       int64  `json:"id"`
	ServerID int64  `json:"server_id"`
	Name     string `json:"name"`
	PersonID *int64 `json:"person_id,omitempty"`
	Plays    int    `json:"plays"` // finished plays of this request's items
}

// Viewer is someone who played the requested item.
type Viewer struct {
	Name         string `json:"name"`
	ServerID     int64  `json:"server_id"`
	Plays        int    `json:"plays"`
	LastPlayedAt int64  `json:"last_played_at"`
}

// Item is a library item a request matched.
type Item struct {
	ServerID int64  `json:"server_id"`
	RemoteID string `json:"remote_id"`
	Title    string `json:"title"`
	Type     string `json:"type"`
	Year     *int64 `json:"year,omitempty"`
	AddedAt  *int64 `json:"added_at,omitempty"`
}

// Entry is one request with what Waywatch knows about it.
type Entry struct {
	integrations.SeerrRequest
	IntegrationID   int64  `json:"integration_id"`
	IntegrationName string `json:"integration_name"`

	// Match is how the request was matched to library items (see the Match
	// constants). Tracked is false for MatchNone: Waywatch then knows
	// nothing about plays, which is not the same as "not watched".
	Match   string `json:"match"`
	Tracked bool   `json:"tracked"`
	Items   []Item `json:"items"`
	// LibraryAddedAt is the earliest time a matched item was added to the
	// library (the server's own date, else when Waywatch first listed it).
	LibraryAddedAt *int64 `json:"library_added_at,omitempty"`
	// AvailableSince is Seerr's mediaAddedAt, else LibraryAddedAt.
	AvailableSince *int64 `json:"available_since,omitempty"`

	Plays        int      `json:"plays"`
	Viewers      []Viewer `json:"viewers"`
	ViewerCount  int      `json:"viewer_count"`
	FirstPlayed  *int64   `json:"first_played_at,omitempty"`
	LastPlayedAt *int64   `json:"last_played_at,omitempty"`
	// Watched is true when anybody finished playing a matched item.
	Watched bool `json:"watched"`
	// RequesterHints are media users named like the requester. Empty when
	// none matches; RequesterWatched is then null.
	RequesterHints   []User `json:"requester_hints"`
	RequesterWatched *bool  `json:"requester_watched,omitempty"`
	// UnwatchedOverdue: tracked, nobody watched it, and it has been
	// available for at least the query's UnwatchedDays.
	UnwatchedOverdue bool `json:"unwatched_overdue"`
	DaysAvailable    *int `json:"days_available,omitempty"`
}

// Source reports the outcome per integration.
type Source struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	Count int    `json:"count"`
}

// Summary counts the returned requests (after the filter).
type Summary struct {
	Total            int `json:"total"`
	InLibrary        int `json:"in_library"`
	Watched          int `json:"watched"`
	UnwatchedOverdue int `json:"unwatched_overdue"`
	Waiting          int `json:"waiting"`
}

// Result is the Requests view.
type Result struct {
	Requests      []Entry  `json:"requests"`
	Sources       []Source `json:"sources"`
	Summary       Summary  `json:"summary"`
	UnwatchedDays int      `json:"unwatched_days"`
	GeneratedAt   int64    `json:"generated_at"`
}

// List fetches recent requests and joins them with the library and plays.
func (s *Service) List(ctx context.Context, q Query) (*Result, error) {
	if q.Limit <= 0 {
		q.Limit = 100
	}
	if q.Limit > integrations.MaxSeerrRequests {
		q.Limit = integrations.MaxSeerrRequests
	}
	if q.UnwatchedDays <= 0 {
		q.UnwatchedDays = DefaultUnwatchedDays
	}
	if q.UnwatchedDays > 3650 {
		return nil, bad("unwatched_days must be at most 3650")
	}
	switch q.Filter {
	case "", "all", "unwatched", "watched", "waiting":
	default:
		return nil, bad("filter must be all, unwatched, watched or waiting")
	}
	res := &Result{Requests: []Entry{}, Sources: []Source{}, UnwatchedDays: q.UnwatchedDays, GeneratedAt: s.now().UnixMilli()}
	if s.mgr == nil {
		return res, nil
	}
	list, err := s.mgr.Store().List(ctx)
	if err != nil {
		return nil, err
	}
	m, err := s.newMatcher(ctx, q.Scope)
	if err != nil {
		return nil, err
	}
	for _, it := range list {
		if it.Kind != "seerr" || !it.Enabled || (q.IntegrationID != 0 && it.ID != q.IntegrationID) {
			continue
		}
		src := Source{ID: it.ID, Name: it.Name}
		feed, reqs, err := s.fetch(ctx, it.ID, q.Limit)
		if err != nil {
			src.Error = integrations.Message(err)
			res.Sources = append(res.Sources, src)
			continue
		}
		if err := m.load(ctx, feed, reqs); err != nil {
			return nil, err
		}
		src.OK, src.Count = true, len(reqs)
		res.Sources = append(res.Sources, src)
		for _, r := range reqs {
			e, err := m.entry(ctx, r, q.UnwatchedDays, s.now())
			if err != nil {
				return nil, err
			}
			e.IntegrationID, e.IntegrationName = it.ID, it.Name
			res.Requests = append(res.Requests, e)
		}
	}
	sort.SliceStable(res.Requests, func(i, j int) bool { return res.Requests[i].RequestedAt > res.Requests[j].RequestedAt })
	kept := res.Requests[:0]
	for _, e := range res.Requests {
		inLib := e.Tracked
		switch q.Filter {
		case "unwatched":
			if !e.UnwatchedOverdue {
				continue
			}
		case "watched":
			if !e.Watched {
				continue
			}
		case "waiting":
			if inLib || e.MediaStatus == "available" {
				continue
			}
		}
		kept = append(kept, e)
		res.Summary.Total++
		if inLib {
			res.Summary.InLibrary++
		} else {
			res.Summary.Waiting++
		}
		if e.Watched {
			res.Summary.Watched++
		}
		if e.UnwatchedOverdue {
			res.Summary.UnwatchedOverdue++
		}
	}
	res.Requests = kept
	return res, nil
}

// fetch returns the recent requests, without titles. The slice is the
// caller's own.
func (s *Service) fetch(ctx context.Context, id int64, limit int) (integrations.RequestFeed, []integrations.SeerrRequest, error) {
	_, feed, err := s.mgr.RequestFeed(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	key := cacheKey{id, limit}
	s.mu.Lock()
	if c, ok := s.cache[key]; ok && s.now().Sub(c.at) < s.ttl {
		s.mu.Unlock()
		return feed, slices.Clone(c.reqs), nil
	}
	s.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, seerrTimeout)
	defer cancel()
	reqs, err := feed.Requests(cctx, limit)
	if err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	if len(s.cache) > 50 {
		s.cache = map[cacheKey]cacheVal{}
	}
	s.cache[key] = cacheVal{at: s.now(), reqs: reqs}
	s.mu.Unlock()
	return feed, slices.Clone(reqs), nil
}

func bad(msg string) error { return &BadRequestError{Msg: msg} }

// ---------------------------------------------------------------- matching

type libItem struct {
	Item
	yr int64 // 0 = unknown
}

type matcher struct {
	db    *database.DB
	scope []int64
	// The requested movies and series, by external id and by title.
	tmdb, tvdb, imdb map[string][]*libItem // key: type+":"+id
	titles           map[string][]*libItem // key: type+":"+normalized title
	users            map[string][]User     // lower-cased name -> users
}

func scopeCond(col string, scope []int64) (string, []any) {
	if scope == nil {
		return "1=1", nil
	}
	if len(scope) == 0 {
		return "0", nil
	}
	args := make([]any, len(scope))
	for i, id := range scope {
		args[i] = id
	}
	return col + " IN (" + strings.TrimSuffix(strings.Repeat("?,", len(scope)), ",") + ")", args
}

// newMatcher returns a matcher that knows the media users; load adds the
// library items.
func (s *Service) newMatcher(ctx context.Context, scope []int64) (*matcher, error) {
	m := &matcher{db: s.db, scope: scope, tmdb: map[string][]*libItem{}, tvdb: map[string][]*libItem{}, imdb: map[string][]*libItem{},
		titles: map[string][]*libItem{}, users: map[string][]User{}}
	uw, uargs := scopeCond("server_id", scope)
	urows, err := s.db.R.QueryContext(ctx, `SELECT id, server_id, name, person_id FROM media_users WHERE `+uw, uargs...)
	if err != nil {
		return nil, err
	}
	defer urows.Close()
	for urows.Next() {
		var u User
		var person sql.NullInt64
		if err := urows.Scan(&u.ID, &u.ServerID, &u.Name, &person); err != nil {
			return nil, err
		}
		if person.Valid {
			p := person.Int64
			u.PersonID = &p
		}
		k := strings.ToLower(strings.TrimSpace(u.Name))
		if k != "" {
			m.users[k] = append(m.users[k], u)
		}
	}
	return m, urows.Err()
}

// load finds the library items of one integration's requests and fills in the
// requests' titles. A library can hold hundreds of thousands of movies and
// series, so only the requested ones are read: by id first, and by title for
// the requests left over. Seerr is asked only for the titles of those.
func (m *matcher) load(ctx context.Context, feed integrations.RequestFeed, reqs []integrations.SeerrRequest) error {
	// A matcher holds one integration's items at a time.
	clear(m.tmdb)
	clear(m.tvdb)
	clear(m.imdb)
	clear(m.titles)
	tmdb, tvdb, imdb := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, r := range reqs {
		tmdb[strconv.FormatInt(r.TMDbID, 10)] = true
		if r.TVDbID != 0 {
			tvdb[strconv.FormatInt(r.TVDbID, 10)] = true
		}
		if r.IMDbID != "" {
			imdb[strings.ToLower(r.IMDbID)] = true
		}
	}
	for _, by := range []struct {
		col  string
		want map[string]bool
		into map[string][]*libItem
	}{{"tmdb_id", tmdb, m.tmdb}, {"tvdb_id", tvdb, m.tvdb}, {"imdb_id", imdb, m.imdb}} {
		if err := m.items(ctx, byIDCond(by.col), by.want, func(it *libItem, ids [3]string) {
			id := map[string]string{"tmdb_id": ids[0], "tvdb_id": ids[1], "imdb_id": strings.ToLower(ids[2])}[by.col]
			by.into[it.Type+":"+id] = append(by.into[it.Type+":"+id], it)
		}); err != nil {
			return err
		}
	}

	var left []int
	var untitled []integrations.SeerrRequest
	for i := range reqs {
		r := &reqs[i]
		if items, _ := m.find(*r); len(items) > 0 && items[0].Title != "" {
			r.Title, r.Year = items[0].Title, int(items[0].yr)
			continue
		}
		left = append(left, i)
		untitled = append(untitled, *r)
	}
	if len(left) == 0 {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, seerrTimeout)
	defer cancel()
	feed.FillTitles(cctx, untitled)
	titles := map[string]bool{}
	for i, at := range left {
		reqs[at] = untitled[i]
		if items, _ := m.find(reqs[at]); len(items) == 0 {
			if n := normTitle(reqs[at].Title); n != "" {
				titles[libType(reqs[at])+":"+n] = true
			}
		}
	}
	if len(titles) == 0 {
		return nil
	}
	return m.loadTitles(ctx, titles)
}

// titleScan reads the titles of present movies and series from an index
// alone. INDEXED BY, because reading the items themselves takes many seconds.
const titleScan = `SELECT id, item_type, title FROM library_items INDEXED BY library_items_requestable
	WHERE removed_at IS NULL AND item_type IN ('movie','series') AND `

// loadTitles reads the items with one of the given titles (type and
// normalized title).
func (m *matcher) loadTitles(ctx context.Context, want map[string]bool) error {
	if m.scope != nil && len(m.scope) == 0 {
		return nil // no server to look in
	}
	w, args := scopeCond("server_id", m.scope)
	rows, err := m.db.R.QueryContext(ctx, titleScan+w, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	ids := map[string]bool{}
	for rows.Next() {
		var id int64
		var typ, title string
		if err := rows.Scan(&id, &typ, &title); err != nil {
			return err
		}
		if want[typ+":"+normTitle(title)] {
			ids[strconv.FormatInt(id, 10)] = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	return m.items(ctx, " WHERE id IN (", ids, func(it *libItem, _ [3]string) {
		k := it.Type + ":" + normTitle(it.Title)
		m.titles[k] = append(m.titles[k], it)
	})
}

// byIDCond selects items by an external id column, through its index.
func byIDCond(col string) string {
	return " INDEXED BY library_items_" + strings.TrimSuffix(col, "_id") + " WHERE " + col + "<>'' AND " + col + " IN ("
}

// items calls add with every present movie and series in scope that matches
// one of the values; cond ends with an open IN list. ids are the TMDb, TVDb
// and IMDb ids.
func (m *matcher) items(ctx context.Context, cond string, values map[string]bool, add func(it *libItem, ids [3]string)) error {
	if m.scope != nil && len(m.scope) == 0 {
		return nil // no server to look in
	}
	for vals := range slices.Chunk(slices.Sorted(maps.Keys(values)), 500) {
		if err := m.itemChunk(ctx, cond, vals, add); err != nil {
			return err
		}
	}
	return nil
}

func (m *matcher) itemChunk(ctx context.Context, cond string, vals []string, add func(it *libItem, ids [3]string)) error {
	w, wargs := scopeCond("server_id", m.scope)
	args := make([]any, 0, len(vals)+len(wargs))
	for _, v := range vals {
		args = append(args, v)
	}
	rows, err := m.db.R.QueryContext(ctx, `SELECT server_id, remote_id, item_type, title, year, added_at, first_seen_at, tmdb_id, tvdb_id, imdb_id
		FROM library_items`+cond+strings.TrimSuffix(strings.Repeat("?,", len(vals)), ",")+`)
		AND removed_at IS NULL AND item_type IN ('movie','series') AND `+w+` ORDER BY id`, append(args, wargs...)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var it libItem
		var year, added sql.NullInt64
		var first int64
		var ids [3]string
		if err := rows.Scan(&it.ServerID, &it.RemoteID, &it.Type, &it.Title, &year, &added, &first, &ids[0], &ids[1], &ids[2]); err != nil {
			return err
		}
		if year.Valid {
			y := year.Int64
			it.Year, it.yr = &y, y
		}
		at := first
		if added.Valid && added.Int64 > 0 {
			at = added.Int64
		}
		it.AddedAt = &at
		add(&it, ids)
	}
	return rows.Err()
}

// libType is the library's item type for a request.
func libType(r integrations.SeerrRequest) string {
	if r.Type == "tv" {
		return "series"
	}
	return "movie"
}

func normTitle(s string) string {
	var b strings.Builder
	for _, r := range fold.Replace(strings.ToLower(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// find returns the matched items and how they matched.
func (m *matcher) find(r integrations.SeerrRequest) ([]*libItem, string) {
	typ := libType(r)
	if items := m.tmdb[typ+":"+strconv.FormatInt(r.TMDbID, 10)]; len(items) > 0 {
		return items, MatchTMDb
	}
	if r.TVDbID != 0 && typ == "series" {
		if items := m.tvdb[typ+":"+strconv.FormatInt(r.TVDbID, 10)]; len(items) > 0 {
			return items, MatchTVDb
		}
	}
	if r.IMDbID != "" {
		if items := m.imdb[typ+":"+strings.ToLower(r.IMDbID)]; len(items) > 0 {
			return items, MatchIMDb
		}
	}
	norm := normTitle(r.Title)
	if norm == "" {
		return nil, MatchNone
	}
	var exact, loose []*libItem
	for _, it := range m.titles[typ+":"+norm] {
		switch {
		case r.Year == 0 || it.yr == 0:
			loose = append(loose, it)
		case yearsAgree(typ, int64(r.Year), it.yr):
			exact = append(exact, it)
		}
	}
	if len(exact) > 0 {
		return exact, MatchTitleYear
	}
	if len(loose) > 0 {
		return loose, MatchTitle
	}
	return nil, MatchNone
}

// yearsAgree: movies must agree; a series' first air year may differ by one
// between sources.
func yearsAgree(typ string, a, b int64) bool {
	d := a - b
	if typ == "movie" {
		return d == 0
	}
	return d >= -1 && d <= 1
}

type playRow struct {
	user     string
	userID   sql.NullInt64
	person   sql.NullInt64
	serverID int64
	plays    int
	first    int64
	last     int64
}

func (m *matcher) entry(ctx context.Context, r integrations.SeerrRequest, days int, now time.Time) (Entry, error) {
	e := Entry{SeerrRequest: r, Items: []Item{}, Viewers: []Viewer{}, RequesterHints: []User{}}
	items, how := m.find(r)
	e.Match, e.Tracked = how, len(items) > 0
	for _, it := range items {
		e.Items = append(e.Items, it.Item)
		if it.AddedAt != nil && (e.LibraryAddedAt == nil || *it.AddedAt < *e.LibraryAddedAt) {
			at := *it.AddedAt
			e.LibraryAddedAt = &at
		}
	}
	switch {
	case r.AvailableAt != nil:
		at := *r.AvailableAt
		e.AvailableSince = &at
	case e.LibraryAddedAt != nil:
		at := *e.LibraryAddedAt
		e.AvailableSince = &at
	}
	if !e.Tracked {
		return e, nil
	}
	hintIDs := map[int64]bool{}
	for _, n := range append([]string{r.RequesterName}, r.RequesterAliases...) {
		for _, u := range m.users[strings.ToLower(strings.TrimSpace(n))] {
			if !hintIDs[u.ID] {
				hintIDs[u.ID] = true
				e.RequesterHints = append(e.RequesterHints, u)
			}
		}
	}
	viewerKey := map[string]*Viewer{}
	people := map[string]bool{}
	for _, it := range items {
		rows, err := m.plays(ctx, it)
		if err != nil {
			return e, err
		}
		for _, p := range rows {
			e.Plays += p.plays
			name := p.user
			if name == "" {
				name = "Unknown"
			}
			key := strings.ToLower(name)
			pk := "n:" + key
			if p.person.Valid {
				pk = "p:" + strconv.FormatInt(p.person.Int64, 10)
			}
			people[pk] = true
			v := viewerKey[key]
			if v == nil {
				v = &Viewer{Name: name, ServerID: p.serverID}
				viewerKey[key] = v
			}
			v.Plays += p.plays
			v.LastPlayedAt = max(v.LastPlayedAt, p.last)
			if e.FirstPlayed == nil || p.first < *e.FirstPlayed {
				f := p.first
				e.FirstPlayed = &f
			}
			if e.LastPlayedAt == nil || p.last > *e.LastPlayedAt {
				l := p.last
				e.LastPlayedAt = &l
			}
			if p.userID.Valid && hintIDs[p.userID.Int64] {
				for i := range e.RequesterHints {
					if e.RequesterHints[i].ID == p.userID.Int64 {
						e.RequesterHints[i].Plays += p.plays
					}
				}
			}
		}
	}
	for _, v := range viewerKey {
		e.Viewers = append(e.Viewers, *v)
	}
	sort.Slice(e.Viewers, func(i, j int) bool {
		if e.Viewers[i].Plays != e.Viewers[j].Plays {
			return e.Viewers[i].Plays > e.Viewers[j].Plays
		}
		return e.Viewers[i].Name < e.Viewers[j].Name
	})
	e.ViewerCount = len(people)
	if len(e.Viewers) > 5 {
		e.Viewers = e.Viewers[:5]
	}
	e.Watched = e.Plays > 0
	if len(e.RequesterHints) > 0 {
		w := false
		for _, u := range e.RequesterHints {
			w = w || u.Plays > 0
		}
		e.RequesterWatched = &w
	}
	if e.AvailableSince != nil {
		d := int(now.Sub(time.UnixMilli(*e.AvailableSince)).Hours() / 24)
		if d < 0 {
			d = 0
		}
		e.DaysAvailable = &d
		e.UnwatchedOverdue = !e.Watched && d >= days
	}
	return e, nil
}

// plays returns the finished plays of an item per viewer; for a series, of
// its episodes (matched through the library's parent link).
func (m *matcher) plays(ctx context.Context, it *libItem) ([]playRow, error) {
	const cols = `SELECT COALESCE(u.name, p.user_name), p.media_user_id, u.person_id, COUNT(*), MIN(p.started_at), MAX(p.started_at)
		FROM plays p LEFT JOIN media_users u ON u.id=p.media_user_id WHERE p.server_id=? AND p.state='ended' AND `
	const group = ` GROUP BY p.media_user_id, COALESCE(u.name, p.user_name)`
	var rows *sql.Rows
	var err error
	if it.Type == "series" {
		rows, err = m.db.R.QueryContext(ctx, cols+`p.item_remote_id IN (SELECT remote_id FROM library_items
			WHERE server_id=? AND parent_remote_id=? AND item_type='episode')`+group, it.ServerID, it.ServerID, it.RemoteID)
	} else {
		rows, err = m.db.R.QueryContext(ctx, cols+`p.item_remote_id=?`+group, it.ServerID, it.RemoteID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []playRow
	for rows.Next() {
		p := playRow{serverID: it.ServerID}
		if err := rows.Scan(&p.user, &p.userID, &p.person, &p.plays, &p.first, &p.last); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// fold maps common accented Latin letters to ASCII so that "Café" and
// "Cafe" compare equal (titles differ in accents between sources).
var fold = strings.NewReplacer(
	"à", "a", "á", "a", "â", "a", "ã", "a", "ä", "a", "å", "a", "ā", "a", "æ", "ae",
	"ç", "c", "ć", "c", "č", "c", "è", "e", "é", "e", "ê", "e", "ë", "e", "ē", "e", "ě", "e",
	"ì", "i", "í", "i", "î", "i", "ï", "i", "ī", "i", "ñ", "n", "ń", "n", "ň", "n",
	"ò", "o", "ó", "o", "ô", "o", "õ", "o", "ö", "o", "ø", "o", "ō", "o", "œ", "oe",
	"ř", "r", "ś", "s", "š", "s", "ß", "ss", "ù", "u", "ú", "u", "û", "u", "ü", "u", "ū", "u",
	"ý", "y", "ÿ", "y", "ź", "z", "ž", "z", "ż", "z")
