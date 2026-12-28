package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/badges"
)

// Quality badges from a pack an administrator chose (docs/appearance.md).
func (s *Server) badgeRoutes() []route {
	manage := P(auth.PermSettingsManage)
	return []route{
		{"GET", "/api/v1/badges", "Badges", "Badges of the current pack for a stream (?resolution=&video=&hdr=&audio=&channels=&release=); rev is empty when no pack is set", false, nil, s.matchBadges},
		{"GET", "/api/v1/badges/images/{rev}/{n}", "Badges", "Image of a badge of the current pack", false, nil, s.badgeImage},
		{"GET", "/api/v1/badges/settings", "Badges", "The badge pack in use and its badges", false, manage, s.getBadgeSettings},
		{"PUT", "/api/v1/badges/settings", "Badges", "Load a badge pack from an https address, again if it is the current one (body: url; empty removes the pack)", false, manage, s.updateBadgeSettings},
	}
}

type badgeOut struct {
	Name   string `json:"name"`
	Image  string `json:"image,omitempty"`
	Fill   string `json:"fill,omitempty"`
	Color  string `json:"color,omitempty"`
	Border string `json:"border,omitempty"`
}

func badgeOf(p *badges.Pack, n int) badgeOut {
	b := p.Badges[n]
	out := badgeOut{Name: b.Name, Fill: b.Fill, Color: b.Color, Border: b.Border}
	if b.Image != "" {
		out.Image = fmt.Sprintf("/api/v1/badges/images/%s/%d", p.Rev(), n)
	}
	return out
}

func (s *Server) matchBadges(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	f := badges.Facts{Resolution: q.Get("resolution"), Video: q.Get("video"), HDR: q.Get("hdr"),
		Audio: q.Get("audio"), Channels: q.Get("channels"), Release: q.Get("release")}
	p, found, err := s.badges.Match(r.Context(), f.Text())
	if err != nil {
		return err
	}
	rev, items := "", make([]badgeOut, 0, len(found))
	if p != nil {
		rev = p.Rev()
		for _, n := range found {
			items = append(items, badgeOf(p, n))
		}
	}
	return ok(w, map[string]any{"rev": rev, "items": items})
}

func (s *Server) badgeImage(w http.ResponseWriter, r *http.Request) error {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		return notFound("Image not available.")
	}
	img, err := s.badges.Image(r.Context(), r.PathValue("rev"), n)
	if errors.Is(err, badges.ErrNoImage) {
		return notFound("Image not available.")
	}
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", img.Type)
	w.Header().Set("Cache-Control", "private, max-age=604800, immutable")
	// An SVG opened as a page must not run anything on Waywatch's origin.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	_, _ = w.Write(img.Data)
	return nil
}

func badgeSettings(p *badges.Pack) map[string]any {
	out := map[string]any{"url": "", "loaded_at": nil, "skipped": 0, "items": []badgeOut{}}
	if p == nil {
		return out
	}
	items := make([]badgeOut, len(p.Badges))
	for i := range p.Badges {
		items[i] = badgeOf(p, i)
	}
	out["url"], out["loaded_at"], out["skipped"], out["items"] = p.URL, p.LoadedAt, p.Skipped, items
	return out
}

func (s *Server) getBadgeSettings(w http.ResponseWriter, r *http.Request) error {
	p, err := s.badges.Current(r.Context())
	if err != nil {
		return err
	}
	return ok(w, badgeSettings(p))
}

func (s *Server) updateBadgeSettings(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		URL *string `json:"url"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.URL == nil {
		return badRequest("url is required.")
	}
	p, err := s.badges.Set(r.Context(), *body.URL)
	var pe *badges.Error
	if errors.As(err, &pe) {
		return badRequest(pe.Error())
	}
	if err != nil {
		return err
	}
	to := ""
	if p != nil {
		to = p.URL
	}
	s.audit(r, "badges.pack_changed", "", map[string]any{"url": to})
	return ok(w, badgeSettings(p))
}
