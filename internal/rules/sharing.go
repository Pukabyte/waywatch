package rules

import (
	"fmt"
	"strings"
)

// Account-sharing review conditions. They look back over a window of recent
// plays (World.Recent) as well as live sessions. All three are observations:
// they can only notify, they never say that an account is shared, and the
// client addresses they read are never written to the rules log, to
// notifications or to the API. Only counts appear.
const (
	CondDistinctAddresses ConditionKind = "distinct_addresses"
	CondDistinctDevices   ConditionKind = "distinct_devices"
	CondSharingScore      ConditionKind = "sharing_score"
)

// Sharing score weights. The score is the sum of three capped parts, so the
// highest possible value is 100. They are documented in docs/rules.md and
// shown, with the inputs, in every match summary.
const (
	scoreAddrStep, scoreAddrCap = 10, 50 // per extra distinct address in the window
	scoreDevStep, scoreDevCap   = 5, 20  // per extra distinct device in the window
	scoreSimStep, scoreSimCap   = 15, 30 // per extra distinct address streaming right now
)

func init() {
	window := ParamDef{Key: "window_minutes", Label: "Window", Type: ParamInt, Min: 5, Max: 10080, Default: 1440.0, Unit: "minutes",
		Description: "How far back plays are looked at (at most 7 days). Plays that are still running count too."}
	linked := ParamDef{Key: "across_linked", Label: "Combine linked accounts", Type: ParamBool, Default: false,
		Description: "Count the plays of accounts linked to the same person together, across servers."}
	filters := []string{FilterServers, FilterUsers, FilterClients, FilterDevices}
	review := " This is an observation for a person to review, not a verdict. It can only notify."

	Register(ConditionDef{
		Kind: CondDistinctAddresses, Name: "Many network addresses in a period (observation)", Category: "playback", Available: true,
		Subject: "user", Observation: true, Recent: true,
		Description: "One account played from more different IP addresses within the window than the given number." + review + " VPNs, mobile networks, carrier NAT, travel and changing addresses produce the same pattern.",
		Params: []ParamDef{
			{Key: "max_addresses", Label: "Maximum addresses", Type: ParamInt, Min: 1, Max: 100, Default: 3.0, Unit: "addresses",
				Description: "The rule fires when an account used more different addresses than this within the window."},
			window, linked,
		},
		Filters: filters, Exceptions: allExceptions, Actions: []ActionKind{ActNotify}, Hold: true, Replay: ReplayPlays,
		DefaultCooldownSeconds: 24 * 3600, RequiresCapability: []string{"remote_address"},
		ReplayNote: "Replayed from the address recorded with each play; history whose addresses were anonymized or removed is not counted.",
		Note:       "Addresses are never written to the rules log or to notifications; only their number is.",
		Evaluate:   evalDistinctAddresses,
	})
	Register(ConditionDef{
		Kind: CondDistinctDevices, Name: "Many devices in a period (observation)", Category: "playback", Available: true,
		Subject: "user", Observation: true, Recent: true,
		Description: "One account played from more different devices within the window than the given number." + review + " Households replace phones, share TVs and use several browsers.",
		Params: []ParamDef{
			{Key: "max_devices", Label: "Maximum devices", Type: ParamInt, Min: 1, Max: 100, Default: 5.0, Unit: "devices",
				Description: "The rule fires when an account used more different devices than this within the window."},
			withDefault(window, 10080.0), linked,
		},
		Filters: filters, Exceptions: allExceptions, Actions: []ActionKind{ActNotify}, Hold: true, Replay: ReplayPlays,
		DefaultCooldownSeconds: 24 * 3600,
		ReplayNote:             "Replayed from the device recorded with each play. Plays with no device are not counted.",
		Evaluate:               evalDistinctDevices,
	})
	Register(ConditionDef{
		Kind: CondSharingScore, Name: "Account sharing score (observation)", Category: "playback", Available: true,
		Subject: "user", Observation: true, Recent: true,
		Description: "Scores each account from 0 to 100 from three counts: distinct IP addresses in the window, distinct devices in the window and distinct addresses streaming right now. The score is a way to sort accounts for review, never a verdict, and the inputs are listed in every match." + review,
		Params: []ParamDef{
			{Key: "min_score", Label: "Alert from score", Type: ParamInt, Min: 1, Max: 100, Default: 60.0, Unit: "points",
				Description: fmt.Sprintf("The rule fires when an account's score is at least this. Score = min(%d, %d x (addresses - 1)) + min(%d, %d x (devices - 1)) + min(%d, %d x (addresses streaming now - 1)).",
					scoreAddrCap, scoreAddrStep, scoreDevCap, scoreDevStep, scoreSimCap, scoreSimStep)},
			withDefault(window, 10080.0), linked,
		},
		Filters: filters, Exceptions: allExceptions, Actions: []ActionKind{ActNotify}, Hold: true, Replay: ReplayPlays,
		DefaultCooldownSeconds: 24 * 3600, RequiresCapability: []string{"remote_address"},
		ReplayNote: "Replayed from the address and device recorded with each play; plays without an address add nothing to the address parts.",
		Note:       "Parts that need an address are zero for servers that do not report client addresses. Addresses are never written to the rules log or to notifications; only their number is.",
		Evaluate:   evalSharingScore,
	})
}

func withDefault(p ParamDef, def float64) ParamDef {
	p.Default = def
	return p
}

// windowSessions returns the live sessions that pass the rule's filters plus
// the recent plays that started inside the window and pass them, each once.
// The second result is the set of keys of the live ones.
func windowSessions(r *Rule, w *World) ([]Session, map[string]bool) {
	from := w.Now.Add(-minutesParam(r, "window_minutes"))
	seen := map[string]bool{}
	live := map[string]bool{}
	var out []Session
	for _, s := range w.Sessions {
		if !r.counts(s) || seen[s.key()] {
			continue
		}
		seen[s.key()] = true
		live[s.key()] = true
		out = append(out, s)
	}
	for _, s := range w.Recent {
		if s.StartedAt.Before(from) || s.StartedAt.After(w.Now) || !r.counts(s) || seen[s.key()] {
			continue
		}
		seen[s.key()] = true
		out = append(out, s)
	}
	return out, live
}

func deviceKey(s Session) string {
	if s.DeviceID != "" {
		return "id:" + s.DeviceID
	}
	if s.DeviceName != "" {
		return "name:" + strings.ToLower(s.DeviceName)
	}
	return ""
}

func distinctAddresses(list []Session) int {
	set := map[string]bool{}
	for _, s := range list {
		if s.Address != "" {
			set[s.Address] = true
		}
	}
	return len(set)
}

func distinctDevices(list []Session) int {
	set := map[string]bool{}
	for _, s := range list {
		if k := deviceKey(s); k != "" {
			set[k] = true
		}
	}
	return len(set)
}

func windowText(r *Rule) string { return minutes(minutesParam(r, "window_minutes")) }

func evalDistinctAddresses(r *Rule, w *World) []Match {
	max := r.Params.Int("max_addresses")
	across := r.Params.Bool("across_linked")
	list, _ := windowSessions(r, w)
	var out []Match
	for _, g := range groupBy(list, func(s Session) (string, string, bool) { return subjectOf(s, across, w) }) {
		n := distinctAddresses(g.list)
		if n <= max {
			continue
		}
		oldestFirst(g.list)
		out = append(out, Match{SubjectKey: g.key, Subject: g.label, ServerID: g.serverID(), Value: float64(n), Threshold: float64(max),
			Unit: "addresses", Summary: fmt.Sprintf("%s played from %d different network addresses in the last %s (more than %d). For review only: VPNs, mobile networks, travel and changing addresses look the same, so this is not evidence of account sharing.",
				g.label, n, windowText(r), max),
			Sessions: capSessions(g.list), Targets: []Session{}})
	}
	return out
}

func evalDistinctDevices(r *Rule, w *World) []Match {
	max := r.Params.Int("max_devices")
	across := r.Params.Bool("across_linked")
	list, _ := windowSessions(r, w)
	var out []Match
	for _, g := range groupBy(list, func(s Session) (string, string, bool) { return subjectOf(s, across, w) }) {
		n := distinctDevices(g.list)
		if n <= max {
			continue
		}
		oldestFirst(g.list)
		out = append(out, Match{SubjectKey: g.key, Subject: g.label, ServerID: g.serverID(), Value: float64(n), Threshold: float64(max),
			Unit: "devices", Summary: fmt.Sprintf("%s played from %d different devices in the last %s (more than %d). For review only: new phones, shared TVs and browsers add devices without any sharing.",
				g.label, n, windowText(r), max),
			Sessions: capSessions(g.list), Targets: []Session{}})
	}
	return out
}

func stepScore(n, step, limit int) int {
	if n <= 1 {
		return 0
	}
	if p := step * (n - 1); p < limit {
		return p
	}
	return limit
}

func evalSharingScore(r *Rule, w *World) []Match {
	min := r.Params.Int("min_score")
	across := r.Params.Bool("across_linked")
	list, live := windowSessions(r, w)
	var out []Match
	for _, g := range groupBy(list, func(s Session) (string, string, bool) { return subjectOf(s, across, w) }) {
		var now []Session
		for _, s := range g.list {
			if live[s.key()] {
				now = append(now, s)
			}
		}
		addrs, devs, sim := distinctAddresses(g.list), distinctDevices(g.list), distinctAddresses(now)
		pa, pd, ps := stepScore(addrs, scoreAddrStep, scoreAddrCap), stepScore(devs, scoreDevStep, scoreDevCap), stepScore(sim, scoreSimStep, scoreSimCap)
		score := pa + pd + ps
		if score < min {
			continue
		}
		oldestFirst(g.list)
		out = append(out, Match{SubjectKey: g.key, Subject: g.label, ServerID: g.serverID(), Value: float64(score), Threshold: float64(min),
			Unit: "points", Summary: fmt.Sprintf("%s has a sharing score of %d of 100 (alert from %d): %d %s in the last %s = %d, %d %s = %d, %d %s streaming now = %d. A score only helps order accounts for review and is not evidence of account sharing: VPNs, travel and household devices raise it too.",
				g.label, score, min, addrs, plural(addrs, "address", "addresses"), windowText(r), pa, devs, plural(devs, "device", "devices"), pd,
				sim, plural(sim, "address", "addresses"), ps),
			Sessions: capSessions(g.list), Targets: []Session{}})
	}
	return out
}
