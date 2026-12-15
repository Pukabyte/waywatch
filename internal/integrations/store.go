package integrations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

// Limits that keep storage and background work bounded.
const (
	MaxIntegrations     = 100
	MinIntervalSeconds  = 30
	MaxIntervalSeconds  = 3600
	DefaultInterval     = 60
	maxSettingLen       = 500
	maxSecretLen        = 1024
	maxCACertLen        = 64 * 1024
	maxStatusMessageLen = 500
)

// ErrNotFound is returned for unknown integration ids.
var ErrNotFound = errors.New("integration not found")

// ValidationError is an input problem to show to the administrator.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(format, a...)} }

// State is the latest check result of an integration.
type State struct {
	Status     Health              `json:"status"` // ok, warning, error, unknown
	Up         bool                `json:"up"`     // the last check reached the service and was authorised
	Message    string              `json:"message"`
	Product    string              `json:"product,omitempty"`
	Version    string              `json:"version"`
	Stats      map[StatKey]float64 `json:"stats"`
	Issues     []Issue             `json:"issues"`
	Extra      map[string]string   `json:"extra,omitempty"`
	CheckedAt  *int64              `json:"checked_at"`
	SuccessAt  *int64              `json:"success_at"`
	ChangedAt  *int64              `json:"changed_at"`
	DurationMS *int64              `json:"duration_ms"`
}

func emptyState() State {
	return State{Status: HealthUnknown, Stats: map[StatKey]float64{}, Issues: []Issue{}}
}

// Integration is a configured integration, safe to return from the API:
// secret settings are reduced to the list of keys that have a stored value.
type Integration struct {
	ID                  int64          `json:"id"`
	Kind                Kind           `json:"kind"`
	Name                string         `json:"name"`
	URL                 string         `json:"url"`
	Enabled             bool           `json:"enabled"`
	TLSSkipVerify       bool           `json:"tls_skip_verify"`
	HasCACert           bool           `json:"has_ca_cert"`
	PollIntervalSeconds int            `json:"poll_interval_seconds"`
	Settings            map[string]any `json:"settings"`
	SecretFields        []string       `json:"secret_fields"`
	State               State          `json:"state"`
	CreatedAt           int64          `json:"created_at"`
	UpdatedAt           int64          `json:"updated_at"`
	caCert              string
}

// Input creates or replaces an integration. On update, an empty secret
// keeps the stored value; ClearSecrets removes stored values.
type Input struct {
	Kind                Kind              `json:"kind"`
	Name                string            `json:"name"`
	URL                 string            `json:"url"`
	Enabled             *bool             `json:"enabled"`
	TLSSkipVerify       bool              `json:"tls_skip_verify"`
	CACertPEM           *string           `json:"ca_cert_pem"` // nil = unchanged on update
	PollIntervalSeconds int               `json:"poll_interval_seconds"`
	Settings            map[string]any    `json:"settings"`
	Secrets             map[string]string `json:"secrets"`
	ClearSecrets        []string          `json:"clear_secrets"`
}

// Store persists integrations.
type Store struct {
	db  *database.DB
	box *security.SecretBox
	// UserAgent is sent to services.
	UserAgent string
	// HTTPClient builds the outbound client; replaceable in tests.
	HTTPClient func(tlsSkip bool, caPEM string) (*http.Client, error)
}

// NewStore creates a store.
func NewStore(db *database.DB, box *security.SecretBox) *Store {
	return &Store{db: db, box: box, UserAgent: "Waywatch", HTTPClient: HTTPClient}
}

// HTTPClient builds the policy-enforcing client for an integration.
// Integrations are configured by administrators (integrations.manage), so
// LAN and loopback destinations are allowed, as for media servers;
// link-local and cloud metadata addresses are always refused. TLS
// verification stays on unless the administrator disables it for this
// integration.
func HTTPClient(tlsSkip bool, caPEM string) (*http.Client, error) {
	return security.NewHTTPClient(security.ClientOptions{
		Policy:         security.DestPolicy{AllowPrivate: true, AllowLoopback: true},
		Timeout:        20 * time.Second,
		SkipTLSVerify:  tlsSkip,
		ExtraRootCAPEM: caPEM,
		MaxRedirects:   3,
	})
}

const cols = `id,kind,name,url,enabled,config,secret_enc,tls_skip_verify,ca_cert_pem,poll_interval_seconds,status,status_message,version,result,last_checked_at,last_success_at,last_duration_ms,status_changed_at,created_at,updated_at`

// storedResult is the JSON kept in the result column.
type storedResult struct {
	Up      bool                `json:"up"`
	Product string              `json:"product,omitempty"`
	Stats   map[StatKey]float64 `json:"stats"`
	Issues  []Issue             `json:"issues"`
	Extra   map[string]string   `json:"extra,omitempty"`
}

func (st *Store) scan(row interface{ Scan(...any) error }) (*Integration, []byte, error) {
	var (
		it                                 Integration
		cfg, result                        string
		secret                             []byte
		checked, success, dur, changedAt   sql.NullInt64
		status, statusMessage, versionText string
	)
	if err := row.Scan(&it.ID, &it.Kind, &it.Name, &it.URL, &it.Enabled, &cfg, &secret, &it.TLSSkipVerify, &it.caCert,
		&it.PollIntervalSeconds, &status, &statusMessage, &versionText, &result, &checked, &success, &dur, &changedAt,
		&it.CreatedAt, &it.UpdatedAt); err != nil {
		return nil, nil, err
	}
	it.HasCACert = it.caCert != ""
	it.Settings = map[string]any{}
	_ = json.Unmarshal([]byte(cfg), &it.Settings)
	it.State = emptyState()
	it.State.Status = Health(status)
	it.State.Message = statusMessage
	it.State.Version = versionText
	var sr storedResult
	if json.Unmarshal([]byte(result), &sr) == nil {
		it.State.Up = sr.Up
		it.State.Product = sr.Product
		if sr.Stats != nil {
			it.State.Stats = sr.Stats
		}
		if sr.Issues != nil {
			it.State.Issues = sr.Issues
		}
		it.State.Extra = sr.Extra
	}
	it.State.CheckedAt = nullable(checked)
	it.State.SuccessAt = nullable(success)
	it.State.DurationMS = nullable(dur)
	it.State.ChangedAt = nullable(changedAt)
	it.SecretFields = []string{}
	if len(secret) > 0 {
		sec, err := st.open(secret)
		if err == nil {
			for k, v := range sec {
				if v != "" {
					it.SecretFields = append(it.SecretFields, k)
				}
			}
			slices.Sort(it.SecretFields)
		}
	}
	return &it, secret, nil
}

func nullable(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	x := v.Int64
	return &x
}

// List returns every integration.
func (st *Store) List(ctx context.Context) ([]*Integration, error) {
	rows, err := st.db.R.QueryContext(ctx, `SELECT `+cols+` FROM integrations ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Integration{}
	for rows.Next() {
		it, _, err := st.scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// Get returns one integration.
func (st *Store) Get(ctx context.Context, id int64) (*Integration, error) {
	it, _, err := st.get(ctx, id)
	return it, err
}

func (st *Store) get(ctx context.Context, id int64) (*Integration, map[string]string, error) {
	it, enc, err := st.scan(st.db.R.QueryRowContext(ctx, `SELECT `+cols+` FROM integrations WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	sec := map[string]string{}
	if len(enc) > 0 {
		if sec, err = st.open(enc); err != nil {
			return nil, nil, fmt.Errorf("integration %d secrets: %w", id, err)
		}
	}
	return it, sec, nil
}

// normalized is a validated input.
type normalized struct {
	def      *Definition
	name     string
	url      string
	settings map[string]any
	secrets  map[string]string
	interval int
}

// normalize validates in against its definition. stored holds the
// current secrets on update (nil on create).
func normalize(in Input, stored map[string]string) (*normalized, error) {
	def, ok := Lookup(in.Kind)
	if !ok {
		return nil, invalid("unknown integration type %q", in.Kind)
	}
	n := &normalized{def: def, name: strings.TrimSpace(in.Name)}
	if n.name == "" || len(n.name) > 100 {
		return nil, invalid("name must be 1 to 100 characters")
	}
	if def.FixedURL != "" {
		in.URL = def.FixedURL
	}
	u, err := security.ValidateServerURL(strings.TrimSpace(in.URL))
	if err != nil {
		return nil, invalid("%s", err.Error())
	}
	n.url = u
	n.interval = in.PollIntervalSeconds
	if n.interval == 0 {
		n.interval = DefaultInterval
	}
	if n.interval < MinIntervalSeconds || n.interval > MaxIntervalSeconds {
		return nil, invalid("the check interval must be between %d and %d seconds", MinIntervalSeconds, MaxIntervalSeconds)
	}
	if in.CACertPEM != nil && len(*in.CACertPEM) > maxCACertLen {
		return nil, invalid("the CA certificate is too large")
	}

	n.settings = map[string]any{}
	n.secrets = map[string]string{}
	fields := map[string]Field{}
	for _, f := range def.Fields {
		fields[f.Key] = f
	}
	for k := range in.Settings {
		if f, ok := fields[k]; !ok || f.Secret {
			return nil, invalid("unknown setting %q for %s", k, def.Name)
		}
	}
	for k := range in.Secrets {
		if f, ok := fields[k]; !ok || !f.Secret {
			return nil, invalid("unknown secret setting %q for %s", k, def.Name)
		}
	}
	for _, k := range in.ClearSecrets {
		if f, ok := fields[k]; !ok || !f.Secret {
			return nil, invalid("unknown secret setting %q for %s", k, def.Name)
		}
	}
	for _, f := range def.Fields {
		if f.Secret {
			v := strings.TrimSpace(in.Secrets[f.Key])
			if len(v) > maxSecretLen {
				return nil, invalid("%s is too long", f.Label)
			}
			switch {
			case v != "":
				n.secrets[f.Key] = v
			case stored != nil && stored[f.Key] != "" && !slices.Contains(in.ClearSecrets, f.Key):
				n.secrets[f.Key] = stored[f.Key]
			}
			if f.Required && n.secrets[f.Key] == "" {
				return nil, invalid("%s is required", f.Label)
			}
			continue
		}
		v, present := in.Settings[f.Key]
		if !present || v == nil {
			if f.Required {
				return nil, invalid("%s is required", f.Label)
			}
			continue
		}
		switch f.Type {
		case "bool":
			b, ok := v.(bool)
			if !ok {
				return nil, invalid("%s must be true or false", f.Label)
			}
			n.settings[f.Key] = b
		case "int":
			x, ok := v.(float64)
			if !ok || x != math.Trunc(x) || x < 0 || x > 1e9 {
				return nil, invalid("%s must be a whole number", f.Label)
			}
			n.settings[f.Key] = int64(x)
		default:
			s, ok := v.(string)
			if !ok {
				return nil, invalid("%s must be text", f.Label)
			}
			s = strings.TrimSpace(s)
			if len(s) > maxSettingLen {
				return nil, invalid("%s is too long", f.Label)
			}
			if s == "" {
				if f.Required {
					return nil, invalid("%s is required", f.Label)
				}
				continue
			}
			n.settings[f.Key] = s
		}
	}
	if def.Validate != nil {
		if err := def.Validate(n.settings, n.secrets); err != nil {
			return nil, invalid("%s", err.Error())
		}
	}
	return n, nil
}

// Create inserts an integration.
func (st *Store) Create(ctx context.Context, in Input) (int64, error) {
	n, err := normalize(in, nil)
	if err != nil {
		return 0, err
	}
	var count int
	if err := st.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM integrations`).Scan(&count); err != nil {
		return 0, err
	}
	if count >= MaxIntegrations {
		return 0, invalid("at most %d integrations can be configured", MaxIntegrations)
	}
	cfg, _ := json.Marshal(n.settings)
	enc, err := st.seal(n.secrets)
	if err != nil {
		return 0, err
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	ca := ""
	if in.CACertPEM != nil {
		ca = *in.CACertPEM
	}
	now := database.NowMS()
	res, err := st.db.W.ExecContext(ctx, `INSERT INTO integrations(kind,name,url,enabled,config,secret_enc,tls_skip_verify,ca_cert_pem,poll_interval_seconds,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`, n.def.Kind, n.name, n.url, enabled, string(cfg), enc, in.TLSSkipVerify, ca, n.interval, now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Update replaces an integration's configuration. The kind cannot change.
func (st *Store) Update(ctx context.Context, id int64, in Input) error {
	cur, stored, err := st.get(ctx, id)
	if err != nil {
		return err
	}
	if in.Kind == "" {
		in.Kind = cur.Kind
	}
	if in.Kind != cur.Kind {
		return invalid("the type of an existing integration cannot be changed")
	}
	n, err := normalize(in, stored)
	if err != nil {
		return err
	}
	cfg, _ := json.Marshal(n.settings)
	enc, err := st.seal(n.secrets)
	if err != nil {
		return err
	}
	enabled := cur.Enabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	ca := cur.caCert
	if in.CACertPEM != nil {
		ca = *in.CACertPEM
	}
	_, err = st.db.W.ExecContext(ctx, `UPDATE integrations SET name=?, url=?, enabled=?, config=?, secret_enc=?, tls_skip_verify=?, ca_cert_pem=?,
		poll_interval_seconds=?, updated_at=? WHERE id=?`, n.name, n.url, enabled, string(cfg), enc, in.TLSSkipVerify, ca, n.interval, database.NowMS(), id)
	return err
}

// SetEnabled turns an integration on or off.
func (st *Store) SetEnabled(ctx context.Context, id int64, enabled bool) error {
	res, err := st.db.W.ExecContext(ctx, `UPDATE integrations SET enabled=?, updated_at=? WHERE id=?`, enabled, database.NowMS(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Delete removes an integration.
func (st *Store) Delete(ctx context.Context, id int64) error {
	res, err := st.db.W.ExecContext(ctx, `DELETE FROM integrations WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// saveState stores the latest check result. The row is overwritten, so
// storage does not grow with the number of checks.
func (st *Store) saveState(ctx context.Context, id int64, s State) error {
	b, _ := json.Marshal(storedResult{Up: s.Up, Product: s.Product, Stats: s.Stats, Issues: s.Issues, Extra: s.Extra})
	_, err := st.db.W.ExecContext(ctx, `UPDATE integrations SET status=?, status_message=?, version=?, result=?, last_checked_at=?,
		last_success_at=?, last_duration_ms=?, status_changed_at=? WHERE id=?`,
		string(s.Status), truncate(s.Message, maxStatusMessageLen), truncate(s.Version, 100), string(b),
		database.NullInt(s.CheckedAt), database.NullInt(s.SuccessAt), database.NullInt(s.DurationMS), database.NullInt(s.ChangedAt), id)
	return err
}

// checker builds a Checker for a stored integration.
func (st *Store) checker(ctx context.Context, id int64) (*Integration, Checker, error) {
	it, sec, err := st.get(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	def, ok := Lookup(it.Kind)
	if !ok {
		return nil, nil, fmt.Errorf("integration %d has unknown type %q", id, it.Kind)
	}
	c, err := st.build(def, it.URL, it.Settings, sec, it.TLSSkipVerify, it.caCert)
	return it, c, err
}

// testChecker builds a Checker from unsaved input. When id is non-zero,
// stored secrets fill in secret settings left empty.
func (st *Store) testChecker(ctx context.Context, id int64, in Input) (Checker, error) {
	var stored map[string]string
	ca := ""
	if id != 0 {
		cur, sec, err := st.get(ctx, id)
		if err != nil {
			return nil, err
		}
		if in.Kind == "" {
			in.Kind = cur.Kind
		}
		if in.Kind != cur.Kind {
			return nil, invalid("the type of an existing integration cannot be changed")
		}
		stored, ca = sec, cur.caCert
	}
	if in.CACertPEM != nil {
		ca = *in.CACertPEM
	}
	n, err := normalize(in, stored)
	if err != nil {
		return nil, err
	}
	return st.build(n.def, n.url, n.settings, n.secrets, in.TLSSkipVerify, ca)
}

func (st *Store) build(def *Definition, baseURL string, settings map[string]any, secrets map[string]string, tlsSkip bool, ca string) (Checker, error) {
	hc, err := st.HTTPClient(tlsSkip, ca)
	if err != nil {
		return nil, invalid("%s", err.Error())
	}
	strs := make(map[string]string, len(settings))
	for k, v := range settings {
		switch x := v.(type) {
		case string:
			strs[k] = x
		case bool:
			strs[k] = strconv.FormatBool(x)
		case float64:
			strs[k] = strconv.FormatInt(int64(x), 10)
		case int64:
			strs[k] = strconv.FormatInt(x, 10)
		}
	}
	return def.New(Config{BaseURL: baseURL, Settings: strs, Secrets: secrets, HTTP: hc, UserAgent: st.UserAgent})
}

func (st *Store) seal(sec map[string]string) ([]byte, error) {
	if len(sec) == 0 {
		return nil, nil
	}
	b, err := json.Marshal(sec)
	if err != nil {
		return nil, err
	}
	return st.box.Seal(b)
}

func (st *Store) open(enc []byte) (map[string]string, error) {
	pt, err := st.box.Open(enc)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	if err := json.Unmarshal(pt, &out); err != nil {
		return nil, err
	}
	return out, nil
}
