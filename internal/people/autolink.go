package people

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/database"
)

// SettingAutoLink is the settings key of the automatic linking switch. The
// value is JSON: {"enabled": bool}. Missing means enabled.
const SettingAutoLink = "people.auto_link"

// AutoLinkEnabled reports whether automatic linking is on (the default).
func (s *Store) AutoLinkEnabled(ctx context.Context) bool {
	var raw string
	err := s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, SettingAutoLink).Scan(&raw)
	if err != nil {
		return true
	}
	var v struct {
		Enabled *bool `json:"enabled"`
	}
	if json.Unmarshal([]byte(raw), &v) != nil || v.Enabled == nil {
		return true
	}
	return *v.Enabled
}

// SetAutoLinkEnabled turns automatic linking on or off. Turning it off keeps
// every existing link.
func (s *Store) SetAutoLinkEnabled(ctx context.Context, on bool) error {
	b, _ := json.Marshal(map[string]bool{"enabled": on})
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, SettingAutoLink, string(b), database.NowMS())
	return err
}

// AutoChange is one account linked automatically.
type AutoChange struct {
	PersonID   int64
	PersonName string
	// Created is true when the person was created by this run.
	Created bool
	Account LinkedAccount
}

// ignoreAccounts records "never link automatically" for the accounts the
// query selects (it must return a column named id).
func ignoreAccounts(ctx context.Context, tx *sql.Tx, query string, args ...any) error {
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO people_link_ignores(media_user_id,created_at)
		SELECT id, ? FROM (`+query+`)`, append([]any{database.NowMS()}, args...)...)
	return err
}

type autoAccount struct {
	id, serverID int64
	name         string
	personID     sql.NullInt64
}

// AutoLink links accounts with the same name on different servers. The name
// match ignores case and surrounding spaces. It is idempotent and safe to run
// often. The rules, in order of importance:
//
//   - Two accounts of one server are never put in one person automatically.
//     If a server has more than one account with a name (for example "Sam"
//     and "sam"), that name is left alone entirely.
//   - A linked account is never moved or unlinked. Names whose accounts
//     belong to two different people are left alone: an administrator
//     separated them.
//   - An account that was unlinked by an administrator, or belonged to a
//     person that was deleted, is never linked again.
//   - When some accounts of a name already belong to one person, the others
//     are added to it; otherwise a person is created once at least two
//     servers have an account with that name.
//
// It does not check the setting; callers do (see AutoLinkJob).
func (s *Store) AutoLink(ctx context.Context) ([]AutoChange, error) {
	var changes []AutoChange
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT u.id, u.server_id, trim(u.name), u.person_id,
				u.person_id IS NULL AND u.id IN (SELECT media_user_id FROM people_link_ignores)
			FROM media_users u
			WHERE lower(trim(u.name)) IN (
				SELECT lower(trim(name)) FROM media_users WHERE trim(name)<>''
				GROUP BY lower(trim(name)) HAVING COUNT(DISTINCT server_id)>1)
			ORDER BY lower(trim(u.name)), u.server_id, u.id`)
		if err != nil {
			return err
		}
		groups := map[string][]autoAccount{}
		var keys []string
		for rows.Next() {
			var a autoAccount
			var ignored bool
			if err := rows.Scan(&a.id, &a.serverID, &a.name, &a.personID, &ignored); err != nil {
				rows.Close()
				return err
			}
			if ignored {
				continue
			}
			k := strings.ToLower(a.name)
			if _, ok := groups[k]; !ok {
				keys = append(keys, k)
			}
			groups[k] = append(groups[k], a)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		sort.Strings(keys)
		for _, k := range keys {
			got, err := autoLinkGroup(ctx, tx, groups[k])
			if err != nil {
				return err
			}
			changes = append(changes, got...)
		}
		return nil
	})
	return changes, err
}

func autoLinkGroup(ctx context.Context, tx *sql.Tx, accts []autoAccount) ([]AutoChange, error) {
	perServer := map[int64]int{}
	persons := map[int64]bool{}
	var free []autoAccount
	for _, a := range accts {
		perServer[a.serverID]++
		if a.personID.Valid {
			persons[a.personID.Int64] = true
		} else {
			free = append(free, a)
		}
	}
	for _, n := range perServer {
		if n > 1 {
			return nil, nil // ambiguous within one server
		}
	}
	if len(perServer) < 2 || len(free) == 0 || len(persons) > 1 {
		return nil, nil
	}
	var out []AutoChange
	now := database.NowMS()
	var pid int64
	var pname string
	created := false
	for id := range persons {
		pid = id
		if err := tx.QueryRowContext(ctx, `SELECT display_name FROM people WHERE id=?`, id).Scan(&pname); err != nil {
			return nil, err
		}
	}
	if pid == 0 {
		// Name the person after the first account; the administrator can rename it.
		pname = free[0].name
		res, err := tx.ExecContext(ctx, `INSERT INTO people(display_name, notes, created_at, updated_at) VALUES(?,?,?,?)`, pname, "", now, now)
		if err != nil {
			return nil, err
		}
		if pid, err = res.LastInsertId(); err != nil {
			return nil, err
		}
		created = true
	} else {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_users WHERE person_id=?`, pid).Scan(&n); err != nil {
			return nil, err
		}
		if n+len(free) > MaxAccountsPerPerson {
			return nil, nil
		}
		// The person must not already hold another account of a server in
		// this group (for example one linked by hand under another name).
		for _, a := range free {
			var c int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_users WHERE person_id=? AND server_id=?`, pid, a.serverID).Scan(&c); err != nil {
				return nil, err
			}
			if c > 0 {
				return nil, nil
			}
		}
	}
	for _, a := range free {
		res, err := tx.ExecContext(ctx, `UPDATE media_users SET person_id=?, auto_linked=1 WHERE id=? AND person_id IS NULL`, pid, a.id)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue
		}
		out = append(out, AutoChange{PersonID: pid, PersonName: pname, Created: created,
			Account: LinkedAccount{ID: a.id, ServerID: a.serverID, Name: a.name}})
		created = false
	}
	_, err := tx.ExecContext(ctx, `UPDATE people SET updated_at=? WHERE id=?`, now, pid)
	return out, err
}

// AutoLinkJob returns a function that runs AutoLink when the setting is on and
// records every automatic link in the audit log as the system. Run it after
// each account sync and once at start-up (the backfill); it is idempotent.
func AutoLinkJob(db *database.DB, log *slog.Logger) func(context.Context) {
	st := New(db)
	return func(ctx context.Context) {
		if !st.AutoLinkEnabled(ctx) {
			return
		}
		changes, err := st.AutoLink(ctx)
		if err != nil && !errors.Is(err, context.Canceled) {
			log.Warn("automatic people linking failed", "err", err)
		}
		AuditAutoLinks(ctx, db, changes)
	}
}

// AuditAutoLinks writes one audit entry per automatic link (and per person
// created), with no acting account.
func AuditAutoLinks(ctx context.Context, db *database.DB, changes []AutoChange) {
	for _, c := range changes {
		if c.Created {
			auth.Audit(ctx, db, nil, "", "person.auto_created", c.PersonName, map[string]any{"person_id": c.PersonID})
		}
		auth.Audit(ctx, db, nil, "", "person.auto_linked", c.PersonName,
			map[string]any{"person_id": c.PersonID, "user_id": c.Account.ID, "user_name": c.Account.Name, "server_id": c.Account.ServerID})
	}
}
