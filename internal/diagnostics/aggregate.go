package diagnostics

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// PlayRow is one play with the per-play counts used by aggregate rules.
type PlayRow struct {
	Play
	Stalls        int      `json:"stalls"`
	Gaps          int      `json:"gaps"`
	MethodChanges int      `json:"method_changes"`
	Samples       *Samples `json:"-"`
}

// ServerAvailability summarizes one server's reachability in the window.
type ServerAvailability struct {
	ServerID         int64  `json:"server_id"`
	ServerName       string `json:"server_name"`
	Checks           int    `json:"checks"`
	Failed           int    `json:"failed"`
	Incidents        int    `json:"incidents"`
	InterruptedPlays int    `json:"interrupted_plays"`
}

// Aggregate thresholds.
const (
	minGroupPlays   = 3    // plays with the condition before a group is reported
	minStallShare   = 0.25 // share of a device's plays with suspected stalls
	maxExamplePlays = 20
)

func pct(n, d int) string {
	if d == 0 {
		return "0%"
	}
	return fmt.Sprintf("%.0f%%", float64(n)/float64(d)*100)
}

func examples(ids []int64) []int64 {
	if len(ids) > maxExamplePlays {
		return ids[:maxExamplePlays]
	}
	return ids
}

type counter map[string]int

func (c counter) top(n int) string {
	type kv struct {
		k string
		v int
	}
	var list []kv
	for k, v := range c {
		if k == "" {
			k = "not reported"
		}
		list = append(list, kv{k, v})
	}
	slices.SortFunc(list, func(a, b kv) int {
		if c := cmp.Compare(b.v, a.v); c != 0 {
			return c
		}
		return strings.Compare(a.k, b.k)
	})
	var parts []string
	for i, x := range list {
		if i == n {
			break
		}
		parts = append(parts, fmt.Sprintf("%s (%d)", x.k, x.v))
	}
	return strings.Join(parts, ", ")
}

func slowNotAhead(s *Samples) bool {
	return s != nil && s.SlowSamples >= 2 && (s.MinLeadMS == nil || *s.MinLeadMS < LeadAheadMS)
}

func deviceKey(p *Play) string {
	if p.DeviceID != nil {
		return fmt.Sprintf("%d|id:%d", p.ServerID, *p.DeviceID)
	}
	return fmt.Sprintf("%d|name:%s|%s", p.ServerID, p.DeviceName, p.Client)
}

// AnalyzeAggregate applies the rules that need many plays.
func AnalyzeAggregate(rows []PlayRow, avail []ServerAvailability) []Finding {
	var out []Finding

	// Repeated suspected stalls on one device.
	type group struct {
		play                        *Play
		total, stalled              int
		stalledRemote, stalledTrans int
		ids                         []int64
	}
	groups := map[string]*group{}
	serverTotals := map[int64][2]int{} // plays, stalled
	for i := range rows {
		r := &rows[i]
		g := groups[deviceKey(&r.Play)]
		if g == nil {
			g = &group{play: &r.Play}
			groups[deviceKey(&r.Play)] = g
		}
		g.total++
		st := serverTotals[r.ServerID]
		st[0]++
		if r.Stalls > 0 {
			g.stalled++
			st[1]++
			g.ids = append(g.ids, r.ID)
			if r.IsRemote != nil && *r.IsRemote {
				g.stalledRemote++
			}
			if isTranscoding(&r.Play) {
				g.stalledTrans++
			}
		}
		serverTotals[r.ServerID] = st
	}
	for _, k := range slices.Sorted(maps.Keys(groups)) {
		g := groups[k]
		if g.stalled < minGroupPlays || float64(g.stalled)/float64(g.total) < minStallShare {
			continue
		}
		st := serverTotals[g.play.ServerID]
		otherPlays, otherStalled := st[0]-g.total, st[1]-g.stalled
		ev := []Evidence{
			{Label: "Plays with suspected stalls", Value: fmt.Sprintf("%d of %d (%s)", g.stalled, g.total, pct(g.stalled, g.total)), Source: "play_event"},
			{Label: "Other devices on this server", Value: fmt.Sprintf("%d of %d plays (%s)", otherStalled, otherPlays, pct(otherStalled, otherPlays)), Source: "play_event"},
			{Label: "Stalled plays on a remote connection", Value: fmt.Sprintf("%d of %d", g.stalledRemote, g.stalled), Source: "play"},
			{Label: "Stalled plays that were converted", Value: fmt.Sprintf("%d of %d", g.stalledTrans, g.stalled), Source: "play"},
		}
		summary := "Plays on this device repeatedly stopped advancing while the server reported them as playing."
		if otherPlays >= minGroupPlays && float64(otherStalled)/float64(otherPlays) < float64(g.stalled)/float64(g.total)/2 {
			summary += " Other devices on the same server show this much less often, so the device, its app or its network path are worth checking first."
		} else {
			summary += " Other devices on the same server show it too, so the cause may be shared."
		}
		summary += " This is not confirmed buffering."
		out = append(out, Finding{Code: "repeated_stalls_device", Category: CatBuffering, Severity: SevWarning, Confidence: Suspected,
			Title:    fmt.Sprintf("Repeated suspected stalls on %s", firstNonEmpty(strings.TrimSpace(g.play.DeviceName+" · "+g.play.Client), "one device")),
			Summary:  summary,
			Caveat:   "None of the supported media servers report client-side buffering; stalls are inferred from server-reported positions.",
			Evidence: ev, PlayIDs: examples(g.ids), ServerID: g.play.ServerID})
	}

	// Client format support, per client application.
	type compat struct {
		plays, video int
		reasons      counter
		codecs       counter
		ids          []int64
	}
	compatByClient := map[string]*compat{}
	var bitrateIDs, burnIDs []int64
	bitrateRemote := 0
	burnFormats, burnClients := counter{}, counter{}
	directFail := map[string][]int64{}
	for i := range rows {
		r := &rows[i]
		if rs := reasonsOf(r.Reasons, rcCodec); len(rs) > 0 {
			c := compatByClient[r.Client]
			if c == nil {
				c = &compat{reasons: counter{}, codecs: counter{}}
				compatByClient[r.Client] = c
			}
			c.plays++
			if r.VideoDecision == "transcode" {
				c.video++
			}
			for _, x := range rs {
				c.reasons[x]++
			}
			c.codecs[r.SourceVideoCodec+"/"+r.SourceAudioCodec+" in "+orUnknown(r.Container)]++
			c.ids = append(c.ids, r.ID)
		}
		if len(reasonsOf(r.Reasons, rcBitrate)) > 0 {
			bitrateIDs = append(bitrateIDs, r.ID)
			if r.IsRemote != nil && *r.IsRemote {
				bitrateRemote++
			}
		}
		if r.SubtitleBurnIn != nil && *r.SubtitleBurnIn && r.VideoDecision == "transcode" {
			burnIDs = append(burnIDs, r.ID)
			burnFormats[r.SubtitleCodec]++
			burnClients[r.Client]++
		}
		if len(reasonsOf(r.Reasons, rcDirectFail)) > 0 {
			directFail[r.Client] = append(directFail[r.Client], r.ID)
		}
	}
	for _, client := range slices.Sorted(maps.Keys(compatByClient)) {
		c := compatByClient[client]
		if c.plays < minGroupPlays {
			continue
		}
		sev := SevInfo
		if c.video > 0 {
			sev = SevWarning
		}
		out = append(out, Finding{Code: "client_unsupported_formats", Category: CatCompatibility, Severity: sev, Confidence: Confirmed,
			Title:   fmt.Sprintf("%s often needs a conversion", orUnknown(client)),
			Summary: "The server repeatedly reported that this client app could not play the source format directly.",
			Evidence: []Evidence{
				{Label: "Plays converted for format support", Value: fmt.Sprint(c.plays), Source: "reason_code"},
				{Label: "Of which video was re-encoded", Value: fmt.Sprint(c.video), Source: "play"},
				{Label: "Most common reasons", Value: c.reasons.top(4), Source: "reason_code"},
				{Label: "Most common sources (video/audio in container)", Value: c.codecs.top(3), Source: "play"},
			}, PlayIDs: examples(c.ids)})
	}
	if len(bitrateIDs) >= minGroupPlays {
		out = append(out, Finding{Code: "bitrate_limited_plays", Category: CatBitrate, Severity: SevWarning, Confidence: Confirmed,
			Title:   "Plays converted to fit a bitrate limit",
			Summary: "The server reported a bitrate limit as the reason for converting these plays. The limit may be a client quality setting, a server-side remote or per-user limit, or the client's bandwidth estimate.",
			Evidence: []Evidence{
				{Label: "Plays", Value: fmt.Sprintf("%d of %d (%s)", len(bitrateIDs), len(rows), pct(len(bitrateIDs), len(rows))), Source: "reason_code"},
				{Label: "On a remote connection", Value: fmt.Sprintf("%d of %d", bitrateRemote, len(bitrateIDs)), Source: "play"},
			}, PlayIDs: examples(bitrateIDs)})
	}
	if len(burnIDs) >= 2 {
		out = append(out, Finding{Code: "subtitle_burn_in_plays", Category: CatSubtitles, Severity: SevWarning, Confidence: Confirmed,
			Title:   "Subtitle burn-in forced video transcodes",
			Summary: "The server burned subtitles into the picture for these plays, which always requires a full video transcode.",
			Evidence: []Evidence{
				{Label: "Plays", Value: fmt.Sprint(len(burnIDs)), Source: "play"},
				{Label: "Subtitle formats", Value: burnFormats.top(4), Source: "play"},
				{Label: "Clients", Value: burnClients.top(4), Source: "play"},
			}, PlayIDs: examples(burnIDs)})
	}
	for _, client := range slices.Sorted(maps.Keys(directFail)) {
		ids := directFail[client]
		if len(ids) < 2 {
			continue
		}
		out = append(out, Finding{Code: "direct_play_failures", Category: CatCompatibility, Severity: SevWarning, Confidence: Confirmed,
			Title:    fmt.Sprintf("Direct play failed repeatedly on %s", orUnknown(client)),
			Summary:  "The server reported that direct play failed and it fell back to converting. It does not report why.",
			Evidence: []Evidence{{Label: "Plays", Value: fmt.Sprint(len(ids)), Source: "reason_code"}}, PlayIDs: examples(ids)})
	}

	// Slow transcodes per server.
	type slow struct {
		name           string
		sampled, plays int
		hw             counter
		maxCPU         *float64
		stalled        int
		ids            []int64
	}
	slowBy := map[int64]*slow{}
	for i := range rows {
		r := &rows[i]
		if r.Samples == nil || r.Samples.SpeedSamples == 0 {
			continue
		}
		s := slowBy[r.ServerID]
		if s == nil {
			s = &slow{name: r.ServerName, hw: counter{}}
			slowBy[r.ServerID] = s
		}
		s.sampled++
		if !slowNotAhead(r.Samples) {
			continue
		}
		s.plays++
		s.ids = append(s.ids, r.ID)
		s.hw[firstNonEmpty(r.Samples.HWAccel, r.HWAccel, "none reported")]++
		if r.Samples.MaxCPU != nil && (s.maxCPU == nil || *r.Samples.MaxCPU > *s.maxCPU) {
			v := *r.Samples.MaxCPU
			s.maxCPU = &v
		}
		if r.Stalls > 0 {
			s.stalled++
		}
	}
	for _, id := range slices.Sorted(maps.Keys(slowBy)) {
		s := slowBy[id]
		if s.plays == 0 {
			continue
		}
		conf, sev := Suspected, SevInfo
		if s.plays >= 2 {
			conf, sev = Likely, SevWarning
		}
		ev := []Evidence{
			{Label: "Converted plays with repeated below-real-time samples", Value: fmt.Sprintf("%d of %d with speed data", s.plays, s.sampled), Source: "transcode_sample"},
			{Label: "Hardware acceleration", Value: s.hw.top(3), Source: "transcode_sample"},
			{Label: "Of those, plays with suspected stalls", Value: fmt.Sprint(s.stalled), Source: "play_event"},
		}
		if s.maxCPU != nil {
			ev = append(ev, Evidence{Label: "Highest transcoder CPU", Value: fmt.Sprintf("%.0f%%", *s.maxCPU), Source: "transcode_sample"})
		}
		out = append(out, Finding{Code: "slow_transcodes", Category: CatTranscoding, Severity: sev, Confidence: conf,
			Title:    fmt.Sprintf("Transcoding on %s was slower than real time", orUnknown(s.name)),
			Summary:  "The transcoder on this server repeatedly ran below real-time speed without a comfortable lead over playback. Server resources or the encoder settings may be the limit.",
			Caveat:   "Speed is derived from what the server reports; Silo does not report it.",
			Evidence: ev, PlayIDs: examples(s.ids), ServerID: id})
	}

	// Reachability.
	for _, a := range avail {
		if a.Failed == 0 && a.InterruptedPlays == 0 {
			continue
		}
		sev := SevWarning
		if a.InterruptedPlays > 0 {
			sev = SevProblem
		}
		out = append(out, Finding{Code: "server_unreachable_window", Category: CatAvailability, Severity: sev, Confidence: Confirmed,
			Title:   fmt.Sprintf("Waywatch could not always reach %s", orUnknown(a.ServerName)),
			Summary: "Some of Waywatch's polls of this server failed in the selected period.",
			Caveat:  "Observed from the Waywatch host; viewers may have been affected differently.",
			Evidence: []Evidence{
				{Label: "Failed polls", Value: fmt.Sprintf("%d of %d", a.Failed, a.Checks), Source: "server_check"},
				{Label: "Incidents", Value: fmt.Sprint(a.Incidents), Source: "incident"},
				{Label: "Plays ended because the server was unreachable", Value: fmt.Sprint(a.InterruptedPlays), Source: "play"},
			}, ServerID: a.ServerID})
	}

	SortFindings(out)
	return out
}
