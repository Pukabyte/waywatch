// Package rules is Waywatch's automated rules engine: administrator-defined
// monitoring and response policies ("when this condition holds, do that").
//
// A rule has one condition from the registry (for example "a user has more
// than N concurrent streams"), filters and exceptions that decide which
// sessions count, an optional hold time, a cooldown per subject, and a list
// of actions: notify (delivered by package notify), send a message to the
// viewer, or stop the stream.
//
// Safety model, in order:
//
//   - New rules start in dry-run mode: matches are logged with what would
//     have happened and nothing is sent or changed.
//   - Viewer-facing actions (message, stop) additionally need an explicit
//     per-rule opt-in (Enforce), the global switches in Settings (both off
//     by default), an authorizing account that still holds
//     streams.message / streams.terminate for the server, and a provider
//     that supports the action. Every check is repeated right before the
//     action runs.
//   - Conditions marked as observations (for example several IP addresses
//     at once) can only notify. Waywatch never treats a VPN, a changing IP
//     address or an approximate location as evidence of account sharing.
//
// Conditions are registered in a registry so other modules can add their own
// with Register. Infrastructure conditions (host metrics, disk space, probe
// failures) read a cache of the latest agent samples and probe statuses.
package rules

import (
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"
)

// ConditionKind identifies a condition in the registry.
type ConditionKind string

// ActionKind identifies an action.
type ActionKind string

// Actions. Message and stop act on viewers and are "enforcement" actions.
const (
	ActNotify  ActionKind = "notify"
	ActMessage ActionKind = "message"
	ActStop    ActionKind = "stop"
)

// IsEnforcement reports whether the action affects viewers.
func (a ActionKind) IsEnforcement() bool { return a == ActMessage || a == ActStop }

// Filter and exception keys a condition may accept.
const (
	FilterServers   = "server_ids"
	FilterUsers     = "users"
	FilterClients   = "clients"
	FilterDevices   = "devices"
	FilterLibraries = "libraries"
	FilterItemTypes = "item_types"
	FilterAgents    = "agent_ids" // infrastructure agents
	FilterChecks    = "check_ids" // remote probe checks

	ExceptUsers    = "users"
	ExceptDevices  = "devices"
	ExceptClients  = "clients"
	ExceptIPRanges = "ip_ranges"
)

// ParamType is the type of a condition parameter.
type ParamType string

const (
	ParamInt   ParamType = "int"
	ParamFloat ParamType = "float"
	ParamBool  ParamType = "bool"
	ParamEnum  ParamType = "enum"
	ParamList  ParamType = "list" // list of short strings
)

// Option is one choice of an enum parameter.
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// ParamDef documents and validates one condition parameter.
type ParamDef struct {
	Key         string    `json:"key"`
	Label       string    `json:"label"`
	Type        ParamType `json:"type"`
	Description string    `json:"description"`
	Unit        string    `json:"unit,omitempty"`
	Min         float64   `json:"min,omitempty"`
	Max         float64   `json:"max,omitempty"`
	// Default is used when the parameter is omitted. Nil makes it required
	// (except for lists and bools, which default to empty and false).
	Default any      `json:"default"`
	Options []Option `json:"options,omitempty"`
}

// ReplaySource names the history a condition can be replayed against.
type ReplaySource string

const (
	ReplayNone         ReplaySource = ""
	ReplayPlays        ReplaySource = "plays"         // recorded playback history
	ReplayServerChecks ReplaySource = "server_checks" // recorded reachability checks
)

// Evaluator returns the subjects that currently violate the rule. It must be
// pure: no I/O, no clock other than w.Now.
type Evaluator func(r *Rule, w *World) []Match

// ConditionDef describes a condition for the API, the UI and the engine.
type ConditionDef struct {
	Kind        ConditionKind `json:"id"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Category    string        `json:"category"` // playback, server, infrastructure
	Available   bool          `json:"available"`
	Reason      string        `json:"reason,omitempty"`
	// Subject says what a match is about (user, server, ...). Cooldowns and
	// hold times are tracked per rule and subject.
	Subject    string       `json:"subject"`
	Params     []ParamDef   `json:"params"`
	Filters    []string     `json:"filters"`
	Exceptions []string     `json:"exceptions"`
	Actions    []ActionKind `json:"actions"`
	// Hold reports whether hold_seconds applies (the condition must hold
	// continuously that long before the rule fires).
	Hold bool `json:"supports_hold"`
	// Observation conditions describe something for a person to review.
	// They can only notify, never message or stop.
	Observation bool         `json:"observation"`
	Replay      ReplaySource `json:"replay"`
	// Recent marks conditions that look back over recent plays (World.Recent)
	// within their window_minutes parameter, not only at live sessions.
	Recent                 bool   `json:"-"`
	ReplayNote             string `json:"replay_note,omitempty"`
	Note                   string `json:"note,omitempty"`
	DefaultCooldownSeconds int    `json:"default_cooldown_seconds"`
	// RequiresCapability lists provider capabilities the condition needs
	// to produce matches (informational; servers without it never match).
	RequiresCapability []string `json:"requires_capability,omitempty"`

	Evaluate Evaluator `json:"-"`
	// Check validates the parameters together, after each one passed its
	// own ParamDef (optional).
	Check func(Params) error `json:"-"`
}

var (
	regMu    sync.RWMutex
	registry = map[ConditionKind]*ConditionDef{}
	regOrder []ConditionKind
)

// Register adds a condition. Available conditions need an Evaluate
// function. Other modules call it from an init function. Registering a kind
// twice panics (programming error), except that an available condition
// replaces an unavailable placeholder of the same kind.
func Register(def ConditionDef) {
	if def.Kind == "" {
		panic("rules: condition kind is empty")
	}
	if def.Available && def.Evaluate == nil {
		panic(fmt.Sprintf("rules: condition %s is available but has no evaluator", def.Kind))
	}
	if def.Observation && slices.ContainsFunc(def.Actions, ActionKind.IsEnforcement) {
		panic(fmt.Sprintf("rules: observation condition %s must not allow enforcement actions", def.Kind))
	}
	if def.Params == nil {
		def.Params = []ParamDef{}
	}
	if def.Filters == nil {
		def.Filters = []string{}
	}
	if def.Exceptions == nil {
		def.Exceptions = []string{}
	}
	if def.Actions == nil {
		def.Actions = []ActionKind{}
	}
	regMu.Lock()
	defer regMu.Unlock()
	if prev, dup := registry[def.Kind]; dup {
		// An available condition may replace the "not available yet"
		// entry listed for it, so the module providing the data does not
		// have to edit this package.
		if prev.Available || !def.Available {
			panic(fmt.Sprintf("rules: condition %s registered twice", def.Kind))
		}
		d := def
		registry[def.Kind] = &d
		return
	}
	d := def
	registry[def.Kind] = &d
	regOrder = append(regOrder, def.Kind)
}

// Lookup returns a registered condition.
func Lookup(k ConditionKind) (*ConditionDef, bool) {
	regMu.RLock()
	defer regMu.RUnlock()
	d, ok := registry[k]
	return d, ok
}

// Conditions returns every registered condition, available ones first, in
// registration order.
func Conditions() []ConditionDef {
	regMu.RLock()
	defer regMu.RUnlock()
	out := make([]ConditionDef, 0, len(regOrder))
	for _, k := range regOrder {
		out = append(out, *registry[k])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Available && !out[j].Available })
	return out
}

func (d *ConditionDef) allowsAction(a ActionKind) bool { return slices.Contains(d.Actions, a) }

func (d *ConditionDef) param(key string) (ParamDef, bool) {
	for _, p := range d.Params {
		if p.Key == key {
			return p, true
		}
	}
	return ParamDef{}, false
}

// minutes formats a duration for summaries.
func minutes(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh %02dm", int(d.Hours()), int(d.Minutes())%60)
}
