package rules

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/diagnostics"
	"github.com/TaakoOfficial/waywatch/internal/people"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
)

// Session is the rules engine's view of one live (or replayed) playback.
type Session struct {
	ServerID   int64     `json:"server_id"`
	ServerName string    `json:"server_name"`
	SessionID  string    `json:"session_id"`
	PlayID     int64     `json:"play_id,omitempty"`
	UserID     string    `json:"user_id"`
	UserName   string    `json:"user"`
	DeviceID   string    `json:"-"`
	DeviceName string    `json:"device"`
	Client     string    `json:"client"`
	Title      string    `json:"title"`
	ItemType   string    `json:"item_type"`
	LibraryID  string    `json:"-"`
	Method     string    `json:"method"`
	Reasons    []string  `json:"transcode_reasons,omitempty"`
	State      string    `json:"state"`
	BitrateBPS int64     `json:"bitrate,omitempty"`
	StartedAt  time.Time `json:"started_at,omitzero"`
	// Address is the client IP address. It is used for exceptions and the
	// address-count observation and is never written to the rules log.
	Address string `json:"-"`
	// Video size of the original file and of the delivered stream (0 when
	// the server did not report it).
	SourceWidth  int `json:"source_width,omitempty"`
	SourceHeight int `json:"source_height,omitempty"`
	StreamWidth  int `json:"stream_width,omitempty"`
	StreamHeight int `json:"stream_height,omitempty"`
	// DeviceFirstSeen is when the device was first added to the inventory
	// (zero when unknown). Used by the new-device condition.
	DeviceFirstSeen time.Time `json:"-"`
}

func (s Session) key() string {
	if s.PlayID != 0 {
		return fmt.Sprintf("%d:p%d", s.ServerID, s.PlayID)
	}
	return fmt.Sprintf("%d:s%s", s.ServerID, s.SessionID)
}

// label describes the session for logs: "alice: Film (Web)".
func (s Session) label() string {
	return fmt.Sprintf("%s: %s (%s)", s.UserName, s.Title, s.Client)
}

// ServerState is what the engine knows about one enabled server.
type ServerState struct {
	ID           int64
	Name         string
	Provider     string
	Status       string // online, degraded, offline, unknown
	OfflineSince time.Time
	Caps         providers.Capabilities
}

// Person is a linked person (several media accounts of one human, linked
// explicitly by an administrator).
type Person struct {
	ID   int64
	Name string
}

// World is everything a condition may look at.
type World struct {
	Now      time.Time
	Servers  map[int64]*ServerState
	Sessions []Session
	// Transcoded are plays observed transcoding recently, with StartedAt
	// set to when transcoding was first seen.
	Transcoded []Session
	// Recent are plays seen within the last recentMemory (any method), with
	// StartedAt set to when they were first seen. Only filled when an
	// enabled rule's condition has ConditionDef.Recent set.
	Recent []Session
	// Persons maps "<server id>:<user id>" to a linked person.
	Persons map[string]Person
	// Hosts are the latest samples of monitoring agents, by agent id.
	Hosts map[int64]*HostState
	// Probes are the current statuses of probe checks, by check id.
	Probes map[int64]*ProbeState
	// CDN holds the newest endpoint comparison of each endpoint group.
	CDN map[int64]*diagnostics.ComparisonEvent
	// Attempts counts the plays started within each window (in minutes) an
	// enabled CondManyPlays rule uses.
	Attempts map[int][]Attempts
	// Addresses are who played from which address within each window (in
	// days) an enabled rule about shared addresses uses.
	Addresses map[int][]people.AddressUse
}

func (w *World) person(serverID int64, userID string) (Person, bool) {
	if w.Persons == nil || userID == "" {
		return Person{}, false
	}
	p, ok := w.Persons[fmt.Sprintf("%d:%s", serverID, userID)]
	return p, ok
}

func (w *World) serverName(id int64) string {
	if s, ok := w.Servers[id]; ok && s.Name != "" {
		return s.Name
	}
	return fmt.Sprintf("server %d", id)
}

func fullTitle(series, title string) string {
	if series != "" && title != "" {
		return series + " - " + title
	}
	if title == "" {
		return series
	}
	return title
}

// FromLive converts a tracker session.
func FromLive(ls sessions.LiveSession) Session {
	br := ls.Source.Bitrate
	if ls.Output != nil && ls.Output.Bitrate > 0 {
		br = ls.Output.Bitrate
	}
	var reasons []string
	if ls.Transcode != nil {
		reasons = ls.Transcode.Reasons
	}
	var outW, outH int
	if ls.Output != nil {
		outW, outH = ls.Output.Width, ls.Output.Height
	}
	return Session{ServerID: ls.ServerID, ServerName: ls.ServerName, SessionID: ls.ID, PlayID: ls.PlayID,
		UserID: ls.UserID, UserName: ls.UserName, DeviceID: ls.DeviceID, DeviceName: ls.DeviceName, Client: ls.Client,
		Title: fullTitle(ls.Item.SeriesTitle, ls.Item.Title), ItemType: string(ls.Item.Type), LibraryID: ls.Item.LibraryID,
		Method: string(ls.Method), Reasons: reasons, State: string(ls.State), BitrateBPS: br, StartedAt: ls.StartedAt,
		Address: ls.RemoteAddress, SourceWidth: ls.Source.Width, SourceHeight: ls.Source.Height, StreamWidth: outW, StreamHeight: outH}
}

func containsFold(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

// serverAllowed applies the server filter.
func (r *Rule) serverAllowed(id int64) bool {
	return r.Filters.ServerIDs == nil || slices.Contains(r.Filters.ServerIDs, id)
}

// excepted reports whether a session is on the rule's exception lists.
func (r *Rule) excepted(s Session) bool {
	e := r.Exceptions
	if containsFold(e.Users, s.UserName) || containsFold(e.Clients, s.Client) {
		return true
	}
	if containsFold(e.Devices, s.DeviceName) || (s.DeviceID != "" && containsFold(e.Devices, s.DeviceID)) {
		return true
	}
	if len(r.ipNets) > 0 && s.Address != "" {
		if a, err := netip.ParseAddr(s.Address); err == nil {
			a = a.Unmap()
			for _, n := range r.ipNets {
				if n.Contains(a) {
					return true
				}
			}
		}
	}
	return false
}

// counts reports whether a session passes the rule's filters and is not
// an exception.
func (r *Rule) counts(s Session) bool {
	f := r.Filters
	if !r.serverAllowed(s.ServerID) {
		return false
	}
	if len(f.Users) > 0 && !containsFold(f.Users, s.UserName) {
		return false
	}
	if len(f.Clients) > 0 && !containsFold(f.Clients, s.Client) {
		return false
	}
	if len(f.Devices) > 0 && !containsFold(f.Devices, s.DeviceName) && (s.DeviceID == "" || !containsFold(f.Devices, s.DeviceID)) {
		return false
	}
	if len(f.ItemTypes) > 0 && !slices.Contains(f.ItemTypes, s.ItemType) {
		return false
	}
	if len(f.Libraries) > 0 && (s.LibraryID == "" || !slices.Contains(f.Libraries, fmt.Sprintf("%d:%s", s.ServerID, s.LibraryID))) {
		return false
	}
	return !r.excepted(s)
}

// Match is one subject that violates a rule.
type Match struct {
	SubjectKey string    `json:"subject_key"`
	Subject    string    `json:"subject"`
	ServerID   int64     `json:"server_id,omitempty"` // 0 when the subject spans servers
	Value      float64   `json:"value"`
	Threshold  float64   `json:"threshold"`
	Unit       string    `json:"unit"`
	Summary    string    `json:"summary"`
	Sessions   []Session `json:"sessions"`
	// Targets are the sessions message and stop act on.
	Targets []Session `json:"targets"`
}

const maxMatchSessions = 20

func capSessions(list []Session) []Session {
	if len(list) > maxMatchSessions {
		return list[:maxMatchSessions]
	}
	return list
}

func minutesParam(r *Rule, k string) time.Duration {
	return time.Duration(r.Params.Int(k)) * time.Minute
}
