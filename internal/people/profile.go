package people

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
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
	var transcodes int64
	if err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(watched_ms),0), COALESCE(SUM(outcome='completed'),0),
			COALESCE(SUM(play_method='transcode'),0), MIN(started_at), MAX(started_at)
		FROM plays WHERE state='ended' AND media_user_id IN `+in, args...).
		Scan(&pr.Totals.Plays, &pr.Totals.WatchedMS, &pr.Totals.Completed, &transcodes, &pr.Totals.FirstPlayAt, &pr.Totals.LastPlayAt); err != nil {
		return nil, err
	}
	if pr.Totals.Plays > 0 {
		v := float64(transcodes) / float64(pr.Totals.Plays) * 100
		pr.Totals.TranscodePct = &v
	}

	rows, err := s.db.R.QueryContext(ctx, `SELECT device_name, MAX(client), COUNT(*), COALESCE(SUM(watched_ms),0), MAX(started_at)
		FROM plays WHERE state='ended' AND media_user_id IN `+in+` GROUP BY device_name, client ORDER BY 3 DESC, 5 DESC LIMIT 15`, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var d DeviceStat
		if err := rows.Scan(&d.Name, &d.Client, &d.Plays, &d.WatchedMS, &d.LastAt); err != nil {
			rows.Close()
			return nil, err
		}
		pr.Devices = append(pr.Devices, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	count := func(q string, args []any) ([]CountStat, error) {
		rows, err := s.db.R.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []CountStat{}
		for rows.Next() {
			var c CountStat
			if err := rows.Scan(&c.Label, &c.Plays, &c.WatchedMS); err != nil {
				return nil, err
			}
			out = append(out, c)
		}
		return out, rows.Err()
	}
	if pr.Clients, err = count(`SELECT client, COUNT(*), COALESCE(SUM(watched_ms),0) FROM plays
		WHERE state='ended' AND media_user_id IN `+in+` GROUP BY client ORDER BY 2 DESC LIMIT 10`, args); err != nil {
		return nil, err
	}
	if pr.Types, err = count(`SELECT item_type, COUNT(*), COALESCE(SUM(watched_ms),0) FROM plays
		WHERE state='ended' AND media_user_id IN `+in+` GROUP BY item_type ORDER BY 2 DESC`, args); err != nil {
		return nil, err
	}
	// Genres: from the item, or from its series when the episode has none.
	const genreJoin = ` FROM plays p
		JOIN library_items li ON li.server_id=p.server_id AND li.remote_id=p.item_remote_id
		JOIN library_items src ON src.id=li.id OR (li.parent_remote_id<>'' AND src.server_id=li.server_id AND src.remote_id=li.parent_remote_id)
		JOIN library_item_tags t ON t.item_id=src.id AND t.kind='genre'
		WHERE p.state='ended' AND p.item_remote_id<>'' AND p.media_user_id IN `
	if pr.Genres, err = count(`SELECT t.name, COUNT(DISTINCT p.id), COALESCE(SUM(p.watched_ms),0)`+genreJoin+in+
		` GROUP BY t.name ORDER BY 2 DESC, t.name LIMIT 10`, args); err != nil {
		return nil, err
	}
	if err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(DISTINCT p.id)`+genreJoin+in, args...).Scan(&pr.GenrePlays); err != nil {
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
func (s *Store) Directory(ctx context.Context, scope []int64, q string, labelID int64, sortBy string, limit, offset int) ([]DirectoryEntry, int, error) {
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
		entries = filterEntries(entries, func(e DirectoryEntry) bool {
			if strings.Contains(strings.ToLower(e.Name), q) {
				return true
			}
			for _, a := range e.Accounts {
				if strings.Contains(strings.ToLower(a.Name), q) {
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
