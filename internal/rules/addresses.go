package rules

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/people"
)

// Conditions about several people on one address. Like the sharing
// conditions they only notify, and the address itself is never written to the
// rules log or to notifications.
const (
	CondSharedAddress   ConditionKind = "shared_address"
	CondDisabledAddress ConditionKind = "disabled_address"
)

// addressesRefresh is how often the uses of addresses are read again.
const addressesRefresh = 5 * time.Minute

func usesAddresses(k ConditionKind) bool { return k == CondSharedAddress || k == CondDisabledAddress }

func init() {
	window := ParamDef{Key: "window_days", Label: "Look back", Type: ParamInt, Min: 1, Max: 365, Default: 30.0, Unit: "days",
		Description: "How far back plays are looked at."}
	const note = "The match names the accounts, never the address; the Shared addresses page under Users shows it. Accounts linked to one person count once. Private addresses are left out, and nothing matches when the privacy settings do not keep full addresses."
	Register(ConditionDef{
		Kind: CondSharedAddress, Name: "Many people on one address (observation)", Category: "playback", Available: true, Subject: "address", Observation: true,
		Description: "More different people than the given number played from one IP address within the window. Families, dormitories, mobile networks and VPNs produce the same pattern, so this is something to look at, not proof of extra accounts.",
		Params: []ParamDef{
			{Key: "max_people", Label: "Maximum people", Type: ParamInt, Min: 1, Max: 1000, Default: 4.0, Unit: "people",
				Description: "The rule fires when more people than this used one address."},
			window,
		},
		Filters: []string{FilterServers, FilterUsers}, Exceptions: []string{ExceptUsers, ExceptIPRanges}, Actions: []ActionKind{ActNotify},
		Replay: ReplayNone, DefaultCooldownSeconds: 7 * 24 * 3600, RequiresCapability: []string{"remote_address"}, Note: note, Evaluate: evalSharedAddress,
	})
	Register(ConditionDef{
		Kind: CondDisabledAddress, Name: "Playing from a disabled account's address (observation)", Category: "playback", Available: true, Subject: "user", Observation: true,
		Description: "An enabled account played from an IP address that a disabled account of someone else used too, as when a person who was banned returns with a new account. Family members and people behind the same mobile network or VPN match as well, so look before you act.",
		Params: []ParamDef{
			{Key: "new_within_days", Label: "Only accounts newer than", Type: ParamInt, Min: 0, Max: 3650, Default: 30.0, Unit: "days",
				Description: "Only accounts Waywatch first saw within this many days. 0 checks every account."},
			withDefault(window, 180.0),
		},
		Filters: []string{FilterServers, FilterUsers}, Exceptions: []string{ExceptUsers, ExceptIPRanges}, Actions: []ActionKind{ActNotify},
		Replay: ReplayNone, DefaultCooldownSeconds: 7 * 24 * 3600, RequiresCapability: []string{"remote_address"}, Note: note, Evaluate: evalDisabledAddress,
	})
}

// sharedFor groups the uses that pass the rule's exceptions, and its filters
// when filtered is set, by address.
func sharedFor(r *Rule, w *World, filtered bool) []people.SharedAddress {
	var list []people.AddressUse
	for _, u := range w.Addresses[r.Params.Int("window_days")] {
		if s := useSession(u); (filtered && r.counts(s)) || (!filtered && !r.excepted(s)) {
			list = append(list, u)
		}
	}
	return people.Shared(list)
}

func useSession(u people.AddressUse) Session {
	ip, _, _ := strings.Cut(u.Address, "/")
	return Session{ServerID: u.ServerID, ServerName: u.ServerName, UserID: u.RemoteID, UserName: u.Name, Address: ip}
}

// useNames lists accounts for a summary, the first few by name.
func useNames(list []people.AddressUse) string {
	const most = 8
	names := []string{}
	for _, u := range list {
		if n := fmt.Sprintf("%s on %s", u.Name, u.ServerName); !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	if extra := len(names) - most; extra > 0 {
		names = append(names[:most], fmt.Sprintf("%d more", extra))
	}
	return strings.Join(names, ", ")
}

func evalSharedAddress(r *Rule, w *World) []Match {
	limit := r.Params.Int("max_people")
	seen := map[string]bool{}
	var out []Match
	for _, a := range sharedFor(r, w, true) {
		if a.People <= limit {
			continue
		}
		// The oldest account names the group: the address must not be
		// stored, and a new account must not start another episode. A group
		// on several addresses is reported once.
		first := slices.MinFunc(a.Accounts, func(x, y people.AddressUse) int { return int(x.UserID - y.UserID) })
		key := fmt.Sprintf("shared:%d", first.UserID)
		if seen[key] {
			continue
		}
		seen[key] = true
		m := Match{SubjectKey: key, Subject: fmt.Sprintf("The address of %s on %s", first.Name, first.ServerName), ServerID: first.ServerID,
			Value: float64(a.People), Threshold: float64(limit), Unit: "people", Sessions: []Session{}, Targets: []Session{},
			Summary: fmt.Sprintf("%d people played from one address in the last %d days (more than %d): %s. For review only: families, mobile networks and VPNs look the same.",
				a.People, r.Params.Int("window_days"), limit, useNames(a.Accounts))}
		for _, u := range a.Accounts {
			if u.ServerID != m.ServerID {
				m.ServerID = 0
			}
		}
		out = append(out, m)
	}
	return out
}

func evalDisabledAddress(r *Rule, w *World) []Match {
	newest := int64(0)
	if days := r.Params.Int("new_within_days"); days > 0 {
		newest = w.Now.AddDate(0, 0, -days).UnixMilli()
	}
	account := map[int64]people.AddressUse{}
	banned := map[int64][]people.AddressUse{}
	var order []int64
	for _, a := range sharedFor(r, w, false) {
		if !a.Disabled() {
			continue
		}
		for _, u := range a.Accounts {
			if u.IsDisabled || u.AccountSince < newest || !r.counts(useSession(u)) {
				continue
			}
			for _, d := range a.Accounts {
				if !d.IsDisabled || d.Who() == u.Who() {
					continue
				}
				if banned[u.UserID] == nil {
					account[u.UserID] = u
					order = append(order, u.UserID)
				}
				if !slices.ContainsFunc(banned[u.UserID], func(x people.AddressUse) bool { return x.UserID == d.UserID }) {
					banned[u.UserID] = append(banned[u.UserID], d)
				}
			}
		}
	}
	var out []Match
	for _, id := range order {
		s := useSession(account[id])
		key, label, _ := subjectOf(s, false, w)
		out = append(out, Match{SubjectKey: key, Subject: label, ServerID: s.ServerID, Value: float64(len(banned[id])), Threshold: 0, Unit: "disabled accounts",
			Summary: fmt.Sprintf("%s played from an address that a disabled account used too in the last %d days: %s. For review only: family members, mobile networks and VPNs look the same.",
				label, r.Params.Int("window_days"), useNames(banned[id])),
			Sessions: []Session{}, Targets: []Session{}})
	}
	return out
}

// loadAddresses reads who used which address for the rule's window.
func (e *Engine) loadAddresses(ctx context.Context, r *Rule, now time.Time) ([]people.AddressUse, error) {
	return people.New(e.db).AddressUses(ctx, nil, now.AddDate(0, 0, -r.Params.Int("window_days")))
}

// refreshAddresses reads the uses for the window of every enabled rule that
// needs them, every few minutes unless a new window appears.
func (e *Engine) refreshAddresses(ctx context.Context, now time.Time, rules []*Rule) {
	fresh := now.Sub(e.addressesAt) < addressesRefresh
	next := map[int][]people.AddressUse{}
	for _, r := range rules {
		if !r.Enabled || !usesAddresses(r.Condition) {
			continue
		}
		window := r.Params.Int("window_days")
		if next[window] != nil {
			continue
		}
		if have := e.addresses[window]; fresh && have != nil {
			next[window] = have
			continue
		}
		list, err := e.loadAddresses(ctx, r, now)
		if err != nil {
			if ctx.Err() == nil {
				e.log.Warn("rules: read shared addresses", "err", err)
			}
			return
		}
		next[window] = list
	}
	e.addresses = next
	if !fresh {
		e.addressesAt = now
	}
}
