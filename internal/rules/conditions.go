package rules

import (
	"fmt"
	"sort"
	"strings"
)

// Built-in conditions. Each only uses data Waywatch already observes: live
// session snapshots, recorded plays and server reachability.
const (
	CondConcurrentStreams   ConditionKind = "concurrent_streams"
	CondServerTranscodes    ConditionKind = "server_transcodes"
	CondServerBandwidth     ConditionKind = "server_bandwidth"
	CondRepeatedTranscoding ConditionKind = "repeated_transcoding"
	CondServerOffline       ConditionKind = "server_offline"
	CondConcurrentAddresses ConditionKind = "concurrent_addresses"
)

var (
	sessionFilters = []string{FilterServers, FilterUsers, FilterClients, FilterDevices, FilterLibraries, FilterItemTypes}
	allExceptions  = []string{ExceptUsers, ExceptDevices, ExceptClients, ExceptIPRanges}
)

func init() {
	Register(ConditionDef{
		Kind: CondConcurrentStreams, Name: "Too many concurrent streams", Category: "playback", Available: true, Subject: "user",
		Description: "A media user has more simultaneous sessions than allowed. With linked accounts, the sessions of every account linked to the same person are counted together.",
		Params: []ParamDef{
			{Key: "max_streams", Label: "Maximum streams", Type: ParamInt, Min: 1, Max: 100, Default: 2.0, Unit: "streams",
				Description: "The rule fires when a user has more sessions than this."},
			{Key: "include_paused", Label: "Count paused sessions", Type: ParamBool, Default: true,
				Description: "Paused sessions still hold a stream slot on most servers."},
			{Key: "across_linked", Label: "Combine linked accounts", Type: ParamBool, Default: false,
				Description: "Count the sessions of accounts an administrator linked to the same person together, across servers. Unlinked accounts are counted per server."},
		},
		Filters: sessionFilters, Exceptions: allExceptions, Actions: []ActionKind{ActNotify, ActMessage, ActStop},
		Hold: true, Replay: ReplayPlays, DefaultCooldownSeconds: 600,
		ReplayNote: "Replayed from recorded plays. Plays shorter than the minimum recorded length are not in history and are not counted.",
		Note:       "Stop acts on the newest sessions beyond the limit; the oldest sessions keep playing.",
		Evaluate:   evalConcurrentStreams,
	})
	Register(ConditionDef{
		Kind: CondServerTranscodes, Name: "Too many transcodes on a server", Category: "server", Available: true, Subject: "server",
		Description: "The number of transcoding sessions on a server is above the limit.",
		Params: []ParamDef{
			{Key: "max_transcodes", Label: "Maximum transcodes", Type: ParamInt, Min: 0, Max: 1000, Default: 2.0, Unit: "transcodes",
				Description: "The rule fires when a server has more transcoding sessions than this."},
			{Key: "include_paused", Label: "Count paused sessions", Type: ParamBool, Default: true,
				Description: "Paused transcodes may still hold transcoder resources."},
		},
		Filters: sessionFilters, Exceptions: allExceptions, Actions: []ActionKind{ActNotify, ActMessage, ActStop},
		Hold: true, Replay: ReplayPlays, DefaultCooldownSeconds: 900,
		ReplayNote: "Replayed from recorded plays using each play's last recorded playback method, so a play that switched method part-way is counted by its final method.",
		Note:       "Message and stop act on the newest transcoding sessions beyond the limit.",
		Evaluate:   evalServerTranscodes,
	})
	Register(ConditionDef{
		Kind: CondServerBandwidth, Name: "Streaming bandwidth above a limit", Category: "server", Available: true, Subject: "server",
		Description: "The summed bitrate of playing sessions on a server is above the limit. Uses the bitrate each server reports for the delivered (or source) stream: an estimate, not a measurement.",
		Params: []ParamDef{
			{Key: "max_mbps", Label: "Maximum bandwidth", Type: ParamFloat, Min: 0.1, Max: 1_000_000, Unit: "Mbit/s",
				Description: "The rule fires when the estimated total is above this."},
		},
		Filters: sessionFilters, Exceptions: allExceptions, Actions: []ActionKind{ActNotify},
		Hold: true, Replay: ReplayPlays, DefaultCooldownSeconds: 900,
		ReplayNote: "Replayed from the delivered (or source) bitrate recorded with each play.",
		Evaluate:   evalServerBandwidth,
	})
	Register(ConditionDef{
		Kind: CondRepeatedTranscoding, Name: "Repeated transcoding", Category: "playback", Available: true, Subject: "user or user + client",
		Description: "A user (or a user's client app) caused at least the given number of transcoded plays within the time window. Useful to tell someone their app or settings force transcoding.",
		Params: []ParamDef{
			{Key: "min_plays", Label: "Transcoded plays", Type: ParamInt, Min: 2, Max: 100, Default: 3.0, Unit: "plays",
				Description: "The rule fires when at least this many transcoded plays happen within the window."},
			{Key: "window_minutes", Label: "Window", Type: ParamInt, Min: 5, Max: 1440, Default: 60.0, Unit: "minutes",
				Description: "How far back plays are counted (at most 24 hours)."},
			{Key: "per", Label: "Count per", Type: ParamEnum, Default: "user",
				Options:     []Option{{"user", "User"}, {"user_client", "User and client app"}},
				Description: "Count all of a user's transcodes together, or separately for each client app."},
			{Key: "reasons", Label: "Only these transcode reasons", Type: ParamList,
				Description: "Provider transcode reason codes (for example ContainerNotSupported). A play counts when any of its reasons contains one of these (case-insensitive). Empty counts every transcode."},
		},
		Filters: sessionFilters, Exceptions: allExceptions, Actions: []ActionKind{ActNotify, ActMessage, ActStop},
		Replay: ReplayPlays, DefaultCooldownSeconds: 3600,
		ReplayNote: "Replayed from recorded plays whose last recorded method was transcode.",
		Note:       "Message and stop act on the subject's sessions that are transcoding right now; if none is live, only notify runs.",
		Evaluate:   evalRepeatedTranscoding,
	})
	Register(ConditionDef{
		Kind: CondServerOffline, Name: "Server offline for too long", Category: "server", Available: true, Subject: "server",
		Description: "Waywatch has not been able to reach a server for longer than the given time. A server counts as offline after two failed polls in a row.",
		Params: []ParamDef{
			{Key: "offline_minutes", Label: "Offline for at least", Type: ParamInt, Min: 1, Max: 10080, Default: 10.0, Unit: "minutes",
				Description: "The rule fires once the server has been offline this long."},
		},
		Filters: []string{FilterServers}, Actions: []ActionKind{ActNotify},
		Replay: ReplayServerChecks, DefaultCooldownSeconds: 3600,
		ReplayNote: "Replayed from Waywatch's recorded reachability checks. Times between polls are approximate (polls back off while a server is down).",
		Evaluate:   evalServerOffline,
	})
	Register(ConditionDef{
		Kind: CondConcurrentAddresses, Name: "Several network addresses at once (observation)", Category: "playback", Available: true,
		Subject: "user", Observation: true,
		Description: "A user is streaming from more different IP addresses at the same time than the given number. This is an observation for a person to review, not a verdict: VPNs, mobile networks, carrier NAT and changing addresses produce the same pattern. It can only notify.",
		Params: []ParamDef{
			{Key: "max_addresses", Label: "Maximum addresses", Type: ParamInt, Min: 1, Max: 50, Default: 1.0, Unit: "addresses",
				Description: "The rule fires when a user's simultaneous sessions come from more different addresses than this."},
			{Key: "across_linked", Label: "Combine linked accounts", Type: ParamBool, Default: false,
				Description: "Count the sessions of accounts linked to the same person together."},
		},
		Filters: []string{FilterServers, FilterUsers, FilterClients, FilterDevices}, Exceptions: allExceptions,
		Actions: []ActionKind{ActNotify}, Hold: true, Replay: ReplayPlays, DefaultCooldownSeconds: 3600,
		RequiresCapability: []string{"remote_address"},
		ReplayNote:         "Replayed from the address recorded with each play; history whose addresses were anonymized or removed is not counted.",
		Note:               "Addresses are never written to the rules log or to notifications; only their number is.",
		Evaluate:           evalConcurrentAddresses,
	})

	// Conditions from other subsystems. They are listed so the editor can
	// explain why they cannot be chosen yet; the module that provides the
	// data registers an available condition under its own kind.
	for _, c := range []struct{ kind, name, reason string }{
		{"host_cpu", "Host CPU utilization", "Needs host metrics from infrastructure agents, which do not feed the rules engine yet."},
		{"host_memory", "Host memory utilization", "Needs host metrics from infrastructure agents, which do not feed the rules engine yet."},
		{"disk_space", "Low disk space", "Needs disk metrics from infrastructure agents, which do not feed the rules engine yet."},
		{"probe_failures", "Monitoring probe failures", "Needs remote probe results, which do not feed the rules engine yet."},
	} {
		Register(ConditionDef{Kind: ConditionKind(c.kind), Name: c.name, Category: "infrastructure", Reason: c.reason})
	}
}

// subjectOf groups sessions by media user, or by linked person.
func subjectOf(s Session, acrossLinked bool, w *World) (key, label string, person bool) {
	if acrossLinked {
		if p, ok := w.person(s.ServerID, s.UserID); ok {
			return fmt.Sprintf("person:%d", p.ID), p.Name + " (linked accounts)", true
		}
	}
	uid := s.UserID
	if uid == "" {
		uid = "name:" + strings.ToLower(s.UserName)
	}
	return fmt.Sprintf("server:%d:user:%s", s.ServerID, uid), fmt.Sprintf("%s on %s", s.UserName, w.serverName(s.ServerID)), false
}

type group struct {
	key, label string
	person     bool
	list       []Session
}

func (g *group) serverID() int64 {
	if len(g.list) == 0 {
		return 0
	}
	id := g.list[0].ServerID
	for _, s := range g.list[1:] {
		if s.ServerID != id {
			return 0
		}
	}
	return id
}

func groupBy(list []Session, keyOf func(Session) (string, string, bool)) []*group {
	idx := map[string]*group{}
	var out []*group
	for _, s := range list {
		k, l, p := keyOf(s)
		g := idx[k]
		if g == nil {
			g = &group{key: k, label: l, person: p}
			idx[k] = g
			out = append(out, g)
		}
		g.list = append(g.list, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	return out
}

// oldestFirst sorts sessions by start time (ties by session id) so "the
// newest beyond the limit" is well defined.
func oldestFirst(list []Session) {
	sort.SliceStable(list, func(i, j int) bool {
		if !list[i].StartedAt.Equal(list[j].StartedAt) {
			return list[i].StartedAt.Before(list[j].StartedAt)
		}
		return list[i].SessionID < list[j].SessionID
	})
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func liveCounted(r *Rule, w *World, includePaused bool) []Session {
	var out []Session
	for _, s := range w.Sessions {
		if !includePaused && s.State == "paused" {
			continue
		}
		if r.counts(s) {
			out = append(out, s)
		}
	}
	return out
}

func evalConcurrentStreams(r *Rule, w *World) []Match {
	max := r.Params.Int("max_streams")
	across := r.Params.Bool("across_linked")
	list := liveCounted(r, w, r.Params.Bool("include_paused"))
	var out []Match
	for _, g := range groupBy(list, func(s Session) (string, string, bool) { return subjectOf(s, across, w) }) {
		n := len(g.list)
		if n <= max {
			continue
		}
		oldestFirst(g.list)
		out = append(out, Match{SubjectKey: g.key, Subject: g.label, ServerID: g.serverID(), Value: float64(n), Threshold: float64(max),
			Unit: "streams", Summary: fmt.Sprintf("%s has %d concurrent %s (limit %d).", g.label, n, plural(n, "stream", "streams"), max),
			Sessions: capSessions(g.list), Targets: capSessions(g.list[max:])})
	}
	return out
}

func evalServerTranscodes(r *Rule, w *World) []Match {
	max := r.Params.Int("max_transcodes")
	var tc []Session
	for _, s := range liveCounted(r, w, r.Params.Bool("include_paused")) {
		if s.Method == "transcode" {
			tc = append(tc, s)
		}
	}
	var out []Match
	for _, g := range groupBy(tc, func(s Session) (string, string, bool) {
		return fmt.Sprintf("server:%d", s.ServerID), w.serverName(s.ServerID), false
	}) {
		n := len(g.list)
		if n <= max {
			continue
		}
		oldestFirst(g.list)
		out = append(out, Match{SubjectKey: g.key, Subject: g.label, ServerID: g.list[0].ServerID, Value: float64(n), Threshold: float64(max),
			Unit: "transcodes", Summary: fmt.Sprintf("%s is transcoding %d %s (limit %d).", g.label, n, plural(n, "session", "sessions"), max),
			Sessions: capSessions(g.list), Targets: capSessions(g.list[max:])})
	}
	return out
}

func evalServerBandwidth(r *Rule, w *World) []Match {
	limit := r.Params.Float("max_mbps")
	var playing []Session
	for _, s := range liveCounted(r, w, false) {
		if s.State != "paused" {
			playing = append(playing, s)
		}
	}
	var out []Match
	for _, g := range groupBy(playing, func(s Session) (string, string, bool) {
		return fmt.Sprintf("server:%d", s.ServerID), w.serverName(s.ServerID), false
	}) {
		var bps int64
		for _, s := range g.list {
			bps += s.BitrateBPS
		}
		mbps := float64(bps) / 1e6
		if mbps <= limit {
			continue
		}
		sort.SliceStable(g.list, func(i, j int) bool { return g.list[i].BitrateBPS > g.list[j].BitrateBPS })
		out = append(out, Match{SubjectKey: g.key, Subject: g.label, ServerID: g.list[0].ServerID, Value: round1(mbps), Threshold: limit,
			Unit: "Mbit/s", Summary: fmt.Sprintf("Estimated streaming bitrate on %s is %.1f Mbit/s across %d playing %s (limit %s Mbit/s).",
				g.label, mbps, len(g.list), plural(len(g.list), "session", "sessions"), fmtNum(limit)),
			Sessions: capSessions(g.list), Targets: []Session{}})
	}
	return out
}

func round1(v float64) float64 { return float64(int64(v*10+0.5)) / 10 }

func reasonMatches(want, have []string) bool {
	if len(want) == 0 {
		return true
	}
	for _, h := range have {
		for _, w := range want {
			if strings.Contains(strings.ToLower(h), strings.ToLower(w)) {
				return true
			}
		}
	}
	return false
}

func evalRepeatedTranscoding(r *Rule, w *World) []Match {
	min := r.Params.Int("min_plays")
	window := minutesParam(r, "window_minutes")
	perClient := r.Params.String("per") == "user_client"
	reasons := r.Params.Strings("reasons")
	from := w.Now.Add(-window)
	keyOf := func(s Session) (string, string, bool) {
		k, l, _ := subjectOf(s, false, w)
		if perClient {
			return k + ":client:" + strings.ToLower(s.Client), fmt.Sprintf("%s using %s", l, s.Client), false
		}
		return k, l, false
	}
	var recent []Session
	for _, s := range w.Transcoded {
		if s.StartedAt.After(from) && !s.StartedAt.After(w.Now) && r.counts(s) && reasonMatches(reasons, s.Reasons) {
			recent = append(recent, s)
		}
	}
	// Live transcoding sessions of each subject are the targets.
	live := map[string][]Session{}
	for _, s := range w.Sessions {
		if s.Method == "transcode" && r.counts(s) && reasonMatches(reasons, s.Reasons) {
			k, _, _ := keyOf(s)
			live[k] = append(live[k], s)
		}
	}
	var out []Match
	for _, g := range groupBy(recent, keyOf) {
		n := len(g.list)
		if n < min {
			continue
		}
		oldestFirst(g.list)
		targets := live[g.key]
		oldestFirst(targets)
		out = append(out, Match{SubjectKey: g.key, Subject: g.label, ServerID: g.serverID(), Value: float64(n), Threshold: float64(min),
			Unit: "transcoded plays", Summary: fmt.Sprintf("%s caused %d transcoded %s in the last %s (threshold %d).",
				g.label, n, plural(n, "play", "plays"), minutes(window), min),
			Sessions: capSessions(g.list), Targets: capSessions(targets)})
	}
	return out
}

func evalServerOffline(r *Rule, w *World) []Match {
	need := minutesParam(r, "offline_minutes")
	ids := make([]int64, 0, len(w.Servers))
	for id := range w.Servers {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	var out []Match
	for _, id := range ids {
		s := w.Servers[id]
		if !r.serverAllowed(id) || s.Status != "offline" || s.OfflineSince.IsZero() {
			continue
		}
		down := w.Now.Sub(s.OfflineSince)
		if down < need {
			continue
		}
		out = append(out, Match{SubjectKey: fmt.Sprintf("server:%d", id), Subject: w.serverName(id), ServerID: id,
			Value: float64(int(down.Minutes())), Threshold: need.Minutes(), Unit: "minutes",
			Summary:  fmt.Sprintf("%s has been unreachable for %s (threshold %s).", w.serverName(id), minutes(down), minutes(need)),
			Sessions: []Session{}, Targets: []Session{}})
	}
	return out
}

func evalConcurrentAddresses(r *Rule, w *World) []Match {
	max := r.Params.Int("max_addresses")
	across := r.Params.Bool("across_linked")
	var withAddr []Session
	for _, s := range liveCounted(r, w, true) {
		if s.Address != "" {
			withAddr = append(withAddr, s)
		}
	}
	var out []Match
	for _, g := range groupBy(withAddr, func(s Session) (string, string, bool) { return subjectOf(s, across, w) }) {
		addrs := map[string]bool{}
		for _, s := range g.list {
			addrs[s.Address] = true
		}
		n := len(addrs)
		if n <= max {
			continue
		}
		oldestFirst(g.list)
		out = append(out, Match{SubjectKey: g.key, Subject: g.label, ServerID: g.serverID(), Value: float64(n), Threshold: float64(max),
			Unit: "addresses", Summary: fmt.Sprintf("%s is streaming from %d different network addresses at once (more than %d). For review only: VPNs, mobile networks and changing addresses look the same, so this is not evidence of account sharing.",
				g.label, n, max),
			Sessions: capSessions(g.list), Targets: []Session{}})
	}
	return out
}
