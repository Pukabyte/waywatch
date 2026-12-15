package incidents

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

// The public status page is opt-in. It is built only from values an
// administrator chose to publish: the page title and texts, the display
// name of each listed server, incidents and incident updates explicitly
// marked public, and public maintenance windows. Server names, URLs,
// hostnames, IP addresses, error messages, evidence, user activity and
// internal ids never appear in it.

const statusPageKey = "status_page"

// Component is one server listed on the status page under an
// administrator-chosen display name.
type Component struct {
	ServerID    int64  `json:"server_id"`
	DisplayName string `json:"display_name"`
}

// StatusPageConfig is the status page configuration.
type StatusPageConfig struct {
	Enabled          bool        `json:"enabled"`
	Title            string      `json:"title"`
	Description      string      `json:"description"`
	Footer           string      `json:"footer"`
	AccentColor      string      `json:"accent_color"` // "#rrggbb" or ""
	Components       []Component `json:"components"`
	ShowUptime       bool        `json:"show_uptime"`
	PublishAutomatic bool        `json:"publish_automatic"` // automatic incidents of listed servers are public
	HistoryDays      int         `json:"history_days"`      // resolved incidents shown (1-90)
}

// DefaultStatusPage is the configuration before an administrator saves one.
func DefaultStatusPage() StatusPageConfig {
	return StatusPageConfig{Title: "Service status", Components: []Component{}, ShowUptime: true, HistoryDays: 14}
}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Validate normalizes the configuration.
func (c *StatusPageConfig) Validate() error {
	var err error
	if c.Title, err = cleanText("title", c.Title, 100, true); err != nil {
		return err
	}
	if c.Description, err = cleanText("description", c.Description, 1000, false); err != nil {
		return err
	}
	if c.Footer, err = cleanText("footer", c.Footer, 300, false); err != nil {
		return err
	}
	if c.AccentColor != "" && !hexColor.MatchString(c.AccentColor) {
		return invalid("accent_color must look like #1a2b3c")
	}
	if c.HistoryDays == 0 {
		c.HistoryDays = 14
	}
	if c.HistoryDays < 1 || c.HistoryDays > 90 {
		return invalid("history_days must be between 1 and 90")
	}
	if len(c.Components) > 50 {
		return invalid("at most 50 servers can be listed")
	}
	if c.Components == nil {
		c.Components = []Component{}
	}
	seen := map[int64]bool{}
	for i := range c.Components {
		cp := &c.Components[i]
		if cp.ServerID <= 0 || seen[cp.ServerID] {
			return invalid("each listed server must be a different, existing server")
		}
		seen[cp.ServerID] = true
		if cp.DisplayName, err = cleanText("display_name", cp.DisplayName, 80, true); err != nil {
			return err
		}
	}
	return nil
}

// StatusPageConfig returns the stored configuration or the default.
func (s *Service) StatusPageConfig(ctx context.Context) (StatusPageConfig, error) {
	cfg := DefaultStatusPage()
	var raw string
	err := s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, statusPageKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return DefaultStatusPage(), nil
	}
	if cfg.Components == nil {
		cfg.Components = []Component{}
	}
	return cfg, nil
}

// SaveStatusPageConfig validates and stores the configuration.
func (s *Service) SaveStatusPageConfig(ctx context.Context, cfg StatusPageConfig) (StatusPageConfig, error) {
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	for _, c := range cfg.Components {
		if _, err := s.servers.Get(ctx, c.ServerID); err != nil {
			return cfg, invalid("server %d does not exist", c.ServerID)
		}
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return cfg, err
	}
	if _, err := s.db.W.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, statusPageKey, string(b), database.NowMS()); err != nil {
		return cfg, err
	}
	s.invalidatePage()
	return cfg, nil
}

// ---------------------------------------------------------------- public view

// Public component and overall states.
const (
	PubOperational = "operational"
	PubDegraded    = "degraded"
	PubOutage      = "outage"
	PubMaintenance = "maintenance"
	PubUnknown     = "unknown"
)

// PublicStatus is the public status page document.
type PublicStatus struct {
	Title       string              `json:"title"`
	Description string              `json:"description"`
	Footer      string              `json:"footer"`
	AccentColor string              `json:"accent_color"`
	GeneratedAt int64               `json:"generated_at"`
	Overall     string              `json:"overall"`
	ShowUptime  bool                `json:"show_uptime"`
	Components  []PublicComponent   `json:"components"`
	Active      []PublicIncident    `json:"active_incidents"`
	Recent      []PublicIncident    `json:"recent_incidents"`
	Maintenance []PublicMaintenance `json:"maintenance"`
	HistoryDays int                 `json:"history_days"`
	Note        string              `json:"note"`
}

// PublicComponent is one listed server.
type PublicComponent struct {
	Name   string              `json:"name"`
	Status string              `json:"status"`
	Uptime map[string]*float64 `json:"uptime,omitempty"` // 24h, 7d, 30d, 90d
	Days   []PublicDay         `json:"days,omitempty"`
}

// PublicDay is one daily uptime bar.
type PublicDay struct {
	Day         string   `json:"day"`
	UptimePct   *float64 `json:"uptime_pct"`
	Maintenance bool     `json:"maintenance"`
}

// PublicIncident is an incident marked public.
type PublicIncident struct {
	Title      string         `json:"title"`
	Severity   string         `json:"severity"`
	Status     string         `json:"status"`
	StartedAt  int64          `json:"started_at"`
	ResolvedAt *int64         `json:"resolved_at"`
	Affected   []string       `json:"affected"`
	Updates    []PublicUpdate `json:"updates"`
}

// PublicUpdate is a public timeline entry.
type PublicUpdate struct {
	TS   int64  `json:"ts"`
	Kind string `json:"kind"`
	Body string `json:"body"`
}

// PublicMaintenance is a public maintenance window.
type PublicMaintenance struct {
	Title       string   `json:"title"`
	Description string   `json:"description"`
	StartsAt    int64    `json:"starts_at"`
	EndsAt      int64    `json:"ends_at"`
	State       string   `json:"state"`
	Affected    []string `json:"affected"`
}

// ErrStatusPageDisabled is returned when the page is not enabled.
var ErrStatusPageDisabled = errors.New("the status page is not enabled")

const pageTTL = 30 * time.Second

type pageCache struct {
	doc *PublicStatus
	at  time.Time
}

func (s *Service) invalidatePage() {
	s.mu.Lock()
	s.page = pageCache{}
	s.mu.Unlock()
}

// PublicStatus returns the public status document, cached for 30 seconds.
func (s *Service) PublicStatus(ctx context.Context) (*PublicStatus, error) {
	now := s.now()
	s.mu.Lock()
	if s.page.doc != nil && now.Sub(s.page.at) < pageTTL {
		doc := s.page.doc
		s.mu.Unlock()
		return doc, nil
	}
	s.mu.Unlock()
	doc, err := s.buildPublic(ctx, now)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.page = pageCache{doc: doc, at: now}
	s.mu.Unlock()
	return doc, nil
}

var rank = map[string]int{PubUnknown: 0, PubOperational: 1, PubMaintenance: 2, PubDegraded: 3, PubOutage: 4}

func worse(a, b string) string {
	if rank[b] > rank[a] {
		return b
	}
	return a
}

func severityState(sev string) string {
	if sev == SevCritical {
		return PubOutage
	}
	return PubDegraded
}

func (s *Service) buildPublic(ctx context.Context, now time.Time) (*PublicStatus, error) {
	cfg, err := s.StatusPageConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled {
		return nil, ErrStatusPageDisabled
	}
	nowMS := now.UnixMilli()
	doc := &PublicStatus{Title: cfg.Title, Description: cfg.Description, Footer: cfg.Footer, AccentColor: cfg.AccentColor,
		GeneratedAt: nowMS, ShowUptime: cfg.ShowUptime, HistoryDays: cfg.HistoryDays,
		Components: []PublicComponent{}, Active: []PublicIncident{}, Recent: []PublicIncident{}, Maintenance: []PublicMaintenance{},
		Note: "Availability is measured from the monitoring host; it may differ from what you experience on your own network."}

	names := map[int64]string{}
	var listed []Component
	for _, c := range cfg.Components {
		if _, err := s.servers.Get(ctx, c.ServerID); err == nil {
			names[c.ServerID] = c.DisplayName
			listed = append(listed, c)
		}
	}
	affected := func(ids []int64) ([]string, bool) {
		out := []string{}
		for _, id := range ids {
			if n, ok := names[id]; ok {
				out = append(out, n)
			}
		}
		// Incidents without servers apply to the whole service.
		return out, len(ids) == 0 || len(out) > 0
	}

	// Incidents: open ones and those resolved within the history window.
	incs, err := s.Store.List(ctx, Filter{From: nowMS - int64(cfg.HistoryDays)*24*time.Hour.Milliseconds(), Limit: 200}, nowMS)
	if err != nil {
		return nil, err
	}
	compIncident := map[int64]string{}
	incOverall := PubUnknown // rank 0: no effect unless an incident applies
	for _, in := range incs {
		if !in.Public {
			continue
		}
		aff, show := affected(in.ServerIDs)
		if !show {
			continue
		}
		full, err := s.Store.Get(ctx, in.ID, nowMS)
		if err != nil {
			return nil, err
		}
		pi := PublicIncident{Title: in.PublicTitle, Severity: in.Severity, Status: in.Status, StartedAt: in.StartedAt,
			ResolvedAt: in.ResolvedAt, Affected: aff, Updates: []PublicUpdate{}}
		if pi.Title == "" {
			pi.Title = "Service disruption"
		}
		for i := len(full.Updates) - 1; i >= 0; i-- {
			u := full.Updates[i]
			if u.Public {
				pi.Updates = append(pi.Updates, PublicUpdate{TS: u.TS, Kind: u.Kind, Body: u.Body})
			}
		}
		if in.Status == StatusOpen {
			doc.Active = append(doc.Active, pi)
			st := severityState(in.Severity)
			if len(in.ServerIDs) == 0 {
				incOverall = worse(incOverall, st)
			}
			for _, id := range in.ServerIDs {
				if _, ok := names[id]; ok {
					compIncident[id] = worse(compIncident[id], st)
				}
			}
		} else {
			doc.Recent = append(doc.Recent, pi)
		}
	}

	// Public maintenance: active and scheduled within 14 days.
	ws, err := s.Store.WindowsBetween(ctx, nowMS, nowMS+14*24*time.Hour.Milliseconds(), nowMS)
	if err != nil {
		return nil, err
	}
	for _, w := range ws {
		if !w.Public {
			continue
		}
		var aff []string
		show := true
		if w.ServerIDs == nil {
			aff = []string{}
		} else {
			aff, show = affected(w.ServerIDs)
			show = show && len(aff) > 0
		}
		if !show {
			continue
		}
		doc.Maintenance = append(doc.Maintenance, PublicMaintenance{Title: w.Title, Description: w.Description, StartsAt: w.StartsAt, EndsAt: w.EndsAt, State: w.State, Affected: aff})
	}
	slices.SortFunc(doc.Maintenance, func(a, b PublicMaintenance) int { return int(a.StartsAt - b.StartsAt) })

	allUnknown := len(listed) > 0
	var states []string
	for _, c := range listed {
		sv, err := s.servers.Get(ctx, c.ServerID)
		if err != nil {
			continue
		}
		st := PubUnknown
		switch {
		case !sv.Enabled:
			st = PubUnknown
		case s.InMaintenance(sv.ID, now):
			st = PubMaintenance
		case sv.Status == "offline":
			st = PubOutage
		case sv.Status == "degraded":
			st = PubDegraded
		case sv.Status == "online":
			st = PubOperational
		}
		if st != PubMaintenance && sv.Enabled {
			if is, ok := compIncident[sv.ID]; ok {
				st = worse(st, is)
			}
		}
		if st != PubUnknown {
			allUnknown = false
		}
		pc := PublicComponent{Name: c.DisplayName, Status: st}
		if cfg.ShowUptime {
			u, err := s.ServerUptime(ctx, sv.ID, 90)
			if err != nil {
				return nil, err
			}
			pc.Uptime = map[string]*float64{}
			for k, sp := range u.Windows {
				pc.Uptime[k] = sp.UptimePct
			}
			pc.Days = make([]PublicDay, 0, len(u.Days))
			for _, d := range u.Days {
				pc.Days = append(pc.Days, PublicDay{Day: d.Day, UptimePct: d.UptimePct, Maintenance: d.MaintenanceMS > 0})
			}
		}
		doc.Components = append(doc.Components, pc)
		states = append(states, st)
	}
	compOverall := PubOperational
	if allUnknown {
		compOverall = PubUnknown
	}
	for _, st := range states {
		compOverall = worse(compOverall, st)
	}
	doc.Overall = worse(compOverall, incOverall)
	return doc, nil
}
