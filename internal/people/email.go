package people

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/mail"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// SettingServerEmails is the settings key of the switch that reads account
// email addresses from the media servers. The value is JSON:
// {"enabled": bool}. Missing means off.
const SettingServerEmails = "people.server_emails"

// maxEmailLen is the longest address SMTP can carry.
const maxEmailLen = 254

// Email is an account's address and whether an administrator typed it.
type Email struct {
	UserID  int64  `json:"user_id"`
	Address string `json:"address"`
	Manual  bool   `json:"manual"`
}

// ServerEmailsEnabled reports whether addresses are read from media servers.
// Any failure to read the setting counts as off.
func (s *Store) ServerEmailsEnabled(ctx context.Context) bool {
	var raw string
	if err := s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, SettingServerEmails).Scan(&raw); err != nil {
		return false
	}
	var v struct {
		Enabled bool `json:"enabled"`
	}
	return json.Unmarshal([]byte(raw), &v) == nil && v.Enabled
}

// SetServerEmailsEnabled turns reading addresses on or off. Turning it off
// deletes the addresses that came from servers and keeps typed ones.
func (s *Store) SetServerEmailsEnabled(ctx context.Context, on bool) error {
	b, _ := json.Marshal(map[string]bool{"enabled": on})
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, SettingServerEmails, string(b), database.NowMS()); err != nil {
			return err
		}
		if on {
			return nil
		}
		_, err := tx.ExecContext(ctx, `UPDATE media_users SET email='' WHERE email_manual=0 AND email<>''`)
		return err
	})
}

// cleanEmail returns the address when raw is a plain one, or "".
func cleanEmail(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxEmailLen {
		return ""
	}
	a, err := mail.ParseAddress(raw)
	if err != nil || a.Address != raw || a.Name != "" {
		return ""
	}
	return raw
}

// SyncEmails reads the addresses of a server's accounts and stores them,
// when the setting is on and the server's adapter can report them. Typed
// addresses are left alone. It returns how many accounts have one.
func (s *Store) SyncEmails(ctx context.Context, serverID int64, prov providers.Provider) (int, error) {
	src, ok := prov.(providers.UserEmailer)
	if !ok || !s.ServerEmailsEnabled(ctx) {
		return 0, nil
	}
	byRemote, err := src.UserEmails(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		n = 0
		// The switch may have been turned off while the server answered.
		var raw string
		err := tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, SettingServerEmails).Scan(&raw)
		if err != nil {
			return err
		}
		if raw != `{"enabled":true}` {
			return nil
		}
		rows, err := tx.QueryContext(ctx, `SELECT id, remote_id, email FROM media_users WHERE server_id=? AND email_manual=0`, serverID)
		if err != nil {
			return err
		}
		changed := map[int64]string{}
		for rows.Next() {
			var id int64
			var remote, have string
			if err := rows.Scan(&id, &remote, &have); err != nil {
				rows.Close()
				return err
			}
			want := cleanEmail(byRemote[remote])
			if want != "" {
				n++
			}
			if want != have {
				changed[id] = want
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for id, email := range changed {
			if _, err := tx.ExecContext(ctx, `UPDATE media_users SET email=? WHERE id=?`, email, id); err != nil {
				return err
			}
		}
		return nil
	})
	return n, err
}

// EmailSyncJob returns SyncEmails for the inventory sync: a failure is logged
// and never fails the sync.
func EmailSyncJob(db *database.DB, log *slog.Logger) func(context.Context, int64, providers.Provider) {
	st := New(db)
	return func(ctx context.Context, serverID int64, prov providers.Provider) {
		if _, err := st.SyncEmails(ctx, serverID, prov); err != nil {
			log.Warn("reading account email addresses failed", "server_id", serverID, "err", err)
		}
	}
}

// SetEmail stores a typed address for an account. An empty one removes the
// typed address; the server's own, if any, returns with the next sync.
func (s *Store) SetEmail(ctx context.Context, userID int64, raw string) (string, error) {
	addr := cleanEmail(raw)
	if addr == "" && strings.TrimSpace(raw) != "" {
		return "", invalid("enter a plain email address, such as name@example.com")
	}
	res, err := s.db.W.ExecContext(ctx, `UPDATE media_users SET email=?, email_manual=? WHERE id=?`, addr, addr != "", userID)
	if err != nil {
		return "", err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return "", errors.Join(err, ErrNotFound)
	}
	return addr, nil
}

// likeEscaper makes a search text literal in LIKE ... ESCAPE '\'.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// usersByEmail returns the accounts whose address contains q.
func (s *Store) usersByEmail(ctx context.Context, q string) (map[int64]bool, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT id FROM media_users WHERE email LIKE ? ESCAPE '\'`, "%"+likeEscaper.Replace(q)+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// Emails returns the known addresses of accounts, in the order given.
func (s *Store) Emails(ctx context.Context, userIDs ...int64) ([]Email, error) {
	out := []Email{}
	for _, id := range userIDs {
		e := Email{UserID: id}
		err := s.db.R.QueryRowContext(ctx, `SELECT email, email_manual FROM media_users WHERE id=?`, id).Scan(&e.Address, &e.Manual)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if e.Address != "" {
			out = append(out, e)
		}
	}
	return out, nil
}
