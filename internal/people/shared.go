package people

import (
	"cmp"
	"context"
	"encoding/json"
	"net/netip"
	"slices"
	"strconv"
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
	Address  string `json:"address"`
	Place    string `json:"place,omitempty"`
	People   int    `json:"people"`
	LastSeen int64  `json:"last_seen"`
	// Mixed is whether both a disabled and an enabled account used the address.
	Mixed    bool         `json:"mixed"`
	Accounts []AddressUse `json:"accounts"`
	// AccountCount is how many accounts used it; the API lists the first ones only.
	AccountCount int `json:"account_count"`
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
	return s.addressUses(ctx, scope, `plays p INDEXED BY plays_ip_user WHERE p.ip_address<>'' AND p.started_at>=?`, from)
}

// NearbyUses lists every use, at any time, of the addresses the given accounts
// played from: what Neighbours needs, without reading all other addresses.
func (s *Store) NearbyUses(ctx context.Context, scope, users []int64) ([]AddressUse, error) {
	list, err := json.Marshal(users)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT DISTINCT ip_address FROM plays WHERE ip_address<>'' AND media_user_id IN (SELECT value FROM json_each(?))`, string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ranges [][2]string
	for rows.Next() {
		var ip string
		if err := rows.Scan(&ip); err != nil {
			return nil, err
		}
		if key := AddressKey(ip); key != "" {
			ranges = append(ranges, storedRanges(key)...)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Overlapping ranges would count a play twice.
	slices.SortFunc(ranges, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
	apart := ranges[:0]
	for _, r := range ranges {
		if len(apart) == 0 || r[0] >= apart[len(apart)-1][1] {
			apart = append(apart, r)
		}
	}
	if list, err = json.Marshal(apart); err != nil {
		return nil, err
	}
	return s.addressUses(ctx, scope, `json_each(?) r CROSS JOIN plays p INDEXED BY plays_ip_user
		ON p.ip_address>=r.value->>0 AND p.ip_address<r.value->>1 WHERE p.ip_address<>''`, string(list))
}

// storedRanges returns the half-open text ranges that hold every stored form of
// the addresses of an AddressKey. A range may hold other addresses too.
func storedRanges(key string) [][2]string {
	p, err := netip.ParsePrefix(key)
	if err != nil { // an IPv4 address, stored plain or mapped to IPv6
		return [][2]string{{key, key + " "}, {"::ffff:" + key, "::ffff:" + key + " "}}
	}
	// Only the groups before the first zero always start the text, because "::"
	// can stand for any zero group.
	b, text := p.Addr().As16(), ""
	for i := 0; i < 8 && (b[i] != 0 || b[i+1] != 0); i += 2 {
		text += strconv.FormatUint(uint64(b[i])<<8|uint64(b[i+1]), 16) + ":"
	}
	if text == "" {
		return [][2]string{{":", ";"}}
	}
	return [][2]string{{text, strings.TrimSuffix(text, ":") + ";"}} // ";" follows ":"
}

// addressUses adds up the plays p of a FROM and WHERE clause per address and account.
func (s *Store) addressUses(ctx context.Context, scope []int64, from string, args ...any) ([]AddressUse, error) {
	cond, scopeArgs := scopeCond(scope, "u.server_id")
	rows, err := s.db.R.QueryContext(ctx, `SELECT x.ip_address,u.id,u.server_id,s.name,u.remote_id,u.name,p.id,COALESCE(p.display_name,''),u.is_disabled,u.first_seen_at,x.n,x.a,x.b
		FROM (SELECT p.ip_address, p.media_user_id, COUNT(*) AS n, MIN(p.started_at) AS a, MAX(p.started_at) AS b FROM `+from+`
			GROUP BY p.ip_address, p.media_user_id) x
		JOIN media_users u ON u.id=x.media_user_id JOIN servers s ON s.id=u.server_id LEFT JOIN people p ON p.id=u.person_id
		WHERE `+cond, append(args, scopeArgs...)...)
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
		a.AccountCount = len(a.Accounts)
		a.Mixed = slices.ContainsFunc(a.Accounts, func(u AddressUse) bool { return u.IsDisabled != a.Accounts[0].IsDisabled })
		out = append(out, *a)
	}
	slices.SortFunc(out, func(x, y SharedAddress) int {
		if x.Mixed != y.Mixed {
			if x.Mixed {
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
