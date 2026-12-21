package geo

import (
	"context"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/analytics"
)

// maxRows bounds how many (address, user) pairs one report reads.
const maxRows = 200000

// maxCities is how many cities a report lists.
const maxCities = 50

// Place is one row of a report: a country or a city.
type Place struct {
	CountryCode string `json:"country_code,omitempty"`
	Country     string `json:"country,omitempty"`
	Region      string `json:"region,omitempty"`
	City        string `json:"city,omitempty"`
	Label       string `json:"label"`
	Local       bool   `json:"local,omitempty"`
	Plays       int64  `json:"plays"`
	Users       int64  `json:"users"`
	// Latitude and Longitude are the database's coordinates for a city
	// (rounded to two decimals); omitted for countries.
	Latitude  *float64 `json:"latitude,omitempty"`
	Longitude *float64 `json:"longitude,omitempty"`
}

// Report is plays and users by country and city for a date range.
type Report struct {
	// Plays in the range, those that could be located, and the rest (no
	// address kept, or an address the database does not know).
	Plays     int64 `json:"plays"`
	Located   int64 `json:"located"`
	Unlocated int64 `json:"unlocated"`
	// Cities is false when the caller or the database only offers countries.
	Cities    bool    `json:"cities"`
	Countries []Place `json:"countries"`
	CityRows  []Place `json:"cities_list"`
	// Truncated is true when the range held more distinct addresses and
	// users than one report reads.
	Truncated bool `json:"truncated,omitempty"`
}

type agg struct {
	p     Place
	users map[int64]struct{}
}

func (a *agg) add(plays, user int64) {
	a.p.Plays += plays
	a.users[user] = struct{}{}
}

func round2(v float64) *float64 {
	r := math.Round(v*100) / 100
	return &r
}

// Locations counts finished plays by the place of the address they were
// played from. canViewIP is whether the caller holds users.view_ip; see
// [Service.Available] for what the privacy settings allow. It returns
// ok=false when geolocation is not available to the caller.
func (s *Service) Locations(ctx context.Context, f analytics.Filter, canViewIP bool) (Report, bool, error) {
	allowed, cityLevel := s.access(ctx, canViewIP)
	if !allowed {
		return Report{}, false, nil
	}
	where, args := f.Where("p")
	var total int64
	if err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM plays p WHERE `+where, args...).Scan(&total); err != nil {
		return Report{}, true, err
	}
	rows, err := s.db.R.QueryContext(ctx,
		`SELECT p.ip_address, COALESCE(p.media_user_id,0), COUNT(*) FROM plays p WHERE `+where+
			` AND p.ip_address<>'' GROUP BY p.ip_address, p.media_user_id LIMIT `+strconv.Itoa(maxRows+1), args...)
	if err != nil {
		return Report{}, true, err
	}
	defer rows.Close()

	rep := Report{Plays: total, Cities: cityLevel && s.Status(ctx).HasCities}
	countries := map[string]*agg{}
	cities := map[string]*agg{}
	n := 0
	for rows.Next() {
		var ip string
		var user, plays int64
		if err := rows.Scan(&ip, &user, &plays); err != nil {
			return Report{}, true, err
		}
		if n++; n > maxRows {
			rep.Truncated = true
			break
		}
		loc, found := s.Lookup(ip)
		if !found {
			continue
		}
		rep.Located += plays
		ckey, cname := loc.CountryCode, loc.Country
		if loc.Local {
			ckey, cname = "local", LocalLabel
		} else if ckey == "" {
			ckey = cname
		}
		c := countries[ckey]
		if c == nil {
			c = &agg{p: Place{CountryCode: loc.CountryCode, Country: cname, Label: cname, Local: loc.Local}, users: map[int64]struct{}{}}
			countries[ckey] = c
		}
		c.add(plays, user)
		if rep.Cities && !loc.Local && loc.City != "" {
			key := strings.Join([]string{loc.CountryCode, loc.Region, loc.City}, "|")
			ci := cities[key]
			if ci == nil {
				p := Place{CountryCode: loc.CountryCode, Country: loc.Country, Region: loc.Region, City: loc.City, Label: loc.Label()}
				if loc.HasCoords {
					p.Latitude, p.Longitude = round2(loc.Latitude), round2(loc.Longitude)
				}
				ci = &agg{p: p, users: map[int64]struct{}{}}
				cities[key] = ci
			}
			ci.add(plays, user)
		}
	}
	if err := rows.Err(); err != nil {
		return Report{}, true, err
	}
	rep.Unlocated = max(rep.Plays-rep.Located, 0)
	rep.Countries = flatten(countries, 0)
	rep.CityRows = flatten(cities, maxCities)
	return rep, true, nil
}

func flatten(m map[string]*agg, limit int) []Place {
	out := make([]Place, 0, len(m))
	for _, a := range m {
		a.p.Users = int64(len(a.users))
		out = append(out, a.p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Plays != out[j].Plays {
			return out[i].Plays > out[j].Plays
		}
		return out[i].Label < out[j].Label
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// SeenPlace is a place an account or person played from.
type SeenPlace struct {
	Label       string `json:"label"`
	CountryCode string `json:"country_code,omitempty"`
	Country     string `json:"country,omitempty"`
	City        string `json:"city,omitempty"`
	Local       bool   `json:"local,omitempty"`
	Plays       int64  `json:"plays"`
	// LastSeen is the start of the most recent play (Unix ms).
	LastSeen int64 `json:"last_seen"`
}

// PlacesForUsers lists the places the given media accounts played from,
// most plays first. scope restricts to servers (nil = all). Returns ok=false
// when geolocation is not available to the caller.
func (s *Service) PlacesForUsers(ctx context.Context, userIDs []int64, scope []int64, canViewIP bool) ([]SeenPlace, bool, error) {
	allowed, cityLevel := s.access(ctx, canViewIP)
	if !allowed {
		return nil, false, nil
	}
	if len(userIDs) == 0 || (scope != nil && len(scope) == 0) {
		return []SeenPlace{}, true, nil
	}
	q := `SELECT p.ip_address, COUNT(*), MAX(p.started_at) FROM plays p WHERE p.ip_address<>'' AND p.media_user_id IN (` + placeholders(len(userIDs)) + `)`
	args := make([]any, 0, len(userIDs)+len(scope))
	for _, id := range userIDs {
		args = append(args, id)
	}
	if scope != nil {
		q += ` AND p.server_id IN (` + placeholders(len(scope)) + `)`
		for _, id := range scope {
			args = append(args, id)
		}
	}
	q += ` GROUP BY p.ip_address LIMIT ` + strconv.Itoa(maxRows)
	rows, err := s.db.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, true, err
	}
	defer rows.Close()
	byLabel := map[string]*SeenPlace{}
	for rows.Next() {
		var ip string
		var plays, last int64
		if err := rows.Scan(&ip, &plays, &last); err != nil {
			return nil, true, err
		}
		loc, found := s.Lookup(ip)
		if !found {
			continue
		}
		if !cityLevel {
			loc = loc.CountryOnly()
		}
		label := loc.Label()
		if label == "" {
			continue
		}
		sp := byLabel[label]
		if sp == nil {
			sp = &SeenPlace{Label: label, CountryCode: loc.CountryCode, Country: loc.Country, City: loc.City, Local: loc.Local}
			byLabel[label] = sp
		}
		sp.Plays += plays
		sp.LastSeen = max(sp.LastSeen, last)
	}
	if err := rows.Err(); err != nil {
		return nil, true, err
	}
	out := make([]SeenPlace, 0, len(byLabel))
	for _, sp := range byLabel {
		out = append(out, *sp)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Plays != out[j].Plays {
			return out[i].Plays > out[j].Plays
		}
		return out[i].Label < out[j].Label
	})
	return out, true, nil
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}
