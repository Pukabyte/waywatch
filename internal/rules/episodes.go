package rules

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Decision is what the episode tracker decided for a match.
type Decision string

const (
	// DecFire: the rule acts (or, in dry-run mode, logs what it would do).
	DecFire Decision = "fire"
	// DecCooldown: the rule would act but the subject is in its cooldown.
	// Logged once per episode.
	DecCooldown Decision = "cooldown"
)

// Firing is a match the tracker decided to act on or to log as suppressed.
type Firing struct {
	Match
	Decision Decision
	HeldFor  time.Duration
	At       time.Time
}

// episode is one continuous stretch during which a subject matches a rule.
type episode struct {
	since  time.Time
	fired  bool
	logged bool // cooldown suppression already logged
}

// tracker applies hold times and cooldowns. A rule fires at most once per
// episode: once the subject stops matching, the episode ends and the next
// match starts a new one. The cooldown is kept per rule and subject across
// episodes and rule edits.
type tracker struct {
	open map[string]map[string]*episode // rule version -> subject -> episode
	last map[string]time.Time           // "<rule id>|<subject>" -> last firing
}

func newTracker() *tracker {
	return &tracker{open: map[string]map[string]*episode{}, last: map[string]time.Time{}}
}

// ruleVersion changes when a rule is edited, which restarts its episodes
// (and therefore its hold times).
func ruleVersion(r *Rule) string { return fmt.Sprintf("%d:%d", r.ID, r.UpdatedAt) }

// step records the matches of rule r at now and returns the firings.
func (t *tracker) step(r *Rule, ms []Match, now time.Time) []Firing {
	v := ruleVersion(r)
	eps := t.open[v]
	if eps == nil {
		eps = map[string]*episode{}
		t.open[v] = eps
	}
	hold := time.Duration(r.HoldSeconds) * time.Second
	cd := time.Duration(r.CooldownSeconds) * time.Second
	seen := make(map[string]bool, len(ms))
	var out []Firing
	for _, m := range ms {
		seen[m.SubjectKey] = true
		ep := eps[m.SubjectKey]
		if ep == nil {
			ep = &episode{since: now}
			eps[m.SubjectKey] = ep
		}
		if ep.fired {
			continue
		}
		held := now.Sub(ep.since)
		if held < hold {
			continue
		}
		lk := fmt.Sprintf("%d|%s", r.ID, m.SubjectKey)
		if last, ok := t.last[lk]; ok && cd > 0 && now.Sub(last) < cd {
			if !ep.logged {
				ep.logged = true
				out = append(out, Firing{Match: m, Decision: DecCooldown, HeldFor: held, At: now})
			}
			continue
		}
		ep.fired = true
		t.last[lk] = now
		out = append(out, Firing{Match: m, Decision: DecFire, HeldFor: held, At: now})
	}
	for k := range eps {
		if !seen[k] {
			delete(eps, k)
		}
	}
	return out
}

// heldFor returns how long subject has matched the current version of r.
func (t *tracker) heldFor(r *Rule, subject string, now time.Time) (time.Duration, bool) {
	if ep := t.open[ruleVersion(r)][subject]; ep != nil {
		return now.Sub(ep.since), true
	}
	return 0, false
}

// retain drops the state of deleted rules and old rule versions, and
// cooldowns that can no longer apply.
func (t *tracker) retain(rules []*Rule, now time.Time) {
	versions := make(map[string]bool, len(rules))
	ids := make(map[string]bool, len(rules))
	for _, r := range rules {
		versions[ruleVersion(r)] = true
		ids[strconv.FormatInt(r.ID, 10)] = true
	}
	for v := range t.open {
		if !versions[v] {
			delete(t.open, v)
		}
	}
	for k, at := range t.last {
		id, _, _ := strings.Cut(k, "|")
		if !ids[id] || now.Sub(at) > maxCooldown*time.Second {
			delete(t.last, k)
		}
	}
}
