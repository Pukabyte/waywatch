package silo

import (
	"context"
	"strings"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func TestDetectCapabilitiesUnscopedKey(t *testing.T) {
	_, srv := newFakeSilo(t)
	caps, err := newTestProvider(t, srv, testKey).DetectCapabilities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	native := []providers.Capability{
		providers.CapSessions, providers.CapRealtimeEvents, providers.CapTranscodeDetails, providers.CapHWAccelInfo,
		providers.CapRemoteAddress, providers.CapStopPlayback, providers.CapSendMessage, providers.CapUsers,
		providers.CapDevices, providers.CapLibraries, providers.CapRecentlyAdded, providers.CapScheduledTasks,
		providers.CapHistoryImport, providers.CapActivityLog,
	}
	for _, c := range native {
		if caps[c].Support != providers.SupportNative {
			t.Errorf("%s = %+v, want native", c, caps[c])
		}
	}
	unavailable := []providers.Capability{
		providers.CapTranscodeSpeed, providers.CapClientBuffering, providers.CapLibraryCounts,
		providers.CapUserManagement,
	}
	for _, c := range unavailable {
		if caps[c].Support != providers.SupportUnavailable || caps[c].Note == "" {
			t.Errorf("%s = %+v, want unavailable with a note", c, caps[c])
		}
	}
	if caps[providers.CapTranscodeSpeed].Note != "Silo's API does not report transcoder speed, framerate or progress." {
		t.Errorf("transcode_speed note = %q", caps[providers.CapTranscodeSpeed].Note)
	}
	if !strings.Contains(caps[providers.CapHistoryImport].Note, "unverified") {
		t.Errorf("history_import note = %q", caps[providers.CapHistoryImport].Note)
	}
	for _, c := range providers.AllCapabilities {
		if _, ok := caps[c]; !ok {
			t.Errorf("%s missing", c)
		}
	}
}

func TestDetectCapabilitiesMonitorScopedKey(t *testing.T) {
	f, srv := newFakeSilo(t)
	// An admin:monitor:read key: libraries, tasks and session control are
	// outside its scope and answer 403.
	f.forbidden["/api/v2/libraries"] = true
	f.forbidden["/api/v2/admin/tasks"] = true
	f.forbidden["/api/v2/admin/logs/audit"] = true
	f.forbidden["/api/v2/admin/sessions/command-capabilities"] = true
	caps, err := newTestProvider(t, srv, testKey).DetectCapabilities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	check := func(c providers.Capability, wantNote string) {
		t.Helper()
		s := caps[c]
		if s.Support != providers.SupportUnavailable || !strings.Contains(s.Note, wantNote) {
			t.Errorf("%s = %+v, want unavailable with note containing %q", c, s, wantNote)
		}
	}
	check(providers.CapLibraries, "unscoped administrator API key")
	check(providers.CapScheduledTasks, "unscoped administrator API key")
	check(providers.CapActivityLog, "unscoped administrator API key")
	check(providers.CapStopPlayback, "admin:sessions:control")
	check(providers.CapSendMessage, "admin:sessions:control")
	for _, c := range []providers.Capability{providers.CapSessions, providers.CapUsers, providers.CapDevices, providers.CapRecentlyAdded, providers.CapRealtimeEvents} {
		if caps[c].Support != providers.SupportNative {
			t.Errorf("%s = %+v, want native", c, caps[c])
		}
	}
}

func TestDetectCapabilitiesWithoutMonitorScope(t *testing.T) {
	f, srv := newFakeSilo(t)
	for _, p := range []string{"/api/v2/admin/sessions/capabilities", "/api/v2/admin/users", "/api/v2/admin/devices", "/api/v2/admin/catalog/items", "/api/v2/admin/playback-history"} {
		f.forbidden[p] = true
	}
	caps, err := newTestProvider(t, srv, testKey).DetectCapabilities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []providers.Capability{providers.CapSessions, providers.CapRealtimeEvents, providers.CapTranscodeDetails, providers.CapUsers, providers.CapDevices, providers.CapRecentlyAdded} {
		if caps[c].Support != providers.SupportUnavailable || !strings.Contains(caps[c].Note, "admin:monitor:read") {
			t.Errorf("%s = %+v", c, caps[c])
		}
	}
}

func TestDetectCapabilitiesBadKey(t *testing.T) {
	_, srv := newFakeSilo(t)
	_, err := newTestProvider(t, srv, "sa_wrong").DetectCapabilities(context.Background())
	if providers.KindOf(err) != providers.ErrUnauthorized {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "sa_wrong") {
		t.Fatal("error leaks the key")
	}
}
