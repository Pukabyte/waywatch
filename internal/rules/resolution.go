package rules

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

// Playback-quality and device conditions: stream resolution and first-seen
// devices. Both only use data Waywatch already stores for plays and devices.
const (
	CondStreamResolution ConditionKind = "stream_resolution"
	CondNewDevice        ConditionKind = "new_device"
)

// deviceRefresh is how often the first-seen times of recent devices are
// re-read while a new-device rule is enabled.
const deviceRefresh = 15 * time.Second

func init() {
	Register(ConditionDef{
		Kind: CondStreamResolution, Name: "Stream resolution at or above a limit", Category: "playback", Available: true, Subject: "session",
		Description: "A session streams video at or above the given height, measured on the original file or on what is delivered to the viewer. Combine it with a playback method (for example only transcodes) to catch 4K transcodes. Each session is its own subject.",
		Params: []ParamDef{
			{Key: "min_height", Label: "Minimum video height", Type: ParamInt, Min: 144, Max: 8640, Default: 2000.0, Unit: "pixels",
				Description: "The rule fires at or above this height. 2000 or more is 4K; 1000 is 1080p."},
			{Key: "measure", Label: "Measure", Type: ParamEnum, Default: "source",
				Options:     []Option{{"source", "The original file"}, {"delivered", "What is delivered"}},
				Description: "Use the height of the file being played, or of the stream sent to the viewer. A transcode whose delivered height the server does not report never matches the delivered measure."},
			{Key: "method", Label: "Playback method", Type: ParamEnum, Default: "any",
				Options:     []Option{{"any", "Any method"}, {"transcode", "Transcodes only"}, {"direct", "Direct play and direct stream only"}},
				Description: "Only count sessions that play this way."},
			{Key: "include_paused", Label: "Count paused sessions", Type: ParamBool, Default: true,
				Description: "Paused sessions may still hold a transcoder."},
		},
		Filters: sessionFilters, Exceptions: allExceptions, Actions: []ActionKind{ActNotify, ActMessage, ActStop},
		Hold: true, Replay: ReplayPlays, DefaultCooldownSeconds: 3600,
		ReplayNote: "Replayed from the resolution and playback method recorded with each play. Plays whose server did not report a resolution are not counted, and a play that switched method part-way is counted by its final method.",
		Note:       "To leave administrators out, add their user names under exceptions. Message and stop act on the matching session. Start with notify only.",
		Evaluate:   evalStreamResolution,
	})
	Register(ConditionDef{
		Kind: CondNewDevice, Name: "New device first seen", Category: "playback", Available: true, Subject: "device",
		Description: "A device appeared for the first time within the window. Waywatch counts a device as new when its server-reported device id was not in the device inventory before, the same definition as the New device detected notification trigger. Sessions without a device id are never new.",
		Params: []ParamDef{
			{Key: "window_minutes", Label: "Seen for the first time within", Type: ParamInt, Min: 5, Max: 1440, Default: 60.0, Unit: "minutes",
				Description: "A device stays new, and matches while it plays, for this long after it was first seen."},
		},
		Filters: sessionFilters, Exceptions: allExceptions, Actions: []ActionKind{ActNotify},
		Hold: true, Replay: ReplayPlays, DefaultCooldownSeconds: 24 * 3600,
		ReplayNote: "Replayed from the first-seen time of each device in the inventory. Devices Waywatch learned about from imported history count from their first recorded play.",
		Note:       "One notification per device (the cooldown is per device). A device that is only ever seen after the window has passed is not reported; for an instant alert on every first sighting use the New device detected trigger in Notifications.",
		Evaluate:   evalNewDevice,
	})
}

// deliveredHeight is the height of the stream the viewer receives, or 0 when
// it is unknown.
func deliveredHeight(s Session) int {
	if s.StreamHeight > 0 {
		return s.StreamHeight
	}
	if s.Method == "transcode" {
		return 0 // the output size was not reported
	}
	return s.SourceHeight
}

func methodWanted(want, method string) bool {
	switch want {
	case "transcode":
		return method == "transcode"
	case "direct":
		return method != "transcode"
	}
	return true
}

func evalStreamResolution(r *Rule, w *World) []Match {
	min := r.Params.Int("min_height")
	delivered := r.Params.String("measure") == "delivered"
	want := r.Params.String("method")
	what := "source"
	if delivered {
		what = "delivered"
	}
	var hits []Session
	heights := map[string]int{}
	for _, s := range liveCounted(r, w, r.Params.Bool("include_paused")) {
		h := s.SourceHeight
		if delivered {
			h = deliveredHeight(s)
		}
		if h < min || !methodWanted(want, s.Method) {
			continue
		}
		heights[s.key()] = h
		hits = append(hits, s)
	}
	oldestFirst(hits)
	var out []Match
	for _, s := range hits {
		h := heights[s.key()]
		label := fmt.Sprintf("%s on %s", s.UserName, w.serverName(s.ServerID))
		how := s.Method
		if how == "" {
			how = "unknown method"
		}
		out = append(out, Match{SubjectKey: "session:" + s.key(), Subject: label, ServerID: s.ServerID, Value: float64(h), Threshold: float64(min),
			Unit: "px", Summary: fmt.Sprintf("%s is streaming %s video at %dp or higher (%s height %d, %s): %s (%s).",
				label, what, min, what, h, how, s.Title, s.Client),
			Sessions: []Session{s}, Targets: []Session{s}})
	}
	return out
}

func evalNewDevice(r *Rule, w *World) []Match {
	window := minutesParam(r, "window_minutes")
	byDevice := map[string][]Session{}
	for _, s := range liveCounted(r, w, true) {
		if s.DeviceID == "" || s.DeviceFirstSeen.IsZero() || s.DeviceFirstSeen.After(w.Now) || w.Now.Sub(s.DeviceFirstSeen) > window {
			continue
		}
		k := fmt.Sprintf("server:%d:device:%s", s.ServerID, s.DeviceID)
		byDevice[k] = append(byDevice[k], s)
	}
	keys := make([]string, 0, len(byDevice))
	for k := range byDevice {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []Match
	for _, k := range keys {
		list := byDevice[k]
		oldestFirst(list)
		s := list[0]
		age := w.Now.Sub(s.DeviceFirstSeen)
		name := s.DeviceName
		if name == "" {
			name = "unnamed device"
		}
		out = append(out, Match{SubjectKey: k, Subject: fmt.Sprintf("%s on %s", name, w.serverName(s.ServerID)), ServerID: s.ServerID,
			Value: float64(int(age.Minutes())), Threshold: window.Minutes(), Unit: "minutes",
			Summary: fmt.Sprintf("New device on %s: %s (%s), first used by %s %s ago.",
				w.serverName(s.ServerID), name, s.Client, s.UserName, minutes(age)),
			Sessions: capSessions(list), Targets: []Session{}})
	}
	return out
}

// usesNewDevice reports whether an enabled rule needs device first-seen times.
func usesNewDevice(rules []*Rule) bool {
	for _, r := range rules {
		if r.Enabled && r.Condition == CondNewDevice {
			return true
		}
	}
	return false
}

// applyDeviceFirstSeen sets the first-seen time on live sessions from a map
// keyed "<server id>:<device id>".
func (w *World) applyDeviceFirstSeen(m map[string]time.Time) {
	if len(m) == 0 {
		return
	}
	for i := range w.Sessions {
		s := &w.Sessions[i]
		if s.DeviceID != "" {
			if t, ok := m[fmt.Sprintf("%d:%s", s.ServerID, s.DeviceID)]; ok {
				s.DeviceFirstSeen = t
			}
		}
	}
}

// loadRecentDevices reads the first-seen time of devices added to the
// inventory in the last day, keyed "<server id>:<device id>".
func loadRecentDevices(ctx context.Context, db *database.DB, now time.Time) (map[string]time.Time, error) {
	rows, err := db.R.QueryContext(ctx, `SELECT server_id,remote_id,first_seen_at FROM devices WHERE first_seen_at>=?`, now.Add(-24*time.Hour).UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var sid, at int64
		var remote string
		if err := rows.Scan(&sid, &remote, &at); err != nil {
			return nil, err
		}
		out[fmt.Sprintf("%d:%s", sid, remote)] = time.UnixMilli(at)
	}
	return out, rows.Err()
}

func (e *Engine) refreshDevices(ctx context.Context, now time.Time, rules []*Rule) {
	if !usesNewDevice(rules) {
		e.devSeen = nil
		return
	}
	if e.devSeen != nil && now.Sub(e.devSeenAt) < deviceRefresh {
		return
	}
	m, err := loadRecentDevices(ctx, e.db, now)
	if err != nil {
		if ctx.Err() == nil {
			e.log.Warn("rules: load recent devices", "err", err)
		}
		return
	}
	e.devSeen, e.devSeenAt = m, now
}
