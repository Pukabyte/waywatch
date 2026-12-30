package main

// TEST FIXTURE ONLY. See main.go. Endpoints and field names follow the calls
// made by internal/providers/jellyfin; payload shapes follow the synthesized
// fixtures in internal/providers/jellyfin/testdata. Nothing here was captured
// from, or checked against, a live Jellyfin server.

import (
	"bytes"
	"crypto/md5" //nolint:gosec // only derives stable fake ids
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultAPIKey is the API key the fixture accepts unless -api-key is given.
const DefaultAPIKey = "e2e-fixture-api-key"

// Version is the Jellyfin version every fake server reports. It is below
// 10.11 on purpose: the adapter then uses polling instead of the WebSocket
// push channel, which this fixture does not implement.
const Version = "10.10.7"

const ticksPerSecond = 10_000_000

// SessionSpec is what a test sends to PUT /control/{key}/sessions to describe
// one playing client. Zero values get sensible defaults.
type SessionSpec struct {
	ID             string  `json:"id"`
	User           string  `json:"user"`
	Kind           string  `json:"kind"` // "movie" (default) or "episode"
	Title          string  `json:"title"`
	Series         string  `json:"series"`
	Season         int     `json:"season"`
	Episode        int     `json:"episode"`
	Year           int     `json:"year"`
	Paused         bool    `json:"paused"`
	Method         string  `json:"method"`       // DirectPlay (default), DirectStream or Transcode
	PositionPct    float64 `json:"position_pct"` // starting position, percent of the runtime
	RuntimeMinutes int     `json:"runtime_minutes"`
	Client         string  `json:"client"`
	Device         string  `json:"device"`
	RemoteAddress  string  `json:"remote_address"`
	File           string  `json:"file"` // path of the played file
}

// Message is one DisplayMessage command a fake server received.
type Message struct {
	SessionID string `json:"session_id"`
	Header    string `json:"header"`
	Text      string `json:"text"`
}

type session struct {
	spec    SessionSpec
	basePos int64 // ticks at baseAt
	baseAt  time.Time
	runtime int64 // ticks
}

func (s *session) position(now time.Time) int64 {
	pos := s.basePos
	if !s.spec.Paused {
		pos += int64(now.Sub(s.baseAt).Seconds() * ticksPerSecond)
	}
	return min(pos, s.runtime)
}

type fakeServer struct {
	key      string
	sessions []*session
	messages []Message
	stopped  []string
	disabled map[string]bool // user id -> IsDisabled, set through POST /Users/{id}/Policy
	library  []libItem
}

// Fake serves any number of fake Jellyfin servers below /srv/{key}/.
type Fake struct {
	apiKey string
	poster []byte

	mu      sync.Mutex
	servers map[string]*fakeServer
}

// New returns the fixture's HTTP handler.
func New(apiKey string) http.Handler {
	f := &Fake{apiKey: apiKey, poster: posterPNG(), servers: map[string]*fakeServer{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })

	// Test control channel.
	mux.HandleFunc("PUT /control/{key}/sessions", f.putSessions)
	mux.HandleFunc("GET /control/{key}/commands", f.getCommands)
	mux.HandleFunc("PUT /control/{key}/library", f.putLibrary)

	// Jellyfin API subset.
	mux.HandleFunc("GET /srv/{key}/System/Info/Public", f.publicInfo)
	mux.HandleFunc("GET /srv/{key}/System/Info", f.authed(f.systemInfo))
	mux.HandleFunc("GET /srv/{key}/Sessions", f.authed(f.listSessions))
	mux.HandleFunc("POST /srv/{key}/Sessions/{id}/Playing/Stop", f.authed(f.stopSession))
	mux.HandleFunc("POST /srv/{key}/Sessions/{id}/Message", f.authed(f.messageSession))
	mux.HandleFunc("GET /srv/{key}/Users", f.authed(f.listUsers))
	mux.HandleFunc("GET /srv/{key}/Users/{id}", f.authed(f.getUser))
	mux.HandleFunc("POST /srv/{key}/Users/{id}/Policy", f.authed(f.postPolicy))
	mux.HandleFunc("GET /srv/{key}/Devices", f.authed(f.listDevices))
	mux.HandleFunc("GET /srv/{key}/Library/VirtualFolders", f.authed(f.virtualFolders))
	mux.HandleFunc("GET /srv/{key}/Items", f.authed(f.items))
	mux.HandleFunc("GET /srv/{key}/Items/{id}/Images/{type}", f.authed(f.image))
	mux.HandleFunc("GET /srv/{key}/Plugins", f.authed(func(w http.ResponseWriter, _ *http.Request, _ *fakeServer) {
		writeJSON(w, []any{})
	}))
	mux.HandleFunc("GET /srv/{key}/ScheduledTasks", f.authed(func(w http.ResponseWriter, _ *http.Request, _ *fakeServer) {
		writeJSON(w, []any{
			map[string]any{"Id": "scan", "Name": "Scan Media Library", "Category": "Library", "State": "Running", "CurrentProgressPercentage": 40,
				"Triggers": []any{map[string]any{"Type": "IntervalTrigger", "IntervalTicks": 432000000000}}},
			map[string]any{"Id": "clean", "Name": "Clean Cache Directory", "Category": "Maintenance", "State": "Idle", "Triggers": []any{},
				"LastExecutionResult": map[string]any{"StartTimeUtc": "2026-12-01T03:00:00Z", "EndTimeUtc": "2026-12-01T03:00:05Z", "Status": "Failed", "ErrorMessage": "Disk is full"}},
		})
	}))
	mux.HandleFunc("GET /srv/{key}/System/ActivityLog/Entries", f.authed(func(w http.ResponseWriter, r *http.Request, _ *fakeServer) {
		start, _ := strconv.Atoi(r.URL.Query().Get("startIndex"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		const total = 60
		items := []any{}
		for i := start; i < min(start+limit, total); i++ {
			items = append(items, map[string]any{"Id": total - i, "Name": fmt.Sprintf("Log entry %d", total-i), "Type": "TaskCompleted",
				"Date": "2026-12-01T03:00:00Z", "Severity": "Information"})
		}
		writeJSON(w, map[string]any{"Items": items, "TotalRecordCount": total, "StartIndex": start})
	}))
	return mux
}

var keyPattern = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

// server returns the fake server for the request's {key}, creating it on
// first use. The caller must hold f.mu.
func (f *Fake) server(r *http.Request) *fakeServer {
	key := r.PathValue("key")
	if !keyPattern.MatchString(key) {
		return nil
	}
	s := f.servers[key]
	if s == nil {
		s = &fakeServer{key: key}
		f.servers[key] = s
	}
	return s
}

func (f *Fake) authed(h func(http.ResponseWriter, *http.Request, *fakeServer)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if tokenFrom(r.Header.Get("Authorization")) != f.apiKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		s := f.server(r)
		if s == nil {
			http.NotFound(w, r)
			return
		}
		h(w, r, s)
	}
}

var tokenPattern = regexp.MustCompile(`Token="([^"]*)"`)

// tokenFrom reads Token="..." from a MediaBrowser Authorization header.
func tokenFrom(h string) string {
	if !strings.HasPrefix(h, "MediaBrowser ") {
		return ""
	}
	m := tokenPattern.FindStringSubmatch(h)
	if m == nil {
		return ""
	}
	v, err := url.QueryUnescape(m[1])
	if err != nil {
		return ""
	}
	return v
}

// ---------------------------------------------------------------- control

func (f *Fake) putSessions(w http.ResponseWriter, r *http.Request) {
	var specs []SessionSpec
	if err := json.NewDecoder(r.Body).Decode(&specs); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.server(r)
	if s == nil {
		http.NotFound(w, r)
		return
	}
	now := time.Now()
	old := map[string]*session{}
	for _, cur := range s.sessions {
		old[cur.spec.ID] = cur
	}
	next := make([]*session, 0, len(specs))
	for _, spec := range specs {
		spec = withDefaults(spec)
		ns := &session{spec: spec, baseAt: now, runtime: int64(spec.RuntimeMinutes) * 60 * ticksPerSecond}
		if prev := old[spec.ID]; prev != nil && itemKey(prev.spec) == itemKey(spec) {
			ns.basePos = prev.position(now) // same play continues where it was
		} else {
			ns.basePos = int64(spec.PositionPct / 100 * float64(ns.runtime))
		}
		next = append(next, ns)
	}
	s.sessions = next
	w.WriteHeader(http.StatusNoContent)
}

func (f *Fake) getCommands(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.server(r)
	if s == nil {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, map[string]any{"messages": append([]Message{}, s.messages...), "stopped": append([]string{}, s.stopped...)})
}

func withDefaults(s SessionSpec) SessionSpec {
	if s.ID == "" {
		s.ID = "session-1"
	}
	if s.User == "" {
		s.User = "alice"
	}
	if s.Kind == "" {
		s.Kind = "movie"
	}
	if s.Title == "" {
		s.Title = "Example Movie"
	}
	if s.Kind == "episode" {
		if s.Series == "" {
			s.Series = "Example Show"
		}
		if s.Season == 0 {
			s.Season = 1
		}
		if s.Episode == 0 {
			s.Episode = 1
		}
	}
	if s.Year == 0 {
		s.Year = 2024
	}
	if s.Method == "" {
		s.Method = "DirectPlay"
	}
	if s.RuntimeMinutes == 0 {
		s.RuntimeMinutes = 120
	}
	if s.Client == "" {
		s.Client = "Jellyfin Web"
	}
	if s.Device == "" {
		s.Device = "Firefox"
	}
	if s.RemoteAddress == "" {
		s.RemoteAddress = "192.168.1.50"
	}
	return s
}

func itemKey(s SessionSpec) string { return s.Kind + "\x00" + s.Series + "\x00" + s.Title }

// ---------------------------------------------------------------- identity

func (s *fakeServer) id() string { return fakeID("server", s.key) }

func (s *fakeServer) publicInfo() map[string]any {
	return map[string]any{
		"LocalAddress":           "http://192.168.1.10:8096",
		"ServerName":             s.key,
		"Version":                Version,
		"ProductName":            "Jellyfin Server",
		"OperatingSystem":        "Linux",
		"Id":                     s.id(),
		"StartupWizardCompleted": true,
	}
}

func (f *Fake) publicInfo(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.server(r)
	if s == nil {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, s.publicInfo())
}

func (f *Fake) systemInfo(w http.ResponseWriter, _ *http.Request, s *fakeServer) {
	info := s.publicInfo()
	info["OperatingSystemDisplayName"] = "Linux"
	info["HasPendingRestart"] = false
	info["IsShuttingDown"] = false
	info["PackageName"] = "e2e-fixture"
	writeJSON(w, info)
}

// ---------------------------------------------------------------- sessions

func (f *Fake) listSessions(w http.ResponseWriter, _ *http.Request, s *fakeServer) {
	now := time.Now()
	out := make([]map[string]any, 0, len(s.sessions))
	for _, cur := range s.sessions {
		out = append(out, sessionDTO(s, cur, now))
	}
	writeJSON(w, out)
}

func (f *Fake) stopSession(w http.ResponseWriter, r *http.Request, s *fakeServer) {
	id := r.PathValue("id")
	kept := s.sessions[:0]
	found := false
	for _, cur := range s.sessions {
		if fakeID("session", s.key, cur.spec.ID) == id {
			found = true
			continue // a well-behaved client stops when told to
		}
		kept = append(kept, cur)
	}
	s.sessions = kept
	if !found {
		http.NotFound(w, r)
		return
	}
	s.stopped = append(s.stopped, id)
	w.WriteHeader(http.StatusNoContent)
}

func (f *Fake) messageSession(w http.ResponseWriter, r *http.Request, s *fakeServer) {
	var body struct {
		Header string `json:"Header"`
		Text   string `json:"Text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	s.messages = append(s.messages, Message{SessionID: r.PathValue("id"), Header: body.Header, Text: body.Text})
	w.WriteHeader(http.StatusNoContent)
}

func sessionDTO(s *fakeServer, cur *session, now time.Time) map[string]any {
	sp := cur.spec
	item := itemDTO(sp, cur.runtime)
	d := map[string]any{
		"Id":                 fakeID("session", s.key, sp.ID),
		"UserId":             fakeID("user", sp.User),
		"UserName":           sp.User,
		"Client":             sp.Client,
		"DeviceName":         sp.Device,
		"DeviceId":           fakeID("device", sp.Device, sp.User),
		"ApplicationVersion": Version,
		"RemoteEndPoint":     sp.RemoteAddress,
		"LastActivityDate":   now.UTC().Format(time.RFC3339Nano),
		"PlayState": map[string]any{
			"PositionTicks":    cur.position(now),
			"CanSeek":          true,
			"IsPaused":         sp.Paused,
			"IsMuted":          false,
			"AudioStreamIndex": 1,
			"MediaSourceId":    item["Id"],
			"PlayMethod":       sp.Method,
		},
		"NowPlayingItem": item,
	}
	if sp.Method == "Transcode" {
		d["TranscodingInfo"] = map[string]any{
			"AudioCodec":               "aac",
			"VideoCodec":               "h264",
			"Container":                "ts",
			"IsVideoDirect":            false,
			"IsAudioDirect":            false,
			"Bitrate":                  8_000_000,
			"Framerate":                47.9,
			"CompletionPercentage":     12.5,
			"Width":                    1920,
			"Height":                   1080,
			"AudioChannels":            2,
			"HardwareAccelerationType": "none",
			"TranscodeReasons":         []string{"VideoCodecNotSupported", "AudioCodecNotSupported"},
		}
	}
	return d
}

func itemDTO(sp SessionSpec, runtime int64) map[string]any {
	id := fakeID("item", itemKey(sp))
	it := map[string]any{
		"Name":           sp.Title,
		"Id":             id,
		"Type":           "Movie",
		"MediaType":      "Video",
		"DateCreated":    "2026-03-02T11:15:42.0000000Z",
		"Container":      "mkv",
		"Path":           sp.File,
		"RunTimeTicks":   runtime,
		"ProductionYear": sp.Year,
		"ImageTags":      map[string]string{"Primary": fakeID("tag", id)},
		"MediaStreams": []map[string]any{
			{"Type": "Video", "Index": 0, "Codec": "h264", "Width": 1920, "Height": 1080, "BitRate": 9_500_000,
				"AverageFrameRate": 23.976025, "RealFrameRate": 23.976025, "VideoRange": "SDR", "VideoRangeType": "SDR", "IsDefault": true},
			{"Type": "Audio", "Index": 1, "Codec": "aac", "Channels": 2, "BitRate": 256_000, "IsDefault": true},
		},
	}
	if sp.Kind == "episode" {
		seriesID := fakeID("series", sp.Series)
		it["Type"] = "Episode"
		it["SeriesName"] = sp.Series
		it["SeriesId"] = seriesID
		it["SeriesPrimaryImageTag"] = fakeID("tag", seriesID)
		it["ParentIndexNumber"] = sp.Season
		it["IndexNumber"] = sp.Episode
		it["MediaStreams"] = []map[string]any{
			{"Type": "Video", "Index": 0, "Codec": "hevc", "Width": 3840, "Height": 2160, "BitRate": 24_000_000,
				"AverageFrameRate": 23.976025, "VideoRange": "HDR", "VideoRangeType": "HDR10", "ColorTransfer": "smpte2084", "IsDefault": true},
			{"Type": "Audio", "Index": 1, "Codec": "eac3", "Channels": 6, "BitRate": 640_000, "IsDefault": true},
		}
	}
	return it
}

// ---------------------------------------------------------------- inventory

func (s *fakeServer) userNames() []string {
	names := []string{"alice", "bob"}
	seen := map[string]bool{"alice": true, "bob": true}
	for _, cur := range s.sessions {
		if !seen[cur.spec.User] {
			seen[cur.spec.User] = true
			names = append(names, cur.spec.User)
		}
	}
	return names
}

// user is a UserDto with a complete UserPolicy: the adapter posts the policy
// back whole and refuses one without both provider ids.
func (s *fakeServer) user(n string) map[string]any {
	id := fakeID("user", n)
	return map[string]any{
		"Name":             n,
		"ServerId":         s.id(),
		"Id":               id,
		"HasPassword":      true,
		"LastActivityDate": "2026-12-01T20:31:05.4412093Z",
		"Policy": map[string]any{
			"IsAdministrator":          n == "alice",
			"IsDisabled":               s.disabled[id],
			"IsHidden":                 false,
			"EnableRemoteAccess":       true,
			"AuthenticationProviderId": "Jellyfin.Server.Implementations.Users.DefaultAuthenticationProvider",
			"PasswordResetProviderId":  "Jellyfin.Server.Implementations.Users.DefaultPasswordResetProvider",
		},
	}
}

func (f *Fake) listUsers(w http.ResponseWriter, _ *http.Request, s *fakeServer) {
	names := s.userNames()
	out := make([]map[string]any, 0, len(names))
	for _, n := range names {
		out = append(out, s.user(n))
	}
	writeJSON(w, out)
}

func (s *fakeServer) userByID(id string) (string, bool) {
	for _, n := range s.userNames() {
		if fakeID("user", n) == id {
			return n, true
		}
	}
	return "", false
}

func (f *Fake) getUser(w http.ResponseWriter, r *http.Request, s *fakeServer) {
	n, ok := s.userByID(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, s.user(n))
}

// postPolicy stores IsDisabled. Like Jellyfin, it refuses to disable an
// administrator with 403.
func (f *Fake) postPolicy(w http.ResponseWriter, r *http.Request, s *fakeServer) {
	id := r.PathValue("id")
	n, ok := s.userByID(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	var policy struct {
		IsDisabled               bool   `json:"IsDisabled"`
		AuthenticationProviderID string `json:"AuthenticationProviderId"`
		PasswordResetProviderID  string `json:"PasswordResetProviderId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&policy); err != nil || policy.AuthenticationProviderID == "" || policy.PasswordResetProviderID == "" {
		http.Error(w, "incomplete policy", http.StatusBadRequest)
		return
	}
	if policy.IsDisabled && n == "alice" {
		http.Error(w, "Administrators cannot be disabled.", http.StatusForbidden)
		return
	}
	if s.disabled == nil {
		s.disabled = map[string]bool{}
	}
	s.disabled[id] = policy.IsDisabled
	w.WriteHeader(http.StatusNoContent)
}

func (f *Fake) listDevices(w http.ResponseWriter, _ *http.Request, s *fakeServer) {
	out := []map[string]any{}
	for _, cur := range s.sessions {
		sp := cur.spec
		out = append(out, map[string]any{
			"Id":               fakeID("device", sp.Device, sp.User),
			"Name":             sp.Device,
			"AppName":          sp.Client,
			"AppVersion":       Version,
			"LastUserId":       fakeID("user", sp.User),
			"LastUserName":     sp.User,
			"DateLastActivity": time.Now().UTC().Format(time.RFC3339Nano),
		})
	}
	writeJSON(w, map[string]any{"Items": out, "TotalRecordCount": len(out)})
}

func (f *Fake) virtualFolders(w http.ResponseWriter, _ *http.Request, s *fakeServer) {
	writeJSON(w, []map[string]any{
		{"Name": "Movies", "CollectionType": "movies", "ItemId": fakeID("library", s.key, "movies"), "Locations": []string{"/media/movies"}},
		{"Name": "Shows", "CollectionType": "tvshows", "ItemId": fakeID("library", s.key, "shows"), "Locations": []string{"/media/shows"}},
	})
}

// items answers library counts (?parentId=...&limit=1), the per-item
// library listing (fields include MediaSources) and the recently-added query.
func (f *Fake) items(w http.ResponseWriter, r *http.Request, s *fakeServer) {
	if strings.Contains(r.URL.Query().Get("fields"), "MediaSources") {
		f.listLibrary(w, r, s)
		return
	}
	if parent := r.URL.Query().Get("parentId"); parent != "" {
		n := 0
		switch parent {
		case fakeID("library", s.key, "movies"):
			n = 42
		case fakeID("library", s.key, "shows"):
			n = 318
		}
		writeJSON(w, map[string]any{"Items": []any{}, "TotalRecordCount": n})
		return
	}
	movie := itemDTO(withDefaults(SessionSpec{}), 120*60*ticksPerSecond)
	writeJSON(w, map[string]any{"Items": []any{movie}})
}

// image serves the same small PNG for every item, so artwork requests made
// by the browser through Waywatch's image proxy succeed.
func (f *Fake) image(w http.ResponseWriter, r *http.Request, _ *fakeServer) {
	switch r.PathValue("type") {
	case "Primary", "Backdrop", "Thumb", "Logo":
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(f.poster)
}

// ---------------------------------------------------------------- helpers

// fakeID derives a stable 32-hex "N" Guid, the format Jellyfin uses for ids.
func fakeID(parts ...string) string {
	sum := md5.Sum([]byte(strings.Join(parts, "\x00"))) //nolint:gosec // not security relevant
	return hex.EncodeToString(sum[:])
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

func posterPNG() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 4, 6))
	for y := 0; y < 6; y++ {
		for x := 0; x < 4; x++ {
			img.Set(x, y, color.RGBA{R: 40, G: 90, B: 160, A: 255})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}
