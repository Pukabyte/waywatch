// Package people links media server accounts to people and tags them with
// labels and groups.
//
// A person is created by an administrator, or automatically when accounts with
// the same name exist on different servers (autolink.go; a setting, on by
// default). Automatic linking never merges two accounts of one server, never
// moves a linked account and never relinks an account an administrator
// unlinked. Suggestions lists the remaining candidates for an administrator
// to confirm.
//
// Every read takes a server scope (nil = every server). A caller restricted
// to some servers sees a person only through the accounts it may see: other
// accounts, and their totals, are left out as if they did not exist, so a
// scoped caller cannot tell that a person has accounts elsewhere. Writes are
// for unscoped callers only; the API enforces that (people and labels span
// every server).
package people

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

// Errors returned by the store.
var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid")
)

// LinkedError is returned when an account is already linked to a person.
type LinkedError struct {
	PersonID   int64
	PersonName string
}

func (e *LinkedError) Error() string {
	return fmt.Sprintf("this account is already linked to %q; unlink it there first", e.PersonName)
}

// invalid wraps a validation message.
func invalid(msg string) error { return fmt.Errorf("%w: %s", ErrInvalid, msg) }

// Limits on names and free text.
const (
	MaxNameLen  = 100
	MaxNotesLen = 1000
	// MaxAccountsPerPerson bounds one person; real people have a handful.
	MaxAccountsPerPerson = 50
)

// Store reads and writes people and labels.
type Store struct{ db *database.DB }

// New returns a store on db.
func New(db *database.DB) *Store { return &Store{db: db} }

// Account is a media server account as shown inside a person.
type Account struct {
	ID             int64  `json:"id"`
	ServerID       int64  `json:"server_id"`
	ServerName     string `json:"server_name"`
	Provider       string `json:"provider"`
	Name           string `json:"name"`
	IsAdmin        bool   `json:"is_admin"`
	IsDisabled     bool   `json:"is_disabled"`
	AutoLinked     bool   `json:"auto_linked"`
	Plays          int64  `json:"plays"`
	WatchedMS      int64  `json:"watched_ms"`
	LastActivityAt *int64 `json:"last_activity_at"`
	WHMCSClientID  *int64 `json:"whmcs_client_id"`
}

// Person is a set of linked accounts. Plays and WatchedMS are combined over
// the accounts listed, which for a scoped caller are only the accounts on
// servers in scope.
type Person struct {
	ID             int64     `json:"id"`
	Name           string    `json:"name"`
	Notes          string    `json:"notes"`
	CreatedAt      int64     `json:"created_at"`
	Accounts       []Account `json:"accounts"`
	Plays          int64     `json:"plays"`
	WatchedMS      int64     `json:"watched_ms"`
	LastActivityAt *int64    `json:"last_activity_at"`
}

// scopeCond restricts col to the scope; nil means every server.
func scopeCond(scope []int64, col string) (string, []any) {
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

const accountCols = `u.id,u.server_id,s.name,s.provider,u.name,u.is_admin,u.is_disabled,u.auto_linked,
	(SELECT COUNT(*) FROM plays p WHERE p.media_user_id=u.id AND p.state='ended'),
	(SELECT COALESCE(SUM(watched_ms),0) FROM plays p WHERE p.media_user_id=u.id AND p.state='ended'),
	u.last_activity_at,u.whmcs_client_id`

func scanAccount(row interface{ Scan(...any) error }, extra ...any) (Account, error) {
	var a Account
	dst := append([]any{&a.ID, &a.ServerID, &a.ServerName, &a.Provider, &a.Name, &a.IsAdmin, &a.IsDisabled, &a.AutoLinked, &a.Plays, &a.WatchedMS, &a.LastActivityAt, &a.WHMCSClientID}, extra...)
	return a, row.Scan(dst...)
}

// List returns every person visible in scope, by name. An unscoped caller
// also sees people with no accounts; a scoped caller sees only people with
// at least one account in scope, and only those accounts.
func (s *Store) List(ctx context.Context, scope []int64) ([]Person, error) {
	return s.list(ctx, scope, nil)
}

// list is List for the people in ids only; nil is everyone.
func (s *Store) list(ctx context.Context, scope, ids []int64) ([]Person, error) {
	out := []Person{}
	byID := map[int64]int{}
	which, whichArgs := scopeCond(ids, "id")
	rows, err := s.db.R.QueryContext(ctx, `SELECT id, display_name, notes, created_at FROM people WHERE `+which+` ORDER BY display_name COLLATE NOCASE, id`, whichArgs...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var p Person
		if err := rows.Scan(&p.ID, &p.Name, &p.Notes, &p.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		p.Accounts = []Account{}
		byID[p.ID] = len(out)
		out = append(out, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	cond, args := scopeCond(scope, "u.server_id")
	which, whichArgs = scopeCond(ids, "u.person_id")
	rows, err = s.db.R.QueryContext(ctx, `SELECT `+accountCols+`, u.person_id FROM media_users u JOIN servers s ON s.id=u.server_id
		WHERE u.person_id IS NOT NULL AND `+cond+` AND `+which+` ORDER BY s.name, u.name, u.id`, append(args, whichArgs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var pid int64
		a, err := scanAccount(rows, &pid)
		if err != nil {
			return nil, err
		}
		if i, ok := byID[pid]; ok {
			out[i].add(a)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if scope != nil {
		out = slices.DeleteFunc(out, func(p Person) bool { return len(p.Accounts) == 0 })
	}
	return out, nil
}

func (p *Person) add(a Account) {
	p.Accounts = append(p.Accounts, a)
	p.Plays += a.Plays
	p.WatchedMS += a.WatchedMS
	if a.LastActivityAt != nil && (p.LastActivityAt == nil || *a.LastActivityAt > *p.LastActivityAt) {
		v := *a.LastActivityAt
		p.LastActivityAt = &v
	}
}

// Get returns one person as seen in scope. A scoped caller gets ErrNotFound
// for a person with no account in scope.
func (s *Store) Get(ctx context.Context, id int64, scope []int64) (*Person, error) {
	var p Person
	err := s.db.R.QueryRowContext(ctx, `SELECT id, display_name, notes, created_at FROM people WHERE id=?`, id).
		Scan(&p.ID, &p.Name, &p.Notes, &p.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.Accounts = []Account{}
	cond, args := scopeCond(scope, "u.server_id")
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+accountCols+` FROM media_users u JOIN servers s ON s.id=u.server_id
		WHERE u.person_id=? AND `+cond+` ORDER BY s.name, u.name, u.id`, append([]any{id}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		p.add(a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if scope != nil && len(p.Accounts) == 0 {
		return nil, ErrNotFound
	}
	return &p, nil
}

// cleanName trims and validates a display name.
func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", invalid("a name is required")
	}
	if utf8.RuneCountInString(name) > MaxNameLen {
		return "", invalid(fmt.Sprintf("the name is longer than %d characters", MaxNameLen))
	}
	return name, nil
}

func cleanNotes(notes string) (string, error) {
	notes = strings.TrimSpace(notes)
	if utf8.RuneCountInString(notes) > MaxNotesLen {
		return "", invalid(fmt.Sprintf("the notes are longer than %d characters", MaxNotesLen))
	}
	return notes, nil
}

// LinkedAccount identifies an account that was linked or unlinked, for the
// audit log.
type LinkedAccount struct {
	ID       int64  `json:"user_id"`
	ServerID int64  `json:"server_id"`
	Name     string `json:"user_name"`
}

// Create makes a person and links userIDs to it in one transaction. Any
// account that is unknown or already linked fails the whole call.
func (s *Store) Create(ctx context.Context, name, notes string, userIDs []int64) (int64, []LinkedAccount, error) {
	name, err := cleanName(name)
	if err != nil {
		return 0, nil, err
	}
	if notes, err = cleanNotes(notes); err != nil {
		return 0, nil, err
	}
	userIDs = dedupe(userIDs)
	if len(userIDs) > MaxAccountsPerPerson {
		return 0, nil, invalid(fmt.Sprintf("a person can have at most %d accounts", MaxAccountsPerPerson))
	}
	var id int64
	var linked []LinkedAccount
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		now := database.NowMS()
		res, err := tx.ExecContext(ctx, `INSERT INTO people(display_name, notes, created_at, updated_at) VALUES(?,?,?,?)`, name, notes, now, now)
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		for _, uid := range userIDs {
			a, err := link(ctx, tx, id, uid)
			if err != nil {
				return err
			}
			linked = append(linked, a)
		}
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	return id, linked, nil
}

func dedupe(ids []int64) []int64 {
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// link sets the person of one unlinked account.
func link(ctx context.Context, tx *sql.Tx, personID, userID int64) (LinkedAccount, error) {
	a := LinkedAccount{ID: userID}
	var current sql.NullInt64
	err := tx.QueryRowContext(ctx, `SELECT server_id, name, person_id FROM media_users WHERE id=?`, userID).Scan(&a.ServerID, &a.Name, &current)
	if errors.Is(err, sql.ErrNoRows) {
		return a, fmt.Errorf("%w: media user %d", ErrNotFound, userID)
	}
	if err != nil {
		return a, err
	}
	if current.Valid {
		if current.Int64 == personID {
			return a, nil
		}
		le := &LinkedError{PersonID: current.Int64}
		_ = tx.QueryRowContext(ctx, `SELECT display_name FROM people WHERE id=?`, current.Int64).Scan(&le.PersonName)
		return a, le
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_users WHERE person_id=?`, personID).Scan(&n); err != nil {
		return a, err
	}
	if n >= MaxAccountsPerPerson {
		return a, invalid(fmt.Sprintf("a person can have at most %d accounts", MaxAccountsPerPerson))
	}
	if _, err := tx.ExecContext(ctx, `UPDATE media_users SET person_id=?, auto_linked=0 WHERE id=? AND person_id IS NULL`, personID, userID); err != nil {
		return a, err
	}
	// An explicit link lifts an earlier "never link automatically".
	if _, err := tx.ExecContext(ctx, `DELETE FROM people_link_ignores WHERE media_user_id=?`, userID); err != nil {
		return a, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE people SET updated_at=? WHERE id=?`, database.NowMS(), personID)
	return a, err
}

// Name returns a person's display name.
func (s *Store) Name(ctx context.Context, id int64) (string, error) {
	var name string
	err := s.db.R.QueryRowContext(ctx, `SELECT display_name FROM people WHERE id=?`, id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return name, err
}

// Update renames a person or changes the notes; nil leaves a field as is.
func (s *Store) Update(ctx context.Context, id int64, name, notes *string) error {
	sets, args := []string{}, []any{}
	if name != nil {
		n, err := cleanName(*name)
		if err != nil {
			return err
		}
		sets, args = append(sets, "display_name=?"), append(args, n)
	}
	if notes != nil {
		n, err := cleanNotes(*notes)
		if err != nil {
			return err
		}
		sets, args = append(sets, "notes=?"), append(args, n)
	}
	sets, args = append(sets, "updated_at=?"), append(args, database.NowMS(), id)
	res, err := s.db.W.ExecContext(ctx, `UPDATE people SET `+strings.Join(sets, ",")+` WHERE id=?`, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Delete removes a person. Its accounts are unlinked; the accounts and their
// history are kept.
func (s *Store) Delete(ctx context.Context, id int64) ([]LinkedAccount, error) {
	var unlinked []LinkedAccount
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id, server_id, name FROM media_users WHERE person_id=? ORDER BY id`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var a LinkedAccount
			if err := rows.Scan(&a.ID, &a.ServerID, &a.Name); err != nil {
				rows.Close()
				return err
			}
			unlinked = append(unlinked, a)
		}
		rows.Close()
		// Accounts of a deleted person are not linked again automatically.
		if err := ignoreAccounts(ctx, tx, `SELECT id FROM media_users WHERE person_id=?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE media_users SET person_id=NULL, auto_linked=0 WHERE person_id=?`, id); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM people WHERE id=?`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
	return unlinked, err
}

// Link links one account to a person.
func (s *Store) Link(ctx context.Context, personID, userID int64) (LinkedAccount, error) {
	var a LinkedAccount
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		var one int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM people WHERE id=?`, personID).Scan(&one); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		var err error
		a, err = link(ctx, tx, personID, userID)
		return err
	})
	return a, err
}

// Unlink removes one account from a person. The account and its history are
// kept.
func (s *Store) Unlink(ctx context.Context, personID, userID int64) (LinkedAccount, error) {
	a := LinkedAccount{ID: userID}
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT server_id, name FROM media_users WHERE id=? AND person_id=?`, userID, personID).Scan(&a.ServerID, &a.Name)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := ignoreAccounts(ctx, tx, `SELECT ? AS id`, userID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE media_users SET person_id=NULL, auto_linked=0 WHERE id=?`, userID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE people SET updated_at=? WHERE id=?`, database.NowMS(), personID)
		return err
	})
	return a, err
}

// SuggestedAccount is one account in a link suggestion.
type SuggestedAccount struct {
	ID         int64  `json:"id"`
	ServerID   int64  `json:"server_id"`
	ServerName string `json:"server_name"`
	Provider   string `json:"provider"`
	Name       string `json:"name"`
	PersonID   *int64 `json:"person_id"`
}

// Suggestion is a set of accounts that might belong to one person. It is
// never applied automatically.
type Suggestion struct {
	// Reason says why these accounts were matched.
	Reason string `json:"reason"`
	// PersonID is set when some of the accounts are already linked to one
	// person: confirming adds the others to it. Otherwise confirming creates
	// a new person.
	PersonID   *int64             `json:"person_id"`
	PersonName string             `json:"person_name,omitempty"`
	Accounts   []SuggestedAccount `json:"accounts"`
}

// MaxSuggestions bounds the suggestion list.
const MaxSuggestions = 50

// Suggestions lists accounts with the same name (ignoring case and
// surrounding spaces) on different servers that are not all linked yet. A
// name shared with accounts of two different people is left out: an
// administrator already separated them. Media servers do not report e-mail
// addresses to Waywatch (only Silo has them, and Waywatch does not store
// them), so names are the only signal. Same name is not proof of the same
// person; the administrator decides.
func (s *Store) Suggestions(ctx context.Context) ([]Suggestion, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT u.id, u.server_id, s.name, s.provider, u.name, u.person_id, p.display_name,
			lower(trim(u.name)) AS k
		FROM media_users u JOIN servers s ON s.id=u.server_id LEFT JOIN people p ON p.id=u.person_id
		WHERE lower(trim(u.name)) IN (
			SELECT lower(trim(name)) FROM media_users WHERE trim(name)<>''
			GROUP BY lower(trim(name)) HAVING COUNT(DISTINCT server_id)>1 AND SUM(person_id IS NULL)>0)
		ORDER BY k, s.name, u.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type group struct {
		key      string
		accounts []SuggestedAccount
		people   map[int64]string
	}
	var groups []*group
	for rows.Next() {
		var a SuggestedAccount
		var pname sql.NullString
		var k string
		if err := rows.Scan(&a.ID, &a.ServerID, &a.ServerName, &a.Provider, &a.Name, &a.PersonID, &pname, &k); err != nil {
			return nil, err
		}
		if len(groups) == 0 || groups[len(groups)-1].key != k {
			groups = append(groups, &group{key: k, people: map[int64]string{}})
		}
		g := groups[len(groups)-1]
		g.accounts = append(g.accounts, a)
		if a.PersonID != nil {
			g.people[*a.PersonID] = pname.String
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []Suggestion{}
	for _, g := range groups {
		if len(g.people) > 1 {
			continue
		}
		sg := Suggestion{Accounts: g.accounts}
		servers := map[int64]bool{}
		for _, a := range g.accounts {
			servers[a.ServerID] = true
		}
		if len(servers) < 2 {
			continue
		}
		for id, name := range g.people {
			sg.PersonID, sg.PersonName = &id, name
		}
		sg.Reason = fmt.Sprintf("Same name on %d servers", len(servers))
		out = append(out, sg)
		if len(out) == MaxSuggestions {
			break
		}
	}
	return out, nil
}
