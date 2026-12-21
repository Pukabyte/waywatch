// Package geo is Waywatch's opt-in, fully offline IP geolocation.
//
// It is off unless an administrator points Waywatch at a MaxMind-format
// database file (.mmdb, for example GeoLite2-City, GeoLite2-Country or DB-IP
// Lite) on the local disk. Addresses are looked up in that file only: the
// package makes no network requests of any kind, and nothing it computes is
// stored. Locations are resolved at read time from the remote addresses
// already stored on plays, so the privacy settings (internal/privacy) keep
// governing what exists to be located.
//
// Other packages that want a place name for an address call
// [Service.Describe].
package geo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	maxminddb "github.com/oschwald/maxminddb-golang/v2"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/privacy"
)

const settingKey = "geoip"

// LocalLabel is the place shown for private and loopback addresses.
const LocalLabel = "Local network"

// ErrInvalid marks a database file that cannot be used.
var ErrInvalid = errors.New("invalid geolocation database")

// Settings are the geolocation settings.
type Settings struct {
	// DatabasePath is the absolute path of a .mmdb file; empty turns
	// geolocation off.
	DatabasePath string `json:"database_path"`
}

// Status describes the loaded database.
type Status struct {
	// Enabled is true when a database is loaded and usable.
	Enabled bool `json:"enabled"`
	// Configured is true when a path is set, even if it failed to load.
	Configured bool `json:"configured"`
	// Error says why a configured database could not be loaded.
	Error string `json:"error,omitempty"`
	// DatabaseType is the type the file declares, e.g. GeoLite2-City.
	DatabaseType string `json:"database_type,omitempty"`
	// HasCities is true when the file carries city records (and coordinates).
	HasCities bool `json:"has_cities"`
	// BuildTime is when the database was built (Unix ms); 0 when unknown.
	BuildTime int64 `json:"build_time,omitempty"`
	// SizeBytes is the size of the file.
	SizeBytes int64 `json:"size_bytes,omitempty"`
	// IPVersion is 4 (IPv4 only) or 6.
	IPVersion uint `json:"ip_version,omitempty"`
}

// Location is where an address is, as far as the database knows.
type Location struct {
	// Local is true for private, loopback and link-local addresses.
	Local       bool    `json:"local,omitempty"`
	CountryCode string  `json:"country_code,omitempty"`
	Country     string  `json:"country,omitempty"`
	Region      string  `json:"region,omitempty"`
	City        string  `json:"city,omitempty"`
	Latitude    float64 `json:"latitude,omitempty"`
	Longitude   float64 `json:"longitude,omitempty"`
	HasCoords   bool    `json:"-"`
}

// Label is a short display name: "Local network", "Paris, France", "France"
// or "" when nothing is known.
func (l Location) Label() string {
	switch {
	case l.Local:
		return LocalLabel
	case l.City != "" && l.Country != "":
		return l.City + ", " + l.Country
	case l.City != "":
		return l.City
	default:
		return l.Country
	}
}

// CountryOnly drops everything finer than the country.
func (l Location) CountryOnly() Location {
	return Location{Local: l.Local, CountryCode: l.CountryCode, Country: l.Country}
}

// record is the part of a GeoIP2/GeoLite2/DB-IP record that is read.
type record struct {
	City struct {
		Names map[string]string `maxminddb:"names"`
	} `maxminddb:"city"`
	Country struct {
		ISOCode string            `maxminddb:"iso_code"`
		Names   map[string]string `maxminddb:"names"`
	} `maxminddb:"country"`
	Subdivisions []struct {
		Names map[string]string `maxminddb:"names"`
	} `maxminddb:"subdivisions"`
	Location struct {
		Latitude  float64 `maxminddb:"latitude"`
		Longitude float64 `maxminddb:"longitude"`
	} `maxminddb:"location"`
}

func name(m map[string]string) string {
	if v := m["en"]; v != "" {
		return v
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if m[k] != "" {
			return m[k]
		}
	}
	return ""
}

const cacheMax = 8192

// Service holds the geolocation settings and the open database.
type Service struct {
	db   *database.DB
	priv *privacy.Service

	mu     sync.RWMutex
	loaded bool
	cur    Settings
	reader *maxminddb.Reader
	status Status

	cmu   sync.Mutex
	cache map[netip.Addr]Location
}

// New creates the service. The database is opened on first use. priv may be
// nil in tests, which then see the default privacy settings.
func New(db *database.DB, priv *privacy.Service) *Service {
	return &Service{db: db, priv: priv, cache: map[netip.Addr]Location{}}
}

// Settings returns the stored settings.
func (s *Service) Settings(ctx context.Context) Settings {
	s.ensure(ctx)
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cur
}

// Status returns the state of the database.
func (s *Service) Status(ctx context.Context) Status {
	s.ensure(ctx)
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.status
}

// Enabled reports whether a database is loaded.
func (s *Service) Enabled(ctx context.Context) bool { return s.Status(ctx).Enabled }

func (s *Service) ensure(ctx context.Context) {
	s.mu.RLock()
	ok := s.loaded
	s.mu.RUnlock()
	if ok {
		return
	}
	var raw string
	err := s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, settingKey).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return // retried next time
	}
	var st Settings
	if err == nil {
		_ = json.Unmarshal([]byte(raw), &st)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loaded {
		return
	}
	s.apply(st)
	s.loaded = true
}

// apply opens the database of st and replaces the current one. The caller
// holds s.mu. A file that cannot be used leaves geolocation off, with the
// reason in the status.
func (s *Service) apply(st Settings) error {
	rd, status, err := open(st.DatabasePath)
	if s.reader != nil {
		_ = s.reader.Close()
		s.reader = nil
	}
	s.cur, s.reader, s.status = st, rd, status
	s.cmu.Lock()
	s.cache = map[netip.Addr]Location{}
	s.cmu.Unlock()
	return err
}

func open(path string) (*maxminddb.Reader, Status, error) {
	if path == "" {
		return nil, Status{}, nil
	}
	st := Status{Configured: true}
	fail := func(msg string) (*maxminddb.Reader, Status, error) {
		st.Error = msg
		return nil, st, fmt.Errorf("%w: %s", ErrInvalid, msg)
	}
	if !filepath.IsAbs(path) {
		return fail("the path must be absolute")
	}
	fi, err := os.Stat(path)
	if err != nil {
		return fail("the file cannot be read: " + errText(err))
	}
	if !fi.Mode().IsRegular() {
		return fail("the path is not a file")
	}
	rd, err := maxminddb.Open(path)
	if err != nil {
		return fail("not a MaxMind DB (.mmdb) file: " + err.Error())
	}
	md := rd.Metadata
	st.Enabled = true
	st.SizeBytes = fi.Size()
	st.DatabaseType = md.DatabaseType
	st.IPVersion = md.IPVersion
	if md.BuildEpoch > 0 {
		st.BuildTime = md.BuildTime().UnixMilli()
	}
	lt := strings.ToLower(md.DatabaseType)
	st.HasCities = strings.Contains(lt, "city")
	return rd, st, nil
}

func errText(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// Update validates and stores new settings and loads the database. A path
// that cannot be used is rejected and nothing changes.
func (s *Service) Update(ctx context.Context, st Settings) error {
	st.DatabasePath = strings.TrimSpace(st.DatabasePath)
	if st.DatabasePath != "" {
		// Validate on a throwaway reader so a bad path never unloads a good database.
		rd, _, err := open(st.DatabasePath)
		if err != nil {
			return err
		}
		_ = rd.Close()
	}
	b, _ := json.Marshal(st)
	if _, err := s.db.W.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, settingKey, string(b), database.NowMS()); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.apply(st)
	s.loaded = true
	return nil
}

// Close releases the database file.
func (s *Service) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reader == nil {
		return nil
	}
	err := s.reader.Close()
	s.reader = nil
	s.status.Enabled = false
	return err
}

// ParseAddr reads a stored address: a plain address, an address with a port,
// or the network a truncated address was reduced to ("203.0.113.0/24").
func ParseAddr(s string) (netip.Addr, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return netip.Addr{}, false
	}
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Addr().Unmap().WithZone(""), true
	}
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Unmap().WithZone(""), true
	}
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap().WithZone(""), true
	}
	return netip.Addr{}, false
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

func isLocal(a netip.Addr) bool {
	return a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsUnspecified() || cgnat.Contains(a)
}

// Lookup resolves one stored address. ok is false when geolocation is off,
// the address is not valid, or the database does not know it. It never
// touches the network.
func (s *Service) Lookup(addr string) (Location, bool) {
	s.ensure(context.Background())
	a, valid := ParseAddr(addr)
	if !valid {
		return Location{}, false
	}
	if isLocal(a) {
		s.mu.RLock()
		on := s.status.Enabled
		s.mu.RUnlock()
		return Location{Local: true}, on
	}
	s.cmu.Lock()
	if l, hit := s.cache[a]; hit {
		s.cmu.Unlock()
		return l, l != Location{}
	}
	s.cmu.Unlock()

	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.reader == nil {
		return Location{}, false
	}
	var loc Location
	res := s.reader.Lookup(a)
	if res.Err() == nil && res.Found() {
		var rec record
		if res.Decode(&rec) == nil {
			loc = Location{CountryCode: rec.Country.ISOCode, Country: name(rec.Country.Names), City: name(rec.City.Names)}
			if len(rec.Subdivisions) > 0 {
				loc.Region = name(rec.Subdivisions[0].Names)
			}
			if rec.Location.Latitude != 0 || rec.Location.Longitude != 0 {
				loc.Latitude, loc.Longitude, loc.HasCoords = rec.Location.Latitude, rec.Location.Longitude, true
			}
		}
	}
	s.cmu.Lock()
	if len(s.cache) >= cacheMax {
		s.cache = map[netip.Addr]Location{}
	}
	s.cache[a] = loc // also caches misses
	s.cmu.Unlock()
	return loc, loc != Location{}
}

// access applies the privacy settings for a caller: whether locations may be
// shown at all, and whether at city level. Without users.view_ip, masking
// "hidden" turns geolocation off for the caller and masking "network" keeps
// it to the country.
func (s *Service) access(ctx context.Context, canViewIP bool) (allowed, city bool) {
	if !s.Enabled(ctx) {
		return false, false
	}
	if canViewIP {
		return true, true
	}
	ps := privacy.Defaults()
	if s.priv != nil {
		ps = s.priv.Settings(ctx)
	}
	if ps.IPMasking == privacy.MaskNetwork {
		return true, false
	}
	return false, false
}

// Available reports whether geolocation may be shown to a caller, and whether
// at city level.
func (s *Service) Available(ctx context.Context, canViewIP bool) (allowed, city bool) {
	return s.access(ctx, canViewIP)
}

// Describe returns a place name for an address ("Paris, France", "France",
// "Local network"), or "" when geolocation is off, the caller may not see
// locations (see the privacy settings) or the address is unknown. canViewIP
// is whether the caller holds users.view_ip. This is the helper for other
// packages.
func (s *Service) Describe(ctx context.Context, addr string, canViewIP bool) string {
	allowed, city := s.access(ctx, canViewIP)
	if !allowed {
		return ""
	}
	loc, ok := s.Lookup(addr)
	if !ok {
		return ""
	}
	if !city {
		loc = loc.CountryOnly()
	}
	return loc.Label()
}
