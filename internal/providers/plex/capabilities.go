package plex

import (
	"context"
	"net/http"
	"net/url"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

type probeResult int

const (
	probeOK        probeResult = iota
	probeForbidden             // 403: the token is not the owner's
	probeMissing               // 404: this server version lacks the endpoint
	probeFailed                // anything else (5xx, protocol): undetermined
)

func (p *Provider) probe(ctx context.Context, path string, q url.Values, out any) (probeResult, error) {
	err := p.get(ctx, path, q, out)
	if err == nil {
		return probeOK, nil
	}
	switch statusOf(err) {
	case http.StatusForbidden:
		return probeForbidden, nil
	case http.StatusNotFound:
		return probeMissing, nil
	case http.StatusUnauthorized:
		return probeFailed, err
	}
	switch providers.KindOf(err) {
	case providers.ErrUnreachable, providers.ErrTLS, providers.ErrBlocked:
		return probeFailed, err
	}
	return probeFailed, nil
}

const needOwner = "Requires the server owner's token; Plex documents this endpoint as admin-only."

func status(r probeResult, okNote string) providers.CapabilityStatus {
	switch r {
	case probeOK:
		return providers.CapabilityStatus{Support: providers.SupportNative, Note: okNote}
	case probeForbidden:
		return providers.CapabilityStatus{Support: providers.SupportUnavailable, Note: needOwner}
	case probeMissing:
		return providers.CapabilityStatus{Support: providers.SupportUnavailable, Note: "This Plex Media Server version does not have the endpoint."}
	}
	return providers.CapabilityStatus{Support: providers.SupportUnknown, Note: "The probe failed; detection will be retried."}
}

func unavailable(note string) providers.CapabilityStatus {
	return providers.CapabilityStatus{Support: providers.SupportUnavailable, Note: note}
}

// DetectCapabilities probes the documented endpoints with the configured
// token. A 403 is reported as unavailable (not the owner's token); a 401 or
// a transport failure aborts detection with an error.
func (p *Provider) DetectCapabilities(ctx context.Context) (providers.Capabilities, error) {
	caps := providers.Capabilities{}
	var root rootDTO
	if err := p.get(ctx, "/", nil, &root); err != nil {
		return nil, err
	}

	r, err := p.probe(ctx, "/status/sessions", nil, nil)
	if err != nil {
		return nil, err
	}
	caps[providers.CapSessions] = status(r, "")
	sessionsOK := r == probeOK
	if sessionsOK {
		caps[providers.CapTranscodeDetails] = providers.CapabilityStatus{Support: providers.SupportNative, Note: "Play method and per-stream decisions, codecs, resolutions and bitrates. Plex does not report transcode reasons on sessions."}
		caps[providers.CapRemoteAddress] = providers.CapabilityStatus{Support: providers.SupportNative, Note: "Local versus remote comes from Plex's own lan/wan session location."}
		caps[providers.CapTranscodeSpeed] = providers.CapabilityStatus{Support: providers.SupportNative, Note: "Transcoder speed and progress as reported by Plex."}
		caps[providers.CapHWAccelInfo] = providers.CapabilityStatus{Support: providers.SupportNative, Note: "Engine names (for example qsv, nvenc, vaapi) come from community-documented fields; when absent, hardware use is unknown."}
		switch {
		case root.MediaContainer.MyPlexSubscription != nil && bool(*root.MediaContainer.MyPlexSubscription):
			caps[providers.CapStopPlayback] = providers.CapabilityStatus{Support: providers.SupportNative, Note: "The client shows a short reason. Plex answers 401 when the server does not have the feature."}
		default:
			caps[providers.CapStopPlayback] = unavailable("This server reports no Plex Pass subscription. Plex documents that terminating a session fails when the server does not have the feature enabled.")
		}
	} else {
		same := caps[providers.CapSessions]
		for _, c := range []providers.Capability{providers.CapTranscodeDetails, providers.CapRemoteAddress, providers.CapTranscodeSpeed, providers.CapHWAccelInfo, providers.CapStopPlayback} {
			caps[c] = same
		}
	}
	caps[providers.CapSendMessage] = unavailable("The Plex Media Server API documents no way to show a message on a client.")
	caps[providers.CapClientBuffering] = unavailable("Plex clients can report a 'buffering' player state (community-documented), but Waywatch does not record it separately yet.")

	switch {
	case !sessionsOK:
		caps[providers.CapRealtimeEvents] = caps[providers.CapSessions]
	case root.MediaContainer.EventStream != nil && !bool(*root.MediaContainer.EventStream):
		caps[providers.CapRealtimeEvents] = unavailable("This server reports that its event stream is off; sessions are polled.")
	default:
		caps[providers.CapRealtimeEvents] = providers.CapabilityStatus{Support: providers.SupportNative, Note: "Playback changes, positions and transcode progress are pushed over a WebSocket. The message format is community-documented only, so the session list is still read about once a minute and when something starts or stops."}
	}

	r, err = p.probe(ctx, "/library/sections/all", nil, nil)
	if err != nil {
		return nil, err
	}
	caps[providers.CapLibraries] = status(r, "")
	caps[providers.CapLibraryCounts] = status(r, "Playable items: movies, episodes, tracks and photos.")
	caps[providers.CapRecentlyAdded] = status(r, "Newest movies, episodes and tracks.")
	caps[providers.CapImages] = status(r, "Artwork stored on the server; artwork held at an external URL is not proxied.")
	caps[providers.CapLibraryItems] = status(r, "Movies, shows, episodes and tracks per library. Format details come from the section listing; HDR is known only when Plex includes the video stream.")

	r, err = p.probe(ctx, "/status/sessions/history/all", pageQuery(0, 1), nil)
	if err != nil {
		return nil, err
	}
	caps[providers.CapHistoryImport] = status(r, "Plex's own history records only when an item was watched: no play time, method or client. For full history, import from Tautulli.")

	r, err = p.probe(ctx, "/butler", nil, nil)
	if err != nil {
		return nil, err
	}
	caps[providers.CapScheduledTasks] = status(r, "Plex lists its maintenance tasks and what it is doing now, but not when a task last ran.")

	caps[providers.CapUsers] = unavailable("The Plex Media Server API reference documents no account list; users are recorded as they appear in sessions.")
	caps[providers.CapUserManagement] = unavailable("Plex accounts are managed on plex.tv, not through the server API.")
	caps[providers.CapDevices] = unavailable("The Plex Media Server API reference documents no device list.")
	caps[providers.CapActivityLog] = unavailable("Plex has no activity log endpoint in its API reference.")
	p.localCapabilities(ctx, caps)
	return caps.Normalize(), nil
}
