package rules

import (
	"errors"
	"fmt"
	"math"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/TaakoOfficial/waywatch/internal/auth"
)

// Params holds a rule's condition parameters, validated against the
// condition's ParamDefs. Numbers are float64 after decoding.
type Params map[string]any

// Int returns an integer parameter (0 when absent).
func (p Params) Int(k string) int { return int(p.Float(k)) }

// Float returns a numeric parameter (0 when absent).
func (p Params) Float(k string) float64 {
	switch v := p[k].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	}
	return 0
}

// Bool returns a boolean parameter.
func (p Params) Bool(k string) bool { b, _ := p[k].(bool); return b }

// String returns a string parameter.
func (p Params) String(k string) string { s, _ := p[k].(string); return s }

// Strings returns a list parameter.
func (p Params) Strings(k string) []string {
	switch v := p[k].(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// Filters narrow which sessions a rule considers. Empty lists mean "any".
type Filters struct {
	ServerIDs []int64  `json:"server_ids"` // null = every server
	Users     []string `json:"users,omitempty"`
	Clients   []string `json:"clients,omitempty"`
	Devices   []string `json:"devices,omitempty"`   // device names or ids
	Libraries []string `json:"libraries,omitempty"` // "<server id>:<library id>"
	ItemTypes []string `json:"item_types,omitempty"`
	AgentIDs  []int64  `json:"agent_ids,omitempty"` // infrastructure agents
	CheckIDs  []int64  `json:"check_ids,omitempty"` // remote probe checks
}

// Exceptions are never counted and never acted on.
type Exceptions struct {
	Users    []string `json:"users,omitempty"`
	Devices  []string `json:"devices,omitempty"`
	Clients  []string `json:"clients,omitempty"`
	IPRanges []string `json:"ip_ranges,omitempty"` // CIDR ranges or single addresses
}

// Action is one thing a rule does when it fires.
type Action struct {
	Kind ActionKind `json:"kind"`
	// Notify: channels to deliver to.
	ChannelIDs       []int64 `json:"channel_ids,omitempty"`
	BypassQuietHours bool    `json:"bypass_quiet_hours,omitempty"`
	// Message: header and text shown to the viewer. Stop: optional text
	// shown before the stream is stopped. Placeholders: {user}, {count},
	// {limit}, {rule}.
	Header string `json:"header,omitempty"`
	Text   string `json:"text,omitempty"`
}

// Rule is a stored rule.
type Rule struct {
	ID              int64         `json:"id"`
	Name            string        `json:"name"`
	Description     string        `json:"description"`
	Enabled         bool          `json:"enabled"`
	Condition       ConditionKind `json:"condition"`
	Params          Params        `json:"params"`
	Filters         Filters       `json:"filters"`
	Exceptions      Exceptions    `json:"exceptions"`
	Actions         []Action      `json:"actions"`
	HoldSeconds     int           `json:"hold_seconds"`
	CooldownSeconds int           `json:"cooldown_seconds"`
	// DryRun logs what would happen without doing anything.
	DryRun bool `json:"dry_run"`
	// Enforce is the explicit per-rule opt-in for message and stop.
	Enforce          bool   `json:"enforce"`
	EnforceAccountID *int64 `json:"enforce_account_id"`
	// EnforceAccount is the user name of the authorizing account ("" when
	// it was deleted, which disables enforcement).
	EnforceAccount string `json:"enforce_account"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`

	ipNets []netip.Prefix
}

// RuleInput creates or replaces a rule. Nil pointers take the defaults:
// enabled, dry-run on, the condition's default cooldown.
type RuleInput struct {
	Name            string        `json:"name"`
	Description     string        `json:"description"`
	Enabled         *bool         `json:"enabled"`
	Condition       ConditionKind `json:"condition"`
	Params          Params        `json:"params"`
	Filters         Filters       `json:"filters"`
	Exceptions      Exceptions    `json:"exceptions"`
	Actions         []Action      `json:"actions"`
	HoldSeconds     int           `json:"hold_seconds"`
	CooldownSeconds *int          `json:"cooldown_seconds"`
	DryRun          *bool         `json:"dry_run"`
	Enforce         bool          `json:"enforce"`
}

// ValidationError is an input error safe to show to the user.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(format, a...)} }

var validItemTypes = []string{"movie", "episode", "track", "audiobook", "video", "livetv", "other"}

const (
	maxListEntries = 200
	maxCooldown    = 7 * 24 * 3600
	maxHold        = 24 * 3600
	maxActions     = 5
)

func cleanList(name string, in []string, allowed []string) ([]string, error) {
	if len(in) > maxListEntries {
		return nil, invalid("%s: at most %d entries", name, maxListEntries)
	}
	out := make([]string, 0, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if len(v) > 200 {
			return nil, invalid("%s: entry too long", name)
		}
		if allowed != nil && !slices.Contains(allowed, v) {
			return nil, invalid("%s: %q is not one of %s", name, v, strings.Join(allowed, ", "))
		}
		if !slices.ContainsFunc(out, func(x string) bool { return strings.EqualFold(x, v) }) {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// parseIPRange accepts a CIDR range or a single address.
func parseIPRange(s string) (netip.Prefix, error) {
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return netip.Prefix{}, err
		}
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()), nil
}

func textLen(s string, max int) bool { return utf8.RuneCountInString(s) <= max }

// Normalize validates in and returns the rule it describes (without ID,
// timestamps and enforcement authority).
func Normalize(in RuleInput) (*Rule, error) {
	r := &Rule{Name: strings.TrimSpace(in.Name), Description: strings.TrimSpace(in.Description), Enabled: true,
		Condition: in.Condition, HoldSeconds: in.HoldSeconds, DryRun: true, Enforce: in.Enforce}
	if r.Name == "" || !textLen(r.Name, 100) {
		return nil, invalid("name must be 1 to 100 characters")
	}
	if !textLen(r.Description, 500) {
		return nil, invalid("description must be at most 500 characters")
	}
	if in.Enabled != nil {
		r.Enabled = *in.Enabled
	}
	if in.DryRun != nil {
		r.DryRun = *in.DryRun
	}
	def, ok := Lookup(in.Condition)
	if !ok {
		return nil, invalid("unknown condition %q", in.Condition)
	}
	if !def.Available {
		return nil, invalid("condition %q is not available: %s", def.Name, def.Reason)
	}
	var err error
	if r.Params, err = normalizeParams(def, in.Params); err != nil {
		return nil, err
	}
	if def.Check != nil {
		if err := def.Check(r.Params); err != nil {
			return nil, err
		}
	}
	if r.Filters, err = normalizeFilters(def, in.Filters); err != nil {
		return nil, err
	}
	if r.Exceptions, r.ipNets, err = normalizeExceptions(def, in.Exceptions); err != nil {
		return nil, err
	}
	if r.HoldSeconds != 0 && !def.Hold {
		return nil, invalid("hold_seconds does not apply to the condition %q", def.Name)
	}
	if r.HoldSeconds < 0 || r.HoldSeconds > maxHold {
		return nil, invalid("hold_seconds must be between 0 and %d", maxHold)
	}
	r.CooldownSeconds = def.DefaultCooldownSeconds
	if in.CooldownSeconds != nil {
		r.CooldownSeconds = *in.CooldownSeconds
	}
	if r.CooldownSeconds < 0 || r.CooldownSeconds > maxCooldown {
		return nil, invalid("cooldown_seconds must be between 0 and %d (7 days)", maxCooldown)
	}
	if r.Actions, err = normalizeActions(def, in.Actions); err != nil {
		return nil, err
	}
	if r.Enforce && !slices.ContainsFunc(r.Actions, func(a Action) bool { return a.Kind.IsEnforcement() }) {
		return nil, invalid("enforce only applies to rules with a message or stop action")
	}
	return r, nil
}

func normalizeParams(def *ConditionDef, in Params) (Params, error) {
	out := Params{}
	for k := range in {
		if _, ok := def.param(k); !ok {
			return nil, invalid("parameter %q does not apply to the condition %q", k, def.Name)
		}
	}
	for _, pd := range def.Params {
		v, set := in[pd.Key]
		if !set || v == nil {
			switch {
			case pd.Default != nil:
				v = pd.Default
			case pd.Type == ParamBool:
				v = false
			case pd.Type == ParamList:
				v = []string{}
			default:
				return nil, invalid("%s is required", pd.Label)
			}
		}
		switch pd.Type {
		case ParamInt, ParamFloat:
			f, ok := toFloat(v)
			if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
				return nil, invalid("%s must be a number", pd.Label)
			}
			if pd.Type == ParamInt && f != math.Trunc(f) {
				return nil, invalid("%s must be a whole number", pd.Label)
			}
			if f < pd.Min || (pd.Max != 0 && f > pd.Max) {
				return nil, invalid("%s must be between %s and %s", pd.Label, fmtNum(pd.Min), fmtNum(pd.Max))
			}
			out[pd.Key] = f
		case ParamBool:
			b, ok := v.(bool)
			if !ok {
				return nil, invalid("%s must be true or false", pd.Label)
			}
			out[pd.Key] = b
		case ParamEnum:
			s, ok := v.(string)
			if !ok || !slices.ContainsFunc(pd.Options, func(o Option) bool { return o.Value == s }) {
				return nil, invalid("%s must be one of the listed options", pd.Label)
			}
			out[pd.Key] = s
		case ParamList:
			var raw []string
			switch x := v.(type) {
			case []string:
				raw = x
			case []any:
				for _, e := range x {
					s, ok := e.(string)
					if !ok {
						return nil, invalid("%s must be a list of text values", pd.Label)
					}
					raw = append(raw, s)
				}
			default:
				return nil, invalid("%s must be a list of text values", pd.Label)
			}
			list, err := cleanList(pd.Label, raw, nil)
			if err != nil {
				return nil, err
			}
			if list == nil {
				list = []string{}
			}
			out[pd.Key] = list
		}
	}
	return out, nil
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	}
	return 0, false
}

func fmtNum(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func normalizeFilters(def *ConditionDef, in Filters) (Filters, error) {
	var out Filters
	var err error
	applies := func(k string) bool { return slices.Contains(def.Filters, k) }
	check := func(k string, set bool) error {
		if set && !applies(k) {
			return invalid("the %s filter does not apply to the condition %q", strings.ReplaceAll(k, "_", " "), def.Name)
		}
		return nil
	}
	if in.ServerIDs != nil {
		if err := check(FilterServers, true); err != nil {
			return out, err
		}
		if len(in.ServerIDs) == 0 {
			return out, invalid("choose at least one server, or use every server")
		}
		out.ServerIDs = []int64{}
		for _, id := range in.ServerIDs {
			if id <= 0 {
				return out, invalid("invalid server id %d", id)
			}
			if !slices.Contains(out.ServerIDs, id) {
				out.ServerIDs = append(out.ServerIDs, id)
			}
		}
	}
	if out.Users, err = cleanList("users", in.Users, nil); err != nil {
		return out, err
	}
	if out.Clients, err = cleanList("clients", in.Clients, nil); err != nil {
		return out, err
	}
	if out.Devices, err = cleanList("devices", in.Devices, nil); err != nil {
		return out, err
	}
	if out.ItemTypes, err = cleanList("item types", in.ItemTypes, validItemTypes); err != nil {
		return out, err
	}
	if out.Libraries, err = cleanList("libraries", in.Libraries, nil); err != nil {
		return out, err
	}
	for _, l := range out.Libraries {
		sid, lib, ok := strings.Cut(l, ":")
		if n, e := strconv.ParseInt(sid, 10, 64); !ok || e != nil || n <= 0 || lib == "" {
			return out, invalid("libraries: %q must be <server id>:<library id>", l)
		}
	}
	if out.AgentIDs, err = cleanIDs("agents", in.AgentIDs); err != nil {
		return out, err
	}
	if out.CheckIDs, err = cleanIDs("probe checks", in.CheckIDs); err != nil {
		return out, err
	}
	for k, set := range map[string]bool{FilterUsers: out.Users != nil, FilterClients: out.Clients != nil,
		FilterDevices: out.Devices != nil, FilterItemTypes: out.ItemTypes != nil, FilterLibraries: out.Libraries != nil,
		FilterAgents: out.AgentIDs != nil, FilterChecks: out.CheckIDs != nil} {
		if err := check(k, set); err != nil {
			return out, err
		}
	}
	return out, nil
}

// cleanIDs removes duplicates and rejects invalid ids. Empty means "any".
func cleanIDs(name string, in []int64) ([]int64, error) {
	if len(in) > maxListEntries {
		return nil, invalid("%s: at most %d entries", name, maxListEntries)
	}
	var out []int64
	for _, id := range in {
		if id <= 0 {
			return nil, invalid("%s: invalid id %d", name, id)
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, nil
}

func normalizeExceptions(def *ConditionDef, in Exceptions) (Exceptions, []netip.Prefix, error) {
	var out Exceptions
	var err error
	if out.Users, err = cleanList("exception users", in.Users, nil); err != nil {
		return out, nil, err
	}
	if out.Devices, err = cleanList("exception devices", in.Devices, nil); err != nil {
		return out, nil, err
	}
	if out.Clients, err = cleanList("exception clients", in.Clients, nil); err != nil {
		return out, nil, err
	}
	if out.IPRanges, err = cleanList("exception IP ranges", in.IPRanges, nil); err != nil {
		return out, nil, err
	}
	var nets []netip.Prefix
	for _, s := range out.IPRanges {
		p, err := parseIPRange(s)
		if err != nil {
			return out, nil, invalid("exception IP ranges: %q is not an IP address or CIDR range", s)
		}
		nets = append(nets, p)
	}
	for k, set := range map[string]bool{ExceptUsers: out.Users != nil, ExceptDevices: out.Devices != nil,
		ExceptClients: out.Clients != nil, ExceptIPRanges: out.IPRanges != nil} {
		if set && !slices.Contains(def.Exceptions, k) {
			return out, nil, invalid("%s exceptions do not apply to the condition %q", strings.ReplaceAll(k, "_", " "), def.Name)
		}
	}
	return out, nets, nil
}

func normalizeActions(def *ConditionDef, in []Action) ([]Action, error) {
	if len(in) == 0 {
		return nil, invalid("add at least one action")
	}
	if len(in) > maxActions {
		return nil, invalid("at most %d actions", maxActions)
	}
	out := make([]Action, 0, len(in))
	seen := map[ActionKind]bool{}
	for _, a := range in {
		if seen[a.Kind] {
			return nil, invalid("the %s action is listed twice", a.Kind)
		}
		seen[a.Kind] = true
		switch a.Kind {
		case ActNotify, ActMessage, ActStop:
		default:
			return nil, invalid("unknown action %q", a.Kind)
		}
		if !def.allowsAction(a.Kind) {
			if def.Observation && a.Kind.IsEnforcement() {
				return nil, invalid("%q is an observation for review and can only notify; it never messages viewers or stops streams", def.Name)
			}
			return nil, invalid("the %s action does not apply to the condition %q", a.Kind, def.Name)
		}
		c := Action{Kind: a.Kind}
		switch a.Kind {
		case ActNotify:
			if len(a.ChannelIDs) == 0 || len(a.ChannelIDs) > 50 {
				return nil, invalid("the notify action needs 1 to 50 channels")
			}
			for _, id := range a.ChannelIDs {
				if id <= 0 {
					return nil, invalid("invalid channel id %d", id)
				}
				if !slices.Contains(c.ChannelIDs, id) {
					c.ChannelIDs = append(c.ChannelIDs, id)
				}
			}
			c.BypassQuietHours = a.BypassQuietHours
		case ActMessage:
			c.Header, c.Text = strings.TrimSpace(a.Header), strings.TrimSpace(a.Text)
			if c.Text == "" || !textLen(c.Text, 500) {
				return nil, invalid("the message text must be 1 to 500 characters")
			}
			if !textLen(c.Header, 100) {
				return nil, invalid("the message header must be at most 100 characters")
			}
		case ActStop:
			c.Text = strings.TrimSpace(a.Text)
			if !textLen(c.Text, 500) {
				return nil, invalid("the message shown before stopping must be at most 500 characters")
			}
		}
		out = append(out, c)
	}
	// Message before stop, so a reason can be shown first.
	slices.SortStableFunc(out, func(a, b Action) int { return actionOrder(a.Kind) - actionOrder(b.Kind) })
	return out, nil
}

func actionOrder(k ActionKind) int {
	switch k {
	case ActNotify:
		return 0
	case ActMessage:
		return 1
	}
	return 2
}

// compile prepares derived fields after loading from the database.
func (r *Rule) compile() {
	r.ipNets = nil
	for _, s := range r.Exceptions.IPRanges {
		if p, err := parseIPRange(s); err == nil {
			r.ipNets = append(r.ipNets, p)
		}
	}
}

// Action returns the rule's action of kind k.
func (r *Rule) Action(k ActionKind) (Action, bool) {
	for _, a := range r.Actions {
		if a.Kind == k {
			return a, true
		}
	}
	return Action{}, false
}

// requiredPermission is the permission an account needs to authorize an
// enforcement action.
func requiredPermission(k ActionKind) auth.Permission {
	if k == ActStop {
		return auth.PermStreamsTerminate
	}
	return auth.PermStreamsMessage
}

// ErrAuthority is returned when the saving account may not enable
// enforcement for a rule.
var ErrAuthority = errors.New("not allowed to enable enforcement")

// CheckAuthority reports whether p may save r. Enforcing rules need, in
// addition to rules.manage, the stream permissions of their enforcement
// actions, and access to every server (or every server the rule is limited
// to).
func CheckAuthority(p *auth.Principal, r *Rule) error {
	if !p.Can(auth.PermRulesManage) {
		return fmt.Errorf("%w: the rules.manage permission is required", ErrAuthority)
	}
	if !r.Enforce {
		return nil
	}
	for _, a := range r.Actions {
		if a.Kind.IsEnforcement() {
			if perm := requiredPermission(a.Kind); !p.Can(perm) {
				return fmt.Errorf("%w: the %s action needs the %s permission", ErrAuthority, a.Kind, perm)
			}
		}
	}
	if p.ServerScope != nil {
		if r.Filters.ServerIDs == nil {
			return fmt.Errorf("%w: your account is limited to specific servers, so an enforcing rule must be limited to them too", ErrAuthority)
		}
		for _, id := range r.Filters.ServerIDs {
			if !p.CanServer(id) {
				return fmt.Errorf("%w: your account cannot act on server %d", ErrAuthority, id)
			}
		}
	}
	return nil
}
