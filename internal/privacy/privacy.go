// Package privacy holds Waywatch's privacy controls: how client IP addresses
// are stored when they arrive (in full, truncated to their network, or not at
// all), how they are shown to accounts without the users.view_ip permission
// (hidden or truncated), selective deletion of playback history, and
// forgetting a media server user.
//
// Geolocation is off by default and, when an administrator opts in, fully
// offline (see internal/geo): it never uses an external service.
package privacy

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"sync"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

const settingKey = "privacy"

// IP storage modes, applied when an address arrives from a media server.
const (
	StoreFull      = "full"      // keep the address as reported
	StoreTruncated = "truncated" // keep only the /24 (IPv4) or /48 (IPv6) network
	StoreNone      = "none"      // do not keep addresses
)

// IP masking modes, applied in API responses for callers without users.view_ip.
const (
	MaskHidden  = "hidden"  // remove the address
	MaskNetwork = "network" // show only the /24 or /48 network
)

// Settings are the privacy settings.
type Settings struct {
	// IPStorage decides what is kept of client addresses on plays and in
	// the live view: full, truncated or none.
	IPStorage string `json:"ip_storage"`
	// IPMasking decides what accounts without users.view_ip see: hidden or network.
	IPMasking string `json:"ip_masking"`
}

// Defaults keeps addresses as reported and hides them from accounts without
// users.view_ip, which is how Waywatch has always behaved.
func Defaults() Settings { return Settings{IPStorage: StoreFull, IPMasking: MaskHidden} }

// Validate checks the values.
func (s Settings) Validate() error {
	switch s.IPStorage {
	case StoreFull, StoreTruncated, StoreNone:
	default:
		return errors.New("ip_storage must be full, truncated or none")
	}
	switch s.IPMasking {
	case MaskHidden, MaskNetwork:
	default:
		return errors.New("ip_masking must be hidden or network")
	}
	return nil
}

// Service reads and applies the privacy settings.
type Service struct {
	db *database.DB

	mu     sync.RWMutex
	cur    Settings
	loaded bool
}

// New creates the service. Settings are read from the database on first use.
func New(db *database.DB) *Service { return &Service{db: db} }

// Settings returns the current settings. If they cannot be read, the
// defaults are returned (and the read is retried next time).
func (s *Service) Settings(ctx context.Context) Settings {
	s.mu.RLock()
	if s.loaded {
		cur := s.cur
		s.mu.RUnlock()
		return cur
	}
	s.mu.RUnlock()
	st, err := s.load(ctx)
	if err != nil {
		return Defaults()
	}
	s.mu.Lock()
	s.cur, s.loaded = st, true
	s.mu.Unlock()
	return st
}

func (s *Service) load(ctx context.Context) (Settings, error) {
	st := Defaults()
	var raw string
	err := s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, settingKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return Defaults(), nil
	}
	// Fall back per field, so a value from a newer version does not reset the other.
	d := Defaults()
	if (Settings{IPStorage: st.IPStorage, IPMasking: d.IPMasking}).Validate() != nil {
		st.IPStorage = d.IPStorage
	}
	if (Settings{IPStorage: d.IPStorage, IPMasking: st.IPMasking}).Validate() != nil {
		st.IPMasking = d.IPMasking
	}
	return st, nil
}

// Update validates and stores new settings. They apply immediately.
func (s *Service) Update(ctx context.Context, st Settings) error {
	if err := st.Validate(); err != nil {
		return err
	}
	b, _ := json.Marshal(st)
	if _, err := s.db.W.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, settingKey, string(b), database.NowMS()); err != nil {
		return err
	}
	s.mu.Lock()
	s.cur, s.loaded = st, true
	s.mu.Unlock()
	return nil
}

// IngestAddress applies the storage setting to an address arriving from a
// media server. It is safe for concurrent use and idempotent.
func (s *Service) IngestAddress(addr string) string {
	if addr == "" {
		return ""
	}
	switch s.Settings(context.Background()).IPStorage {
	case StoreNone:
		return ""
	case StoreTruncated:
		return Network(addr)
	default:
		return addr
	}
}

// Viewer returns the function that turns a stored address into what a caller
// may see: unchanged when canView, otherwise hidden or reduced to its network.
func (s *Service) Viewer(ctx context.Context, canView bool) func(string) string {
	if canView {
		return func(a string) string { return a }
	}
	if s.Settings(ctx).IPMasking == MaskNetwork {
		return Network
	}
	return func(string) string { return "" }
}

// Network reduces an address to its /24 (IPv4) or /48 (IPv6) network in CIDR
// form, e.g. "203.0.113.0/24". Ports and zones are dropped. Input that is not
// an address (or a network already) returns "", so nothing more precise than
// the network can leak.
func Network(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return ""
	}
	if p, err := netip.ParsePrefix(addr); err == nil {
		return truncate(p.Addr(), p.Bits())
	}
	ip, err := netip.ParseAddr(addr)
	if err != nil {
		ap, perr := netip.ParseAddrPort(addr)
		if perr != nil {
			return ""
		}
		ip = ap.Addr()
	}
	return truncate(ip, -1)
}

// truncate masks ip to /24 or /48, or to bits if that is already shorter.
func truncate(ip netip.Addr, bits int) string {
	ip = ip.Unmap().WithZone("")
	want := 48
	if ip.Is4() {
		want = 24
	}
	if bits >= 0 && bits < want {
		want = bits
	}
	p, err := ip.Prefix(want)
	if err != nil {
		return ""
	}
	return p.String()
}
