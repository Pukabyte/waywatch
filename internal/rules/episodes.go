package rules

import (
	"fmt"

	"github.com/TaakoOfficial/waywatch/internal/alertstate"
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
	// last is the last evaluation that matched; saved is the value of last
	// that was stored (see persist.go).
	last, saved time.Time
	// restored episodes were loaded at startup and have not been matched
	// since. They survive non-matching evaluations until restoreGrace has
	// passed, while the data they depend on resumes.
	restored bool
}

const (
	// restoreGrace is how long an episode restored at startup waits for its
	// subject to match again (agents report up to every 5 minutes, and
	// their samples stay current for three intervals plus 15 s).
	restoreGrace = 16 * time.Minute
	// resumeGap: a restored hold that has not fired continues only if its
	// subject matches again within this time of the last match stored
	// before the stop; otherwise it starts again.
	resumeGap = 2 * time.Minute
	// episodeCheckpoint bounds how often the last match of a long episode
	// is stored while nothing else changes.
	episodeCheckpoint = 10 * time.Minute
)

// tracker applies hold times and cooldowns. A rule fires at most once per
// episode: once the subject stops matching, the episode ends and the next
// match starts a new one. The cooldown is kept per rule and subject across
// episodes and rule edits.
type tracker struct {
	open map[string]map[string]*episode // rule version -> subject -> episode
	last map[string]time.Time           // "<rule id>|<subject>" -> last firing
	// batch, when set, receives every change for the database (the live
	// engine; replays leave it nil).
	batch *alertstate.Batch
	// graceUntil ends the restoreGrace period after a restart.
	graceUntil time.Time
}

func newTracker() *tracker {
	return &tracker{open: map[string]map[string]*episode{}, last: map[string]time.Time{}}
}

// ruleVersion changes when a rule is edited, which restarts its episodes
// (and therefore its hold times).
func ruleVersion(r *Rule) string { return fmt.Sprintf("%d:%d", r.ID, r.UpdatedAt) }

func episodeSubject(r *Rule, key string) string { return fmt.Sprintf("%d|%s", r.UpdatedAt, key) }

type episodeData struct {
	Since  int64 `json:"since"`
	Last   int64 `json:"last"`
	Fired  bool  `json:"fired,omitempty"`
	Logged bool  `json:"logged,omitempty"`
}

func (t *tracker) putEpisode(r *Rule, key string, ep *episode, now time.Time) {
	ep.saved = ep.last
	if t.batch == nil {
		return
	}
	rk, rid := alertstate.RefOf(key)
	t.batch.Put(alertstate.Key{Kind: kindEpisode, Rule: r.ID, Subject: episodeSubject(r, key)}, rk, rid,
		episodeData{Since: ep.since.UnixMilli(), Last: ep.last.UnixMilli(), Fired: ep.fired, Logged: ep.logged}, now)
}

func (t *tracker) delEpisode(r *Rule, key string) {
	if t.batch != nil {
		t.batch.Delete(alertstate.Key{Kind: kindEpisode, Rule: r.ID, Subject: episodeSubject(r, key)})
	}
}

func (t *tracker) putCooldown(r *Rule, key string, at time.Time) {
	if t.batch != nil {
		rk, rid := alertstate.RefOf(key)
		t.batch.Put(alertstate.Key{Kind: kindCooldown, Rule: r.ID, Subject: key}, rk, rid, struct{}{}, at)
	}
}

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
		switch {
		case ep == nil:
			ep = &episode{since: now, last: now}
			eps[m.SubjectKey] = ep
			t.putEpisode(r, m.SubjectKey, ep, now)
		case ep.restored:
			ep.restored = false
			if !ep.fired && now.Sub(ep.last) > resumeGap {
				ep.since, ep.logged = now, false
			}
			ep.last = now
			t.putEpisode(r, m.SubjectKey, ep, now)
		default:
			ep.last = now
			if now.Sub(ep.saved) >= episodeCheckpoint {
				t.putEpisode(r, m.SubjectKey, ep, now)
			}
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
				t.putEpisode(r, m.SubjectKey, ep, now)
				out = append(out, Firing{Match: m, Decision: DecCooldown, HeldFor: held, At: now})
			}
			continue
		}
		ep.fired = true
		t.last[lk] = now
		t.putEpisode(r, m.SubjectKey, ep, now)
		t.putCooldown(r, m.SubjectKey, now)
		out = append(out, Firing{Match: m, Decision: DecFire, HeldFor: held, At: now})
	}
	for k, ep := range eps {
		if seen[k] || (ep.restored && now.Before(t.graceUntil)) {
			continue
		}
		delete(eps, k)
		t.delEpisode(r, k)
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
// cooldowns that can no longer apply. Their stored rows are pruned by the
// engine (pruneState).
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

// checkpoint stores the last match of every open episode that changed since
// it was stored (at shutdown).
func (t *tracker) checkpoint(rules []*Rule, now time.Time) {
	for _, r := range rules {
		for k, ep := range t.open[ruleVersion(r)] {
			if !ep.restored && ep.last.After(ep.saved) {
				t.putEpisode(r, k, ep, now)
			}
		}
	}
}

// restore loads stored episodes and cooldowns of the current rule versions.
// It returns the keys of rows that no longer apply.
func (t *tracker) restore(rules []*Rule, rows []alertstate.Row, now time.Time) []alertstate.Key {
	byID := make(map[int64]*Rule, len(rules))
	for _, r := range rules {
		byID[r.ID] = r
	}
	t.graceUntil = now.Add(restoreGrace)
	var stale []alertstate.Key
	for _, row := range rows {
		r := byID[row.Rule]
		if r == nil {
			stale = append(stale, row.Key)
			continue
		}
		switch row.Kind {
		case kindCooldown:
			t.last[fmt.Sprintf("%d|%s", row.Rule, row.Subject)] = time.UnixMilli(row.UpdatedAt)
		case kindEpisode:
			ver, key, ok := strings.Cut(row.Subject, "|")
			var d episodeData
			if !ok || ver != strconv.FormatInt(r.UpdatedAt, 10) || row.Decode(&d) != nil {
				stale = append(stale, row.Key)
				continue
			}
			v := ruleVersion(r)
			if t.open[v] == nil {
				t.open[v] = map[string]*episode{}
			}
			last := time.UnixMilli(d.Last)
			t.open[v][key] = &episode{since: time.UnixMilli(d.Since), last: last, saved: last, fired: d.Fired, logged: d.Logged, restored: true}
		}
	}
	return stale
}
