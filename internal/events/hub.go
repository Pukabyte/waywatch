// Package events is an in-process publish/subscribe hub. It feeds the
// Server-Sent Events endpoint and the notification engine. Slow subscribers
// drop messages instead of blocking publishers.
package events

import (
	"sync"
	"sync/atomic"
	"time"
)

// Topic names.
const (
	TopicSessions     = "sessions" // full live session list for a server changed
	TopicPlayStarted  = "play.started"
	TopicPlayStopped  = "play.stopped"
	TopicPlayPaused   = "play.paused"
	TopicPlayResumed  = "play.resumed"
	TopicServerStatus = "server.status"  // online/offline transitions
	TopicServerChange = "server.changed" // configuration added/edited/removed
	TopicUserNew      = "user.new"       // a media user seen for the first time (after the server's baseline sync)
	TopicDeviceNew    = "device.new"     // a client device seen for the first time in playback
	TopicServerTLS    = "server.tls"     // result of a TLS certificate check of an https server URL
	TopicNotification = "notification"   // a new in-application notification
	TopicIncident     = "incident"       // an incident was opened, updated, resolved or reopened
	TopicLibraryAdded = "library.added"  // items added to a server's libraries, one digest per sync pass (library.AddedDigest)
	// TopicAvailability carries availability verdicts from sources other
	// than Waywatch's own polls (remote probes, host agents). The payload
	// is incidents.Observation.
	TopicAvailability = "availability.observation"
)

// Event is one published message.
type Event struct {
	Topic    string    `json:"topic"`
	ServerID int64     `json:"server_id,omitempty"`
	At       time.Time `json:"at"`
	Data     any       `json:"data,omitempty"`
}

// Subscription receives events on C until Close.
type Subscription struct {
	C       <-chan Event
	c       chan Event
	hub     *Hub
	filter  func(Event) bool
	dropped atomic.Int64
}

// Close unsubscribes.
func (s *Subscription) Close() { s.hub.remove(s) }

// Hub fans events out to subscribers.
type Hub struct {
	mu   sync.RWMutex
	subs map[*Subscription]struct{}
}

// NewHub creates a hub.
func NewHub() *Hub { return &Hub{subs: map[*Subscription]struct{}{}} }

// Subscribe registers a subscriber with a buffer; filter may be nil.
func (h *Hub) Subscribe(buffer int, filter func(Event) bool) *Subscription {
	c := make(chan Event, buffer)
	s := &Subscription{C: c, c: c, hub: h, filter: filter}
	h.mu.Lock()
	h.subs[s] = struct{}{}
	h.mu.Unlock()
	return s
}

func (h *Hub) remove(s *Subscription) {
	h.mu.Lock()
	if _, ok := h.subs[s]; ok {
		delete(h.subs, s)
		close(s.c)
	}
	h.mu.Unlock()
}

// Publish delivers e to every matching subscriber without blocking.
func (h *Hub) Publish(e Event) {
	if e.At.IsZero() {
		e.At = time.Now()
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for s := range h.subs {
		if s.filter != nil && !s.filter(e) {
			continue
		}
		select {
		case s.c <- e:
		default:
			s.dropped.Add(1)
		}
	}
}

// Subscribers returns the number of subscribers.
func (h *Hub) Subscribers() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.subs)
}
