package api

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// The scheduled tasks, devices and activity log of a media server are read when
// someone opens them and are not stored, so they cost the server nothing
// otherwise.
const serverReadTimeout = 20 * time.Second

// serverFeature returns the adapter of a server that offers a capability.
func (s *Server) serverFeature(r *http.Request, c providers.Capability) (int64, providers.Provider, error) {
	sv, err := s.scopedServer(r)
	if err != nil {
		return 0, nil, err
	}
	if !sv.Capabilities.Has(c) {
		return 0, nil, &apiError{Status: 409, Code: "unsupported", Message: "This server does not offer this.", Hint: sv.Capabilities[c].Note}
	}
	prov, err := s.Tracker.Provider(sv.ID)
	if err != nil {
		return 0, nil, &apiError{Status: 503, Code: "unavailable", Message: err.Error()}
	}
	return sv.ID, prov, nil
}

// readFailure reports a read from a media server that failed.
func readFailure(err error) error {
	e := &apiError{Status: 502, Code: "provider_error", Message: "Could not read this from the media server: " + err.Error()}
	var pe *providers.Error
	if errors.As(err, &pe) {
		e.Hint = pe.Hint
	}
	if e.Hint == "" {
		switch providers.KindOf(err) {
		case providers.ErrUnauthorized:
			e.Hint = "The media server refused this API key or token. Use an administrator key and check it has not been revoked."
		case providers.ErrNotFound:
			e.Hint = "This version of the media server does not offer it."
		}
	}
	return e
}

func (s *Server) serverTasks(w http.ResponseWriter, r *http.Request) error {
	_, prov, err := s.serverFeature(r, providers.CapScheduledTasks)
	if err != nil {
		return err
	}
	lister, okc := prov.(providers.ScheduledTaskLister)
	if !okc {
		return &apiError{Status: 409, Code: "unsupported", Message: "This server does not offer this."}
	}
	ctx, cancel := context.WithTimeout(r.Context(), serverReadTimeout)
	defer cancel()
	tasks, err := lister.ScheduledTasks(ctx)
	if err != nil {
		return readFailure(err)
	}
	if tasks == nil {
		tasks = []providers.ScheduledTask{}
	}
	for i := range tasks {
		tasks[i].LastError = clip(tasks[i].LastError)
	}
	return ok(w, map[string]any{"tasks": tasks, "read_at": time.Now().UTC()})
}

// serverLogEntry is an activity log entry with the Waywatch user it is about.
type serverLogEntry struct {
	providers.ActivityEntry
	MediaUserID *int64 `json:"media_user_id"`
	UserName    string `json:"user_name"`
}

type serverDevice struct {
	providers.Device
	MediaUserID *int64 `json:"media_user_id"`
}

func (s *Server) serverDevices(w http.ResponseWriter, r *http.Request) error {
	serverID, prov, err := s.serverFeature(r, providers.CapDevices)
	if err != nil {
		return err
	}
	lister, okc := prov.(providers.DeviceLister)
	if !okc {
		return &apiError{Status: 409, Code: "unsupported", Message: "This server does not offer this."}
	}
	ctx, cancel := context.WithTimeout(r.Context(), serverReadTimeout)
	defer cancel()
	list, err := lister.Devices(ctx)
	if err != nil {
		return readFailure(err)
	}
	slices.SortStableFunc(list, func(a, b providers.Device) int { return b.LastActivity.Compare(a.LastActivity) })
	total := len(list)
	list = list[:min(total, 5000)]
	ids := make([]string, len(list))
	for i, d := range list {
		ids[i] = d.LastUserID
	}
	users, err := s.usersByRemoteID(r.Context(), serverID, ids)
	if err != nil {
		return err
	}
	devices := make([]serverDevice, len(list))
	for i, d := range list {
		devices[i] = serverDevice{Device: d}
		if u, found := users[d.LastUserID]; found {
			devices[i].MediaUserID, devices[i].LastUserName = &u.id, u.name
		}
	}
	return ok(w, map[string]any{"devices": devices, "total": total, "read_at": time.Now().UTC()})
}

func (s *Server) serverActivityLog(w http.ResponseWriter, r *http.Request) error {
	serverID, prov, err := s.serverFeature(r, providers.CapActivityLog)
	if err != nil {
		return err
	}
	reader, okc := prov.(providers.ActivityLogReader)
	if !okc {
		return &apiError{Status: 409, Code: "unsupported", Message: "This server does not offer this."}
	}
	cursor := r.URL.Query().Get("cursor")
	if len(cursor) > 8192 {
		return badRequest("invalid cursor")
	}
	ctx, cancel := context.WithTimeout(r.Context(), serverReadTimeout)
	defer cancel()
	page, err := reader.ActivityLog(ctx, cursor, clampInt(r.URL.Query().Get("limit"), 50, 1, 200))
	if err != nil {
		return readFailure(err)
	}
	ids := make([]string, len(page.Entries))
	for i, e := range page.Entries {
		ids[i] = e.UserID
	}
	users, err := s.usersByRemoteID(r.Context(), serverID, ids)
	if err != nil {
		return err
	}
	ip := s.ipView(r)
	entries := make([]serverLogEntry, len(page.Entries))
	for i, e := range page.Entries {
		e.Title, e.Detail, e.Address = clip(maskAddresses(e.Title, ip)), clip(maskAddresses(e.Detail, ip)), ip(e.Address)
		entries[i] = serverLogEntry{ActivityEntry: e}
		if u, found := users[e.UserID]; found {
			entries[i].MediaUserID, entries[i].UserName = &u.id, u.name
		}
	}
	return ok(w, map[string]any{"entries": entries, "next_cursor": page.Next, "read_at": time.Now().UTC()})
}

type remoteUser struct {
	id   int64
	name string
}

// usersByRemoteID finds the known users of a server by the ids the server uses.
func (s *Server) usersByRemoteID(ctx context.Context, serverID int64, ids []string) (map[string]remoteUser, error) {
	args := []any{serverID}
	out := map[string]remoteUser{}
	seen := map[string]bool{"": true}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			args = append(args, id)
		}
	}
	if len(args) == 1 {
		return out, nil
	}
	rows, err := s.DB.R.QueryContext(ctx, `SELECT remote_id,id,name FROM media_users WHERE server_id=? AND remote_id IN (?`+
		strings.Repeat(",?", len(args)-2)+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var remote string
		var u remoteUser
		if err := rows.Scan(&remote, &u.id, &u.name); err != nil {
			return nil, err
		}
		out[remote] = u
	}
	return out, rows.Err()
}

// clip bounds text a media server wrote, such as a stack trace.
func clip(s string) string {
	const limit = 1000
	if len(s) <= limit {
		return s
	}
	return strings.ToValidUTF8(s[:limit], "") + "…"
}

// addressLike matches anything that may be an IP address, with or without a port.
var addressLike = regexp.MustCompile(`\[?[0-9A-Fa-f:.]*[:.][0-9A-Fa-f:.]*(?:%\w+)?(?:\](?::\d+)?)?`)

// maskAddresses applies view to every IP address inside text: servers write
// client addresses into their log sentences. A version number of four parts
// looks the same and is hidden too.
func maskAddresses(text string, view func(string) string) string {
	return addressLike.ReplaceAllStringFunc(text, func(m string) string {
		core := strings.TrimRight(m, ".:")
		addr := strings.Trim(core, "[]")
		if _, err := netip.ParseAddr(addr); err != nil {
			if _, err := netip.ParseAddrPort(core); err != nil {
				return m
			}
			addr = core
		}
		shown := view(addr)
		if shown == addr {
			return m
		}
		if shown == "" {
			shown = "(address hidden)"
		}
		return shown + m[len(core):]
	})
}
