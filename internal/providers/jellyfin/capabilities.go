package jellyfin

import (
	"context"
	"net/http"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// playbackReportingID is the Playback Reporting plugin's Guid ("N" format).
const playbackReportingID = "5c53438191a343cb907a35aa02eb9d2c"

type pluginDTO struct {
	ID     string `json:"Id"`
	Name   string `json:"Name"`
	Status string `json:"Status"`
}

// DetectCapabilities reports what this server supports. It needs GET
// /System/Info (version) and GET /Plugins (Playback Reporting). A failed
// plugin probe leaves history_import unknown instead of failing detection.
func (p *Provider) DetectCapabilities(ctx context.Context) (providers.Capabilities, error) {
	info, err := p.Info(ctx)
	if err != nil {
		return nil, err
	}
	v, verOK := parseVersion(info.Version)

	native := func(note string) providers.CapabilityStatus {
		return providers.CapabilityStatus{Support: providers.SupportNative, Note: note}
	}
	caps := providers.Capabilities{
		providers.CapSessions:         native(""),
		providers.CapTranscodeDetails: native("Decisions, transcode reasons and output format come from the server's TranscodingInfo."),
		providers.CapHWAccelInfo:      native("Reports the server's configured hardware acceleration, not proof that a given job used the GPU."),
		providers.CapTranscodeSpeed:   native("Speed is the encoder frame rate divided by the source frame rate; shown only when both are reported."),
		providers.CapRemoteAddress:    native("Local or remote is derived from the client IP Jellyfin sees; behind a reverse proxy this needs Jellyfin's known-proxies setting."),
		providers.CapStopPlayback:     native("Jellyfin forwards Stop to the client app; it has no server-side way to end a stream, so an unresponsive client keeps playing."),
		providers.CapSendMessage:      native("Shown only by clients that support DisplayMessage."),
		providers.CapUsers:            native(""),
		providers.CapUserManagement:   native("Administrators and the last enabled user cannot be disabled. Disabling revokes the user's sessions."),
		providers.CapDevices:          native(""),
		providers.CapLibraries:        native(""),
		providers.CapLibraryCounts:    native("Counts playable items (movies, episodes, tracks, ...) per library."),
		providers.CapRecentlyAdded:    native(""),
		providers.CapLibraryItems:     native("Pages through each library's items (GET /Items) with codecs, file sizes, genres, cast and provider ids."),
		providers.CapImages:           native(""),
		providers.CapScheduledTasks:   native(""),
		providers.CapActivityLog:      native("The core activity log holds start/stop events only and is kept 30 days by default."),
		providers.CapClientBuffering: {Support: providers.SupportUnavailable,
			Note: "Jellyfin does not report client buffer state; Waywatch can only flag stalls it infers from position."},
	}

	switch {
	case !verOK:
		caps[providers.CapRealtimeEvents] = providers.CapabilityStatus{Support: providers.SupportUnknown,
			Note: "Could not parse the server version; realtime events need Jellyfin 10.11+. Polling is used."}
	case v.atLeast(10, 11):
		caps[providers.CapRealtimeEvents] = native("WebSocket session pushes; the WebSocket appears as a Waywatch session on the server.")
	default:
		caps[providers.CapRealtimeEvents] = providers.CapabilityStatus{Support: providers.SupportUnavailable,
			Note: "Requires Jellyfin 10.11+ for API-key WebSocket session updates (this server runs " + v.String() + "). Polling is used."}
	}

	caps[providers.CapHistoryImport] = p.historyImportStatus(ctx)
	return caps, nil
}

func (p *Provider) historyImportStatus(ctx context.Context) providers.CapabilityStatus {
	var plugins []pluginDTO
	if err := p.c.Do(ctx, http.MethodGet, "/Plugins", nil, nil, &plugins); err != nil {
		return providers.CapabilityStatus{Support: providers.SupportUnknown,
			Note: "Could not list plugins to look for Playback Reporting."}
	}
	for _, pl := range plugins {
		id := strings.ToLower(strings.ReplaceAll(pl.ID, "-", ""))
		if id != playbackReportingID {
			continue
		}
		if pl.Status == "" || strings.EqualFold(pl.Status, "Active") {
			return providers.CapabilityStatus{Support: providers.SupportPlugin,
				Note: "Playback Reporting plugin is installed. Its dates are in the server's local time zone."}
		}
		return providers.CapabilityStatus{Support: providers.SupportPluginAbsent,
			Note: "Playback Reporting plugin is installed but not active (status " + pl.Status + ")."}
	}
	return providers.CapabilityStatus{Support: providers.SupportPluginAbsent,
		Note: "Install the Playback Reporting plugin in Jellyfin to import past plays."}
}
