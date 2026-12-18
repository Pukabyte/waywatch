// Package servers stores media server configurations and builds provider
// instances for them. Credentials are encrypted at rest and never leave this
// package except inside a providers.Config.
package servers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

// Server is a configured media server, safe to return from the API.
type Server struct {
	ID              int64                  `json:"id"`
	Name            string                 `json:"name"`
	Provider        providers.Kind         `json:"provider"`
	URL             string                 `json:"url"`
	TLSSkipVerify   bool                   `json:"tls_skip_verify"`
	HasCACert       bool                   `json:"has_ca_cert"`
	Enabled         bool                   `json:"enabled"`
	RemoteID        string                 `json:"remote_id"`
	RemoteName      string                 `json:"remote_name"`
	Version         string                 `json:"version"`
	Capabilities    providers.Capabilities `json:"capabilities"`
	Status          string                 `json:"status"`
	StatusMessage   string                 `json:"status_message"`
	LastSeenAt      *int64                 `json:"last_seen_at"`
	StatusChangedAt *int64                 `json:"status_changed_at"`
	CreatedAt       int64                  `json:"created_at"`
	caCert          string
}

// Input is a create/update request. Empty APIKey on update keeps the old key.
type Input struct {
	Name          string         `json:"name"`
	Provider      providers.Kind `json:"provider"`
	URL           string         `json:"url"`
	APIKey        string         `json:"api_key"`
	TLSSkipVerify bool           `json:"tls_skip_verify"`
	CACertPEM     *string        `json:"ca_cert_pem"` // nil = unchanged on update
	Enabled       *bool          `json:"enabled"`
}

// Store persists servers.
type Store struct {
	db  *database.DB
	box *security.SecretBox
	// Identity is sent to media servers that track client devices.
	ClientName, DeviceID, Version string
}

// NewStore creates a store.
func NewStore(db *database.DB, box *security.SecretBox) *Store {
	return &Store{db: db, box: box, ClientName: "Waywatch", DeviceID: "waywatch", Version: "dev"}
}

// ErrNotFound is returned for unknown server ids.
var ErrNotFound = errors.New("server not found")

const cols = `id,name,provider,url,tls_skip_verify,ca_cert_pem,enabled,remote_id,remote_name,version,capabilities,status,status_message,last_seen_at,status_changed_at,created_at`

func scan(row interface{ Scan(...any) error }) (*Server, error) {
	var s Server
	var caps string
	var last, changed sql.NullInt64
	if err := row.Scan(&s.ID, &s.Name, &s.Provider, &s.URL, &s.TLSSkipVerify, &s.caCert, &s.Enabled, &s.RemoteID, &s.RemoteName,
		&s.Version, &caps, &s.Status, &s.StatusMessage, &last, &changed, &s.CreatedAt); err != nil {
		return nil, err
	}
	s.HasCACert = s.caCert != ""
	_ = json.Unmarshal([]byte(caps), &s.Capabilities)
	s.Capabilities = s.Capabilities.Normalize()
	if last.Valid {
		s.LastSeenAt = &last.Int64
	}
	if changed.Valid {
		s.StatusChangedAt = &changed.Int64
	}
	return &s, nil
}

// List returns every server.
func (st *Store) List(ctx context.Context) ([]*Server, error) {
	rows, err := st.db.R.QueryContext(ctx, `SELECT `+cols+` FROM servers ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Server{}
	for rows.Next() {
		s, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Get returns one server.
func (st *Store) Get(ctx context.Context, id int64) (*Server, error) {
	s, err := scan(st.db.R.QueryRowContext(ctx, `SELECT `+cols+` FROM servers WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return s, err
}

// Validate normalizes and checks an input. requireKey is true on create.
func (in *Input) Validate(requireKey bool) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 100 {
		return errors.New("name must be 1 to 100 characters")
	}
	if !in.Provider.Valid() {
		return errors.New("provider must be emby, jellyfin, plex or silo")
	}
	u, err := security.ValidateServerURL(strings.TrimSpace(in.URL))
	if err != nil {
		return err
	}
	in.URL = u
	in.APIKey = strings.TrimSpace(in.APIKey)
	if requireKey && in.APIKey == "" {
		return errors.New("an API key is required")
	}
	if len(in.APIKey) > 512 {
		return errors.New("API key is too long")
	}
	if in.CACertPEM != nil && len(*in.CACertPEM) > 64*1024 {
		return errors.New("CA certificate is too large")
	}
	return nil
}

// Create inserts a server.
func (st *Store) Create(ctx context.Context, in Input, info *providers.ServerInfo, caps providers.Capabilities) (int64, error) {
	if err := in.Validate(true); err != nil {
		return 0, err
	}
	cred, err := st.seal(providers.Credential{APIKey: in.APIKey})
	if err != nil {
		return 0, err
	}
	capsJSON, _ := json.Marshal(caps)
	ca := ""
	if in.CACertPEM != nil {
		ca = *in.CACertPEM
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	now := database.NowMS()
	var rid, rname, ver string
	status := "unknown"
	var seen any
	if info != nil {
		rid, rname, ver, status, seen = info.ID, info.Name, info.Version, "online", now
	}
	res, err := st.db.W.ExecContext(ctx, `INSERT INTO servers(name,provider,url,credential_enc,tls_skip_verify,ca_cert_pem,enabled,remote_id,remote_name,version,capabilities,status,last_seen_at,status_changed_at,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, in.Name, in.Provider, in.URL, cred, in.TLSSkipVerify, ca, enabled, rid, rname, ver, string(capsJSON), status, seen, now, now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Update modifies a server. An empty APIKey keeps the stored key.
func (st *Store) Update(ctx context.Context, id int64, in Input) error {
	if err := in.Validate(false); err != nil {
		return err
	}
	return st.db.Tx(ctx, func(tx *sql.Tx) error {
		var prov string
		if err := tx.QueryRowContext(ctx, `SELECT provider FROM servers WHERE id=?`, id).Scan(&prov); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if providers.Kind(prov) != in.Provider {
			return errors.New("the platform of an existing server cannot be changed; add it as a new server")
		}
		now := database.NowMS()
		if _, err := tx.ExecContext(ctx, `UPDATE servers SET name=?, url=?, tls_skip_verify=?, updated_at=? WHERE id=?`,
			in.Name, in.URL, in.TLSSkipVerify, now, id); err != nil {
			return err
		}
		if in.APIKey != "" {
			cred, err := st.seal(providers.Credential{APIKey: in.APIKey})
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE servers SET credential_enc=? WHERE id=?`, cred, id); err != nil {
				return err
			}
		}
		if in.CACertPEM != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE servers SET ca_cert_pem=? WHERE id=?`, *in.CACertPEM, id); err != nil {
				return err
			}
		}
		if in.Enabled != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE servers SET enabled=? WHERE id=?`, *in.Enabled, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// Delete removes a server and, by cascade, all of its history.
func (st *Store) Delete(ctx context.Context, id int64) error {
	res, err := st.db.W.ExecContext(ctx, `DELETE FROM servers WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetIdentity stores detected identity and capabilities.
func (st *Store) SetIdentity(ctx context.Context, id int64, info providers.ServerInfo, caps providers.Capabilities) error {
	b, _ := json.Marshal(caps)
	_, err := st.db.W.ExecContext(ctx, `UPDATE servers SET remote_id=?, remote_name=?, version=?, capabilities=?, updated_at=? WHERE id=?`,
		info.ID, info.Name, info.Version, string(b), database.NowMS(), id)
	return err
}

// SetStatus records reachability. It returns true when the status changed.
func (st *Store) SetStatus(ctx context.Context, id int64, status, message string, latency time.Duration, ok bool) (bool, error) {
	now := database.NowMS()
	var changed bool
	err := st.db.Tx(ctx, func(tx *sql.Tx) error {
		var prev string
		if err := tx.QueryRowContext(ctx, `SELECT status FROM servers WHERE id=?`, id).Scan(&prev); err != nil {
			return err
		}
		changed = prev != status
		q := `UPDATE servers SET status=?, status_message=?`
		args := []any{status, message}
		if ok {
			q += `, last_seen_at=?`
			args = append(args, now)
		}
		if changed {
			q += `, status_changed_at=?`
			args = append(args, now)
		}
		q += ` WHERE id=?`
		args = append(args, id)
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			return err
		}
		var lat any
		if ok {
			lat = latency.Milliseconds()
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO server_checks(server_id,ts,ok,latency_ms,error) VALUES(?,?,?,?,?)`, id, now, ok, lat, truncate(message, 500))
		return err
	})
	return changed, err
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func (st *Store) seal(c providers.Credential) ([]byte, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	return st.box.Seal(b)
}

// HTTPClient builds the policy-enforcing client for a server. Administrators
// configure server URLs, so LAN and loopback destinations are allowed;
// link-local and metadata addresses are not.
func HTTPClient(tlsSkip bool, caPEM string) (*http.Client, error) {
	return security.NewHTTPClient(security.ClientOptions{
		Policy:         security.DestPolicy{AllowPrivate: true, AllowLoopback: true},
		Timeout:        30 * time.Second,
		SkipTLSVerify:  tlsSkip,
		ExtraRootCAPEM: caPEM,
		MaxRedirects:   3,
	})
}

// ProviderConfig builds the adapter configuration for a stored server,
// decrypting its credential.
func (st *Store) ProviderConfig(ctx context.Context, id int64) (*Server, providers.Config, error) {
	s, err := st.Get(ctx, id)
	if err != nil {
		return nil, providers.Config{}, err
	}
	var enc []byte
	if err := st.db.R.QueryRowContext(ctx, `SELECT credential_enc FROM servers WHERE id=?`, id).Scan(&enc); err != nil {
		return nil, providers.Config{}, err
	}
	pt, err := st.box.Open(enc)
	if err != nil {
		return nil, providers.Config{}, fmt.Errorf("server %d credential: %w", id, err)
	}
	var cred providers.Credential
	if err := json.Unmarshal(pt, &cred); err != nil {
		return nil, providers.Config{}, err
	}
	hc, err := HTTPClient(s.TLSSkipVerify, s.caCert)
	if err != nil {
		return nil, providers.Config{}, err
	}
	return s, providers.Config{
		ServerID: s.ID, BaseURL: s.URL, Credential: cred, HTTP: hc,
		ClientName: st.ClientName, DeviceID: st.DeviceID + "-" + fmt.Sprint(s.ID), Version: st.Version,
	}, nil
}
