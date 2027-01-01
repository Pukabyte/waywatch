package silo

import (
	"context"
	"net/http"
	"net/url"
	"slices"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// probeResult classifies one capability probe.
type probeResult int

const (
	probeOK        probeResult = iota
	probeForbidden             // 403: the key's scope does not admit the endpoint
	probeMissing               // 404: this Silo build lacks the endpoint
	probeFailed                // anything else (5xx, protocol): undetermined
)

func (p *Provider) probe(ctx context.Context, path string, q url.Values, out any) (probeResult, error) {
	err := p.readClient(path).Do(ctx, http.MethodGet, path, q, nil, out)
	if err == nil {
		return probeOK, nil
	}
	switch statusOf(err) {
	case http.StatusForbidden:
		return probeForbidden, nil
	case http.StatusNotFound:
		return probeMissing, nil
	case http.StatusUnauthorized:
		return probeFailed, withHint(err, providers.ErrUnauthorized, "Silo rejected the API key. Check that it is correct and not deleted.")
	}
	switch providers.KindOf(err) {
	case providers.ErrUnreachable, providers.ErrTLS, providers.ErrBlocked:
		return probeFailed, err
	}
	return probeFailed, nil
}

func status(r probeResult, okNote, forbiddenNote string) providers.CapabilityStatus {
	switch r {
	case probeOK:
		return providers.CapabilityStatus{Support: providers.SupportNative, Note: okNote}
	case probeForbidden:
		return providers.CapabilityStatus{Support: providers.SupportUnavailable, Note: forbiddenNote}
	case probeMissing:
		return providers.CapabilityStatus{Support: providers.SupportUnavailable, Note: "This Silo server does not have the endpoint (older or newer API build)."}
	}
	return providers.CapabilityStatus{Support: providers.SupportUnknown, Note: "The probe failed; detection will be retried."}
}

func unavailable(note string) providers.CapabilityStatus {
	return providers.CapabilityStatus{Support: providers.SupportUnavailable, Note: note}
}

// DetectCapabilities probes each scope-dependent endpoint with the
// configured key. What a Silo key may do depends on its scopes, so a 403 is
// reported as unavailable with a note naming the missing scope or key type.
// A 401 or a transport failure aborts detection with an error.
func (p *Provider) DetectCapabilities(ctx context.Context) (providers.Capabilities, error) {
	caps := providers.Capabilities{}
	one := url.Values{"limit": {"1"}}
	const needMonitor = "Requires the admin:monitor:read scope on an administrator's API key."
	const needUnscoped = "Requires an unscoped administrator API key; admin:monitor:read does not cover this endpoint."
	const needControl = "Requires the admin:sessions:control scope (or an unscoped administrator API key)."

	// Sessions and the details carried on session rows.
	var sc sessionCapabilities
	r, err := p.probe(ctx, apiPrefix+"/admin/sessions/capabilities", nil, &sc)
	if err != nil {
		return nil, err
	}
	if r == probeOK && !sc.Allowed {
		r = probeForbidden
	}
	caps[providers.CapSessions] = status(r, "", needMonitor)
	sessionsOK := r == probeOK
	if sessionsOK {
		caps[providers.CapTranscodeDetails] = providers.CapabilityStatus{Support: providers.SupportNative, Note: "Play method, per-stream decisions, codecs and transcode reasons. Silo reports no dynamic-range format on live sessions."}
		caps[providers.CapRemoteAddress] = providers.CapabilityStatus{Support: providers.SupportNative}
		if sc.TranscodeHWAccel {
			caps[providers.CapHWAccelInfo] = providers.CapabilityStatus{Support: providers.SupportNative}
		} else {
			caps[providers.CapHWAccelInfo] = unavailable("This Silo build does not report the hardware acceleration backend on sessions.")
		}
	} else {
		same := caps[providers.CapSessions]
		caps[providers.CapTranscodeDetails] = same
		caps[providers.CapRemoteAddress] = same
		caps[providers.CapHWAccelInfo] = same
	}
	caps[providers.CapTranscodeSpeed] = unavailable("Silo's API does not report transcoder speed, framerate or progress.")
	caps[providers.CapClientBuffering] = unavailable("Silo's API does not report client buffering state.")

	// Realtime: the events socket with the sessions channel.
	switch {
	case !sessionsOK:
		caps[providers.CapRealtimeEvents] = caps[providers.CapSessions]
	case !sc.LifecycleEvents:
		caps[providers.CapRealtimeEvents] = unavailable("This Silo build does not publish playback lifecycle events; sessions are polled.")
	default:
		var ec eventsCapabilities
		r, err := p.probe(ctx, apiPrefix+"/events/capabilities", nil, &ec)
		if err != nil {
			return nil, err
		}
		if r == probeOK && (!ec.Allowed || !slices.Contains(ec.Channels, "sessions")) {
			r = probeForbidden
		}
		caps[providers.CapRealtimeEvents] = status(r, "Session start, pause, resume and stop are pushed; positions are read every 30 seconds. Delivery is at most once.", "The sessions event channel requires the admin:monitor:read scope on an administrator's API key.")
	}

	// Session control.
	var cc commandCapabilities
	r, err = p.probe(ctx, apiPrefix+"/admin/sessions/command-capabilities", nil, &cc)
	if err != nil {
		return nil, err
	}
	if r == probeOK && (!cc.Allowed || !cc.Available) {
		r = probeForbidden
	}
	stop, msg := status(r, "", needControl), status(r, "", needControl)
	if r == probeOK {
		if !slices.Contains(cc.Actions, "stop") {
			stop = unavailable("This Silo server does not offer the stop command.")
		}
		if !slices.Contains(cc.Actions, "message") {
			msg = unavailable("This Silo server does not offer the message command.")
		}
	}
	caps[providers.CapStopPlayback] = stop
	caps[providers.CapSendMessage] = msg

	// Users, devices, recently added: admin:monitor:read.
	for _, pr := range []struct {
		cap  providers.Capability
		path string
		note string
	}{
		{providers.CapUsers, apiPrefix + "/admin/users", "Lists accounts; Silo's household profiles are not tracked separately."},
		{providers.CapDevices, apiPrefix + "/admin/devices", ""},
		{providers.CapRecentlyAdded, apiPrefix + "/admin/catalog/items", "Movies and episodes from the admin catalog listing."},
		{providers.CapLibraryItems, apiPrefix + "/admin/catalog/items", "Movies, series and episodes with file versions, sizes and genres from the admin catalog listing. Silo reports no runtime and no video width."},
	} {
		r, err := p.probe(ctx, pr.path, one, nil)
		if err != nil {
			return nil, err
		}
		caps[pr.cap] = status(r, pr.note, needMonitor)
	}

	// Libraries and tasks: unscoped admin key only.
	r, err = p.probe(ctx, apiPrefix+"/libraries", nil, nil)
	if err != nil {
		return nil, err
	}
	caps[providers.CapLibraries] = status(r, "", needUnscoped)
	caps[providers.CapLibraryCounts] = unavailable("Silo's library list carries no item counts.")

	r, err = p.probe(ctx, apiPrefix+"/admin/tasks", nil, nil)
	if err != nil {
		return nil, err
	}
	caps[providers.CapScheduledTasks] = status(r, "Task state is per Silo API process.", needUnscoped)

	r, err = p.probe(ctx, apiPrefix+"/admin/logs/audit", one, nil)
	if err != nil {
		return nil, err
	}
	caps[providers.CapActivityLog] = status(r, "From Silo's audit log of administrative requests.", needUnscoped)

	// History: Silo stores rich per-play history readable with
	// admin:monitor:read; the importer reads it page by page.
	r, err = p.probe(ctx, apiPrefix+"/admin/playback-history", one, nil)
	if err != nil {
		return nil, err
	}
	caps[providers.CapHistoryImport] = status(r,
		"Imports finished plays from /api/v2/admin/playback-history. The importer follows Silo's source and OpenAPI contract; it is unverified against a live server.",
		needMonitor)

	// Artwork: posters always; the rest depends on the key and on how Silo
	// delivers its images.
	r, err = p.probe(ctx, apiPrefix+"/profiles", nil, nil)
	if err != nil {
		return nil, err
	}
	artNote := "Posters, backdrops and title logos."
	if r != probeOK {
		artNote = "Posters only. Backdrops and title logos need an unscoped administrator API key, or the catalog:read scope on this one."
	} else {
		var img struct {
			Delivery string `json:"delivery"`
		}
		if _, err = p.probe(ctx, apiPrefix+"/images/capabilities", nil, &img); err != nil {
			return nil, err
		}
		if img.Delivery == "direct" {
			artNote = "Posters. This Silo delivers backdrops and title logos from other hosts: Waywatch loads them from TMDB, MediUX and TheTVDB, but not from other object storage."
		}
	}
	caps[providers.CapImages] = providers.CapabilityStatus{Support: providers.SupportNative, Note: artNote}
	caps[providers.CapUserManagement] = unavailable("Silo's published API documents reading accounts (/api/v2/admin/users) but no endpoint to enable or disable one, so Waywatch cannot do it.")

	return caps.Normalize(), nil
}
