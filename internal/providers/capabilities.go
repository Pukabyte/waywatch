package providers

// Capability names one monitoring or management feature.
type Capability string

const (
	CapSessions         Capability = "sessions"          // list active playback sessions
	CapRealtimeEvents   Capability = "realtime_events"   // push events (websocket or similar)
	CapTranscodeDetails Capability = "transcode_details" // codecs, decisions, reasons
	CapHWAccelInfo      Capability = "hw_accel_info"     // hardware acceleration in use
	CapTranscodeSpeed   Capability = "transcode_speed"   // transcoder framerate/speed
	CapRemoteAddress    Capability = "remote_address"    // client IP address
	CapStopPlayback     Capability = "stop_playback"
	CapSendMessage      Capability = "send_message"
	CapUsers            Capability = "users"
	CapUserManagement   Capability = "user_management" // enable/disable accounts
	CapDevices          Capability = "devices"
	CapLibraries        Capability = "libraries"
	CapLibraryCounts    Capability = "library_counts"
	CapRecentlyAdded    Capability = "recently_added"
	CapLibraryItems     Capability = "library_items" // page through every item of a library (per-item tracking)
	CapImages           Capability = "images"
	CapScheduledTasks   Capability = "scheduled_tasks"
	CapActivityLog      Capability = "activity_log"
	CapHistoryImport    Capability = "history_import" // server-side play history (e.g. Playback Reporting)
	CapClientBuffering  Capability = "client_buffering"
)

// Support says how a capability is available.
type Support string

const (
	SupportNative       Support = "native"         // built into the server API
	SupportPlugin       Support = "plugin"         // needs a server plugin, which is installed
	SupportPluginAbsent Support = "plugin_missing" // needs a server plugin that is not installed
	SupportAgent        Support = "agent"          // needs a Waywatch monitoring agent
	SupportUnavailable  Support = "unavailable"    // not possible with this server
	SupportUnknown      Support = "unknown"        // not yet detected
)

// Available reports whether the feature can be used now.
func (s Support) Available() bool { return s == SupportNative || s == SupportPlugin }

// CapabilityStatus is the detected support for one capability.
type CapabilityStatus struct {
	Support Support `json:"support"`
	Note    string  `json:"note,omitempty"`
}

// Capabilities maps each capability to its status.
type Capabilities map[Capability]CapabilityStatus

// Has reports whether c is available.
func (cs Capabilities) Has(c Capability) bool {
	s, ok := cs[c]
	return ok && s.Support.Available()
}

// AllCapabilities lists every capability in display order.
var AllCapabilities = []Capability{
	CapSessions, CapRealtimeEvents, CapTranscodeDetails, CapHWAccelInfo, CapTranscodeSpeed,
	CapRemoteAddress, CapStopPlayback, CapSendMessage, CapUsers, CapUserManagement, CapDevices,
	CapLibraries, CapLibraryCounts, CapRecentlyAdded, CapLibraryItems, CapImages, CapScheduledTasks,
	CapActivityLog, CapHistoryImport, CapClientBuffering,
}

// Normalize fills every missing capability with SupportUnknown.
func (cs Capabilities) Normalize() Capabilities {
	out := make(Capabilities, len(AllCapabilities))
	for _, c := range AllCapabilities {
		if s, ok := cs[c]; ok {
			out[c] = s
		} else {
			out[c] = CapabilityStatus{Support: SupportUnknown}
		}
	}
	return out
}

// capabilityInterfaces maps capabilities to a check that Waywatch can use
// them: the adapter implements the optional interface and a Waywatch feature
// calls it. A capability that the server supports but no feature uses yet is
// shown as unavailable rather than suggesting something Waywatch cannot do.
// When a feature starts using one of the "not used yet" interfaces, switch its
// entry to the interface check.
var capabilityInterfaces = map[Capability]func(Provider) bool{
	CapStopPlayback:   func(p Provider) bool { _, ok := p.(SessionController); return ok },
	CapSendMessage:    func(p Provider) bool { _, ok := p.(SessionController); return ok },
	CapUsers:          func(p Provider) bool { _, ok := p.(UserLister); return ok },
	CapLibraries:      func(p Provider) bool { _, ok := p.(LibraryLister); return ok },
	CapLibraryCounts:  func(p Provider) bool { _, ok := p.(LibraryLister); return ok },
	CapImages:         func(p Provider) bool { _, ok := p.(ImageFetcher); return ok },
	CapRealtimeEvents: func(p Provider) bool { _, ok := p.(EventStreamer); return ok },
	CapRecentlyAdded:  func(p Provider) bool { _, ok := p.(RecentlyAddedLister); return ok }, // scheduled reports
	CapHistoryImport:  func(p Provider) bool { _, ok := p.(HistoryImporter); return ok },
	CapUserManagement: func(p Provider) bool { _, ok := p.(UserManager); return ok },       // enable/disable on the user page
	CapLibraryItems:   func(p Provider) bool { _, ok := p.(LibraryItemLister); return ok }, // library tracking
	CapScheduledTasks: func(p Provider) bool { _, ok := p.(ScheduledTaskLister); return ok },
	CapActivityLog:    func(p Provider) bool { _, ok := p.(ActivityLogReader); return ok },

	// Implemented by adapters but not used by any Waywatch feature yet.
	CapDevices: notUsedYet, // the Devices page lists devices seen in playback
}

func notUsedYet(Provider) bool { return false }

// Effective downgrades capabilities that the server supports but Waywatch
// cannot use with this adapter yet, so the UI never offers them as working.
// The server's own support is kept in the note.
func Effective(p Provider, caps Capabilities) Capabilities {
	out := make(Capabilities, len(caps))
	for c, st := range caps {
		if check, ok := capabilityInterfaces[c]; ok && st.Support.Available() && !check(p) {
			note := "Supported by the server but not yet used by Waywatch."
			if st.Note != "" {
				note += " " + st.Note
			}
			st = CapabilityStatus{Support: SupportUnavailable, Note: note}
		}
		out[c] = st
	}
	return out
}
