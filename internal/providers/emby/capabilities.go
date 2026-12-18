package emby

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// Playback Reporting plugin identity (faush01/playback_reporting Plugin.cs).
const (
	playbackReportingName = "Playback Reporting"
	playbackReportingGUID = "9e6eb40f9a1a4ca1a29962b4d252453e"
)

// DetectCapabilities implements providers.Provider. It probes
// /System/Info (version, Premiere flag), /Users/Query?Limit=1 (administrator
// access) and /Plugins (Playback Reporting). Only the /System/Info failure is
// fatal; other probes degrade the capabilities they gate.
func (p *Provider) DetectCapabilities(ctx context.Context) (providers.Capabilities, error) {
	si, err := p.systemInfo(ctx)
	if err != nil {
		return nil, err
	}
	native := func(note string) providers.CapabilityStatus {
		return providers.CapabilityStatus{Support: providers.SupportNative, Note: note}
	}
	unavailable := func(note string) providers.CapabilityStatus {
		return providers.CapabilityStatus{Support: providers.SupportUnavailable, Note: note}
	}

	ver, verOK := parseVersion(si.Version)
	old := verOK && ver.less(minRecommended)

	sessionsNote := ""
	transcodeNote := ""
	switch {
	case !verOK:
		sessionsNote = "Could not parse the server version (" + si.Version + "); fields added in 4.8.0.80 may be missing."
	case old:
		sessionsNote = "Emby " + si.Version + " is older than the recommended minimum 4.8.0.80; untested."
		transcodeNote = "HDR type (ExtendedVideoType) and transcoder CPU (ProcessStatistics) need Emby 4.8.0.80+; they are reported as unknown on this version."
	}

	hwNote := "From VideoDecoderIsHardware/VideoEncoderIsHardware; accelerator names are Emby's free text."
	if si.HardwareAccelerationReqPrm != nil && *si.HardwareAccelerationReqPrm {
		hwNote += " This server reports that hardware transcoding requires Emby Premiere; without it sessions show software transcoding."
	}

	caps := providers.Capabilities{
		providers.CapSessions: native(sessionsNote),
		providers.CapRealtimeEvents: native("WebSocket /embywebsocket with SessionsStart. SessionsStart on Emby 4.x and WebSocket " +
			"access with a dashboard API key are unverified; realtime is only reported once the server pushes a session list, and polling remains the fallback."),
		providers.CapTranscodeDetails: native(transcodeNote),
		providers.CapHWAccelInfo:      native(hwNote),
		providers.CapTranscodeSpeed: native("Speed is measured from transcoder progress between observations (first observation has none). " +
			"Emby's Framerate field is shown as reported; its exact meaning is unverified."),
		providers.CapRemoteAddress: native("Local/remote is derived from the client IP: private, loopback and link-local addresses are local."),
		providers.CapStopPlayback:  native(""),
		providers.CapSendMessage:   native("Only clients that support DisplayMessage show messages."),
		providers.CapLibraries:     native(""),
		providers.CapLibraryCounts: native("Counts non-folder items per library; the library ID used as ParentId is unverified, so a count may be missing."),
		providers.CapRecentlyAdded: native(""),
		providers.CapLibraryItems: native("Pages through each library's items (GET /Items). Whether file sizes are returned with an API key is unverified; " +
			"items without a reported size are shown as unknown."),
		providers.CapImages:      native(""),
		providers.CapActivityLog: providers.CapabilityStatus{Support: providers.SupportUnknown, Note: "Emby has an activity log; this adapter does not read it yet."},
		providers.CapClientBuffering: unavailable("Emby does not report client buffer state. Position stalls while playing are " +
			"recorded only as suspected stalls."),
	}

	// Administrator access gates users, devices and scheduled tasks. Whether a
	// dashboard API key passes admin checks is UNVERIFIED, hence the probe.
	adminErr := p.client.Do(ctx, http.MethodGet, "/Users/Query", url.Values{"Limit": {"1"}}, nil, &userQuery{})
	adminCaps := []providers.Capability{providers.CapUsers, providers.CapUserManagement, providers.CapDevices, providers.CapScheduledTasks}
	switch {
	case adminErr == nil:
		caps[providers.CapUsers] = native("")
		caps[providers.CapUserManagement] = native("Enable/disable only. Administrators are never disabled.")
		caps[providers.CapDevices] = native("")
		caps[providers.CapScheduledTasks] = native("")
	case providers.KindOf(adminErr) == providers.ErrUnauthorized:
		for _, c := range adminCaps {
			caps[c] = unavailable("The API key does not have administrator access on this Emby server.")
		}
	default:
		kind := string(providers.KindOf(adminErr))
		if kind == "" {
			kind = "error"
		}
		for _, c := range adminCaps {
			caps[c] = providers.CapabilityStatus{Support: providers.SupportUnknown, Note: "Administrator access could not be checked (" + kind + ")."}
		}
	}

	caps[providers.CapHistoryImport] = p.detectPlaybackReporting(ctx)
	return caps.Normalize(), nil
}

// detectPlaybackReporting looks for the plugin in GET /Plugins (admin). The
// response shape was not checked by the research, so both a bare array and a
// {Items: [...]} wrapper are accepted, matching on Name or plugin GUID.
func (p *Provider) detectPlaybackReporting(ctx context.Context) providers.CapabilityStatus {
	const notYet = " Import reads it with the plugin's custom-query API; dates are in the server's local time zone."
	var raw json.RawMessage
	if err := p.client.Do(ctx, http.MethodGet, "/Plugins", nil, nil, &raw); err != nil {
		note := "Could not list plugins (" + string(providers.KindOf(err)) + "); Playback Reporting status unknown."
		return providers.CapabilityStatus{Support: providers.SupportUnknown, Note: note}
	}
	type plugin struct {
		Name string `json:"Name"`
		ID   string `json:"Id"`
	}
	var list []plugin
	if err := json.Unmarshal(raw, &list); err != nil {
		var wrapped struct {
			Items []plugin `json:"Items"`
		}
		if err := json.Unmarshal(raw, &wrapped); err != nil {
			return providers.CapabilityStatus{Support: providers.SupportUnknown, Note: "Unrecognized plugin list; Playback Reporting status unknown."}
		}
		list = wrapped.Items
	}
	for _, pl := range list {
		id := strings.ToLower(strings.NewReplacer("-", "", "{", "", "}", "").Replace(pl.ID))
		if strings.EqualFold(strings.TrimSpace(pl.Name), playbackReportingName) || id == playbackReportingGUID {
			return providers.CapabilityStatus{Support: providers.SupportPlugin, Note: "Playback Reporting plugin is installed." + notYet}
		}
	}
	return providers.CapabilityStatus{Support: providers.SupportPluginAbsent, Note: "Install the Playback Reporting plugin to keep server-side play history that Waywatch can import."}
}
