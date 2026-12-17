package rules

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func ptr[T any](v T) *T { return &v }

var notifyAction = []Action{{Kind: ActNotify, ChannelIDs: []int64{1}}}

func TestNormalizeDefaultsAreSafe(t *testing.T) {
	r, err := Normalize(RuleInput{Name: " Limit ", Condition: CondConcurrentStreams, Actions: []Action{{Kind: ActStop}}})
	if err != nil {
		t.Fatal(err)
	}
	if !r.DryRun || r.Enforce || !r.Enabled || r.Name != "Limit" {
		t.Fatalf("defaults: dry_run=%v enforce=%v enabled=%v name=%q", r.DryRun, r.Enforce, r.Enabled, r.Name)
	}
	if r.Params.Int("max_streams") != 2 || !r.Params.Bool("include_paused") || r.Params.Bool("across_linked") {
		t.Fatalf("default params = %v", r.Params)
	}
	if r.CooldownSeconds != 600 {
		t.Fatalf("default cooldown = %d", r.CooldownSeconds)
	}
}

// registerPlaceholder registers an unavailable condition for the duration
// of a test.
func registerPlaceholder(t *testing.T, kind ConditionKind) {
	t.Helper()
	Register(ConditionDef{Kind: kind, Name: "Test placeholder", Category: "infrastructure", Reason: "Not available in this test."})
	t.Cleanup(func() {
		regMu.Lock()
		delete(registry, kind)
		regOrder = slices.DeleteFunc(regOrder, func(k ConditionKind) bool { return k == kind })
		regMu.Unlock()
	})
}

func TestNormalizeRejects(t *testing.T) {
	registerPlaceholder(t, "test_unavailable")
	cases := []struct {
		name string
		in   RuleInput
		want string
	}{
		{"no name", RuleInput{Condition: CondConcurrentStreams, Actions: notifyAction}, "name"},
		{"unknown condition", RuleInput{Name: "x", Condition: "nope", Actions: notifyAction}, "unknown condition"},
		{"unavailable condition", RuleInput{Name: "x", Condition: "test_unavailable", Actions: notifyAction}, "not available"},
		{"no actions", RuleInput{Name: "x", Condition: CondConcurrentStreams}, "at least one action"},
		{"duplicate action", RuleInput{Name: "x", Condition: CondConcurrentStreams, Actions: append(notifyAction, notifyAction...)}, "twice"},
		{"notify without channels", RuleInput{Name: "x", Condition: CondConcurrentStreams, Actions: []Action{{Kind: ActNotify}}}, "channels"},
		{"message without text", RuleInput{Name: "x", Condition: CondConcurrentStreams, Actions: []Action{{Kind: ActMessage}}}, "message text"},
		{"stop not allowed on bandwidth", RuleInput{Name: "x", Condition: CondServerBandwidth, Params: Params{"max_mbps": 10.0}, Actions: []Action{{Kind: ActStop}}}, "does not apply"},
		{"stop not allowed on offline", RuleInput{Name: "x", Condition: CondServerOffline, Actions: []Action{{Kind: ActStop}}}, "does not apply"},
		{"observation cannot stop", RuleInput{Name: "x", Condition: CondConcurrentAddresses, Actions: []Action{{Kind: ActStop}}}, "observation"},
		{"enforce without enforcement action", RuleInput{Name: "x", Condition: CondConcurrentStreams, Actions: notifyAction, Enforce: true}, "enforce only applies"},
		{"unknown param", RuleInput{Name: "x", Condition: CondConcurrentStreams, Params: Params{"bogus": 1.0}, Actions: notifyAction}, "does not apply"},
		{"param out of range", RuleInput{Name: "x", Condition: CondConcurrentStreams, Params: Params{"max_streams": 0.0}, Actions: notifyAction}, "between"},
		{"param fractional", RuleInput{Name: "x", Condition: CondConcurrentStreams, Params: Params{"max_streams": 1.5}, Actions: notifyAction}, "whole number"},
		{"param wrong type", RuleInput{Name: "x", Condition: CondConcurrentStreams, Params: Params{"include_paused": "yes"}, Actions: notifyAction}, "true or false"},
		{"required param missing", RuleInput{Name: "x", Condition: CondServerBandwidth, Actions: notifyAction}, "required"},
		{"bad enum", RuleInput{Name: "x", Condition: CondRepeatedTranscoding, Params: Params{"per": "device"}, Actions: notifyAction}, "options"},
		{"hold on offline", RuleInput{Name: "x", Condition: CondServerOffline, HoldSeconds: 30, Actions: notifyAction}, "hold_seconds"},
		{"negative cooldown", RuleInput{Name: "x", Condition: CondConcurrentStreams, CooldownSeconds: ptr(-1), Actions: notifyAction}, "cooldown"},
		{"user filter on offline", RuleInput{Name: "x", Condition: CondServerOffline, Filters: Filters{Users: []string{"a"}}, Actions: notifyAction}, "filter does not apply"},
		{"exceptions on offline", RuleInput{Name: "x", Condition: CondServerOffline, Exceptions: Exceptions{Users: []string{"a"}}, Actions: notifyAction}, "do not apply"},
		{"bad ip range", RuleInput{Name: "x", Condition: CondConcurrentStreams, Exceptions: Exceptions{IPRanges: []string{"10.0.0.0/33"}}, Actions: notifyAction}, "CIDR"},
		{"bad item type", RuleInput{Name: "x", Condition: CondConcurrentStreams, Filters: Filters{ItemTypes: []string{"podcast"}}, Actions: notifyAction}, "item types"},
		{"bad library", RuleInput{Name: "x", Condition: CondConcurrentStreams, Filters: Filters{Libraries: []string{"movies"}}, Actions: notifyAction}, "libraries"},
		{"empty server list", RuleInput{Name: "x", Condition: CondConcurrentStreams, Filters: Filters{ServerIDs: []int64{}}, Actions: notifyAction}, "at least one server"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Normalize(c.in)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want containing %q", err, c.want)
			}
		})
	}
}

func TestNormalizeActionsOrderedAndCleaned(t *testing.T) {
	r, err := Normalize(RuleInput{Name: "x", Condition: CondConcurrentStreams, Enforce: true, Actions: []Action{
		{Kind: ActStop, Text: " bye "}, {Kind: ActNotify, ChannelIDs: []int64{3, 3, 4}}, {Kind: ActMessage, Text: " hi {user} "},
	}})
	if err != nil {
		t.Fatal(err)
	}
	kinds := []ActionKind{r.Actions[0].Kind, r.Actions[1].Kind, r.Actions[2].Kind}
	if kinds[0] != ActNotify || kinds[1] != ActMessage || kinds[2] != ActStop {
		t.Fatalf("order = %v", kinds)
	}
	if len(r.Actions[0].ChannelIDs) != 2 || r.Actions[1].Text != "hi {user}" || r.Actions[2].Text != "bye" {
		t.Fatalf("actions = %+v", r.Actions)
	}
}

func TestCheckAuthority(t *testing.T) {
	stopRule := func(enforce bool, servers []int64) *Rule {
		r, err := Normalize(RuleInput{Name: "x", Condition: CondConcurrentStreams, Enforce: enforce, Filters: Filters{ServerIDs: servers},
			Actions: []Action{{Kind: ActMessage, Text: "hi"}, {Kind: ActStop}}})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	perms := func(p ...auth.Permission) *auth.Principal { return &auth.Principal{Username: "u", Permissions: p} }
	cases := []struct {
		name string
		p    *auth.Principal
		r    *Rule
		ok   bool
	}{
		{"needs rules.manage", perms(auth.PermStreamsTerminate, auth.PermStreamsMessage), stopRule(false, nil), false},
		{"dry rule without stream perms", perms(auth.PermRulesManage), stopRule(false, nil), true},
		{"enforce needs terminate", perms(auth.PermRulesManage, auth.PermStreamsMessage), stopRule(true, nil), false},
		{"enforce needs message", perms(auth.PermRulesManage, auth.PermStreamsTerminate), stopRule(true, nil), false},
		{"enforce with both", perms(auth.PermRulesManage, auth.PermStreamsTerminate, auth.PermStreamsMessage), stopRule(true, nil), true},
		{"admin", perms(auth.PermAll), stopRule(true, nil), true},
		{"scoped account, every server", &auth.Principal{Permissions: []auth.Permission{auth.PermAll}, ServerScope: []int64{1}}, stopRule(true, nil), false},
		{"scoped account, other server", &auth.Principal{Permissions: []auth.Permission{auth.PermAll}, ServerScope: []int64{1}}, stopRule(true, []int64{2}), false},
		{"scoped account, own server", &auth.Principal{Permissions: []auth.Permission{auth.PermAll}, ServerScope: []int64{1}}, stopRule(true, []int64{1}), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := CheckAuthority(c.p, c.r); (err == nil) != c.ok {
				t.Fatalf("err = %v, want ok=%v", err, c.ok)
			}
		})
	}
}

func TestTrackerHoldCooldownAndRearm(t *testing.T) {
	r := mustRule(t, RuleInput{Condition: CondConcurrentStreams, HoldSeconds: 60, CooldownSeconds: ptr(600)})
	m := []Match{{SubjectKey: "u1"}}
	tr := newTracker()
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	step := func(s int, ms []Match) []Firing { return tr.step(r, ms, at(s)) }

	if f := step(0, m); len(f) != 0 {
		t.Fatal("fired before the hold time")
	}
	if f := step(30, m); len(f) != 0 {
		t.Fatal("fired before the hold time")
	}
	if f := step(60, m); len(f) != 1 || f[0].Decision != DecFire || f[0].HeldFor != time.Minute {
		t.Fatalf("at hold: %+v", f)
	}
	if f := step(90, m); len(f) != 0 {
		t.Fatal("fired twice in one episode")
	}
	// Episode ends, a new one starts and holds again: within the cooldown.
	step(100, nil)
	step(110, m)
	if f := step(170, m); len(f) != 1 || f[0].Decision != DecCooldown {
		t.Fatalf("within cooldown: %+v", f)
	}
	if f := step(200, m); len(f) != 0 {
		t.Fatal("cooldown suppression logged twice")
	}
	// Same episode, cooldown over: fires now.
	if f := step(661, m); len(f) != 1 || f[0].Decision != DecFire {
		t.Fatalf("after cooldown: %+v", f)
	}
	// Editing the rule restarts the hold but keeps the cooldown.
	r2 := *r
	r2.UpdatedAt = 99
	if f := tr.step(&r2, m, at(700)); len(f) != 0 {
		t.Fatal("edited rule fired without holding")
	}
	tr.retain([]*Rule{&r2}, at(700))
	if _, ok := tr.open[ruleVersion(r)]; ok {
		t.Fatal("old rule version kept")
	}
	if f := tr.step(&r2, m, at(760)); len(f) != 1 || f[0].Decision != DecCooldown {
		t.Fatalf("edited rule within cooldown: %+v", f)
	}
	tr.retain(nil, at(800))
	if len(tr.open) != 0 || len(tr.last) != 0 {
		t.Fatal("state kept for deleted rules")
	}
}

func TestTrackerNoCooldown(t *testing.T) {
	r := mustRule(t, RuleInput{Condition: CondConcurrentStreams, CooldownSeconds: ptr(0)})
	tr := newTracker()
	m := []Match{{SubjectKey: "u1"}, {SubjectKey: "u2"}}
	if f := tr.step(r, m, t0); len(f) != 2 {
		t.Fatalf("both subjects should fire: %+v", f)
	}
	tr.step(r, nil, t0.Add(time.Second))
	if f := tr.step(r, m[:1], t0.Add(2*time.Second)); len(f) != 1 || f[0].Decision != DecFire {
		t.Fatalf("new episode without cooldown: %+v", f)
	}
}

// ---------------------------------------------------------------- gating

func capable(message, stop bool) map[int64]*ServerState {
	caps := providers.Capabilities{}
	if message {
		caps[providers.CapSendMessage] = providers.CapabilityStatus{Support: providers.SupportNative}
	}
	if stop {
		caps[providers.CapStopPlayback] = providers.CapabilityStatus{Support: providers.SupportNative}
	} else {
		caps[providers.CapStopPlayback] = providers.CapabilityStatus{Support: providers.SupportUnavailable, Note: "needs a newer server"}
	}
	return map[int64]*ServerState{1: {ID: 1, Name: "Home", Provider: "emby", Caps: caps}}
}

func enforcingRule(t *testing.T, enforce, dryRun bool) (*Rule, *ConditionDef) {
	t.Helper()
	r, err := Normalize(RuleInput{Name: "limit", Condition: CondConcurrentStreams, Enforce: enforce, DryRun: &dryRun,
		Actions: []Action{{Kind: ActNotify, ChannelIDs: []int64{1}}, {Kind: ActMessage, Text: "hi"}, {Kind: ActStop}}})
	if err != nil {
		t.Fatal(err)
	}
	def, _ := Lookup(CondConcurrentStreams)
	return r, def
}

var target = Match{SubjectKey: "u", Value: 3, Threshold: 2, Targets: []Session{{ServerID: 1, ServerName: "Home", SessionID: "s9", UserName: "alice", Title: "Film", Client: "Web"}}}

func statuses(p []planned) map[ActionKind]ActionResult {
	out := map[ActionKind]ActionResult{}
	for _, x := range p {
		out[x.Kind] = x.ActionResult
	}
	return out
}

func TestGating(t *testing.T) {
	admin := &auth.Principal{Username: "root", Permissions: []auth.Permission{auth.PermAll}}
	both := Settings{AllowMessages: true, AllowStops: true}
	cases := []struct {
		name        string
		enforce     bool
		dryRun      bool
		settings    Settings
		authority   *auth.Principal
		servers     map[int64]*ServerState
		message     string // expected status, then substring of reason after ":"
		stop        string
		notify      string
		noTargets   bool
		observation bool
	}{
		{name: "defaults: dry run, no enforcement, switches off", enforce: false, dryRun: true, servers: capable(true, true),
			message: "skipped:not enabled for this rule", stop: "skipped:not enabled for this rule", notify: "would:dry run"},
		{name: "live but enforcement not opted in", enforce: false, settings: both, authority: admin, servers: capable(true, true),
			message: "skipped:not enabled for this rule", stop: "skipped:not enabled for this rule", notify: "queued:"},
		{name: "opted in, global switches off", enforce: true, authority: admin, servers: capable(true, true),
			message: "skipped:turned off globally", stop: "skipped:turned off globally", notify: "queued:"},
		{name: "opted in, only messages allowed", enforce: true, settings: Settings{AllowMessages: true}, authority: admin, servers: capable(true, true),
			message: "queued:", stop: "skipped:turned off globally", notify: "queued:"},
		{name: "opted in, only stops allowed", enforce: true, settings: Settings{AllowStops: true}, authority: admin, servers: capable(true, true),
			message: "skipped:turned off globally", stop: "queued:", notify: "queued:"},
		{name: "authority gone", enforce: true, settings: both, servers: capable(true, true),
			message: "skipped:no account authorizes", stop: "skipped:no account authorizes", notify: "queued:"},
		{name: "authority lost terminate", enforce: true, settings: both,
			authority: &auth.Principal{Username: "op", Permissions: []auth.Permission{auth.PermStreamsMessage}}, servers: capable(true, true),
			message: "queued:", stop: "skipped:no longer holds the streams.terminate", notify: "queued:"},
		{name: "authority scoped to another server", enforce: true, settings: both,
			authority: &auth.Principal{Username: "op", Permissions: []auth.Permission{auth.PermAll}, ServerScope: []int64{5}}, servers: capable(true, true),
			message: "skipped:has no access", stop: "skipped:has no access", notify: "queued:"},
		{name: "provider cannot stop", enforce: true, settings: both, authority: admin, servers: capable(true, false),
			message: "queued:", stop: "skipped:Emby does not support stopping streams: needs a newer server", notify: "queued:"},
		{name: "server unknown", enforce: true, settings: both, authority: admin, servers: map[int64]*ServerState{},
			message: "skipped:not configured", stop: "skipped:not configured", notify: "queued:"},
		{name: "everything allowed but dry run", enforce: true, dryRun: true, settings: both, authority: admin, servers: capable(true, true),
			message: "would:dry run", stop: "would:dry run", notify: "would:dry run"},
		{name: "everything allowed", enforce: true, settings: both, authority: admin, servers: capable(true, true),
			message: "queued:", stop: "queued:", notify: "queued:"},
		{name: "no live session", enforce: true, settings: both, authority: admin, servers: capable(true, true), noTargets: true,
			message: "skipped:no live session", stop: "skipped:no live session", notify: "queued:"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, def := enforcingRule(t, c.enforce, c.dryRun)
			m := target
			if c.noTargets {
				m.Targets = nil
			}
			got := statuses(plan(r, def, m, gate{settings: c.settings, authority: c.authority, servers: c.servers}, r.DryRun))
			for kind, want := range map[ActionKind]string{ActMessage: c.message, ActStop: c.stop, ActNotify: c.notify} {
				status, reason, _ := strings.Cut(want, ":")
				res := got[kind]
				if res.Status != status || !strings.Contains(res.Reason, reason) {
					t.Errorf("%s = %s (%s), want %s (%s)", kind, res.Status, res.Reason, status, reason)
				}
			}
		})
	}
}

// A rule created with every default and every global default can never stop
// or message anyone, whatever its actions say.
func TestEnforcementNeverFiresByDefault(t *testing.T) {
	r, err := Normalize(RuleInput{Name: "x", Condition: CondConcurrentStreams, Actions: []Action{{Kind: ActMessage, Text: "hi"}, {Kind: ActStop}}})
	if err != nil {
		t.Fatal(err)
	}
	def, _ := Lookup(CondConcurrentStreams)
	admin := &auth.Principal{Username: "root", Permissions: []auth.Permission{auth.PermAll}}
	for _, dry := range []bool{true, false} {
		r.DryRun = dry
		for _, p := range plan(r, def, target, gate{settings: Settings{}, authority: admin, servers: capable(true, true)}, r.DryRun) {
			if p.Status == ResQueued {
				t.Fatalf("dry_run=%v: %s would run by default", dry, p.Kind)
			}
		}
	}
	// Even opting in is not enough while the global switches are off.
	r.DryRun, r.Enforce = false, true
	for _, p := range plan(r, def, target, gate{settings: Settings{}, authority: admin, servers: capable(true, true)}, false) {
		if p.Status == ResQueued {
			t.Fatalf("%s runs with the global switches off", p.Kind)
		}
	}
}

func TestObservationNeverEnforces(t *testing.T) {
	def, _ := Lookup(CondConcurrentAddresses)
	r := &Rule{Name: "x", Condition: CondConcurrentAddresses, Enforce: true, Actions: []Action{{Kind: ActStop}}}
	admin := &auth.Principal{Username: "root", Permissions: []auth.Permission{auth.PermAll}}
	p := plan(r, def, target, gate{settings: Settings{AllowMessages: true, AllowStops: true}, authority: admin, servers: capable(true, true)}, false)
	if p[0].Status != ResSkipped || !strings.Contains(p[0].Reason, "observations") {
		t.Fatalf("observation stop = %+v", p[0])
	}
	for _, d := range Conditions() {
		if d.Observation {
			for _, a := range d.Actions {
				if a.IsEnforcement() {
					t.Fatalf("observation %s allows %s", d.Kind, a)
				}
			}
		}
	}
}

func TestFillPlaceholders(t *testing.T) {
	r := &Rule{Name: "Limit"}
	got := fill("{user}: {count} of {limit} ({rule})", r, Match{Value: 3, Threshold: 2}, Session{UserName: "alice"})
	if got != "alice: 3 of 2 (Limit)" {
		t.Fatal(got)
	}
}

func TestRegistry(t *testing.T) {
	list := Conditions()
	seenUnavailable := false
	for _, d := range list {
		if !d.Available {
			seenUnavailable = true
			if d.Reason == "" {
				t.Errorf("%s: unavailable without a reason", d.Kind)
			}
			continue
		}
		if seenUnavailable {
			t.Fatal("available conditions must come first")
		}
		if d.Evaluate == nil || len(d.Actions) == 0 || d.Name == "" {
			t.Errorf("%s: incomplete definition", d.Kind)
		}
	}
	// An available condition replaces its placeholder; a second available
	// registration panics.
	registerPlaceholder(t, "test_placeholder")
	if d, _ := Lookup("test_placeholder"); d.Available {
		t.Fatal("placeholder registered as available")
	}
	Register(ConditionDef{Kind: "test_placeholder", Name: "Test", Available: true, Actions: []ActionKind{ActNotify},
		Evaluate: func(*Rule, *World) []Match { return nil }})
	if d, _ := Lookup("test_placeholder"); !d.Available {
		t.Fatal("placeholder not replaced")
	}
	defer func() {
		if recover() == nil {
			t.Fatal("duplicate registration did not panic")
		}
	}()
	Register(ConditionDef{Kind: CondConcurrentStreams, Available: true, Evaluate: evalConcurrentStreams})
}
