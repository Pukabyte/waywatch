package notify

// Browser push channel: delivers notifications to the browsers of Waywatch
// accounts through the browser vendor's push service (Web Push, RFC 8030).
// Payloads are encrypted end to end (RFC 8291, webpush.go); requests are
// signed with the instance's VAPID key (RFC 8292).
//
// Who receives a push follows the in-app inbox exactly: accounts that are
// enabled, hold notifications.view and may see the notification's server
// (notifications not tied to a server reach every such account).

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

// KindBrowserPush is the browser push channel kind.
const KindBrowserPush Kind = "browser_push"

// Browser push limits and defaults.
const (
	// MaxPushDevices is the number of browsers one account may subscribe.
	MaxPushDevices = 10
	// PushInboxLink is the page a push notification opens: the inbox,
	// where the same notification is listed.
	PushInboxLink = "/notifications?tab=inbox"

	pushDefaultTTL   = 24 * 3600
	pushMaxTTL       = 4 * 7 * 24 * 3600 // 4 weeks, the longest common push service limit
	pushMaxPayload   = 3000              // JSON octets; below the 3993-octet limit of RFC 8291 §4
	pushPadBlock     = 256               // plaintext is padded to a multiple of this
	pushConcurrency  = 4
	pushMaxEndpoint  = 2048
	pushMaxLabel     = 80
	vapidSettingsKey = "notify.push.vapid"
)

// Browser push errors returned to the API.
var (
	ErrPushDeviceNotFound = errors.New("browser device not found")
	ErrPushUnavailable    = errors.New("browser notifications are not set up: an administrator needs to add a Browser push channel first")
	ErrPushDeviceLimit    = fmt.Errorf("at most %d browsers per account can receive notifications; remove one first", MaxPushDevices)
	ErrPushPaused         = errors.New("every Browser push channel is turned off, so nothing is sent at the moment")
)

var pushUrgencies = []string{"", "very-low", "low", "normal", "high"}

func init() { register(browserPushSpec) }

var browserPushSpec = &kindSpec{
	info: KindInfo{Kind: KindBrowserPush, Name: "Browser push", Available: true,
		Docs: "Shows notifications on the devices of people who turn on browser notifications under Notifications > Inbox. " +
			"Each notification goes to the subscribed browsers of every account with notifications.view that may see the server, " +
			"through the push service of that browser's vendor (for example Google, Mozilla or Apple). Messages are encrypted end to end: " +
			"the push service sees only their size and timing. Browsers allow this only when Waywatch is opened over HTTPS.",
		Fields: []FieldSpec{
			{Key: "subject", Type: "string", Required: true, Description: "Contact for the push services, sent with every message (RFC 8292): mailto:you@example.com or an https:// URL. They use it only to reach you about problems."},
			{Key: "ttl_seconds", Type: "int", Default: pushDefaultTTL, Description: "How long a push service keeps a message for a browser that is offline, in seconds (0 to 2419200; 0 reaches only browsers that are online right now)"},
			{Key: "urgency", Type: "enum", Options: []any{"", "very-low", "low", "normal", "high"}, Description: "Delivery urgency for battery-saving devices. Empty: high for warning and critical notifications, normal otherwise"},
		}},
	build: func(cfg json.RawMessage, sec map[string]string) (driver, error) {
		d := &pushDriver{}
		return d, strictDecode(cfg, &d.cfg)
	},
}

type pushDriver struct {
	noEscape
	cfg struct {
		Subject    string `json:"subject"`
		TTLSeconds *int   `json:"ttl_seconds,omitempty"`
		Urgency    string `json:"urgency,omitempty"`
	}
}

func (d *pushDriver) validate() error {
	d.cfg.Subject = strings.TrimSpace(d.cfg.Subject)
	if err := validateVAPIDSubject(d.cfg.Subject); err != nil {
		return err
	}
	if t := d.cfg.TTLSeconds; t != nil && (*t < 0 || *t > pushMaxTTL) {
		return fmt.Errorf("ttl_seconds: 0 to %d", pushMaxTTL)
	}
	if !slices.Contains(pushUrgencies, d.cfg.Urgency) {
		return errors.New("urgency: very-low, low, normal, high or empty")
	}
	return nil
}

func (d *pushDriver) ttl() int {
	if d.cfg.TTLSeconds == nil {
		return pushDefaultTTL
	}
	return *d.cfg.TTLSeconds
}

func (d *pushDriver) urgency(severity string) string {
	if d.cfg.Urgency != "" {
		return d.cfg.Urgency
	}
	if severity == SevWarning || severity == SevCritical {
		return "high"
	}
	return "normal"
}

// pushMessage is the decrypted payload the service worker receives. It
// carries only what the in-app inbox shows.
type pushMessage struct {
	Title    string `json:"title"`
	Body     string `json:"body,omitempty"`
	URL      string `json:"url"`
	Severity string `json:"severity"`
	Trigger  string `json:"trigger"`
	TS       int64  `json:"ts"`
	Test     bool   `json:"test,omitempty"`
}

func newPushMessage(r *Rendered) pushMessage {
	ev := r.event
	return pushMessage{Title: truncateRunes(r.Title, 200), Body: truncateRunes(r.Body, 1000), URL: PushInboxLink,
		Severity: r.Severity, Trigger: string(ev.Trigger), TS: ev.At.UnixMilli(), Test: ev.Test || ev.Sample}
}

// encode returns the JSON payload, shortening the body until it fits.
func (m pushMessage) encode() ([]byte, error) {
	for {
		var b strings.Builder
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(m); err != nil {
			return nil, err
		}
		out := strings.TrimSuffix(b.String(), "\n")
		if len(out) <= pushMaxPayload {
			return []byte(out), nil
		}
		switch n := len([]rune(m.Body)); {
		case n > 0:
			m.Body = truncateRunes(m.Body, n/2)
		default:
			m.Title = truncateRunes(m.Title, len([]rune(m.Title))/2)
		}
	}
}

func (d *pushDriver) payload(r *Rendered) any { return newPushMessage(r) }

// send is never called: the service delivers browser push itself because
// it needs the subscriptions and the signing key (see Service.sendPush).
func (d *pushDriver) send(context.Context, *http.Client, *Rendered) error {
	return permanentf("browser push: no sender configured")
}

// ---------------------------------------------------------------- sender state

// pushSender holds the signing key and the outbound client. Push services
// are public internet hosts, so the client refuses private, loopback and
// link-local addresses at dial time, refuses redirects and verifies TLS.
type pushSender struct {
	mu   sync.Mutex
	keys *vapidKeys
	hc   *http.Client
}

func newPushSender(timeout time.Duration) *pushSender {
	hc, _ := security.NewHTTPClient(security.ClientOptions{Policy: security.DestPolicy{}, Timeout: timeout, MaxRedirects: 0})
	return &pushSender{hc: hc}
}

// send routes a delivery to the browser push sender or to the driver.
func (s *Service) send(ctx context.Context, drv driver, r *Rendered) error {
	if pd, ok := drv.(*pushDriver); ok {
		return s.sendPush(ctx, pd, r)
	}
	return drv.send(ctx, s.hc, r)
}

type vapidRecord struct {
	PublicKey  string `json:"public_key"`
	PrivateEnc string `json:"private_key_enc"` // base64 of the secret box ciphertext of the raw scalar
	CreatedAt  int64  `json:"created_at"`
}

// pushKeys returns the VAPID key pair, generating and storing it on first
// use when create is set. It returns nil, nil when none exists yet.
func (s *Service) pushKeys(ctx context.Context, create bool) (*vapidKeys, error) {
	s.push.mu.Lock()
	defer s.push.mu.Unlock()
	if s.push.keys != nil {
		return s.push.keys, nil
	}
	db := s.Store.db
	load := func() (*vapidKeys, error) {
		var raw string
		err := db.W.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, vapidSettingsKey).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		var rec vapidRecord
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			return nil, fmt.Errorf("stored push key is corrupt: %w", err)
		}
		enc, err := base64.StdEncoding.DecodeString(rec.PrivateEnc)
		if err != nil {
			return nil, fmt.Errorf("stored push key is corrupt: %w", err)
		}
		d, err := s.Store.box.Open(enc)
		if err != nil {
			return nil, fmt.Errorf("cannot decrypt the stored push key (was the secret key changed?): %w", err)
		}
		k, err := vapidFromRaw(d)
		if err != nil {
			return nil, fmt.Errorf("stored push key is invalid: %w", err)
		}
		if k.publicKey() != rec.PublicKey {
			return nil, errors.New("stored push key does not match its public key")
		}
		return k, nil
	}
	k, err := load()
	if err != nil || k != nil || !create {
		s.push.keys = k
		return k, err
	}
	k, err = newVAPIDKeys()
	if err != nil {
		return nil, err
	}
	d, err := k.priv.Bytes()
	if err != nil {
		return nil, err
	}
	enc, err := s.Store.box.Seal(d)
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(vapidRecord{PublicKey: k.publicKey(), PrivateEnc: base64.StdEncoding.EncodeToString(enc), CreatedAt: database.NowMS()})
	// DO NOTHING keeps a key another process stored first; read it back.
	if _, err := db.W.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO NOTHING`,
		vapidSettingsKey, string(b), database.NowMS()); err != nil {
		return nil, err
	}
	k, err = load()
	if err == nil && k == nil {
		err = errors.New("push key was not stored")
	}
	s.push.keys = k
	return k, err
}

// ---------------------------------------------------------------- subscriptions

// PushDevice is one browser subscribed for an account. The endpoint and keys
// are never returned; EndpointHash lets a browser recognise its own entry.
type PushDevice struct {
	ID            int64  `json:"id"`
	Label         string `json:"label"`
	PushService   string `json:"push_service"`
	EndpointHash  string `json:"endpoint_hash"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
	LastSuccessAt *int64 `json:"last_success_at"`
	LastErrorAt   *int64 `json:"last_error_at"`
	LastError     string `json:"last_error"`
}

// PushSubscriptionInput is the browser's PushSubscription.toJSON() plus a
// label for the device list.
type PushSubscriptionInput struct {
	Endpoint       string `json:"endpoint"`
	ExpirationTime *int64 `json:"expirationTime"`
	Keys           struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
	Label string `json:"label"`
}

type pushSecret struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
}

type pushTarget struct {
	id, accountID int64
	endpoint      *url.URL
	raw           string
	p256dh, auth  []byte
}

// PushEndpointHash identifies a subscription without storing the endpoint
// in the clear.
func PushEndpointHash(endpoint string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(endpoint)))
	return hex.EncodeToString(sum[:])
}

// validatePushEndpoint checks a push endpoint: https, a public host name or
// address, no credentials or fragment. The dial-time address check of the
// push client remains authoritative.
func validatePushEndpoint(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > pushMaxEndpoint {
		return nil, invalid("the push endpoint must be 1 to %d characters", pushMaxEndpoint)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return nil, invalid("the push endpoint must be an https:// URL")
	}
	if u.User != nil || u.Fragment != "" {
		return nil, invalid("the push endpoint must not contain credentials or a fragment")
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return nil, invalid("the push endpoint must be on a public host")
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if err := (security.DestPolicy{}).Check(ip); err != nil {
			return nil, invalid("the push endpoint must be on a public host")
		}
	}
	return u, nil
}

func cleanLabel(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == 0 {
			return -1
		}
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = truncateRunes(strings.Join(strings.Fields(s), " "), pushMaxLabel)
	if s == "" {
		return "Browser"
	}
	return s
}

const pushCols = `id,label,push_host,endpoint_hash,created_at,updated_at,last_success_at,last_error_at,last_error`

func scanPushDevice(row interface{ Scan(...any) error }) (*PushDevice, error) {
	var d PushDevice
	var ok, bad sql.NullInt64
	if err := row.Scan(&d.ID, &d.Label, &d.PushService, &d.EndpointHash, &d.CreatedAt, &d.UpdatedAt, &ok, &bad, &d.LastError); err != nil {
		return nil, err
	}
	if ok.Valid {
		d.LastSuccessAt = &ok.Int64
	}
	if bad.Valid {
		d.LastErrorAt = &bad.Int64
	}
	return &d, nil
}

// ListPushDevices returns the account's subscribed browsers, newest first.
func (s *Store) ListPushDevices(ctx context.Context, accountID int64) ([]*PushDevice, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+pushCols+` FROM push_subscriptions WHERE account_id=? ORDER BY id DESC`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*PushDevice{}
	for rows.Next() {
		d, err := scanPushDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// savePushSubscription stores or refreshes a subscription for an account.
// A browser endpoint belongs to one account: subscribing it again from
// another account moves it.
func (s *Store) savePushSubscription(ctx context.Context, accountID int64, sec pushSecret, host, label string, now int64) (*PushDevice, error) {
	hash := PushEndpointHash(sec.Endpoint)
	b, err := json.Marshal(sec)
	if err != nil {
		return nil, err
	}
	enc, err := s.box.Seal(b)
	if err != nil {
		return nil, err
	}
	var id int64
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		var owner int64
		err := tx.QueryRowContext(ctx, `SELECT id, account_id FROM push_subscriptions WHERE endpoint_hash=?`, hash).Scan(&id, &owner)
		switch {
		case err == nil && owner == accountID:
			_, err = tx.ExecContext(ctx, `UPDATE push_subscriptions SET secret_enc=?, push_host=?, label=?, updated_at=? WHERE id=?`, enc, host, label, now, id)
			return err
		case err == nil:
			if _, err := tx.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE id=?`, id); err != nil {
				return err
			}
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM push_subscriptions WHERE account_id=?`, accountID).Scan(&n); err != nil {
			return err
		}
		if n >= MaxPushDevices {
			return ErrPushDeviceLimit
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO push_subscriptions(account_id,endpoint_hash,push_host,secret_enc,label,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?)`, accountID, hash, host, enc, label, now, now)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return nil, err
	}
	return scanPushDevice(s.db.W.QueryRowContext(ctx, `SELECT `+pushCols+` FROM push_subscriptions WHERE id=?`, id))
}

// DeletePushDevice removes one of the account's browsers.
func (s *Store) DeletePushDevice(ctx context.Context, accountID, id int64) (*PushDevice, error) {
	d, err := scanPushDevice(s.db.W.QueryRowContext(ctx, `SELECT `+pushCols+` FROM push_subscriptions WHERE id=? AND account_id=?`, id, accountID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrPushDeviceNotFound
	}
	if err != nil {
		return nil, err
	}
	_, err = s.db.W.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE id=? AND account_id=?`, id, accountID)
	return d, err
}

// DeletePushEndpoint removes the account's subscription for one endpoint. It
// reports whether one existed.
func (s *Store) DeletePushEndpoint(ctx context.Context, accountID int64, endpoint string) (*PushDevice, error) {
	d, err := scanPushDevice(s.db.W.QueryRowContext(ctx, `SELECT `+pushCols+` FROM push_subscriptions WHERE endpoint_hash=? AND account_id=?`,
		PushEndpointHash(endpoint), accountID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_, err = s.db.W.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE id=?`, d.ID)
	return d, err
}

func (s *Store) openPushTarget(id, accountID int64, enc []byte) (*pushTarget, error) {
	pt, err := s.box.Open(enc)
	if err != nil {
		return nil, err
	}
	var sec pushSecret
	if err := json.Unmarshal(pt, &sec); err != nil {
		return nil, err
	}
	u, err := url.Parse(sec.Endpoint)
	if err != nil {
		return nil, err
	}
	p, err1 := decodeB64URL(sec.P256dh)
	a, err2 := decodeB64URL(sec.Auth)
	if err := errors.Join(err1, err2); err != nil {
		return nil, err
	}
	return &pushTarget{id: id, accountID: accountID, endpoint: u, raw: sec.Endpoint, p256dh: p, auth: a}, nil
}

// pushTargets returns the subscriptions that may receive a notification
// about serverID (0 = not tied to a server): those of enabled accounts that
// hold notifications.view and may see the server, as for the in-app inbox.
// A notification not tied to a server reaches server-scoped accounts only
// when it is a test message (inboxNullCond).
func (s *Store) pushTargets(ctx context.Context, serverID int64, test bool) ([]*pushTarget, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT p.id, p.account_id, p.secret_enc, r.permissions, a.server_scope
		FROM push_subscriptions p JOIN accounts a ON a.id=p.account_id JOIN roles r ON r.id=a.role_id
		WHERE a.disabled=0 ORDER BY p.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*pushTarget
	for rows.Next() {
		var (
			id, account int64
			enc         []byte
			perms       string
			scope       sql.NullString
		)
		if err := rows.Scan(&id, &account, &enc, &perms, &scope); err != nil {
			return nil, err
		}
		p := &auth.Principal{AccountID: account}
		if json.Unmarshal([]byte(perms), &p.Permissions) != nil {
			continue
		}
		if scope.Valid {
			p.ServerScope = []int64{}
			if json.Unmarshal([]byte(scope.String), &p.ServerScope) != nil {
				continue // a corrupt scope must not widen access
			}
		}
		if !p.Can(auth.PermNotificationsView) || (serverID > 0 && !p.CanServer(serverID)) {
			continue
		}
		if serverID == 0 && p.ServerScope != nil && !test {
			continue
		}
		t, err := s.openPushTarget(id, account, enc)
		if err != nil {
			continue // undecryptable rows are skipped; the account can subscribe again
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) pushTargetByID(ctx context.Context, accountID, id int64) (*pushTarget, error) {
	var enc []byte
	err := s.db.R.QueryRowContext(ctx, `SELECT secret_enc FROM push_subscriptions WHERE id=? AND account_id=?`, id, accountID).Scan(&enc)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrPushDeviceNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.openPushTarget(id, accountID, enc)
}

// recordPush stores the outcome of one push. Expired subscriptions are
// removed.
func (s *Store) recordPush(ctx context.Context, id int64, o pushOutcome, now int64) error {
	var err error
	switch {
	case o.gone:
		_, err = s.db.W.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE id=?`, id)
	case o.err == nil:
		_, err = s.db.W.ExecContext(ctx, `UPDATE push_subscriptions SET last_success_at=?, last_error='' WHERE id=?`, now, id)
	default:
		_, err = s.db.W.ExecContext(ctx, `UPDATE push_subscriptions SET last_error_at=?, last_error=? WHERE id=?`, now, truncateRunes(o.err.Error(), 300), id)
	}
	return err
}

// ---------------------------------------------------------------- delivery

type pushOutcome struct {
	gone bool  // the push service reported the subscription expired (404/410)
	err  error // nil on success
}

// pushOne encrypts and posts one message. Errors never contain the
// endpoint, which is a capability URL.
func (s *Service) pushOne(ctx context.Context, keys *vapidKeys, d *pushDriver, t *pushTarget, payload []byte, severity string) pushOutcome {
	host := t.endpoint.Hostname()
	if t.endpoint.Scheme != "https" {
		return pushOutcome{err: permanentf("%s: the push endpoint is not https", host)}
	}
	padTo := (len(payload)/pushPadBlock + 1) * pushPadBlock
	body, err := encryptPushRandom(payload, t.p256dh, t.auth, padTo)
	if err != nil {
		return pushOutcome{err: permanentf("%s: encrypt: %v", host, err)}
	}
	authz, err := keys.authorization(t.endpoint, d.cfg.Subject, s.now())
	if err != nil {
		return pushOutcome{err: permanentf("%s: sign: %v", host, err)}
	}
	headers := map[string]string{
		"Authorization":    authz,
		"Content-Encoding": "aes128gcm",
		"TTL":              strconv.Itoa(d.ttl()),
		"Urgency":          d.urgency(severity),
	}
	resp, err := postRaw(ctx, s.push.hc, host, t.raw, headers, "application/octet-stream", body)
	if err != nil {
		return pushOutcome{err: redactPush(err, t.raw)}
	}
	switch {
	case resp.status/100 == 2:
		return pushOutcome{}
	case resp.status == http.StatusNotFound || resp.status == http.StatusGone:
		return pushOutcome{gone: true, err: permanentf("%s: HTTP %d: the subscription has expired", host, resp.status)}
	}
	detail := ""
	switch resp.status {
	case http.StatusUnauthorized, http.StatusForbidden:
		detail = "the push service rejected the VAPID signature; turn browser notifications off and on again on that device"
	case http.StatusRequestEntityTooLarge:
		detail = "the message is too large"
	}
	if detail != "" {
		if e := excerpt(resp.body); e != "" {
			detail += " (" + e + ")"
		}
	}
	return pushOutcome{err: redactPush(httpFailure(host, resp, detail, 0), t.raw)}
}

func redactPush(err error, endpoint string) error {
	var de *deliveryError
	if errors.As(err, &de) {
		return &deliveryError{msg: redact(de.msg, map[string]string{"endpoint": endpoint}), retryable: de.retryable, retryAfter: de.retryAfter}
	}
	return permanentf("%s", redact(stripURL(err).Error(), map[string]string{"endpoint": endpoint}))
}

// sendPush delivers r to every browser that may receive it. Per-browser
// results are recorded on the subscription and summarised in r.Notes. The
// delivery fails (and may be retried) only when no browser received it, so
// a retry never duplicates a notification on a browser that already has it.
func (s *Service) sendPush(ctx context.Context, d *pushDriver, r *Rendered) error {
	targets, err := s.Store.pushTargets(ctx, r.event.ServerID, r.event.Test || r.event.Sample)
	if err != nil {
		return retryablef(0, "browser push: load subscriptions: %v", err)
	}
	if len(targets) == 0 {
		r.Notes = append(r.Notes, "No browser is subscribed for an account that may see this notification.")
		return nil
	}
	keys, err := s.pushKeys(ctx, true)
	if err != nil {
		return permanentf("browser push: %v", err)
	}
	payload, err := newPushMessage(r).encode()
	if err != nil {
		return permanentf("browser push: encode: %v", err)
	}
	outcomes := make([]pushOutcome, len(targets))
	sem := make(chan struct{}, pushConcurrency)
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			outcomes[i] = s.pushOne(ctx, keys, d, t, payload, r.Severity)
		}()
	}
	wg.Wait()

	var sent, gone int
	var failed []error
	now := s.now().UnixMilli()
	for i, o := range outcomes {
		if err := s.Store.recordPush(dbctx(ctx), targets[i].id, o, now); err != nil {
			s.log.Warn("record browser push result", "err", err)
		}
		switch {
		case o.gone:
			gone++
		case o.err == nil:
			sent++
		default:
			failed = append(failed, o.err)
		}
	}
	if gone > 0 {
		r.Notes = append(r.Notes, fmt.Sprintf("Removed %d expired browser %s.", gone, plural(gone, "subscription", "subscriptions")))
	}
	switch {
	case sent > 0:
		note := fmt.Sprintf("Delivered to %d of %d %s.", sent, len(targets), plural(len(targets), "browser", "browsers"))
		if len(failed) > 0 {
			note += fmt.Sprintf(" %d failed: %v", len(failed), failed[0])
		}
		r.Notes = append(r.Notes, note)
		return nil
	case len(failed) == 0:
		r.Notes = append(r.Notes, "No browser is subscribed for an account that may see this notification.")
		return nil
	}
	// Nothing was delivered: retry if any failure is temporary.
	var retry *deliveryError
	for _, e := range failed {
		var de *deliveryError
		if errors.As(e, &de) && de.retryable && (retry == nil || de.retryAfter > retry.retryAfter) {
			retry = de
		}
	}
	msg := fmt.Sprintf("browser push: not delivered to any of %d %s: %v", len(targets), plural(len(targets), "browser", "browsers"), failed[0])
	if retry != nil {
		return &deliveryError{msg: msg, retryable: true, retryAfter: retry.retryAfter}
	}
	return permanentf("%s", msg)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// ---------------------------------------------------------------- account API

// PushStatus is what a browser needs to offer notifications to the
// signed-in account.
type PushStatus struct {
	// Available is true when an administrator created a Browser push
	// channel. Until then nobody can subscribe.
	Available       bool          `json:"available"`
	Reason          string        `json:"reason,omitempty"`
	EnabledChannels int           `json:"enabled_channels"`
	PublicKey       string        `json:"public_key,omitempty"`
	MaxDevices      int           `json:"max_devices"`
	Devices         []*PushDevice `json:"devices"`
}

// pushChannels returns the browser push channels, enabled ones first.
func (s *Service) pushChannels(ctx context.Context) ([]*Channel, error) {
	all, err := s.Store.ListChannels(ctx)
	if err != nil {
		return nil, err
	}
	var out []*Channel
	for _, ch := range all {
		if ch.Kind == KindBrowserPush {
			out = append(out, ch)
		}
	}
	slices.SortStableFunc(out, func(a, b *Channel) int {
		switch {
		case a.Enabled == b.Enabled:
			return 0
		case a.Enabled:
			return -1
		}
		return 1
	})
	return out, nil
}

// PushStatus returns the account's browser notification state. The VAPID
// key pair is generated on first use, once a channel exists.
func (s *Service) PushStatus(ctx context.Context, accountID int64) (*PushStatus, error) {
	devices, err := s.Store.ListPushDevices(ctx, accountID)
	if err != nil {
		return nil, err
	}
	st := &PushStatus{MaxDevices: MaxPushDevices, Devices: devices}
	chans, err := s.pushChannels(ctx)
	if err != nil {
		return nil, err
	}
	if len(chans) == 0 {
		st.Reason = "No Browser push channel has been set up. An administrator can add one under Notifications > Channels."
		return st, nil
	}
	for _, ch := range chans {
		if ch.Enabled {
			st.EnabledChannels++
		}
	}
	keys, err := s.pushKeys(ctx, true)
	if err != nil {
		return nil, err
	}
	st.Available, st.PublicKey = true, keys.publicKey()
	return st, nil
}

// SubscribePush registers (or refreshes) a browser for the account.
func (s *Service) SubscribePush(ctx context.Context, accountID int64, in PushSubscriptionInput) (*PushDevice, error) {
	chans, err := s.pushChannels(ctx)
	if err != nil {
		return nil, err
	}
	if len(chans) == 0 {
		return nil, ErrPushUnavailable
	}
	u, err := validatePushEndpoint(in.Endpoint)
	if err != nil {
		return nil, err
	}
	p256, err := decodeB64URL(in.Keys.P256dh)
	if err != nil || len(p256) != pushKeyLen {
		return nil, invalid("keys.p256dh must be the browser's 65-octet P-256 public key, base64url encoded")
	}
	if _, err := ecdhP256Check(p256); err != nil {
		return nil, invalid("keys.p256dh is not a valid P-256 public key")
	}
	authSecret, err := decodeB64URL(in.Keys.Auth)
	if err != nil || len(authSecret) != pushAuthSecretLen {
		return nil, invalid("keys.auth must be the browser's 16-octet authentication secret, base64url encoded")
	}
	endpoint := strings.TrimSpace(in.Endpoint)
	return s.Store.savePushSubscription(ctx, accountID, pushSecret{Endpoint: endpoint, P256dh: b64.EncodeToString(p256), Auth: b64.EncodeToString(authSecret)},
		strings.ToLower(u.Hostname()), cleanLabel(in.Label), s.now().UnixMilli())
}

// PushTestResult is the outcome of a test push to one browser.
type PushTestResult struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Removed bool   `json:"removed"` // the push service reported the subscription expired
}

// TestPushDevice sends a labelled test notification to one of the
// account's browsers, using the settings of a Browser push channel.
func (s *Service) TestPushDevice(ctx context.Context, accountID, id int64) (*PushTestResult, error) {
	chans, err := s.pushChannels(ctx)
	if err != nil {
		return nil, err
	}
	if len(chans) == 0 {
		return nil, ErrPushUnavailable
	}
	if !chans[0].Enabled { // enabled channels sort first
		return nil, ErrPushPaused
	}
	t, err := s.Store.pushTargetByID(ctx, accountID, id)
	if err != nil {
		return nil, err
	}
	drv, err := newDriver(KindBrowserPush, chans[0].Config, nil)
	if err != nil {
		return nil, err
	}
	pd := drv.(*pushDriver)
	if err := pd.validate(); err != nil {
		return nil, invalid("the Browser push channel's settings are invalid: %v", err)
	}
	keys, err := s.pushKeys(ctx, true)
	if err != nil {
		return nil, err
	}
	now := s.now()
	msg := pushMessage{Title: "[Test] Waywatch browser notifications", Body: "Notifications from Waywatch will appear on this device.",
		URL: PushInboxLink, Severity: SevInfo, Trigger: string(trigTest), TS: now.UnixMilli(), Test: true}
	payload, err := msg.encode()
	if err != nil {
		return nil, err
	}
	sctx, cancel := context.WithTimeout(ctx, s.opts.SendTimeout)
	defer cancel()
	o := s.pushOne(sctx, keys, pd, t, payload, SevInfo)
	if err := s.Store.recordPush(dbctx(ctx), t.id, o, now.UnixMilli()); err != nil {
		s.log.Warn("record browser push result", "err", err)
	}
	res := &PushTestResult{OK: o.err == nil, Removed: o.gone}
	if o.err != nil {
		res.Error = o.err.Error()
	}
	return res, nil
}
