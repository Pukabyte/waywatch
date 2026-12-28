package people

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/itemtags"
)

// Totals are combined over the accounts a caller may see.
type Totals struct {
	Plays        int64    `json:"plays"`
	WatchedMS    int64    `json:"watched_ms"`
	Completed    int64    `json:"completed"`
	TranscodePct *float64 `json:"transcode_pct"`
	FirstPlayAt  *int64   `json:"first_play_at"`
	LastPlayAt   *int64   `json:"last_play_at"`
}

// ServerStat is one server's share of a person's activity.
type ServerStat struct {
	ServerID       int64  `json:"server_id"`
	ServerName     string `json:"server_name"`
	Provider       string `json:"provider"`
	Accounts       int    `json:"accounts"`
	Plays          int64  `json:"plays"`
	WatchedMS      int64  `json:"watched_ms"`
	LastActivityAt *int64 `json:"last_activity_at"`
}

// DeviceStat is one device (and the client app on it).
type DeviceStat struct {
	Name      string `json:"name"`
	Client    string `json:"client"`
	Plays     int64  `json:"plays"`
	WatchedMS int64  `json:"watched_ms"`
	LastAt    int64  `json:"last_at"`
}

// CountStat is a label with a play count and watch time.
type CountStat struct {
	Label     string `json:"label"`
	Plays     int64  `json:"plays"`
	WatchedMS int64  `json:"watched_ms"`
}

// Profile is everything shown on a person's page, for the accounts in scope.
type Profile struct {
	Person  *Person      `json:"person"`
	Totals  Totals       `json:"totals"`
	Servers []ServerStat `json:"servers"`
	Devices []DeviceStat `json:"devices"`
	Clients []CountStat  `json:"clients"`
	Types   []CountStat  `json:"types"`
	// Genres come from the library catalogue (Settings -> Libraries must have
	// been synced) and only cover plays Waywatch could match to a catalogued
	// item (or its series); GenrePlays says how many plays that was.
	Genres     []CountStat `json:"genres"`
	GenrePlays int64       `json:"genre_plays"`
}

func inList(ids []int64) (string, []any) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return "(" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")", args
}

// activity fills the totals, devices, clients and types of pr. The plays are
// read once and added up per combination, as reading them is the slow part.
func (s *Store) activity(ctx context.Context, pr *Profile, in string, args []any) error {
	rows, err := s.db.R.QueryContext(ctx, `SELECT device_name, client, item_type, COUNT(*), COALESCE(SUM(watched_ms),0),
			COALESCE(SUM(outcome='completed'),0), COALESCE(SUM(play_method='transcode'),0), MIN(started_at), MAX(started_at)
		FROM plays WHERE state='ended' AND media_user_id IN `+in+` GROUP BY device_name, client, item_type`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	type deviceKey struct{ name, client string }
	devices := map[deviceKey]*DeviceStat{}
	clients, types := map[string]*CountStat{}, map[string]*CountStat{}
	add := func(m map[string]*CountStat, label string, plays, watched int64) {
		c := m[label]
		if c == nil {
			c = &CountStat{Label: label}
			m[label] = c
		}
		c.Plays += plays
		c.WatchedMS += watched
	}
	var transcodes int64
	for rows.Next() {
		var k deviceKey
		var itemType string
		var plays, watched, completed, transcoded, first, last int64
		if err := rows.Scan(&k.name, &k.client, &itemType, &plays, &watched, &completed, &transcoded, &first, &last); err != nil {
			return err
		}
		t := &pr.Totals
		t.Plays += plays
		t.WatchedMS += watched
		t.Completed += completed
		transcodes += transcoded
		if t.FirstPlayAt == nil || first < *t.FirstPlayAt {
			t.FirstPlayAt = &first
		}
		if t.LastPlayAt == nil || last > *t.LastPlayAt {
			t.LastPlayAt = &last
		}
		d := devices[k]
		if d == nil {
			d = &DeviceStat{Name: k.name, Client: k.client}
			devices[k] = d
		}
		d.Plays += plays
		d.WatchedMS += watched
		d.LastAt = max(d.LastAt, last)
		add(clients, k.client, plays, watched)
		add(types, itemType, plays, watched)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if pr.Totals.Plays > 0 {
		v := float64(transcodes) / float64(pr.Totals.Plays) * 100
		pr.Totals.TranscodePct = &v
	}
	for _, d := range devices {
		pr.Devices = append(pr.Devices, *d)
	}
	slices.SortFunc(pr.Devices, func(a, b DeviceStat) int {
		return cmp.Or(cmp.Compare(b.Plays, a.Plays), cmp.Compare(b.LastAt, a.LastAt), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Client, b.Client))
	})
	pr.Devices = pr.Devices[:min(len(pr.Devices), 15)]
	ranked := func(m map[string]*CountStat) []CountStat {
		out := make([]CountStat, 0, len(m))
		for _, c := range m {
			out = append(out, *c)
		}
		slices.SortFunc(out, func(a, b CountStat) int {
			return cmp.Or(cmp.Compare(b.Plays, a.Plays), cmp.Compare(a.Label, b.Label))
		})
		return out
	}
	pr.Clients, pr.Types = ranked(clients), ranked(types)
	pr.Clients = pr.Clients[:min(len(pr.Clients), 10)]
	return nil
}

// genreQuery returns the most played genres, then a row without a name that
// counts the plays with a known genre. It starts from the items the accounts
// in the list in played; tag_item is the item whose genres count, which is
// the series when an episode has none of its own.
//
// CROSS JOIN fixes the order, from the plays to the library. Left to choose,
// SQLite may start from every genre of every item in the library instead,
// which takes minutes with a million items.
func genreQuery(in string) string {
	return `WITH played AS MATERIALIZED (SELECT server_id, item_remote_id, COUNT(*) AS plays, COALESCE(SUM(watched_ms),0) AS watched
			FROM plays WHERE state='ended' AND item_remote_id<>'' AND media_user_id IN ` + in + ` GROUP BY server_id, item_remote_id),
		tagged AS MATERIALIZED (SELECT p.plays, p.watched,
			CASE WHEN ` + itemtags.Has("li.id", itemtags.Genre) + ` THEN li.id
			ELSE (SELECT s.id FROM library_items s WHERE li.parent_remote_id<>'' AND s.server_id=li.server_id AND s.remote_id=li.parent_remote_id)
			END AS tag_item
			FROM played p CROSS JOIN library_items li ON li.server_id=p.server_id AND li.remote_id=p.item_remote_id)
		SELECT * FROM (` + itemtags.Ranked("tagged", "tag_item", itemtags.Genre, "SUM(s.plays)", "SUM(s.watched)") + ` ORDER BY 2 DESC, name LIMIT 10)
		UNION ALL SELECT NULL, COALESCE(SUM(g.plays),0), COALESCE(SUM(g.watched),0) FROM tagged g
			WHERE ` + itemtags.Has("g.tag_item", itemtags.Genre)
}

func (s *Store) genres(ctx context.Context, pr *Profile, in string, args []any) error {
	rows, err := s.db.R.QueryContext(ctx, genreQuery(in), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name sql.NullString
		var c CountStat
		if err := rows.Scan(&name, &c.Plays, &c.WatchedMS); err != nil {
			return err
		}
		if !name.Valid {
			pr.GenrePlays = c.Plays
			continue
		}
		c.Label = name.String
		pr.Genres = append(pr.Genres, c)
	}
	return rows.Err()
}

// Profile returns a person's combined activity over the accounts in scope. A
// scoped caller never sees data of accounts on other servers.
func (s *Store) Profile(ctx context.Context, id int64, scope []int64) (*Profile, error) {
	p, err := s.Get(ctx, id, scope)
	if err != nil {
		return nil, err
	}
	pr := &Profile{Person: p, Servers: []ServerStat{}, Devices: []DeviceStat{}, Clients: []CountStat{},
		Types: []CountStat{}, Genres: []CountStat{}}
	if len(p.Accounts) == 0 {
		return pr, nil
	}
	byServer := map[int64]*ServerStat{}
	ids := make([]int64, 0, len(p.Accounts))
	for _, a := range p.Accounts {
		ids = append(ids, a.ID)
		st := byServer[a.ServerID]
		if st == nil {
			st = &ServerStat{ServerID: a.ServerID, ServerName: a.ServerName, Provider: a.Provider}
			byServer[a.ServerID] = st
			pr.Servers = append(pr.Servers, ServerStat{})
		}
		st.Accounts++
		st.Plays += a.Plays
		st.WatchedMS += a.WatchedMS
		if a.LastActivityAt != nil && (st.LastActivityAt == nil || *a.LastActivityAt > *st.LastActivityAt) {
			v := *a.LastActivityAt
			st.LastActivityAt = &v
		}
	}
	pr.Servers = pr.Servers[:0]
	for _, st := range byServer {
		pr.Servers = append(pr.Servers, *st)
	}
	sort.Slice(pr.Servers, func(i, j int) bool {
		if pr.Servers[i].WatchedMS != pr.Servers[j].WatchedMS {
			return pr.Servers[i].WatchedMS > pr.Servers[j].WatchedMS
		}
		return pr.Servers[i].ServerName < pr.Servers[j].ServerName
	})
	in, args := inList(ids)
	if err := s.activity(ctx, pr, in, args); err != nil {
		return nil, err
	}
	if err := s.genres(ctx, pr, in, args); err != nil {
		return nil, err
	}
	return pr, nil
}

// DirectoryEntry is one row of the users list: a person (with every account
// of it the caller may see) or an account not linked to any person.
type DirectoryEntry struct {
	// Kind is "person" or "account".
	Kind           string    `json:"kind"`
	PersonID       *int64    `json:"person_id"`
	Name           string    `json:"name"`
	Accounts       []Account `json:"accounts"`
	Plays          int64     `json:"plays"`
	WatchedMS      int64     `json:"watched_ms"`
	LastActivityAt *int64    `json:"last_activity_at"`
}

// ErrSort marks an unknown directory sort.
var ErrSort = errors.New("sort must be activity, plays, watched or name, optionally with _asc or _desc")

// directoryOrder returns the comparison of a directory sort. Alone, name is
// ascending and the others descending. Ties are broken by name, and people
// who were never active come last either way.
func directoryOrder(sortBy string) (func(a, b DirectoryEntry) int, error) {
	name, dir, hasDir := strings.Cut(sortBy, "_")
	desc := name != "name"
	if hasDir {
		if dir != "asc" && dir != "desc" {
			return nil, ErrSort
		}
		desc = dir == "desc"
	}
	byName := func(a, b DirectoryEntry) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) }
	var by func(a, b DirectoryEntry) int
	switch name {
	case "", "activity":
		return func(a, b DirectoryEntry) int {
			x, y := a.LastActivityAt, b.LastActivityAt
			switch {
			case x == nil && y == nil:
				return byName(a, b)
			case x == nil:
				return 1
			case y == nil:
				return -1
			}
			c := cmp.Compare(*x, *y)
			if desc {
				c = -c
			}
			return cmp.Or(c, byName(a, b))
		}, nil
	case "plays":
		by = func(a, b DirectoryEntry) int { return cmp.Compare(a.Plays, b.Plays) }
	case "watched":
		by = func(a, b DirectoryEntry) int { return cmp.Compare(a.WatchedMS, b.WatchedMS) }
	case "name":
		by = byName
	default:
		return nil, ErrSort
	}
	return func(a, b DirectoryEntry) int {
		c := by(a, b)
		if desc {
			c = -c
		}
		return cmp.Or(c, byName(a, b))
	}, nil
}

// Directory lists one entry per person plus one per unlinked account, ordered
// by sortBy (see directoryOrder; empty is newest activity first). q matches the person's name or any of its account names.
// labelID, when non-zero, keeps entries with at least one account carrying
// that label. Returns the page and the total.
func (s *Store) Directory(ctx context.Context, scope []int64, q string, byEmail bool, labelID int64, sortBy string, limit, offset int) ([]DirectoryEntry, int, error) {
	order, err := directoryOrder(sortBy)
	if err != nil {
		return nil, 0, err
	}
	list, err := s.List(ctx, scope)
	if err != nil {
		return nil, 0, err
	}
	var entries []DirectoryEntry
	for _, p := range list {
		id := p.ID
		entries = append(entries, DirectoryEntry{Kind: "person", PersonID: &id, Name: p.Name, Accounts: p.Accounts,
			Plays: p.Plays, WatchedMS: p.WatchedMS, LastActivityAt: p.LastActivityAt})
	}
	cond, args := scopeCond(scope, "u.server_id")
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+accountCols+` FROM media_users u JOIN servers s ON s.id=u.server_id
		WHERE u.person_id IS NULL AND `+cond+` ORDER BY u.name, u.id`, args...)
	if err != nil {
		return nil, 0, err
	}
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			rows.Close()
			return nil, 0, err
		}
		entries = append(entries, DirectoryEntry{Kind: "account", Name: a.Name, Accounts: []Account{a},
			Plays: a.Plays, WatchedMS: a.WatchedMS, LastActivityAt: a.LastActivityAt})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if q = strings.ToLower(strings.TrimSpace(q)); q != "" {
		// Addresses are searched only for callers who may see them.
		emailed := map[int64]bool{}
		if byEmail {
			ids, err := s.usersByEmail(ctx, q)
			if err != nil {
				return nil, 0, err
			}
			emailed = ids
		}
		client, _ := strconv.ParseInt(q, 10, 64) // also a WHMCS client ID
		entries = filterEntries(entries, func(e DirectoryEntry) bool {
			if strings.Contains(strings.ToLower(e.Name), q) {
				return true
			}
			for _, a := range e.Accounts {
				if strings.Contains(strings.ToLower(a.Name), q) || emailed[a.ID] || (a.WHMCSClientID != nil && *a.WHMCSClientID == client) {
					return true
				}
			}
			return false
		})
	}
	if labelID != 0 {
		labelled := map[int64]bool{}
		rows, err := s.db.R.QueryContext(ctx, `SELECT media_user_id FROM media_user_labels WHERE label_id=?`, labelID)
		if err != nil {
			return nil, 0, err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, 0, err
			}
			labelled[id] = true
		}
		rows.Close()
		entries = filterEntries(entries, func(e DirectoryEntry) bool {
			for _, a := range e.Accounts {
				if labelled[a.ID] {
					return true
				}
			}
			return false
		})
	}
	slices.SortStableFunc(entries, order)
	total := len(entries)
	if offset > total {
		offset = total
	}
	end := min(offset+limit, total)
	return entries[offset:end], total, nil
}

func filterEntries(in []DirectoryEntry, keep func(DirectoryEntry) bool) []DirectoryEntry {
	out := in[:0]
	for _, e := range in {
		if keep(e) {
			out = append(out, e)
		}
	}
	return out
}
