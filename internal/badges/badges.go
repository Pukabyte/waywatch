// Package badges reads badge packs in the Nuvio JSON format: a list of regular
// expressions, each with an image or a coloured text tag, matched against a
// description of a stream such as "2160p DV HEVC TrueHD 7.1".
//
// The pack and its images come from an address an administrator enters. Only
// the Waywatch server contacts it; browsers get the images from Waywatch.
package badges

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dlclark/regexp2"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

// SettingPack is the settings key of the loaded pack (JSON of Pack). Missing
// means Waywatch shows no pack badges.
const SettingPack = "badge_pack"

const (
	maxPack    = 4 << 20
	maxBadges  = 1000
	maxPattern = 100_000
	maxName    = 60
	maxText    = 300
	// A pattern from a pack can be slow on purpose or by accident.
	patternTimeout = 50 * time.Millisecond
	matchBudget    = 500 * time.Millisecond
	maxResults     = 2000 // remembered texts
)

// Badge is one badge of a pack.
type Badge struct {
	Name    string `json:"name"`
	Pattern string `json:"pattern"`
	Image   string `json:"image,omitempty"` // https address at the pack's host
	// CSS colours (#rrggbbaa); empty when transparent or not given.
	Fill   string `json:"fill,omitempty"`
	Color  string `json:"color,omitempty"`
	Border string `json:"border,omitempty"`
}

// Pack is a loaded pack as it is stored.
type Pack struct {
	URL      string  `json:"url"`
	LoadedAt int64   `json:"loaded_at"`
	Skipped  int     `json:"skipped"` // badges whose pattern cannot be used
	Badges   []Badge `json:"badges"`

	rev      string
	patterns []*regexp2.Regexp
}

// Rev identifies the pack's content, so browsers can keep its images.
func (p *Pack) Rev() string { return p.rev }

// Error is a problem with the address or the pack, worded for people.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

func problem(format string, a ...any) error { return &Error{fmt.Sprintf(format, a...)} }

// Service holds the current pack.
type Service struct {
	db   *database.DB
	http *http.Client

	mu      sync.Mutex
	loaded  bool // pack reflects the database
	pack    *Pack
	results map[string][]int
	images  imageCache
}

// New creates the service. A nil client gets one that only connects to public
// addresses.
func New(db *database.DB, client *http.Client) *Service {
	if client == nil {
		client, _ = security.NewHTTPClient(security.ClientOptions{Timeout: 20 * time.Second, MaxRedirects: 3})
	}
	return &Service{db: db, http: client}
}

// Current returns the loaded pack, or nil when none is set.
func (s *Service) Current(ctx context.Context) (*Pack, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current(ctx)
}

func (s *Service) current(ctx context.Context) (*Pack, error) {
	if s.loaded {
		return s.pack, nil
	}
	var raw string
	err := s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, SettingPack).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		s.loaded = true
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p := &Pack{}
	if err := json.Unmarshal([]byte(raw), p); err != nil {
		return nil, err
	}
	p.compile()
	s.use(p)
	return p, nil
}

func (s *Service) use(p *Pack) {
	s.pack, s.loaded, s.results = p, true, map[string][]int{}
	s.images.reset()
}

// Set reads the pack at an address and stores it. An empty address removes the
// current pack. On failure the current pack stays.
func (s *Service) Set(ctx context.Context, raw string) (*Pack, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		if _, err := s.db.W.ExecContext(ctx, `DELETE FROM settings WHERE key=?`, SettingPack); err != nil {
			return nil, err
		}
		s.mu.Lock()
		s.use(nil)
		s.mu.Unlock()
		return nil, nil
	}
	addr, err := packURL(raw)
	if err != nil {
		return nil, err
	}
	body, err := s.fetch(ctx, addr, maxPack)
	if err != nil {
		return nil, problem("The badge pack could not be downloaded: %s", reason(err))
	}
	p, err := parse(body)
	if err != nil {
		return nil, err
	}
	p.URL, p.LoadedAt = addr, database.NowMS()
	p.compile()
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err = s.db.W.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, SettingPack, string(b), database.NowMS()); err != nil {
		return nil, err
	}
	s.use(p)
	return p, nil
}

// packURL checks an address. The page of a file on GitHub becomes the address
// of the file itself.
func packURL(raw string) (string, error) {
	if len(raw) > 1000 {
		return "", problem("The address must be at most 1000 characters.")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return "", problem("The address must start with https:// and must not contain a password.")
	}
	if parts := strings.SplitN(strings.TrimPrefix(u.Path, "/"), "/", 4); u.Hostname() == "github.com" && len(parts) == 4 && parts[2] == "blob" {
		u.Host, u.Path, u.RawPath = "raw.githubusercontent.com", "/"+parts[0]+"/"+parts[1]+"/"+parts[3], ""
	}
	u.Fragment, u.RawFragment = "", ""
	return u.String(), nil
}

type statusError int

func (e statusError) Error() string { return fmt.Sprintf("the server answered with HTTP %d", int(e)) }

var errTooLarge = errors.New("the file is too large")

func reason(err error) string {
	var se statusError
	var ue *url.Error
	switch {
	case errors.As(err, &se), errors.Is(err, errTooLarge):
	case errors.Is(err, security.ErrDestinationBlocked):
		return "the address is not on the public internet."
	case errors.As(err, &ue):
		if ue.Timeout() {
			return "the server did not answer in time."
		}
		err = ue.Err
	}
	return err.Error() + "."
}

func (s *Service) fetch(ctx context.Context, addr string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Waywatch")
	res, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, statusError(res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errTooLarge
	}
	return b, err
}

// parse reads a pack. Badges come out in the order the format defines: by
// group, then as listed.
func parse(body []byte) (*Pack, error) {
	var in struct {
		Groups []struct {
			ID string `json:"id"`
		} `json:"groups"`
		Filters []struct {
			GroupID   string `json:"groupId"`
			Name      string `json:"name"`
			Pattern   string `json:"pattern"`
			ImageURL  string `json:"imageURL"`
			Fill      string `json:"tagColor"`
			Color     string `json:"textColor"`
			Border    string `json:"borderColor"`
			Style     string `json:"tagStyle"`
			IsEnabled *bool  `json:"isEnabled"`
		} `json:"filters"`
	}
	if err := json.Unmarshal(bytes.TrimPrefix(body, []byte("\xef\xbb\xbf")), &in); err != nil {
		return nil, problem("This address is not a badge pack. Use the address of the pack's JSON file, not of a page about it.")
	}
	if len(in.Filters) > maxBadges {
		return nil, problem("This pack has more than %d badges.", maxBadges)
	}
	rank := map[string]int{}
	for i, g := range in.Groups {
		if _, dup := rank[g.ID]; !dup {
			rank[g.ID] = i
		}
	}
	at := func(id string) int {
		if i, ok := rank[id]; ok {
			return i
		}
		return len(in.Groups)
	}
	sort.SliceStable(in.Filters, func(a, b int) bool { return at(in.Filters[a].GroupID) < at(in.Filters[b].GroupID) })

	p := &Pack{}
	for _, f := range in.Filters {
		if f.IsEnabled != nil && !*f.IsEnabled {
			continue
		}
		name := strings.TrimSpace(f.Name)
		if r := []rune(name); len(r) > maxName {
			name = string(r[:maxName])
		}
		if _, err := compile(f.Pattern); name == "" || f.Pattern == "" || err != nil {
			p.Skipped++
			continue
		}
		b := Badge{Name: name, Pattern: f.Pattern, Color: cssColor(f.Color)}
		if u, err := url.Parse(f.ImageURL); err == nil && u.Scheme == "https" && u.Hostname() != "" {
			b.Image = f.ImageURL
		}
		style := strings.ToLower(f.Style)
		if strings.Contains(style, "filled") {
			b.Fill = cssColor(f.Fill)
		}
		if strings.Contains(style, "bordered") || strings.Contains(style, "outlined") {
			b.Border = cssColor(f.Border)
		}
		p.Badges = append(p.Badges, b)
	}
	if len(p.Badges) == 0 {
		return nil, problem("This file has no badges Waywatch can use.")
	}
	return p, nil
}

func (p *Pack) compile() {
	h := sha256.New()
	p.patterns = make([]*regexp2.Regexp, len(p.Badges))
	for i, b := range p.Badges {
		p.patterns[i], _ = compile(b.Pattern)
		fmt.Fprintf(h, "%q", []string{b.Name, b.Pattern, b.Image, b.Fill, b.Color, b.Border})
	}
	// The load time is part of it: reloading a pack is how changed images at
	// the same address are picked up.
	fmt.Fprint(h, p.LoadedAt)
	p.rev = hex.EncodeToString(h.Sum(nil)[:8])
}

// unicodeFlag is Java's (?u), which has no meaning for this engine: it always
// matches Unicode.
var unicodeFlag = regexp.MustCompile(`\(\?([a-zA-Z]*)u([a-zA-Z]*)\)`)

// compile uses a backtracking engine, because packs rely on lookaheads that
// Go's own regexp does not have. The timeout bounds what that can cost.
func compile(pattern string) (*regexp2.Regexp, error) {
	if len(pattern) > maxPattern {
		return nil, errTooLarge
	}
	pattern = unicodeFlag.ReplaceAllString(pattern, "(?$1$2)")
	re, err := regexp2.Compile(strings.ReplaceAll(pattern, "(?)", ""), regexp2.None)
	if err != nil {
		return nil, err
	}
	re.MatchTimeout = patternTimeout
	return re, nil
}

var hexColor = regexp.MustCompile(`^#(?:[0-9a-fA-F]{2})?[0-9a-fA-F]{6}$`)

// cssColor converts #AARRGGBB or #RRGGBB to a CSS colour, or "" when it is
// transparent or not a colour.
func cssColor(c string) string {
	c = strings.ToLower(strings.TrimSpace(c))
	switch {
	case !hexColor.MatchString(c), len(c) == 9 && c[1:3] == "00":
		return ""
	case len(c) == 9:
		return "#" + c[3:] + c[1:3]
	}
	return c
}

// Match returns the pack in use and the indexes of its badges for text, in
// order. The pack is nil when none is set.
func (s *Service) Match(ctx context.Context, text string) (*Pack, []int, error) {
	if r := []rune(text); len(r) > maxText {
		text = string(r[:maxText])
	}
	// One at a time, so a slow pack cannot use more than one processor.
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.current(ctx)
	if err != nil || p == nil || strings.TrimSpace(text) == "" {
		return p, nil, err
	}
	if r, ok := s.results[text]; ok {
		return p, r, nil
	}
	var out []int
	for i, until := 0, time.Now().Add(matchBudget); i < len(p.patterns) && time.Now().Before(until); i++ {
		if p.patterns[i] == nil {
			continue
		}
		if ok, err := p.patterns[i].MatchString(text); err == nil && ok {
			out = append(out, i)
		}
	}
	if len(s.results) >= maxResults {
		clear(s.results)
	}
	s.results[text] = out
	return p, out, nil
}
