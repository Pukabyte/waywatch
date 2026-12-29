package people

import (
	"cmp"
	"context"
	"net/netip"
	"slices"
	"strings"
	"time"
)

// AddressUse is one account's use of one address. IPv6 addresses are combined
// by /64, the network one home gets, because devices change the rest often.
type AddressUse struct {
	Address      string `json:"-"`
	UserID       int64  `json:"id"`
	ServerID     int64  `json:"server_id"`
	ServerName   string `json:"server_name"`
	RemoteID     string `json:"-"`
	Name         string `json:"name"`
	PersonID     *int64 `json:"person_id"`
	PersonName   string `json:"person_name,omitempty"`
	IsDisabled   bool   `json:"is_disabled"`
	AccountSince int64  `json:"account_since"` // when Waywatch first saw the account
	Plays        int64  `json:"plays"`         // short attempts included
	FirstSeen    int64  `json:"first_seen"`
	LastSeen     int64  `json:"last_seen"`
}

// Who identifies the human behind the account as far as known: accounts
// linked to one person are the same.
func (u AddressUse) Who() int64 {
	if u.PersonID != nil {
		return -*u.PersonID
	}
	return u.UserID
}

// SharedAddress is an address that more than one person played from.
type SharedAddress struct {
	Address  string       `json:"address"`
	Place    string       `json:"place,omitempty"`
	People   int          `json:"people"`
	LastSeen int64        `json:"last_seen"`
	Accounts []AddressUse `json:"accounts"`
}

// Disabled reports whether both a disabled and an enabled account used the address.
func (a SharedAddress) Disabled() bool {
	on := slices.ContainsFunc(a.Accounts, func(u AddressUse) bool { return !u.IsDisabled })
	return on && slices.ContainsFunc(a.Accounts, func(u AddressUse) bool { return u.IsDisabled })
}

// AddressKey returns the form under which uses of an address are compared, or
// "" for one that says nothing about who is behind it: private and local
// addresses (often a reverse proxy) and networks kept instead of addresses.
func AddressKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ""
	}
	a = a.Unmap().WithZone("")
	if a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsUnspecified() {
		return ""
	}
	if a.Is4() {
		return a.String()
	}
	p, _ := a.Prefix(64)
	return p.String()
}

// AddressUses lists who played from which address since the given time (zero
// for all time) on servers in scope, one entry per address and account.
func (s *Store) AddressUses(ctx context.Context, scope []int64, since time.Time) ([]AddressUse, error) {
	from := int64(0)
	if !since.IsZero() {
		from = since.UnixMilli()
	}
	cond, args := scopeCond(scope, "u.server_id")
	rows, err := s.db.R.QueryContext(ctx, `SELECT x.ip_address,u.id,u.server_id,s.name,u.remote_id,u.name,p.id,COALESCE(p.display_name,''),u.is_disabled,u.first_seen_at,x.n,x.a,x.b
		FROM (SELECT ip_address, media_user_id, COUNT(*) AS n, MIN(started_at) AS a, MAX(started_at) AS b FROM plays INDEXED BY plays_ip_user
			WHERE ip_address<>'' AND started_at>=? GROUP BY ip_address, media_user_id) x
		JOIN media_users u ON u.id=x.media_user_id JOIN servers s ON s.id=u.server_id LEFT JOIN people p ON p.id=u.person_id
		WHERE `+cond, append([]any{from}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type key struct {
		address string
		user    int64
	}
	at := map[key]int{}
	out := []AddressUse{}
	for rows.Next() {
		var u AddressUse
		if err := rows.Scan(&u.Address, &u.UserID, &u.ServerID, &u.ServerName, &u.RemoteID, &u.Name, &u.PersonID, &u.PersonName,
			&u.IsDisabled, &u.AccountSince, &u.Plays, &u.FirstSeen, &u.LastSeen); err != nil {
			return nil, err
		}
		if u.Address = AddressKey(u.Address); u.Address == "" {
			continue
		}
		k := key{u.Address, u.UserID}
		i, ok := at[k]
		if !ok {
			at[k] = len(out)
			out = append(out, u)
			continue
		}
		o := &out[i]
		o.Plays += u.Plays
		o.FirstSeen, o.LastSeen = min(o.FirstSeen, u.FirstSeen), max(o.LastSeen, u.LastSeen)
	}
	return out, rows.Err()
}

// Shared groups the uses by address and keeps the addresses used by more than
// one person. Those with a disabled and an enabled account come first, then
// the ones with the most people.
func Shared(uses []AddressUse) []SharedAddress {
	by := map[string]*SharedAddress{}
	for _, u := range uses {
		a := by[u.Address]
		if a == nil {
			a = &SharedAddress{Address: u.Address}
			by[u.Address] = a
		}
		a.Accounts = append(a.Accounts, u)
		a.LastSeen = max(a.LastSeen, u.LastSeen)
	}
	out := []SharedAddress{}
	for _, a := range by {
		who := map[int64]bool{}
		for _, u := range a.Accounts {
			who[u.Who()] = true
		}
		if a.People = len(who); a.People < 2 {
			continue
		}
		slices.SortFunc(a.Accounts, func(x, y AddressUse) int {
			return cmp.Or(cmp.Compare(y.LastSeen, x.LastSeen), cmp.Compare(x.UserID, y.UserID))
		})
		out = append(out, *a)
	}
	slices.SortFunc(out, func(x, y SharedAddress) int {
		if x.Disabled() != y.Disabled() {
			if x.Disabled() {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(y.People, x.People), cmp.Compare(y.LastSeen, x.LastSeen), strings.Compare(x.Address, y.Address))
	})
	return out
}

// Neighbour is another account that played from the same addresses.
type Neighbour struct {
	AddressUse
	Addresses int `json:"addresses"` // how many addresses they have in common
}

// Neighbours lists the accounts of other people that share an address with
// one of the given accounts, the ones sharing the most addresses first.
func Neighbours(uses []AddressUse, users []int64) []Neighbour {
	mine, who := map[string]bool{}, map[int64]bool{}
	for _, u := range uses {
		if slices.Contains(users, u.UserID) {
			mine[u.Address], who[u.Who()] = true, true
		}
	}
	at := map[int64]int{}
	out := []Neighbour{}
	for _, u := range uses {
		if !mine[u.Address] || who[u.Who()] {
			continue
		}
		i, ok := at[u.UserID]
		if !ok {
			at[u.UserID] = len(out)
			out = append(out, Neighbour{AddressUse: u, Addresses: 1})
			continue
		}
		n := &out[i]
		n.Addresses++
		n.Plays += u.Plays
		n.FirstSeen, n.LastSeen = min(n.FirstSeen, u.FirstSeen), max(n.LastSeen, u.LastSeen)
	}
	slices.SortFunc(out, func(x, y Neighbour) int {
		return cmp.Or(cmp.Compare(y.Addresses, x.Addresses), cmp.Compare(y.LastSeen, x.LastSeen), cmp.Compare(x.UserID, y.UserID))
	})
	return out
}
