// Package notify is Waywatch's event-driven notification engine. It turns
// hub events into notifications according to administrator-defined rules
// (filters, per-server routing, cooldowns, deduplication, quiet hours and
// escalation), renders sandboxed templates and delivers them through a
// bounded worker pool with retries.
//
// Only triggers that Waywatch can actually observe are offered. Triggers for
// subsystems that do not exist yet are listed as unavailable with a reason.
package notify

import (
	"time"
)

// Trigger identifies what a rule reacts to.
type Trigger string

// Triggers Waywatch can fire today.
const (
	TrigPlayStarted    Trigger = "play_started"
	TrigPlayStopped    Trigger = "play_stopped"
	TrigPlayCompleted  Trigger = "play_completed"
	TrigServerOffline  Trigger = "server_offline"
	TrigServerRestored Trigger = "server_restored"
	TrigTranscodes     Trigger = "excessive_transcoding"
	TrigBandwidth      Trigger = "bandwidth_exceeded"
	TrigNewUser        Trigger = "new_user"
	TrigNewDevice      Trigger = "new_device"
	TrigTLSExpiring    Trigger = "tls_certificate_expiring"

	// trigTest is used for channel test messages only; rules cannot use it.
	trigTest Trigger = "test"
)

// Severity levels; they pick Discord embed colours and are exposed to
// templates and the generic webhook.
const (
	SevInfo     = "info"
	SevSuccess  = "success"
	SevWarning  = "warning"
	SevCritical = "critical"
)

// Field documents one template field.
type Field struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
}

// TriggerInfo describes a trigger for the API and the UI.
type TriggerInfo struct {
	ID                     Trigger  `json:"id"`
	Name                   string   `json:"name"`
	Description            string   `json:"description"`
	Severity               string   `json:"severity"`
	Available              bool     `json:"available"`
	Reason                 string   `json:"reason,omitempty"`
	Fields                 []Field  `json:"fields"`
	Conditions             []string `json:"conditions"`
	DefaultCooldownSeconds int      `json:"default_cooldown_seconds"`
	SupportsEscalation     bool     `json:"supports_escalation"`
	DedupKey               string   `json:"dedup_key"`
	// Infrastructure triggers come from monitoring agents and probes. Their
	// events carry the linked media server, or none (see notifications.md).
	Infrastructure bool `json:"infrastructure,omitempty"`
}

// CommonFields are available in every template.
var CommonFields = []Field{
	{"Trigger", "string", "Trigger id, for example play_started"},
	{"TriggerName", "string", "Human-readable trigger name"},
	{"Severity", "string", "info, success, warning or critical"},
	{"ServerID", "int", "Waywatch server id (0 when not tied to a server)"},
	{"ServerName", "string", "Server name as configured in Waywatch"},
	{"Provider", "string", "emby, jellyfin, plex or silo"},
	{"At", "time", "When the event happened (UTC); format with the date function"},
	{"Test", "bool", "True for test messages"},
	{"Sample", "bool", "True when rendered against sample data (preview and test)"},
	{"Escalation", "bool", "True when this is an escalation message"},
}

var playFields = []Field{
	{"User", "string", "Media server user name"},
	{"Title", "string", "Item title (episode title for episodes)"},
	{"SeriesTitle", "string", "Series title, empty for movies"},
	{"FullTitle", "string", "\"Series - Episode\" for episodes, otherwise the title"},
	{"ItemType", "string", "movie, episode, track, audiobook, video, livetv or other"},
	{"Client", "string", "Client application"},
	{"Device", "string", "Device name"},
	{"Method", "string", "direct_play, direct_stream, transcode or unknown"},
	{"PlayID", "int", "Waywatch history id of the play"},
	{"Why", "string", "Why the stream is transcoded, in words (for example \"audio codec not supported by the client\"); empty when the server gives no reason"},
	{"Video", "string", "What happens to the video, for example \"Video: transcoding HEVC 4K to H.264 1080p\"; empty when not reported"},
	{"Audio", "string", "What happens to the audio, for example \"Audio: transcoding TrueHD 7.1 to AAC stereo\""},
	{"Subtitles", "string", "Subtitle handling, set when subtitles are burned in or in play"},
	{"Hardware", "string", "Hardware: the encoder in use, or software encoding; empty when direct"},
	{"Speed", "string", "Transcoder speed against realtime, set only when the server reports it"},
	{"Container", "string", "Container change, for example \"Container: mkv to ts\""},
}

var stopFields = []Field{
	{"Outcome", "string", "completed, abandoned, interrupted, estimated or unknown"},
	{"Watched", "string", "Watched time, for example 1h 05m (excludes pauses)"},
	{"WatchedMinutes", "int", "Watched time in whole minutes"},
	{"Completion", "string", "Position reached as a percentage, for example 87%; empty when the duration is unknown"},
}

var sessionListField = Field{"Sessions", "list", "Live sessions counted; each has User, Title, Client, Device, Method, State, Mbps, Why, Video, Audio, Subtitles, Hardware, Speed and Container"}

var triggerInfos = []TriggerInfo{
	{
		ID: TrigPlayStarted, Name: "Playback started", Severity: SevInfo, Available: true,
		Description: "A new play was observed on a media server.",
		Fields:      playFields,
		Conditions:  []string{"users", "exclude_users", "item_types", "methods", "clients", "min_source_height", "max_output_height"},
		DedupKey:    "server + user",
	},
	{
		ID: TrigPlayStopped, Name: "Playback stopped", Severity: SevInfo, Available: true,
		Description: "A play ended, for any reason and with any outcome (completed plays also fire play_completed).",
		Fields:      append(append([]Field{}, playFields...), stopFields...),
		Conditions:  []string{"users", "exclude_users", "item_types", "methods", "clients", "outcomes", "min_watched_minutes"},
		DedupKey:    "server + user",
	},
	{
		ID: TrigPlayCompleted, Name: "Playback completed", Severity: SevSuccess, Available: true,
		Description: "A play ended with the outcome completed (the completion threshold was reached).",
		Fields:      append(append([]Field{}, playFields...), stopFields...),
		Conditions:  []string{"users", "exclude_users", "item_types", "methods", "clients", "min_watched_minutes"},
		DedupKey:    "server + user",
	},
	{
		ID: TrigServerOffline, Name: "Server offline", Severity: SevCritical, Available: true,
		Description: "Waywatch could not reach a server on two consecutive polls.",
		Fields: []Field{
			{"Message", "string", "Last connection error as reported to the UI"},
			{"OfflineFor", "string", "How long the server has been offline (escalation messages)"},
		},
		Conditions: []string{}, DefaultCooldownSeconds: 300, SupportsEscalation: true,
		DedupKey: "server",
	},
	{
		ID: TrigServerRestored, Name: "Server restored", Severity: SevSuccess, Available: true,
		Description: "A server that was offline is reachable again.",
		Fields:      []Field{{"DownFor", "string", "How long the server was offline, if known"}},
		Conditions:  []string{}, DefaultCooldownSeconds: 300,
		DedupKey: "server",
	},
	{
		ID: TrigTranscodes, Name: "Excessive transcoding", Severity: SevWarning, Available: true,
		Description: "The number of concurrent transcoding sessions (playing or paused) on a server reached min_transcodes. Set min_source_height and max_output_height to count only video transcodes that downscale (for example 2000 and 1080 for 4K down to 1080p). Fires when the count crosses the threshold, then re-arms when it drops below.",
		Fields: []Field{
			{"Transcodes", "int", "Current number of transcoding sessions"},
			{"Threshold", "int", "The rule's min_transcodes"},
			sessionListField,
		},
		Conditions: []string{"min_transcodes", "min_source_height", "max_output_height"}, DefaultCooldownSeconds: 900,
		DedupKey: "server",
	},
	{
		ID: TrigBandwidth, Name: "Bandwidth threshold exceeded", Severity: SevWarning, Available: true,
		Description: "The summed estimated bitrate of playing sessions on a server reached min_mbps. The estimate uses the bitrate each server reports for the delivered (or source) stream; it is not a measurement.",
		Fields: []Field{
			{"Mbps", "float", "Summed estimated bitrate in Mbit/s, one decimal"},
			{"ThresholdMbps", "float", "The rule's min_mbps"},
			{"Streams", "int", "Number of playing sessions counted"},
			sessionListField,
		},
		Conditions: []string{"min_mbps"}, DefaultCooldownSeconds: 900,
		DedupKey: "server",
	},
	{
		ID: TrigNewUser, Name: "New user detected", Severity: SevInfo, Available: true,
		Description: "A media server account Waywatch has not seen before, found by the periodic inventory sync (about every 6 hours) or in playback. Accounts that existed when the server was added are not announced.",
		Fields: []Field{
			{"User", "string", "User name"},
			{"Source", "string", "inventory or playback"},
		},
		Conditions: []string{}, DedupKey: "server + user",
	},
	{
		ID: TrigNewDevice, Name: "New device detected", Severity: SevInfo, Available: true,
		Description: "A client device was seen in playback for the first time on a server. Devices are learned from playback only; the first plays after adding a server will report devices that already existed.",
		Fields: []Field{
			{"Device", "string", "Device name"},
			{"Client", "string", "Client application"},
			{"AppVersion", "string", "Client version"},
			{"User", "string", "User who played on the device"},
		},
		Conditions: []string{"users", "exclude_users", "clients"},
		DedupKey:   "server + device",
	},
	{
		ID: TrigTLSExpiring, Name: "TLS certificate expiration", Severity: SevWarning, Available: true,
		Description: "The certificate presented by an https media server URL expires within days_before days (or has expired). Checked shortly after start and then every 12 hours.",
		Fields: []Field{
			{"Host", "string", "Host name and port checked"},
			{"NotAfter", "time", "Certificate expiry time (UTC)"},
			{"DaysLeft", "int", "Whole days until expiry (negative when expired)"},
			{"Expired", "bool", "True when the certificate has expired"},
			{"Subject", "string", "Certificate subject common name"},
			{"Issuer", "string", "Certificate issuer common name"},
		},
		Conditions: []string{"days_before"}, DefaultCooldownSeconds: 86400,
		DedupKey: "server",
	},
}

// unavailableTriggers are part of the product specification but cannot be
// observed by Waywatch yet. They are listed so the UI can explain why.
var unavailableTriggers = []TriggerInfo{
	{ID: "playback_error", Name: "Playback errors", Reason: "None of the supported media server APIs report playback errors."},
	{ID: "buffering", Name: "Repeated buffering reports", Reason: "None of the supported media server APIs report buffering."},
}

// Triggers returns every trigger, available ones first.
func Triggers() []TriggerInfo {
	out := make([]TriggerInfo, 0, len(triggerInfos)+len(unavailableTriggers))
	for _, t := range triggerInfos {
		t.Fields = append(append([]Field{}, CommonFields...), t.Fields...)
		out = append(out, t)
	}
	for _, t := range unavailableTriggers {
		t.Fields, t.Conditions = []Field{}, []string{}
		out = append(out, t)
	}
	return out
}

// lookupTrigger returns the info of an available trigger.
func lookupTrigger(t Trigger) (TriggerInfo, bool) {
	for _, ti := range triggerInfos {
		if ti.ID == t {
			return ti, true
		}
	}
	return TriggerInfo{}, false
}

func triggerName(t Trigger) string {
	if t == trigTest {
		return "Test message"
	}
	if ti, ok := lookupTrigger(t); ok {
		return ti.Name
	}
	return string(t)
}

func triggerSeverity(t Trigger) string {
	if ti, ok := lookupTrigger(t); ok {
		return ti.Severity
	}
	return SevInfo
}

// sampleEvent returns a clearly labelled sample event for previews and test
// messages. It never contains real user data.
func sampleEvent(t Trigger, now time.Time) *Event {
	ev := &Event{Trigger: t, ServerID: 0, ServerName: "Sample Server", Provider: "jellyfin", At: now.UTC(), Sample: true,
		Key: "sample", Occurrence: "sample"}
	play := map[string]any{
		"User": "sample-user", "Title": "Sample Episode", "SeriesTitle": "Sample Series", "FullTitle": "Sample Series - Sample Episode",
		"ItemType": "episode", "Client": "Sample Client", "Device": "Sample Device", "Method": "transcode", "PlayID": int64(0),
		"Why": "audio codec not supported by the client", "Video": "Video: untouched (H.264 1080p)", "Audio": "Audio: transcoding TrueHD 7.1 to AAC stereo",
		"Subtitles": "", "Container": "", "Hardware": "", "Speed": "", "Detail": "", "Reasons": []any{},
	}
	stop := map[string]any{"Outcome": "completed", "Watched": "42m", "WatchedMinutes": int64(42), "Completion": "95%"}
	sessions := []any{
		map[string]any{"User": "sample-user", "Title": "Sample Movie", "Client": "Sample Client", "Device": "Sample Device", "Method": "transcode", "State": "playing", "Mbps": 8.0, "Why": "audio codec not supported by the client; subtitle format not supported by the client", "Video": "Video: untouched (H.264 1080p)", "Audio": "Audio: transcoding TrueHD 7.1 to AAC stereo", "Subtitles": "Subtitles: PGS", "Container": "", "Hardware": "Hardware: software encoding", "Speed": "Speed: 1.4x realtime", "Detail": "", "Reasons": []any{}},
		map[string]any{"User": "another-sample-user", "Title": "Sample Series - Sample Episode", "Client": "Sample Client", "Device": "Sample TV", "Method": "transcode", "State": "playing", "Mbps": 4.5, "Why": "video codec not supported by the client", "Video": "Video: transcoding HEVC 4K HDR10 to H.264 1080p", "Audio": "Audio: untouched (AAC stereo)", "Subtitles": "", "Container": "", "Hardware": "Hardware: vaapi", "Speed": "Speed: 2.1x realtime", "Detail": "", "Reasons": []any{}},
	}
	switch t {
	case TrigPlayStarted:
		ev.Fields = play
	case TrigPlayStopped, TrigPlayCompleted:
		ev.Fields = merge(play, stop)
	case TrigServerOffline:
		ev.Fields = map[string]any{"Message": "Sample error: connection refused", "OfflineFor": "15m"}
	case TrigServerRestored:
		ev.Fields = map[string]any{"DownFor": "12m"}
	case TrigTranscodes:
		ev.Fields = map[string]any{"Transcodes": int64(2), "Threshold": int64(2), "Sessions": sessions}
	case TrigBandwidth:
		ev.Fields = map[string]any{"Mbps": 12.5, "ThresholdMbps": 10.0, "Streams": int64(2), "Sessions": sessions}
	case TrigNewUser:
		ev.Fields = map[string]any{"User": "sample-user", "Source": "inventory"}
	case TrigNewDevice:
		ev.Fields = map[string]any{"Device": "Sample Device", "Client": "Sample Client", "AppVersion": "1.0.0", "User": "sample-user"}
	case TrigTLSExpiring:
		ev.Fields = map[string]any{"Host": "media.example.invalid:443", "NotAfter": now.UTC().Add(10 * 24 * time.Hour), "DaysLeft": int64(10),
			"Expired": false, "Subject": "media.example.invalid", "Issuer": "Sample CA"}
	case TrigRuleMatched:
		ev.Fields = sampleRuleNotice()
	case TrigNewMedia:
		ev.Fields = sampleNewMedia()
	case trigTest:
		ev.Fields = map[string]any{"ChannelName": "Sample channel"}
		ev.Test = true
	default:
		if f, ok := infraSample(t); ok {
			ev.Fields = f
		} else if f, ok := cdnSample(t); ok {
			ev.Fields = f
		} else {
			ev.Fields = map[string]any{}
		}
	}
	return ev
}

func merge(a, b map[string]any) map[string]any {
	out := make(map[string]any, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}
