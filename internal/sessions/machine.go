// Package sessions turns periodic session snapshots from a media server into
// playback history.
//
// The Machine is a pure state machine: it receives "at time T the server
// reported these sessions" observations and produces changes (play started,
// updated, ended) without doing I/O. The Tracker wires it to providers and the
// database. Keeping the arithmetic pure lets every edge case be unit tested.
//
// Accounting rules (also documented in docs/metrics.md):
//
//   - Watched time is content time that advanced at a plausible rate between
//     two observations. Forward jumps larger than the plausible advance are
//     seeks: the skipped content is not counted. Backward jumps count nothing
//     for that interval.
//   - Paused time is wall time between observations where the session was
//     paused at either end, minus any watched time in that interval.
//   - Server-side position not advancing while "playing" is recorded only as a
//     suspected stall, never as confirmed buffering.
//   - A play whose observation had a gap (Waywatch restart, server unreachable)
//     is marked Estimated; its outcome is never "abandoned" because Waywatch
//     cannot know what happened in the gap.
package sessions

import (
	"fmt"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// Outcome classifies a finished play.
type Outcome string

const (
	OutcomeCompleted   Outcome = "completed"   // reached the watched threshold
	OutcomeAbandoned   Outcome = "abandoned"   // stopped before the threshold, fully observed
	OutcomeInterrupted Outcome = "interrupted" // ended because the server became unreachable
	OutcomeEstimated   Outcome = "estimated"   // observation had gaps; outcome uncertain
	OutcomeUnknown     Outcome = "unknown"     // media duration unknown (e.g. live TV)
)

// EndReason says why the play ended.
type EndReason string

const (
	EndStopped       EndReason = "stopped"        // session left the server's list or changed item
	EndServerOffline EndReason = "server_offline" // server unreachable longer than the grace period
	EndAppRestart    EndReason = "app_restart"    // play was active when Waywatch stopped and was gone on return
	EndStale         EndReason = "stale"          // session frozen for longer than StaleAfter
	EndShutdown      EndReason = "shutdown"       // Waywatch shutting down with the play still active
)

// Config tunes the machine.
type Config struct {
	// CompletedPct is the position percentage at which a play counts as
	// completed (Tautulli's default is 85; ours is 90).
	CompletedPct float64
	// GapThreshold: an interval between observations longer than this marks
	// the play Estimated.
	GapThreshold time.Duration
	// OfflineGrace: how long a server may be unreachable before its active
	// plays are ended as interrupted.
	OfflineGrace time.Duration
	// StaleAfter: a "playing" session whose position has not moved for this
	// long is ended as stale.
	StaleAfter time.Duration
	// SeekTolerance is added to the plausible advance to absorb clients that
	// report progress coarsely.
	SeekTolerance time.Duration
	// MaxRate is the fastest plausible playback rate (2.0 allows 2x playback).
	MaxRate float64
	// StallIntervals: consecutive non-advancing "playing" intervals before a
	// suspected stall is recorded, after at least 20 seconds without progress.
	StallIntervals int
}

// DefaultConfig returns production defaults.
func DefaultConfig() Config {
	return Config{
		CompletedPct:   90,
		GapThreshold:   90 * time.Second,
		OfflineGrace:   5 * time.Minute,
		StaleAfter:     30 * time.Minute,
		SeekTolerance:  15 * time.Second,
		MaxRate:        2.0,
		StallIntervals: 2,
	}
}

// EventKind is a play timeline event.
type EventKind string

const (
	EvStart          EventKind = "start"
	EvPause          EventKind = "pause"
	EvResume         EventKind = "resume"
	EvSeek           EventKind = "seek"
	EvStop           EventKind = "stop"
	EvMethodChange   EventKind = "method_change"
	EvStallSuspected EventKind = "stall_suspected"
	EvGap            EventKind = "gap"
	EvStale          EventKind = "stale"
)

// PlayEvent is one entry in a play's timeline.
type PlayEvent struct {
	At         time.Time
	Kind       EventKind
	PositionMS int64
	Details    map[string]any
}

// Play is the in-memory state of one tracked playback.
type Play struct {
	DBID int64 // assigned by the store; 0 until persisted
	// MediaUserID is the media_users row, assigned by the store with DBID.
	MediaUserID int64
	ServerID    int64

	SessionID     string
	UserID        string
	UserName      string
	ProfileName   string
	DeviceID      string
	DeviceName    string
	Client        string
	ClientVersion string
	RemoteAddress string
	IsRemote      *bool

	Item providers.MediaItem

	StartedAt  time.Time
	StoppedAt  time.Time // zero while active
	LastSeenAt time.Time

	StartPositionMS int64
	LastPositionMS  int64
	MaxPositionMS   int64
	WatchedMS       int64
	PausedMS        int64
	PauseCount      int
	SeekCount       int

	State          providers.PlayState
	Method         providers.PlayMethod
	Source         providers.StreamInfo
	Output         *providers.StreamInfo
	Transcode      *providers.TranscodeInfo
	SubtitleBurnIn *bool

	Estimated bool // observation had a gap
	Outcome   Outcome
	EndReason EndReason

	stalledIntervals int
	stalledSince     time.Time
	stallSuspected   bool
	lastMove         time.Time // last observation where the position advanced
	acctAt           time.Time // observation time of the last position accounting
	posAt            time.Time // provider timestamp of the last accounted position (zero if not reported)
	restored         bool      // loaded from the database after a restart, not yet re-observed
}

// Key identifies a play within one server: the session plus the item.
func (p *Play) Key() string { return playKey(p.SessionID, p.Item.ID) }

func playKey(sessionID, itemID string) string { return sessionID + "\x00" + itemID }

// Ended reports whether the play has finished.
func (p *Play) Ended() bool { return !p.StoppedAt.IsZero() }

// CompletionPct returns last position over duration, or nil if unknown.
func (p *Play) CompletionPct() *float64 {
	if p.Item.DurationMS <= 0 {
		return nil
	}
	v := float64(p.LastPositionMS) / float64(p.Item.DurationMS) * 100
	if v > 100 {
		v = 100
	}
	if v < 0 {
		v = 0
	}
	return &v
}

// EstimatedBytes estimates data delivered: delivered bitrate x watched time.
// Returns nil when no bitrate is known. Always an estimate.
func (p *Play) EstimatedBytes() *int64 {
	br := p.Source.Bitrate
	if p.Output != nil && p.Output.Bitrate > 0 {
		br = p.Output.Bitrate
	}
	if br <= 0 {
		return nil
	}
	v := br / 8 * p.WatchedMS / 1000
	return &v
}

func (p *Play) clone() *Play {
	c := *p
	return &c
}

// ChangeKind classifies a Change.
type ChangeKind int

const (
	ChangeStarted ChangeKind = iota + 1
	ChangeUpdated
	ChangeEnded
)

func (k ChangeKind) String() string {
	switch k {
	case ChangeStarted:
		return "started"
	case ChangeUpdated:
		return "updated"
	case ChangeEnded:
		return "ended"
	}
	return fmt.Sprintf("ChangeKind(%d)", int(k))
}

// Change is the result of applying an observation to one play. Play is a
// snapshot copy; Live points at the machine's tracked play so the store can
// write back the database id.
type Change struct {
	Kind   ChangeKind
	Play   *Play
	Live   *Play
	Events []PlayEvent
	// Quiet is set when the observation brought no news about the play: the
	// same position report and state as before. Its counters are complete in
	// the next change, so it need not be stored on its own.
	Quiet bool
}

type staleMarker struct {
	positionMS int64
}

// Machine tracks the active plays of one server.
type Machine struct {
	cfg      Config
	serverID int64
	active   map[string]*Play
	stale    map[string]staleMarker // plays ended as stale; ignored until they move
	// unreachableSince is set while the server cannot be reached.
	unreachableSince time.Time
	lastObserved     time.Time
}

// NewMachine creates a machine for one server.
func NewMachine(serverID int64, cfg Config) *Machine {
	return &Machine{cfg: cfg, serverID: serverID, active: map[string]*Play{}, stale: map[string]staleMarker{}}
}

// Active returns copies of the currently tracked plays.
func (m *Machine) Active() []*Play {
	out := make([]*Play, 0, len(m.active))
	for _, p := range m.active {
		out = append(out, p.clone())
	}
	return out
}

// Restore loads plays that were active when Waywatch last stopped. They are
// treated as having an observation gap.
func (m *Machine) Restore(plays []*Play) {
	for _, p := range plays {
		p.restored = true
		if p.lastMove.IsZero() {
			p.lastMove = p.LastSeenAt
		}
		if p.acctAt.IsZero() {
			p.acctAt = p.LastSeenAt
		}
		m.active[p.Key()] = p
	}
}

// Observe applies a successful session snapshot taken at now.
func (m *Machine) Observe(now time.Time, sessions []providers.Session) []Change {
	m.unreachableSince = time.Time{}
	m.lastObserved = now
	var changes []Change

	seen := make(map[string]bool, len(sessions))
	var unmatched []providers.Session
	for _, s := range sessions {
		if s.Item.ID == "" {
			continue // idle session: nothing playing
		}
		k := playKey(s.ID, s.Item.ID)
		if mk, ok := m.stale[k]; ok {
			if s.PositionMS == mk.positionMS {
				seen[k] = true
				continue // still frozen; stay ended
			}
			delete(m.stale, k) // moved again: track as a new play below
		}
		if p, ok := m.active[k]; ok {
			seen[k] = true
			changes = append(changes, m.update(now, p, s))
			continue
		}
		unmatched = append(unmatched, s)
	}

	// Session id changed (client reconnect, server restart): continue an
	// active play by the same user, device and item that is not in this
	// snapshot, rather than ending it and starting a duplicate.
	for _, s := range unmatched {
		var match *Play
		for k, p := range m.active {
			if seen[k] {
				continue
			}
			if p.UserID == s.UserID && p.DeviceID == s.DeviceID && p.Item.ID == s.Item.ID && s.DeviceID != "" {
				match = p
				delete(m.active, k)
				break
			}
		}
		if match != nil {
			match.SessionID = s.ID
			m.active[match.Key()] = match
			seen[match.Key()] = true
			ch := m.update(now, match, s)
			ch.Events = append(ch.Events, PlayEvent{At: now, Kind: EvGap, PositionMS: s.PositionMS,
				Details: map[string]any{"reason": "session_id_changed"}})
			changes = append(changes, ch)
			continue
		}
		p := m.start(now, s)
		seen[p.Key()] = true
		changes = append(changes, Change{Kind: ChangeStarted, Play: p.clone(), Live: p,
			Events: []PlayEvent{{At: now, Kind: EvStart, PositionMS: s.PositionMS}}})
	}

	for k, p := range m.active {
		if seen[k] {
			continue
		}
		reason := EndStopped
		if p.restored {
			reason = EndAppRestart
		}
		changes = append(changes, m.end(p, p.LastSeenAt, reason))
	}

	// Stale detection after updates.
	for _, p := range m.active {
		noReports := !p.posAt.IsZero() && now.Sub(p.posAt) >= m.cfg.StaleAfter
		if p.State == providers.StatePlaying && (p.stalledIntervals > 0 || noReports) &&
			now.Sub(p.lastMoveAt()) >= m.cfg.StaleAfter {
			m.stale[p.Key()] = staleMarker{positionMS: p.LastPositionMS}
			ch := m.end(p, now, EndStale)
			ch.Events = append([]PlayEvent{{At: now, Kind: EvStale, PositionMS: p.LastPositionMS}}, ch.Events...)
			changes = append(changes, ch)
		}
	}
	return changes
}

// lastMoveAt is when the position last advanced. Used for stale detection.
func (p *Play) lastMoveAt() time.Time { return p.lastMove }

// Unreachable records a failed poll at now. Plays are kept for OfflineGrace,
// then ended as interrupted at their last-seen time.
func (m *Machine) Unreachable(now time.Time) []Change {
	if m.unreachableSince.IsZero() {
		m.unreachableSince = now
	}
	if now.Sub(m.unreachableSince) < m.cfg.OfflineGrace {
		return nil
	}
	var changes []Change
	for _, p := range m.active {
		changes = append(changes, m.end(p, p.LastSeenAt, EndServerOffline))
	}
	return changes
}

// Shutdown ends nothing (plays survive restarts) but returns the current
// state so the store can persist the latest counters.
func (m *Machine) Shutdown() []*Play { return m.Active() }

func (m *Machine) start(now time.Time, s providers.Session) *Play {
	p := &Play{
		ServerID:        m.serverID,
		StartedAt:       now,
		LastSeenAt:      now,
		StartPositionMS: s.PositionMS,
		LastPositionMS:  s.PositionMS,
		MaxPositionMS:   s.PositionMS,
		lastMove:        now,
		acctAt:          now,
		posAt:           s.PositionAt,
	}
	applySessionFields(p, s)
	m.active[p.Key()] = p
	return p
}

func applySessionFields(p *Play, s providers.Session) {
	p.SessionID = s.ID
	p.UserID, p.UserName, p.ProfileName = s.UserID, s.UserName, s.ProfileName
	p.DeviceID, p.DeviceName = s.DeviceID, s.DeviceName
	p.Client, p.ClientVersion = s.Client, s.ClientVersion
	if s.RemoteAddress != "" {
		p.RemoteAddress = s.RemoteAddress
	}
	if s.IsRemote != nil {
		p.IsRemote = s.IsRemote
	}
	p.Item = s.Item
	p.State = s.State
	p.Method = s.Method
	p.Source = s.Source
	// Retained paused output is a UI annotation, not a fresh provider report.
	if !s.OutputLastReported {
		p.Output = s.Output
	}
	p.Transcode = s.Transcode
	p.SubtitleBurnIn = s.SubtitleBurnIn
}

func (m *Machine) update(now time.Time, p *Play, s providers.Session) Change {
	var events []PlayEvent
	obsGap := now.Sub(p.LastSeenAt)
	gap := obsGap > m.cfg.GapThreshold || p.restored

	// Providers that timestamp position reports (PositionAt) may return the
	// same report on several polls. Without a new report there is no new
	// information about position, so accounting waits for the next report
	// instead of guessing. A state change is always accounted.
	fresh := s.PositionAt.IsZero() || !s.PositionAt.Equal(p.posAt) || s.State != p.State || gap
	if !fresh {
		if s.Method != p.Method && p.Method != "" {
			events = append(events, PlayEvent{At: now, Kind: EvMethodChange, PositionMS: s.PositionMS,
				Details: map[string]any{"from": string(p.Method), "to": string(s.Method)}})
		}
		// Paused time needs no position, so it is still accounted: the
		// server says the session is paused now and was paused before.
		if p.State == providers.StatePaused {
			if dt := now.Sub(p.acctAt); dt > 0 {
				p.PausedMS += dt.Milliseconds()
			}
			p.acctAt = now
		}
		quiet := len(events) == 0
		pos, maxPos := p.LastPositionMS, p.MaxPositionMS
		applySessionFields(p, s)
		p.LastPositionMS, p.MaxPositionMS = pos, maxPos
		p.LastSeenAt = now
		return Change{Kind: ChangeUpdated, Play: p.clone(), Live: p, Events: events, Quiet: quiet}
	}
	dt := now.Sub(p.acctAt)
	if dt < 0 {
		dt = 0
	}
	p.acctAt = now
	p.posAt = s.PositionAt
	if gap {
		p.Estimated = true
		p.restored = false
		events = append(events, PlayEvent{At: now, Kind: EvGap, PositionMS: s.PositionMS,
			Details: map[string]any{"seconds": int64(obsGap.Seconds())}})
	}

	prevState := p.State
	dpos := s.PositionMS - p.LastPositionMS
	maxAdvance := time.Duration(float64(dt)*m.cfg.MaxRate) + m.cfg.SeekTolerance
	var watchedInc int64
	switch {
	case dpos < -int64(m.cfg.SeekTolerance/time.Millisecond):
		p.SeekCount++
		events = append(events, PlayEvent{At: now, Kind: EvSeek, PositionMS: s.PositionMS,
			Details: map[string]any{"from_ms": p.LastPositionMS, "direction": "backward"}})
	case dpos > maxAdvance.Milliseconds():
		p.SeekCount++
		events = append(events, PlayEvent{At: now, Kind: EvSeek, PositionMS: s.PositionMS,
			Details: map[string]any{"from_ms": p.LastPositionMS, "direction": "forward"}})
	case dpos > 0:
		watchedInc = dpos
	}
	p.WatchedMS += watchedInc

	// Wall time spent playing this interval at 1x is at most dt.
	wallPlayMS := watchedInc
	if wallPlayMS > dt.Milliseconds() {
		wallPlayMS = dt.Milliseconds()
	}
	if prevState == providers.StatePaused || s.State == providers.StatePaused {
		if inc := dt.Milliseconds() - wallPlayMS; inc > 0 {
			p.PausedMS += inc
		}
	}

	if prevState != providers.StatePaused && s.State == providers.StatePaused {
		p.PauseCount++
		events = append(events, PlayEvent{At: now, Kind: EvPause, PositionMS: s.PositionMS})
	} else if prevState == providers.StatePaused && s.State == providers.StatePlaying {
		events = append(events, PlayEvent{At: now, Kind: EvResume, PositionMS: s.PositionMS})
	}

	// Suspected stall: playing at both ends, position did not move at all.
	if prevState == providers.StatePlaying && s.State == providers.StatePlaying && dpos == 0 && !gap {
		if p.stalledIntervals == 0 {
			p.stalledSince = now.Add(-dt)
		}
		p.stalledIntervals++
		// Polls and event refreshes can repeat a client report several times
		// before Plex advances it. Count elapsed time as well as observations.
		if !p.stallSuspected && p.stalledIntervals >= m.cfg.StallIntervals && now.Sub(p.stalledSince) >= 20*time.Second {
			p.stallSuspected = true
			events = append(events, PlayEvent{At: now, Kind: EvStallSuspected, PositionMS: s.PositionMS,
				Details: map[string]any{"note": "server-reported position did not advance; client-side buffering is not confirmed"}})
		}
	} else {
		p.stalledIntervals = 0
		p.stalledSince = time.Time{}
		p.stallSuspected = false
		p.lastMove = now
	}

	if s.Method != p.Method && p.Method != "" {
		events = append(events, PlayEvent{At: now, Kind: EvMethodChange, PositionMS: s.PositionMS,
			Details: map[string]any{"from": string(p.Method), "to": string(s.Method)}})
	}

	applySessionFields(p, s)
	p.LastPositionMS = s.PositionMS
	if s.PositionMS > p.MaxPositionMS {
		p.MaxPositionMS = s.PositionMS
	}
	p.LastSeenAt = now
	return Change{Kind: ChangeUpdated, Play: p.clone(), Live: p, Events: events}
}

func (m *Machine) end(p *Play, at time.Time, reason EndReason) Change {
	delete(m.active, p.Key())
	if at.Before(p.StartedAt) {
		at = p.StartedAt
	}
	p.StoppedAt = at
	p.EndReason = reason
	if reason == EndAppRestart {
		p.Estimated = true
	}
	p.Outcome = m.classify(p)
	return Change{Kind: ChangeEnded, Play: p.clone(), Live: p,
		Events: []PlayEvent{{At: at, Kind: EvStop, PositionMS: p.LastPositionMS,
			Details: map[string]any{"reason": string(reason)}}}}
}

func (m *Machine) classify(p *Play) Outcome {
	pct := p.CompletionPct()
	switch {
	case pct != nil && *pct >= m.cfg.CompletedPct:
		return OutcomeCompleted
	case p.EndReason == EndServerOffline:
		return OutcomeInterrupted
	case p.Estimated || p.EndReason == EndStale:
		return OutcomeEstimated
	case pct == nil:
		return OutcomeUnknown
	default:
		return OutcomeAbandoned
	}
}
