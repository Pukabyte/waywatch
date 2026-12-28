package people

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

// SettingWHMCS is the settings key of the WHMCS admin address. The value is
// JSON: {"admin_url": string}. Missing or empty means WHMCS is not used.
const SettingWHMCS = "whmcs"

// whmcsID is replaced by the client ID in a client link.
const whmcsID = "{id}"

// maxWHMCSClientID keeps IDs exact in JavaScript and far above real ones.
const maxWHMCSClientID = 1_000_000_000_000

// WHMCSAdminURL returns the configured address, or "" when there is none.
func (s *Store) WHMCSAdminURL(ctx context.Context) (string, error) {
	var raw string
	err := s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, SettingWHMCS).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var v struct {
		AdminURL string `json:"admin_url"`
	}
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return "", err
	}
	return v.AdminURL, nil
}

// SetWHMCSAdminURL validates and stores the address, and returns it as
// stored. An empty address turns the WHMCS links off and keeps client IDs.
func (s *Store) SetWHMCSAdminURL(ctx context.Context, raw string) (string, error) {
	addr, err := normalizeWHMCSURL(raw)
	if err != nil {
		return "", err
	}
	b, _ := json.Marshal(map[string]string{"admin_url": addr})
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, SettingWHMCS, string(b), database.NowMS())
	return addr, err
}

// normalizeWHMCSURL accepts the address of the WHMCS admin area, a page in
// it copied from the browser, or a full client link containing {id}. The
// result is opened by browsers, so only http and https are allowed.
func normalizeWHMCSURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if len(raw) > 500 {
		return "", invalid("the WHMCS address must be at most 500 characters")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", invalid("the WHMCS address must be a full address starting with https:// or http://")
	}
	if u.User != nil {
		return "", invalid("the WHMCS address must not contain a username or password")
	}
	if strings.Contains(raw, whmcsID) {
		if strings.Contains(u.Host, whmcsID) {
			return "", invalid("{id} must come after the host name")
		}
		return raw, nil
	}
	u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment, u.RawPath = "", false, "", "", ""
	if i := strings.LastIndexByte(u.Path, '/'); i >= 0 && strings.HasSuffix(u.Path, ".php") {
		u.Path = u.Path[:i]
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return u.String(), nil
}

// WHMCSClientLink returns the address of a client's page with {id} in place
// of the client ID, or "" when WHMCS is not set up.
func (s *Store) WHMCSClientLink(ctx context.Context) (string, error) {
	addr, err := s.WHMCSAdminURL(ctx)
	if err != nil || addr == "" || strings.Contains(addr, whmcsID) {
		return addr, err
	}
	return addr + "/clientssummary.php?userid=" + whmcsID, nil
}

// SetWHMCSClient stores (or with nil clears) the WHMCS client ID of an
// account, and with allLinked of every account of the same person. It
// returns the accounts it applied to.
func (s *Store) SetWHMCSClient(ctx context.Context, userID int64, clientID *int64, allLinked bool) ([]LinkedAccount, error) {
	if clientID != nil && (*clientID <= 0 || *clientID > maxWHMCSClientID) {
		return nil, invalid("the WHMCS client ID must be a positive number")
	}
	var out []LinkedAccount
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		out = nil
		q := `SELECT id, server_id, name FROM media_users WHERE id=?1`
		if allLinked {
			q += ` OR person_id=(SELECT person_id FROM media_users WHERE id=?1)`
		}
		rows, err := tx.QueryContext(ctx, q+` ORDER BY id`, userID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var a LinkedAccount
			if err := rows.Scan(&a.ID, &a.ServerID, &a.Name); err != nil {
				rows.Close()
				return err
			}
			out = append(out, a)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(out) == 0 {
			return ErrNotFound
		}
		for _, a := range out {
			if _, err := tx.ExecContext(ctx, `UPDATE media_users SET whmcs_client_id=? WHERE id=?`, clientID, a.ID); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}
