package imports

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// User decision actions.
const (
	ActionMap      = "map"      // link to an existing media user of the target server
	ActionCreate   = "create"   // add the source's user id as a media user of the target server
	ActionUnlinked = "unlinked" // import the plays with the source's user name but no linked user
	ActionSkip     = "skip"     // do not import this user's plays
)

// Mapping is the administrator's confirmed server and user mapping plus the
// commit settings.
type Mapping struct {
	Servers []ServerDecision `json:"servers"`
	Users   []UserDecision   `json:"users"`
	// DefaultUserAction applies to users without their own decision:
	// "" (every user must be decided), unlinked or skip. Matching by name is
	// never a default; it always needs a decision per user.
	DefaultUserAction string `json:"default_user_action"`
	// DuplicateWindowMinutes is how far apart two starts may be for an
	// existing play to count as the same play (0-120).
	DuplicateWindowMinutes int `json:"duplicate_window_minutes"`
	// SkipProbableDuplicates skips rows that match an existing play by
	// server, item, user and start time. Exact duplicates (same source row
	// imported before) are always skipped.
	SkipProbableDuplicates bool `json:"skip_probable_duplicates"`
	// IncludeAddresses imports client IP addresses when the source has them.
	IncludeAddresses bool `json:"include_addresses"`
}

// ServerDecision maps a source server to a Waywatch server. A nil target
// skips that server's plays.
type ServerDecision struct {
	ServerKey      string `json:"server_key"`
	TargetServerID *int64 `json:"target_server_id"`
}

// UserDecision says what to do with one source user's plays.
type UserDecision struct {
	ServerKey   string `json:"server_key"`
	UserKey     string `json:"user_key"`
	Action      string `json:"action"`
	MediaUserID *int64 `json:"media_user_id,omitempty"`
}

const defaultDuplicateWindow = 5

// Preview is what the wizard shows before commit.
type Preview struct {
	Servers        []PreviewServer `json:"servers"`
	Users          []PreviewUser   `json:"users"`
	UsersTotal     int             `json:"users_total"`
	UsersTruncated bool            `json:"users_truncated"`
	Targets        []Target        `json:"targets"`
	Sample         []SampleRow     `json:"sample"`
	Mapping        Mapping         `json:"mapping"`
	// Missing lists what must still be decided before commit.
	Missing []string `json:"missing"`
	// CanCreateUsers: the source's user ids are media server ids.
	CanCreateUsers bool `json:"can_create_users"`
}

// PreviewServer is one source server.
type PreviewServer struct {
	ServerKey   string `json:"server_key"`
	ServerName  string `json:"server_name"`
	Plays       int64  `json:"plays"`
	FirstAt     int64  `json:"first_started_at"`
	LastAt      int64  `json:"last_started_at"`
	SuggestedID *int64 `json:"suggested_server_id"`
	SuggestedBy string `json:"suggested_by,omitempty"` // source, server_id, name
	Decided     bool   `json:"decided"`
	TargetID    *int64 `json:"target_server_id"`
}

// PreviewUser is one source user with match suggestions.
type PreviewUser struct {
	ServerKey  string        `json:"server_key"`
	UserKey    string        `json:"user_key"`
	UserID     string        `json:"user_id"`
	UserName   string        `json:"user_name"`
	Plays      int64         `json:"plays"`
	TargetID   *int64        `json:"target_server_id"`
	Candidates []Candidate   `json:"candidates"`
	Decision   *UserDecision `json:"decision"`
}

// Candidate is a possible match among the target server's media users.
// Match "id" means the same account id on that server; "name" only means the
// names are equal and needs the administrator's confirmation.
type Candidate struct {
	MediaUserID int64  `json:"media_user_id"`
	Name        string `json:"name"`
	RemoteID    string `json:"remote_id"`
	Match       string `json:"match"`
}

// Target is a Waywatch server plays can be imported into.
type Target struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	RemoteID string `json:"remote_id"`
}

// SampleRow is a parsed row shown in the preview.
type SampleRow struct {
	ServerKey string                   `json:"server_key"`
	Play      providers.HistoricalPlay `json:"play"`
}

// Duplicates are counts against existing history for the saved mapping.
type Duplicates struct {
	Existing int64 `json:"existing"` // same source row imported before
	Probable int64 `json:"probable"` // same server, item, user and start within the window
	Checked  int64 `json:"checked"`  // rows of mapped servers
}

const maxPreviewUsers = 2000

func (s *Service) readyImport(ctx context.Context, id int64) (*Import, error) {
	imp, err := s.get(ctx, id)
	if err != nil {
		return nil, err
	}
	if imp.Status != StatusReady {
		return nil, stateErr("The preview is available once analysis has finished.")
	}
	return imp, nil
}

// canCreateUsers: sources whose user ids are the media server's own ids.
func canCreateUsers(k Kind) bool {
	return k == KindServerPull || k == KindPlaybackReporting || k == KindJellystat || k == KindGenericCSV || k == KindTautulli
}

func (s *Service) targets(ctx context.Context, allowed func(int64) bool) ([]Target, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT id,name,provider,remote_id FROM servers ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Target{}
	for rows.Next() {
		var t Target
		if err := rows.Scan(&t.ID, &t.Name, &t.Provider, &t.RemoteID); err != nil {
			return nil, err
		}
		if allowed(t.ID) {
			out = append(out, t)
		}
	}
	return out, rows.Err()
}

func normID(s string) string {
	return strings.ToLower(strings.NewReplacer("-", "", "{", "", "}", "").Replace(strings.TrimSpace(s)))
}

// Preview returns servers, users with suggestions, a sample and what is
// still undecided. allowed limits target servers to the caller's scope.
func (s *Service) Preview(ctx context.Context, id int64, allowed func(int64) bool) (*Preview, error) {
	imp, err := s.readyImport(ctx, id)
	if err != nil {
		return nil, err
	}
	targets, err := s.targets(ctx, allowed)
	if err != nil {
		return nil, err
	}
	p := &Preview{Targets: targets, Mapping: imp.Mapping, CanCreateUsers: canCreateUsers(imp.Kind), Users: []PreviewUser{}, Sample: []SampleRow{}}
	if p.Mapping.DuplicateWindowMinutes == 0 && len(p.Mapping.Servers) == 0 {
		p.Mapping.DuplicateWindowMinutes = defaultDuplicateWindow
		p.Mapping.SkipProbableDuplicates = true
	}

	// Servers.
	rows, err := s.db.R.QueryContext(ctx, `SELECT server_key, MAX(server_name), COUNT(*), MIN(started_at), MAX(started_at)
		FROM import_rows WHERE import_id=? GROUP BY server_key ORDER BY COUNT(*) DESC LIMIT 100`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var ps PreviewServer
		if err := rows.Scan(&ps.ServerKey, &ps.ServerName, &ps.Plays, &ps.FirstAt, &ps.LastAt); err != nil {
			rows.Close()
			return nil, err
		}
		p.Servers = append(p.Servers, ps)
	}
	rows.Close()
	decidedServer := map[string]*int64{}
	for _, d := range imp.Mapping.Servers {
		decidedServer[d.ServerKey] = d.TargetServerID
	}
	for i := range p.Servers {
		ps := &p.Servers[i]
		if t, ok := decidedServer[ps.ServerKey]; ok {
			ps.Decided, ps.TargetID = true, t
		}
		ps.SuggestedID, ps.SuggestedBy = suggestServer(imp, ps, targets)
		if !ps.Decided {
			p.Missing = append(p.Missing, "server:"+ps.ServerKey)
		}
	}

	// Users, with candidates on the decided (or suggested) target server.
	var total int
	if err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT 1 FROM import_rows WHERE import_id=? GROUP BY server_key,user_key)`, id).Scan(&total); err != nil {
		return nil, err
	}
	p.UsersTotal, p.UsersTruncated = total, total > maxPreviewUsers
	rows, err = s.db.R.QueryContext(ctx, `SELECT server_key,user_key,MAX(user_id),MAX(user_name),COUNT(*) FROM import_rows
		WHERE import_id=? GROUP BY server_key,user_key ORDER BY COUNT(*) DESC, user_key LIMIT ?`, id, maxPreviewUsers)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var u PreviewUser
		if err := rows.Scan(&u.ServerKey, &u.UserKey, &u.UserID, &u.UserName, &u.Plays); err != nil {
			rows.Close()
			return nil, err
		}
		u.Candidates = []Candidate{}
		p.Users = append(p.Users, u)
	}
	rows.Close()
	decidedUser := map[[2]string]UserDecision{}
	for _, d := range imp.Mapping.Users {
		decidedUser[[2]string{d.ServerKey, d.UserKey}] = d
	}
	serverTarget := map[string]*int64{}
	for _, ps := range p.Servers {
		switch {
		case ps.Decided:
			serverTarget[ps.ServerKey] = ps.TargetID
		case ps.SuggestedID != nil:
			serverTarget[ps.ServerKey] = ps.SuggestedID
		}
	}
	users := map[int64]*mediaUsers{}
	for i := range p.Users {
		u := &p.Users[i]
		if d, ok := decidedUser[[2]string{u.ServerKey, u.UserKey}]; ok {
			d := d
			u.Decision = &d
		}
		t := serverTarget[u.ServerKey]
		if t == nil {
			continue
		}
		u.TargetID = t
		mu, ok := users[*t]
		if !ok {
			if mu, err = s.loadMediaUsers(ctx, *t); err != nil {
				return nil, err
			}
			users[*t] = mu
		}
		u.Candidates = mu.candidates(u.UserID, u.UserName)
	}
	missingUsers, err := s.undecidedUsers(ctx, id, imp.Mapping)
	if err != nil {
		return nil, err
	}
	if missingUsers > 0 {
		p.Missing = append(p.Missing, "users")
	}
	if p.Missing == nil {
		p.Missing = []string{}
	}

	// Sample rows.
	rows, err = s.db.R.QueryContext(ctx, `SELECT server_key,data FROM import_rows WHERE import_id=? ORDER BY seq LIMIT 10`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var sr SampleRow
		var data string
		if err := rows.Scan(&sr.ServerKey, &data); err != nil {
			return nil, err
		}
		if json.Unmarshal([]byte(data), &sr.Play) == nil {
			switch {
			case !imp.Mapping.IncludeAddresses:
				sr.Play.RemoteAddress = ""
			case s.AddressFilter != nil:
				sr.Play.RemoteAddress = s.AddressFilter(sr.Play.RemoteAddress)
			}
			p.Sample = append(p.Sample, sr)
		}
	}
	return p, rows.Err()
}

// suggestServer proposes a target for a source server: the pulled server
// itself, a server with the same server id, or one with the same name and
// platform (Waywatch exports).
func suggestServer(imp *Import, ps *PreviewServer, targets []Target) (*int64, string) {
	if imp.Kind == KindServerPull && imp.SourceServerID != nil && ps.ServerKey == serverPullKey(*imp.SourceServerID) {
		for _, t := range targets {
			if t.ID == *imp.SourceServerID {
				return &t.ID, "source"
			}
		}
	}
	if k := normID(ps.ServerKey); k != "" {
		for _, t := range targets {
			if t.RemoteID != "" && normID(t.RemoteID) == k {
				return &t.ID, "server_id"
			}
		}
	}
	if imp.Kind == KindWaywatchJSON || imp.Kind == KindWaywatchCSV {
		if prov, name, ok := strings.Cut(ps.ServerKey, ":"); ok {
			for _, t := range targets {
				if t.Provider == prov && strings.EqualFold(t.Name, name) {
					return &t.ID, "name"
				}
			}
		}
	}
	if imp.Kind == KindTautulli {
		var plex []Target
		for _, t := range targets {
			if t.Provider == string(providers.KindPlex) {
				plex = append(plex, t)
			}
		}
		if len(plex) == 1 {
			return &plex[0].ID, "only_plex_server"
		}
		return nil, ""
	}
	if len(targets) == 1 && ps.ServerKey == "" {
		return &targets[0].ID, "only_server"
	}
	return nil, ""
}

type mediaUser struct {
	id             int64
	name, remoteID string
}

type mediaUsers struct {
	byID   map[string]mediaUser
	byName map[string][]mediaUser
}

func (s *Service) loadMediaUsers(ctx context.Context, serverID int64) (*mediaUsers, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT id,name,remote_id FROM media_users WHERE server_id=? LIMIT 50000`, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := &mediaUsers{byID: map[string]mediaUser{}, byName: map[string][]mediaUser{}}
	for rows.Next() {
		var u mediaUser
		if err := rows.Scan(&u.id, &u.name, &u.remoteID); err != nil {
			return nil, err
		}
		m.byID[normID(u.remoteID)] = u
		k := strings.ToLower(strings.TrimSpace(u.name))
		m.byName[k] = append(m.byName[k], u)
	}
	return m, rows.Err()
}

func (m *mediaUsers) candidates(userID, userName string) []Candidate {
	out := []Candidate{}
	seen := map[int64]bool{}
	if userID != "" {
		if u, ok := m.byID[normID(userID)]; ok {
			out = append(out, Candidate{MediaUserID: u.id, Name: u.name, RemoteID: u.remoteID, Match: "id"})
			seen[u.id] = true
		}
	}
	if userName != "" {
		for _, u := range m.byName[strings.ToLower(strings.TrimSpace(userName))] {
			if !seen[u.id] {
				out = append(out, Candidate{MediaUserID: u.id, Name: u.name, RemoteID: u.remoteID, Match: "name"})
			}
		}
	}
	return out
}

// undecidedUsers counts source users of non-skipped servers without a
// decision when there is no default action.
func (s *Service) undecidedUsers(ctx context.Context, id int64, m Mapping) (int, error) {
	if m.DefaultUserAction != "" {
		return 0, nil
	}
	skippedServer := map[string]bool{}
	for _, d := range m.Servers {
		if d.TargetServerID == nil {
			skippedServer[d.ServerKey] = true
		}
	}
	decided := map[[2]string]bool{}
	for _, d := range m.Users {
		decided[[2]string{d.ServerKey, d.UserKey}] = true
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT DISTINCT server_key,user_key FROM import_rows WHERE import_id=?`, id)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var sk, uk string
		if err := rows.Scan(&sk, &uk); err != nil {
			return 0, err
		}
		if !skippedServer[sk] && !decided[[2]string{sk, uk}] {
			n++
		}
	}
	return n, rows.Err()
}

// SetMapping validates and saves the mapping. allowed limits targets to the
// caller's server scope.
func (s *Service) SetMapping(ctx context.Context, id int64, m Mapping, allowed func(int64) bool) error {
	imp, err := s.readyImport(ctx, id)
	if err != nil {
		return err
	}
	if m.DuplicateWindowMinutes < 0 || m.DuplicateWindowMinutes > 120 {
		return inputErr("The duplicate window must be between 0 and 120 minutes.")
	}
	switch m.DefaultUserAction {
	case "", ActionUnlinked, ActionSkip:
	default:
		return inputErr("The default for unmatched users must be: import without a linked user, or skip.")
	}
	if len(m.Servers) > 100 || len(m.Users) > 100_000 {
		return inputErr("Too many mapping entries.")
	}
	// Source servers and users that exist in this import.
	keys := map[string]bool{}
	rows, err := s.db.R.QueryContext(ctx, `SELECT DISTINCT server_key FROM import_rows WHERE import_id=?`, id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return err
		}
		keys[k] = true
	}
	rows.Close()
	target := map[string]*int64{}
	for _, d := range m.Servers {
		if !keys[d.ServerKey] {
			return inputErr("Unknown source server %q.", truncate(d.ServerKey, 60))
		}
		if _, dup := target[d.ServerKey]; dup {
			return inputErr("Source server %q is mapped twice.", truncate(d.ServerKey, 60))
		}
		if d.TargetServerID != nil {
			if !allowed(*d.TargetServerID) {
				return inputErr("You cannot import into server %d.", *d.TargetServerID)
			}
			srv, err := s.servers.Get(ctx, *d.TargetServerID)
			if err != nil {
				return inputErr("Server %d does not exist.", *d.TargetServerID)
			}
			if imp.Kind == KindTautulli && srv.Provider != providers.KindPlex {
				return inputErr("Tautulli history can only be imported into a Plex server; %s is a %s server.", srv.Name, srv.Provider)
			}
		}
		target[d.ServerKey] = d.TargetServerID
	}
	seen := map[[2]string]bool{}
	for i := range m.Users {
		u := &m.Users[i]
		k := [2]string{u.ServerKey, u.UserKey}
		if seen[k] {
			return inputErr("User %q is mapped twice.", truncate(u.UserKey, 60))
		}
		seen[k] = true
		var userID string
		err := s.db.R.QueryRowContext(ctx, `SELECT user_id FROM import_rows WHERE import_id=? AND server_key=? AND user_key=? LIMIT 1`, id, u.ServerKey, u.UserKey).Scan(&userID)
		if errors.Is(err, sql.ErrNoRows) {
			return inputErr("Unknown source user %q.", truncate(u.UserKey, 60))
		} else if err != nil {
			return err
		}
		t, mapped := target[u.ServerKey]
		switch u.Action {
		case ActionSkip, ActionUnlinked:
			u.MediaUserID = nil
		case ActionMap:
			if !mapped || t == nil {
				return inputErr("Map the server of user %q before linking the user.", truncate(u.UserKey, 60))
			}
			if u.MediaUserID == nil {
				return inputErr("Choose which user %q is.", truncate(u.UserKey, 60))
			}
			var sid int64
			if err := s.db.R.QueryRowContext(ctx, `SELECT server_id FROM media_users WHERE id=?`, *u.MediaUserID).Scan(&sid); err != nil || sid != *t {
				return inputErr("Media user %d does not belong to the target server.", *u.MediaUserID)
			}
		case ActionCreate:
			if !canCreateUsers(imp.Kind) || userID == "" {
				return inputErr("User %q has no media server id, so it cannot be added as a user.", truncate(u.UserKey, 60))
			}
			if !mapped || t == nil {
				return inputErr("Map the server of user %q first.", truncate(u.UserKey, 60))
			}
		default:
			return inputErr("Unknown action %q.", truncate(u.Action, 20))
		}
	}
	b, _ := json.Marshal(m)
	res, err := s.db.W.ExecContext(ctx, `UPDATE imports SET mapping=?, updated_at=? WHERE id=? AND status=?`, string(b), s.now().UnixMilli(), id, StatusReady)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return stateErr("The import changed; reload it.")
	}
	return nil
}

// probableDupSQL is true for an existing play (not from this import) on the
// same server, of the same item (or title, when the source has no item id),
// started within the window, by the same user (or any user when the source
// recorded none).
//
// Plex's history has the time an item was marked watched, near the end of the
// play, instead of the start. Such a row also matches a play of the item by
// the same user that was going on at that time.
//
// r is an import row with its source as r.source. Parameters: server_id,
// window_ms, import_id.
const probableDupSQL = `(EXISTS (SELECT 1 FROM plays p WHERE p.server_id=?1
	AND p.started_at BETWEEN r.started_at-?2 AND r.started_at+?2
	AND (p.import_id IS NULL OR p.import_id<>?3)
	AND ((r.item_id<>'' AND p.item_remote_id=r.item_id) OR (r.item_id='' AND p.title=r.title COLLATE NOCASE))
	AND (r.user_key='' OR (r.user_name<>'' AND p.user_name=r.user_name COLLATE NOCASE)
		OR (r.user_id<>'' AND p.media_user_id IN (SELECT mu.id FROM media_users mu WHERE mu.server_id=p.server_id AND mu.remote_id=r.user_id))))
	OR (r.source='plex-history' AND r.item_id<>'' AND EXISTS (SELECT 1 FROM plays p INDEXED BY plays_item
		WHERE p.server_id=?1 AND p.item_remote_id=r.item_id AND p.started_at<=r.started_at+?2
		AND COALESCE(p.stopped_at,p.last_seen_at)>=r.started_at-?2 AND (p.import_id IS NULL OR p.import_id<>?3)
		AND ((r.user_name<>'' AND p.user_name=r.user_name COLLATE NOCASE)
			OR p.media_user_id IN (SELECT mu.id FROM media_users mu WHERE mu.server_id=?1 AND mu.remote_id=r.user_id)))))`

// Duplicates counts rows that duplicate existing history under the saved mapping.
func (s *Service) Duplicates(ctx context.Context, id int64) (*Duplicates, error) {
	imp, err := s.readyImport(ctx, id)
	if err != nil {
		return nil, err
	}
	window := int64(imp.Mapping.DuplicateWindowMinutes) * 60_000
	out := &Duplicates{}
	for _, d := range imp.Mapping.Servers {
		if d.TargetServerID == nil {
			continue
		}
		var checked, existing, probable int64
		err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*),
			COALESCE(SUM(EXISTS (SELECT 1 FROM plays p WHERE p.server_id=?1 AND p.import_key=r.source_key)),0),
			COALESCE(SUM(NOT EXISTS (SELECT 1 FROM plays p WHERE p.server_id=?1 AND p.import_key=r.source_key) AND `+probableDupSQL+`),0)
			FROM (SELECT *, json_extract(data,'$.source') AS source FROM import_rows WHERE import_id=?3 AND server_key=?4) r`,
			*d.TargetServerID, window, id, d.ServerKey).Scan(&checked, &existing, &probable)
		if err != nil {
			return nil, err
		}
		out.Checked += checked
		out.Existing += existing
		out.Probable += probable
	}
	return out, nil
}

// MediaUserOption is a media user offered in the manual mapping picker.
type MediaUserOption struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	RemoteID string `json:"remote_id"`
}

// TargetUsers lists media users of a server for manual mapping, the closest
// match to q first.
func (s *Service) TargetUsers(ctx context.Context, serverID int64, q string) ([]MediaUserOption, error) {
	q = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.TrimSpace(q))
	rows, err := s.db.R.QueryContext(ctx, `SELECT id,name,remote_id FROM media_users WHERE server_id=? AND name LIKE ? ESCAPE '\'
		ORDER BY (name LIKE ? ESCAPE '\') + (name LIKE ? ESCAPE '\') DESC, name COLLATE NOCASE LIMIT 200`, serverID, "%"+q+"%", q, q+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MediaUserOption{}
	for rows.Next() {
		var o MediaUserOption
		if err := rows.Scan(&o.ID, &o.Name, &o.RemoteID); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
