package api

import (
	"cmp"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/people"
)

// addressLimit bounds how many addresses one response lists.
const addressLimit = 500

// accountsPerAddress bounds the accounts listed for one shared address. A VPN
// or a mobile network can have hundreds; account_count tells how many.
const accountsPerAddress = 50

// seenAddress is an address an account or person played from.
type seenAddress struct {
	Address string `json:"address"`
	// Place is the offline geolocation of the address, when that is on.
	Place string `json:"place,omitempty"`
	Plays int64  `json:"plays"`
	// FirstSeen and LastSeen are the starts of the first and the most
	// recent play from the address (Unix ms).
	FirstSeen int64 `json:"first_seen"`
	LastSeen  int64 `json:"last_seen"`
	// Device is the device of the most recent play, and Devices how many
	// different ones played from the address.
	Device  string `json:"device,omitempty"`
	Devices int    `json:"devices"`

	names map[string]struct{}
}

// addressesResponse lists the addresses the accounts played from, most
// recently used first. They pass through ipView like every other address:
// a caller who may only see networks gets one row per network, and a caller
// who may see nothing gets available=false.
func (s *Server) addressesResponse(w http.ResponseWriter, r *http.Request, userIDs []int64) error {
	view := s.ipView(r)
	out := []*seenAddress{}
	if view("192.0.2.1") == "" {
		return ok(w, map[string]any{"available": false, "total": 0, "items": out})
	}
	if len(userIDs) == 0 {
		return ok(w, map[string]any{"available": true, "total": 0, "items": out})
	}
	args := make([]any, len(userIDs))
	for i, id := range userIDs {
		args[i] = id
	}
	rows, err := s.DB.R.QueryContext(r.Context(), `SELECT ip_address, device_name, client, COUNT(*), MIN(started_at), MAX(started_at)
		FROM plays WHERE ip_address<>'' AND media_user_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(userIDs)), ",")+`)
		GROUP BY ip_address, device_name, client`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	byAddress := map[string]*seenAddress{}
	for rows.Next() {
		var ip, device, client string
		var plays, first, last int64
		if err := rows.Scan(&ip, &device, &client, &plays, &first, &last); err != nil {
			return err
		}
		if ip = view(ip); ip == "" {
			continue
		}
		a := byAddress[ip]
		if a == nil {
			a = &seenAddress{Address: ip, FirstSeen: first, names: map[string]struct{}{}}
			byAddress[ip] = a
			out = append(out, a)
		}
		name := cmp.Or(device, client)
		if name != "" {
			a.names[name] = struct{}{}
		}
		if last >= a.LastSeen {
			a.LastSeen, a.Device = last, name
		}
		a.Plays += plays
		a.FirstSeen = min(a.FirstSeen, first)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	slices.SortFunc(out, func(a, b *seenAddress) int {
		return cmp.Or(cmp.Compare(b.LastSeen, a.LastSeen), strings.Compare(a.Address, b.Address))
	})
	total := len(out)
	out = out[:min(total, addressLimit)]
	located, cities := s.Geo.Available(r.Context(), s.canViewIP(r))
	for _, a := range out {
		a.Devices = len(a.names)
		if !located {
			continue
		}
		if loc, found := s.Geo.Lookup(a.Address); found {
			if !cities {
				loc = loc.CountryOnly()
			}
			a.Place = loc.Label()
		}
	}
	return ok(w, map[string]any{"available": true, "total": total, "items": out})
}

func (s *Server) userAddresses(w http.ResponseWriter, r *http.Request) error {
	id, err := s.visibleUserID(r)
	if err != nil {
		return err
	}
	return s.addressesResponse(w, r, []int64{id})
}

func (s *Server) personAddresses(w http.ResponseWriter, r *http.Request) error {
	ids, err := s.visiblePersonAccounts(r)
	if err != nil {
		return err
	}
	return s.addressesResponse(w, r, ids)
}

// sharedAddresses lists the addresses more than one person played from. Only
// callers who may see addresses get them: a masked network says nothing about
// who shares a connection.
func (s *Server) sharedAddresses(w http.ResponseWriter, r *http.Request) error {
	if !s.canViewIP(r) {
		return ok(w, map[string]any{"available": false, "total": 0, "items": []people.SharedAddress{}})
	}
	days := clampInt(r.URL.Query().Get("days"), 30, 1, 3650)
	uses, err := s.peopleStore().AddressUses(r.Context(), principal(r).ServerScope, time.Now().AddDate(0, 0, -days))
	if err != nil {
		return err
	}
	limit := clampInt(r.URL.Query().Get("limit"), 25, 1, 100)
	offset := clampInt(r.URL.Query().Get("offset"), 0, 0, 1_000_000)
	items := people.Shared(uses)
	total := len(items)
	items = items[min(offset, total):min(offset+limit, total)]
	for i := range items {
		a := &items[i]
		if a.Mixed { // or a long list could hide the disabled ones
			slices.SortStableFunc(a.Accounts, func(x, y people.AddressUse) int {
				if x.IsDisabled == y.IsDisabled {
					return 0
				}
				if x.IsDisabled {
					return -1
				}
				return 1
			})
		}
		a.Accounts = a.Accounts[:min(len(a.Accounts), accountsPerAddress)]
	}
	if located, cities := s.Geo.Available(r.Context(), true); located {
		for i := range items {
			ip, _, _ := strings.Cut(items[i].Address, "/")
			if loc, found := s.Geo.Lookup(ip); found {
				if !cities {
					loc = loc.CountryOnly()
				}
				items[i].Place = loc.Label()
			}
		}
	}
	return ok(w, map[string]any{"available": true, "total": total, "items": items})
}

// neighboursResponse lists the accounts of other people that played from the
// same addresses as the given accounts, at any time.
func (s *Server) neighboursResponse(w http.ResponseWriter, r *http.Request, userIDs []int64) error {
	if !s.canViewIP(r) {
		return ok(w, map[string]any{"available": false, "total": 0, "items": []people.Neighbour{}})
	}
	uses, err := s.peopleStore().NearbyUses(r.Context(), principal(r).ServerScope, userIDs)
	if err != nil {
		return err
	}
	items := people.Neighbours(uses, userIDs)
	return ok(w, map[string]any{"available": true, "total": len(items), "items": items[:min(len(items), addressLimit)]})
}

func (s *Server) userNeighbours(w http.ResponseWriter, r *http.Request) error {
	id, err := s.visibleUserID(r)
	if err != nil {
		return err
	}
	return s.neighboursResponse(w, r, []int64{id})
}

func (s *Server) personNeighbours(w http.ResponseWriter, r *http.Request) error {
	ids, err := s.visiblePersonAccounts(r)
	if err != nil {
		return err
	}
	return s.neighboursResponse(w, r, ids)
}
