package rules

import (
	"strings"
	"testing"
	"time"
)

// withChannel picks a notification channel, which a template leaves to the
// administrator.
func withChannel(in RuleInput) RuleInput {
	in.Actions = []Action{{Kind: ActNotify, ChannelIDs: []int64{1}}}
	return in
}

func TestTemplatesAreValidAndSafe(t *testing.T) {
	list := Templates()
	if len(list) < 6 {
		t.Fatalf("only %d templates", len(list))
	}
	ids := map[string]bool{}
	for _, tpl := range list {
		if tpl.ID == "" || ids[tpl.ID] {
			t.Fatalf("template id %q empty or repeated", tpl.ID)
		}
		ids[tpl.ID] = true
		if tpl.Name == "" || len(strings.Fields(tpl.Description)) < 8 {
			t.Errorf("%s: needs a name and a plain-language description", tpl.ID)
		}
		r, err := Normalize(withChannel(tpl.Rule))
		if err != nil {
			t.Errorf("%s does not validate: %v", tpl.ID, err)
			continue
		}
		if r.Enforce || !r.DryRun {
			t.Errorf("%s: enforce=%v dry_run=%v, want notify-only and dry run", tpl.ID, r.Enforce, r.DryRun)
		}
		for _, a := range r.Actions {
			if a.Kind.IsEnforcement() {
				t.Errorf("%s has enforcement action %s", tpl.ID, a.Kind)
			}
		}
		if len(tpl.Rule.Actions) != 1 || tpl.Rule.Actions[0].Kind != ActNotify || len(tpl.Rule.Actions[0].ChannelIDs) != 0 {
			t.Errorf("%s: template actions = %+v", tpl.ID, tpl.Rule.Actions)
		}
		if len(r.Actions) != 1 || r.Actions[0].Kind != ActNotify {
			t.Errorf("%s: actions = %+v", tpl.ID, r.Actions)
		}
	}
}

func TestResolutionAndDeviceTemplates(t *testing.T) {
	byID := map[string]Template{}
	for _, tpl := range Templates() {
		byID[tpl.ID] = tpl
	}
	for _, id := range []string{"transcode-4k", "transcode-4k-excluding-admins"} {
		tpl, ok := byID[id]
		if !ok || tpl.Rule.Condition != CondStreamResolution || tpl.Rule.Params["method"] != "transcode" || tpl.Rule.Params["min_height"] != 2000 {
			t.Fatalf("%s: %+v", id, tpl.Rule)
		}
	}
	if len(byID["transcode-4k"].Rule.Exceptions.Users) != 0 || len(byID["transcode-4k-excluding-admins"].Rule.Exceptions.Users) == 0 {
		t.Fatal("admin exclusion variants are wrong")
	}
	if byID["new-device"].Rule.Condition != CondNewDevice {
		t.Fatal("no new device template")
	}
}

func TestTemplatesSimulate(t *testing.T) {
	h := newHarness(t)
	h.now = t0.Add(3 * time.Hour)
	h.playFrom(1, "alice", "tv", "203.0.113.1", 0, 30)
	for _, tpl := range Templates() {
		r, err := Normalize(withChannel(tpl.Rule))
		if err != nil {
			t.Fatalf("%s: %v", tpl.ID, err)
		}
		if _, err := h.e.TestNow(h.ctx, r, h.admin); err != nil {
			t.Errorf("%s: test now: %v", tpl.ID, err)
		}
		if def, _ := Lookup(r.Condition); def.Replay != ReplayNone {
			if _, err := h.e.Replay(h.ctx, r, 1, h.admin); err != nil {
				t.Errorf("%s: replay: %v", tpl.ID, err)
			}
		}
	}
}
