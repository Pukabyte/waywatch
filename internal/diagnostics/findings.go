// Package diagnostics analyses playback data Waywatch already records and
// runs bounded, administrator-configured network tests.
//
// Analysis rules (also documented in docs/diagnostics.md):
//
//   - Every finding carries its evidence and a confidence class.
//     Confirmed: the fact was reported directly by the media server, or
//     observed directly by Waywatch (for example a failed poll). Likely:
//     several independent signals agree. Suspected: one indirect signal.
//   - Server-reported playback state is never treated as proof of client
//     buffering. A session reported as playing whose position stops
//     advancing is a suspected stall, never confirmed buffering.
//   - Findings describe what was observed. They never blame the client, the
//     viewer's network or the server unless the evidence names that cause
//     (for example a transcode reason code reported by the server).
//   - Reachability is measured from the Waywatch host and is labelled so.
package diagnostics

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Confidence classes.
const (
	Confirmed = "confirmed"
	Likely    = "likely"
	Suspected = "suspected"
)

// Severities.
const (
	SevInfo    = "info"
	SevWarning = "warning"
	SevProblem = "problem"
)

// Categories (spec §14 diagnostic categories that Waywatch can evaluate).
const (
	CatTranscoding   = "transcoding_bottleneck"
	CatCompatibility = "client_compatibility"
	CatSubtitles     = "subtitle_burn_in"
	CatBitrate       = "bitrate_limit"
	CatBuffering     = "suspected_buffering"
	CatAvailability  = "server_availability"
	CatDataQuality   = "data_quality"
	CatPlayback      = "playback_changes"
)

// Evidence is one supporting fact.
type Evidence struct {
	Label  string `json:"label"`
	Value  string `json:"value"`
	Source string `json:"source"` // play, play_event, server_check, transcode_sample, incident, reason_code
	TS     *int64 `json:"ts,omitempty"`
}

// Finding is one diagnostic conclusion.
type Finding struct {
	Code       string     `json:"code"`
	Category   string     `json:"category"`
	Title      string     `json:"title"`
	Severity   string     `json:"severity"`
	Confidence string     `json:"confidence"`
	Summary    string     `json:"summary"`
	Caveat     string     `json:"caveat,omitempty"`
	Evidence   []Evidence `json:"evidence"`
	PlayIDs    []int64    `json:"play_ids,omitempty"`
	ServerID   int64      `json:"server_id,omitempty"`
}

// ---------------------------------------------------------------- reason codes

// Reason classes. Codes come unmodified from the providers: Jellyfin and
// Emby TranscodeReason names and Silo adaptation_reasons.
const (
	rcBitrate     = "bitrate"
	rcSubtitle    = "subtitle"
	rcCodec       = "codec"
	rcDirectFail  = "direct_play_failed"
	rcViewer      = "viewer_choice"
	rcBuffering   = "buffering"
	rcUnknownInfo = "unknown_stream_info"
	rcOther       = "other"
)

var reasonClasses = map[string]string{
	// Bitrate and bandwidth limits.
	"containerbitrateexceedslimit": rcBitrate, "videobitratenotsupported": rcBitrate, "audiobitratenotsupported": rcBitrate,
	"bandwidth_limit": rcBitrate, "bandwidth_cap": rcBitrate, "server_bitrate_limit": rcBitrate,
	// Subtitles.
	"subtitlecodecnotsupported": rcSubtitle, "subtitlecontentoptionsenabled": rcSubtitle,
	"subtitle_burn_in": rcSubtitle, "subtitle_unsupported": rcSubtitle,
	// Codec, container and format support of the client.
	"containernotsupported": rcCodec, "videocodecnotsupported": rcCodec, "audiocodecnotsupported": rcCodec,
	"videoprofilenotsupported": rcCodec, "videolevelnotsupported": rcCodec, "videoresolutionnotsupported": rcCodec,
	"videobitdepthnotsupported": rcCodec, "videoframeratenotsupported": rcCodec, "refframesnotsupported": rcCodec,
	"anamorphicvideonotsupported": rcCodec, "interlacedvideonotsupported": rcCodec, "audiochannelsnotsupported": rcCodec,
	"audioprofilenotsupported": rcCodec, "audiosampleratenotsupported": rcCodec, "audiobitdepthnotsupported": rcCodec,
	"videorangetypenotsupported": rcCodec, "videorangenotsupported": rcCodec, "videocodectagnotsupported": rcCodec,
	"secondaryaudionotsupported": rcCodec, "audioisexternal": rcCodec, "externalaudionotsupported": rcCodec,
	"audiodelaynotsupported": rcCodec, "streamcountexceedslimit": rcCodec,
	"video_codec_unsupported": rcCodec, "video_capability_unconfirmed": rcCodec, "dynamic_range_unsupported": rcCodec,
	"resolution_limit": rcCodec, "audio_codec_unsupported": rcCodec, "audio_channels_unsupported": rcCodec,
	"device_workaround": rcCodec, "container_unsupported": rcCodec,
	// Direct play attempted and failed.
	"directplayerror": rcDirectFail, "direct_play_failed": rcDirectFail,
	// Viewer choices.
	"quality_selected": rcViewer, "audio_track_selection": rcViewer,
	// Silo adapts a stream when the client reports buffering.
	"buffering": rcBuffering,
	// The server could not read the source stream's properties.
	"unknownvideostreaminfo": rcUnknownInfo, "unknownaudiostreaminfo": rcUnknownInfo,
}

// ReasonClass classifies a provider transcode reason code.
func ReasonClass(code string) string {
	if c, ok := reasonClasses[strings.ToLower(strings.TrimSpace(code))]; ok {
		return c
	}
	return rcOther
}

func reasonsOf(codes []string, class string) []string {
	var out []string
	for _, c := range codes {
		if ReasonClass(c) == class {
			out = append(out, c)
		}
	}
	return out
}

// ---------------------------------------------------------------- inputs

// Play is the subset of a play the rules use.
type Play struct {
	ID               int64    `json:"id"`
	ServerID         int64    `json:"server_id"`
	ServerName       string   `json:"server_name"`
	UserName         string   `json:"user_name"`
	Title            string   `json:"title"`
	SeriesTitle      string   `json:"series_title"`
	ItemType         string   `json:"item_type"`
	Client           string   `json:"client"`
	ClientVersion    string   `json:"client_version"`
	DeviceName       string   `json:"device_name"`
	DeviceID         *int64   `json:"device_id"`
	IsRemote         *bool    `json:"is_remote"`
	StartedAt        int64    `json:"started_at"`
	StoppedAt        *int64   `json:"stopped_at"`
	LastSeenAt       int64    `json:"last_seen_at"`
	State            string   `json:"state"`
	Outcome          *string  `json:"outcome"`
	EndReason        string   `json:"end_reason"`
	Method           string   `json:"play_method"`
	VideoDecision    string   `json:"video_decision"`
	AudioDecision    string   `json:"audio_decision"`
	Reasons          []string `json:"transcode_reasons"`
	HWAccel          string   `json:"hw_accel"`
	Container        string   `json:"container"`
	SourceVideoCodec string   `json:"source_video_codec"`
	SourceAudioCodec string   `json:"source_audio_codec"`
	SourceHeight     *int     `json:"source_height"`
	SourceBitrate    *int64   `json:"source_bitrate"`
	StreamVideoCodec string   `json:"stream_video_codec"`
	StreamAudioCodec string   `json:"stream_audio_codec"`
	StreamHeight     *int     `json:"stream_height"`
	StreamBitrate    *int64   `json:"stream_bitrate"`
	SubtitleCodec    string   `json:"subtitle_codec"`
	SubtitleBurnIn   *bool    `json:"subtitle_burn_in"`
	WatchedMS        int64    `json:"watched_ms"`
	Source           string   `json:"source"` // live or import:...
}

// End returns the end of the play's observed window.
func (p *Play) End() int64 {
	if p.StoppedAt != nil {
		return *p.StoppedAt
	}
	return p.LastSeenAt
}

// Event is a play timeline event.
type Event struct {
	TS         int64          `json:"ts"`
	Kind       string         `json:"kind"`
	PositionMS *int64         `json:"position_ms"`
	Details    map[string]any `json:"details"`
}

// Check is one of Waywatch's polls of the server.
type Check struct {
	TS        int64  `json:"ts"`
	OK        bool   `json:"ok"`
	LatencyMS *int64 `json:"latency_ms"`
	Error     string `json:"error"`
}

// Samples summarizes transcoder state seen in live snapshots.
type Samples struct {
	FirstTS      int64    `json:"first_ts"`
	LastTS       int64    `json:"last_ts"`
	Samples      int      `json:"samples"`
	SpeedSamples int      `json:"speed_samples"`
	SlowSamples  int      `json:"slow_samples"`
	MinSpeed     *float64 `json:"min_speed"`
	AvgSpeed     *float64 `json:"avg_speed"`
	SlowFirstTS  *int64   `json:"slow_first_ts"`
	SlowLastTS   *int64   `json:"slow_last_ts"`
	LeadSamples  int      `json:"lead_samples"`
	MinLeadMS    *int64   `json:"min_lead_ms"`
	MaxCPU       *float64 `json:"max_cpu"`
	HWAccel      string   `json:"hw_accel"`
}

// IncidentRef is an incident overlapping a play.
type IncidentRef struct {
	ID         int64  `json:"id"`
	Title      string `json:"title"`
	Origin     string `json:"origin"`
	StartedAt  int64  `json:"started_at"`
	ResolvedAt *int64 `json:"resolved_at"`
}

// PlayInput is everything known about one play.
type PlayInput struct {
	Play      Play
	Events    []Event
	Checks    []Check // polls within the play's window
	Samples   *Samples
	Incidents []IncidentRef
}

// ---------------------------------------------------------------- per-play rules

// LeadAheadMS is how far ahead of playback the transcoder must stay for a
// low reported speed to be considered harmless (throttling).
const LeadAheadMS = 60_000

func ts(v int64) *int64 { return &v }

func fmtTime(ms int64) string { return time.UnixMilli(ms).UTC().Format("2006-01-02 15:04:05 UTC") }

func yesNo(b *bool) string {
	switch {
	case b == nil:
		return "unknown"
	case *b:
		return "yes"
	}
	return "no"
}

func mbps(bps *int64) string {
	if bps == nil || *bps <= 0 {
		return "not reported"
	}
	return fmt.Sprintf("%.1f Mbit/s", float64(*bps)/1e6)
}

func heightLabel(h *int) string {
	if h == nil || *h <= 0 {
		return "not reported"
	}
	return fmt.Sprintf("%dp", *h)
}

func orUnknown(s string) string {
	if strings.TrimSpace(s) == "" {
		return "not reported"
	}
	return s
}

func countKind(evs []Event, kind string) []Event {
	var out []Event
	for _, e := range evs {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

func isTranscoding(p *Play) bool { return p.Method == "transcode" || p.Method == "direct_stream" }

// AnalyzePlay applies every per-play rule.
func AnalyzePlay(in PlayInput) []Finding {
	p := &in.Play
	var out []Finding
	add := func(f Finding) {
		if f.Evidence == nil {
			f.Evidence = []Evidence{}
		}
		f.PlayIDs = nil
		f.ServerID = p.ServerID
		out = append(out, f)
	}
	reasonEv := func(codes []string) Evidence {
		return Evidence{Label: "Reason reported by the server", Value: strings.Join(codes, ", "), Source: "reason_code"}
	}

	// Bitrate limits.
	if rs := reasonsOf(p.Reasons, rcBitrate); len(rs) > 0 {
		add(Finding{Code: "bitrate_limited", Category: CatBitrate, Severity: SevWarning, Confidence: Confirmed,
			Title: "Transcoded to fit a bitrate limit",
			Summary: "The server converted this play because the source exceeded a bitrate limit. The limit can come from the client's quality setting, " +
				"a remote or per-user bitrate limit on the server, or the client's own bandwidth estimate; the server's reason does not say which.",
			Evidence: []Evidence{reasonEv(rs),
				{Label: "Source bitrate", Value: mbps(p.SourceBitrate), Source: "play"},
				{Label: "Delivered bitrate", Value: mbps(p.StreamBitrate), Source: "play"},
				{Label: "Resolution", Value: heightLabel(p.SourceHeight) + " → " + heightLabel(p.StreamHeight), Source: "play"},
				{Label: "Remote connection", Value: yesNo(p.IsRemote), Source: "play"}}})
	}

	// Client format support.
	if rs := reasonsOf(p.Reasons, rcCodec); len(rs) > 0 {
		sev := SevInfo
		if p.VideoDecision == "transcode" {
			sev = SevWarning
		}
		add(Finding{Code: "client_unsupported_format", Category: CatCompatibility, Severity: sev, Confidence: Confirmed,
			Title: "Client could not play the source format directly",
			Summary: fmt.Sprintf("The server reported that %s could not play part of this file as is, so it was converted. "+
				"This reflects the capabilities the client app reported to the server.", orUnknown(p.Client)),
			Evidence: []Evidence{reasonEv(rs),
				{Label: "Container", Value: orUnknown(p.Container), Source: "play"},
				{Label: "Video codec", Value: orUnknown(p.SourceVideoCodec) + " → " + orUnknown(firstNonEmpty(p.StreamVideoCodec, p.SourceVideoCodec)), Source: "play"},
				{Label: "Audio codec", Value: orUnknown(p.SourceAudioCodec) + " → " + orUnknown(firstNonEmpty(p.StreamAudioCodec, p.SourceAudioCodec)), Source: "play"},
				{Label: "Video / audio decision", Value: orUnknown(p.VideoDecision) + " / " + orUnknown(p.AudioDecision), Source: "play"},
				{Label: "Client", Value: strings.TrimSpace(orUnknown(p.Client) + " " + p.ClientVersion), Source: "play"}}})
	}

	// Direct play failure.
	if rs := reasonsOf(p.Reasons, rcDirectFail); len(rs) > 0 {
		add(Finding{Code: "direct_play_failed", Category: CatCompatibility, Severity: SevWarning, Confidence: Confirmed,
			Title:    "Direct play failed and the server fell back to converting",
			Summary:  "The server reported that the client's attempt to play the file directly failed. The server does not report why.",
			Evidence: []Evidence{reasonEv(rs), {Label: "Client", Value: orUnknown(p.Client), Source: "play"}}})
	}

	// Subtitle burn-in.
	subReasons := reasonsOf(p.Reasons, rcSubtitle)
	burn := p.SubtitleBurnIn != nil && *p.SubtitleBurnIn
	if burn || len(subReasons) > 0 {
		f := Finding{Code: "subtitle_burn_in", Category: CatSubtitles, Severity: SevInfo, Confidence: Confirmed,
			Title: "Subtitles caused a conversion",
			Evidence: []Evidence{{Label: "Subtitle format", Value: orUnknown(p.SubtitleCodec), Source: "play"},
				{Label: "Burned in", Value: yesNo(p.SubtitleBurnIn), Source: "play"},
				{Label: "Video decision", Value: orUnknown(p.VideoDecision), Source: "play"}}}
		if len(subReasons) > 0 {
			f.Evidence = append(f.Evidence, reasonEv(subReasons))
		}
		switch {
		case burn && p.VideoDecision == "transcode":
			f.Title = "Subtitles were burned into the video"
			f.Severity = SevWarning
			f.Summary = "The server drew the subtitles into the picture, which requires a full video transcode. " +
				"Choosing a text subtitle format the client supports, or turning subtitles off, avoids it."
		case burn:
			f.Title = "Subtitles were burned into the video"
			f.Summary = "The server reported subtitle burn-in for this play."
		default:
			f.Summary = "The server reported a subtitle-related reason for converting this play."
		}
		add(f)
	}

	// Silo adapts streams when the client reports buffering.
	if rs := reasonsOf(p.Reasons, rcBuffering); len(rs) > 0 {
		add(Finding{Code: "adapted_for_buffering", Category: CatBuffering, Severity: SevWarning, Confidence: Likely,
			Title:    "Server adapted the stream because of buffering",
			Summary:  "The server's adaptation reason says it changed this stream because of buffering. Waywatch cannot see the client's buffer itself.",
			Evidence: []Evidence{reasonEv(rs), {Label: "Remote connection", Value: yesNo(p.IsRemote), Source: "play"}}})
	}

	stalls := countKind(in.Events, "stall_suspected")

	// Transcoder speed.
	if sm := in.Samples; sm != nil && sm.SlowSamples > 0 {
		f := transcodeFinding(p, sm, stalls)
		add(f)
	}

	// Suspected stalls.
	if len(stalls) > 0 {
		ev := []Evidence{{Label: "Suspected stalls", Value: fmt.Sprint(len(stalls)), Source: "play_event"}}
		for i, s := range stalls {
			if i == 5 {
				ev = append(ev, Evidence{Label: "More", Value: fmt.Sprintf("%d more not listed", len(stalls)-5), Source: "play_event"})
				break
			}
			pos := ""
			if s.PositionMS != nil {
				pos = " at position " + clock(*s.PositionMS)
			}
			ev = append(ev, Evidence{Label: "Position stopped advancing", Value: fmtTime(s.TS) + pos, Source: "play_event", TS: ts(s.TS)})
		}
		ev = append(ev, Evidence{Label: "Playback method", Value: orUnknown(p.Method), Source: "play"},
			Evidence{Label: "Remote connection", Value: yesNo(p.IsRemote), Source: "play"})
		failedNear := 0
		for _, c := range in.Checks {
			if c.OK {
				continue
			}
			for _, s := range stalls {
				if abs(c.TS-s.TS) <= 2*60_000 {
					failedNear++
					break
				}
			}
		}
		if failedNear > 0 {
			ev = append(ev, Evidence{Label: "Failed Waywatch polls within 2 min of a stall", Value: fmt.Sprint(failedNear), Source: "server_check"})
		}
		add(Finding{Code: "stall_suspected", Category: CatBuffering, Severity: SevWarning, Confidence: Suspected,
			Title: "Possible buffering (not confirmed)",
			Summary: "The server reported this session as playing while its position did not advance. That can be buffering, " +
				"but it can also be a client that reports progress slowly; the server's state alone cannot confirm what the viewer saw.",
			Caveat:   "None of the supported media servers report client-side buffering.",
			Evidence: ev})
	}

	// Server reachability during the play.
	var failed []Check
	for _, c := range in.Checks {
		if !c.OK {
			failed = append(failed, c)
		}
	}
	if len(failed) > 0 || p.EndReason == "server_offline" {
		sev := SevWarning
		if p.EndReason == "server_offline" {
			sev = SevProblem
		}
		ev := []Evidence{{Label: "Failed polls during the play", Value: fmt.Sprintf("%d of %d", len(failed), len(in.Checks)), Source: "server_check"}}
		if len(failed) > 0 {
			ev = append(ev, Evidence{Label: "First failed poll", Value: fmtTime(failed[0].TS), Source: "server_check", TS: ts(failed[0].TS)})
			if e := failed[0].Error; e != "" {
				ev = append(ev, Evidence{Label: "Error", Value: e, Source: "server_check"})
			}
		}
		if p.EndReason == "server_offline" {
			ev = append(ev, Evidence{Label: "End reason", Value: "server unreachable for longer than the grace period", Source: "play"})
		}
		add(Finding{Code: "server_unreachable", Category: CatAvailability, Severity: sev, Confidence: Confirmed,
			Title:    "Waywatch could not reach the server during this play",
			Summary:  "Waywatch's polls of the media server failed while this play was active.",
			Caveat:   "Observed from the Waywatch host. Viewers on other networks may not have been affected, and viewers on the same network as the server may have kept playing.",
			Evidence: ev})
	}

	// Incidents.
	for _, inc := range in.Incidents {
		ev := []Evidence{{Label: "Incident", Value: fmt.Sprintf("#%d %s", inc.ID, inc.Title), Source: "incident", TS: ts(inc.StartedAt)},
			{Label: "Started", Value: fmtTime(inc.StartedAt), Source: "incident"}}
		if inc.ResolvedAt != nil {
			ev = append(ev, Evidence{Label: "Resolved", Value: fmtTime(*inc.ResolvedAt), Source: "incident"})
		}
		add(Finding{Code: "incident_overlap", Category: CatAvailability, Severity: SevInfo, Confidence: Confirmed,
			Title: "An incident was open during this play", Summary: "An incident affecting this server overlapped the play.", Evidence: ev})
	}

	// Method changes.
	if mc := countKind(in.Events, "method_change"); len(mc) > 0 {
		ev := []Evidence{}
		for i, e := range mc {
			if i == 5 {
				break
			}
			ev = append(ev, Evidence{Label: "Changed", Value: fmt.Sprintf("%v → %v at %s", e.Details["from"], e.Details["to"], fmtTime(e.TS)), Source: "play_event", TS: ts(e.TS)})
		}
		add(Finding{Code: "method_changed", Category: CatPlayback, Severity: SevInfo, Confidence: Confirmed,
			Title:    "Playback method changed during the play",
			Summary:  "The server reported a different playback method part-way through. Clients do this after a quality change, an audio or subtitle track change, or a failed direct play.",
			Evidence: ev})
	}

	// Observation gaps.
	if gaps := countKind(in.Events, "gap"); len(gaps) > 0 || p.Source != "live" && p.Source != "" {
		f := Finding{Code: "incomplete_observation", Category: CatDataQuality, Severity: SevInfo, Confidence: Confirmed,
			Title:    "Observation was incomplete",
			Summary:  "Waywatch did not observe all of this play (a restart, a server outage or an imported record), so timings and the absence of other findings are less reliable.",
			Evidence: []Evidence{{Label: "Observation gaps", Value: fmt.Sprint(len(gaps)), Source: "play_event"}, {Label: "Recorded by", Value: orUnknown(p.Source), Source: "play"}}}
		add(f)
	}

	SortFindings(out)
	return out
}

func transcodeFinding(p *Play, sm *Samples, stalls []Event) Finding {
	ev := []Evidence{
		{Label: "Samples below real time", Value: fmt.Sprintf("%d of %d with a reported speed", sm.SlowSamples, sm.SpeedSamples), Source: "transcode_sample"},
	}
	if sm.MinSpeed != nil {
		ev = append(ev, Evidence{Label: "Lowest speed", Value: fmt.Sprintf("%.2f×", *sm.MinSpeed), Source: "transcode_sample"})
	}
	if sm.AvgSpeed != nil {
		ev = append(ev, Evidence{Label: "Average speed", Value: fmt.Sprintf("%.2f×", *sm.AvgSpeed), Source: "transcode_sample"})
	}
	hw := sm.HWAccel
	if hw == "" {
		hw = p.HWAccel
	}
	if hw == "" {
		hw = "none reported (software or unknown)"
	}
	ev = append(ev, Evidence{Label: "Hardware acceleration", Value: hw, Source: "transcode_sample"})
	if sm.MaxCPU != nil {
		ev = append(ev, Evidence{Label: "Highest transcoder CPU", Value: fmt.Sprintf("%.0f%%", *sm.MaxCPU), Source: "transcode_sample"})
	}
	ahead := sm.MinLeadMS != nil && *sm.MinLeadMS >= LeadAheadMS
	if sm.MinLeadMS != nil {
		ev = append(ev, Evidence{Label: "Smallest transcoder lead over playback", Value: fmt.Sprintf("%.0f s", float64(*sm.MinLeadMS)/1000), Source: "transcode_sample"})
	}
	if sm.SlowFirstTS != nil {
		ev = append(ev, Evidence{Label: "First slow sample", Value: fmtTime(*sm.SlowFirstTS), Source: "transcode_sample", TS: sm.SlowFirstTS})
	}
	overlapping := 0
	if sm.SlowFirstTS != nil && sm.SlowLastTS != nil {
		for _, s := range stalls {
			if s.TS >= *sm.SlowFirstTS-60_000 && s.TS <= *sm.SlowLastTS+60_000 {
				overlapping++
			}
		}
	}
	if overlapping > 0 {
		ev = append(ev, Evidence{Label: "Suspected stalls while the transcoder was slow", Value: fmt.Sprint(overlapping), Source: "play_event"})
	}
	f := Finding{Code: "transcode_slow", Category: CatTranscoding, Evidence: ev,
		Caveat: "Speed is derived from what the server reports. A transcoder that throttles (pauses once it is far enough ahead) can report a low speed without affecting playback."}
	ratio := float64(sm.SlowSamples) / float64(max(sm.SpeedSamples, 1))
	switch {
	case ahead:
		f.Severity, f.Confidence = SevInfo, Likely
		f.Title = "Transcoder reported below real-time speed but stayed ahead"
		f.Summary = "The reported speed dropped below 1×, but the transcoder stayed at least a minute ahead of playback, which points to throttling rather than a bottleneck."
	case sm.SlowSamples >= 2 && (overlapping > 0 || ratio >= 0.5):
		f.Severity, f.Confidence = SevProblem, Likely
		f.Title = "Transcoder could not keep up with real time"
		f.Summary = "The server's transcoder ran below real-time speed for much of this play"
		if overlapping > 0 {
			f.Summary += ", and the session also stopped advancing while it was slow"
		}
		f.Summary += ". A slow transcode is a common cause of buffering; the transcoder's lead over playback was not large enough to rule it out."
	case sm.SlowSamples >= 2:
		f.Severity, f.Confidence = SevWarning, Suspected
		f.Title = "Transcoder was sometimes slower than real time"
		f.Summary = "Some samples showed the transcoder below real-time speed. On their own they do not show that playback was affected."
	default:
		f.Severity, f.Confidence = SevInfo, Suspected
		f.Title = "One transcoder sample was below real time"
		f.Summary = "A single sample showed the transcoder below real-time speed. That is not enough to conclude anything."
	}
	return f
}

func clock(ms int64) string {
	s := ms / 1000
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

var sevRank = map[string]int{SevProblem: 0, SevWarning: 1, SevInfo: 2}
var confRank = map[string]int{Confirmed: 0, Likely: 1, Suspected: 2}

// SortFindings orders findings by severity, then confidence.
func SortFindings(fs []Finding) {
	slices.SortStableFunc(fs, func(a, b Finding) int {
		if c := cmp.Compare(sevRank[a.Severity], sevRank[b.Severity]); c != 0 {
			return c
		}
		return cmp.Compare(confRank[a.Confidence], confRank[b.Confidence])
	})
}

// WorstSeverity returns the most severe severity among fs, or "".
func WorstSeverity(fs []Finding) string {
	best := ""
	for _, f := range fs {
		if best == "" || sevRank[f.Severity] < sevRank[best] {
			best = f.Severity
		}
	}
	return best
}
