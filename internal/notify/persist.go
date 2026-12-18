package notify

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/alertstate"
	"github.com/TaakoOfficial/waywatch/internal/infra"
)

// Persistent alert state (package alertstate, docs/notifications.md#alert-
// state-across-restarts). The engine keeps its state in memory and records
// every change in s.batch; flushState writes the batch in one transaction at
// the end of each handled event or tick. restore loads it at start.
//
// Stored kinds:
//
//	cooldown    rule + dedup key        last delivery (updated_at)
//	dedup       rule + occurrence       handled at (updated_at)
//	edge        rule + version:server   transcoding / bandwidth threshold crossed
//	escalation  rule + server           pending server_offline escalation
//	episode     rule + episode key      host resource episode (hold and fired)
//	hold        rule + pending key      agent_offline / probe_failure hold timer
//	agent       agent                   offline since, last seen offline
//	check       probe check             last status, failing since

const (
	kindCooldown   = "cooldown"
	kindDedup      = "dedup"
	kindEdge       = "edge"
	kindEscalation = "escalation"
	kindEpisode    = "episode"
	kindHold       = "hold"
	kindAgent      = "agent"
	kindCheck      = "check"

	// episodeCheckpoint bounds how often the last reading of an open
	// episode is stored while nothing else changes.
	episodeCheckpoint = 10 * time.Minute
	resyncInterval    = time.Minute
)

// stateMaxAge is how long rows of each kind can still matter.
var stateMaxAge = map[string]time.Duration{
	kindCooldown:   7 * 24 * time.Hour, // longest cooldown
	kindDedup:      dedupWindow,
	kindEpisode:    dedupWindow, // as sweepInfra; open episodes are checkpointed
	kindEscalation: 7 * 24 * time.Hour,
	kindHold:       7 * 24 * time.Hour,
}

// InfraSource is the current state of agents and probe checks (implemented
// by infra.Service). The engine reads it at start and about once a minute to
// find transitions that happened while Waywatch was stopped or whose hub
// event was dropped.
type InfraSource interface {
	ListAgents(ctx context.Context) ([]infra.Agent, error)
	CurrentProbeStatuses(ctx context.Context) ([]infra.ProbeStatusEvent, error)
}

// UseInfra connects the engine to the infrastructure service. Call it before
// Start.
func (s *Service) UseInfra(src InfraSource) { s.infraSrc = src }

type episodeData struct {
	Since int64 `json:"since"`
	Last  int64 `json:"last"`
	Fired bool  `json:"fired,omitempty"`
	Maint bool  `json:"maint,omitempty"`
	Agent int64 `json:"agent"`
}

type holdData struct {
	Trigger Trigger `json:"trigger"`
	ID      int64   `json:"id"`
	Due     int64   `json:"due"`
}

type agentData struct {
	Offline bool  `json:"offline"`
	Since   int64 `json:"since,omitempty"`
	Until   int64 `json:"until,omitempty"`
}

type checkData struct {
	Status string `json:"status"`
	Since  int64  `json:"since,omitempty"`
}

type escalationData struct {
	Due        int64  `json:"due"`
	At         int64  `json:"at"`
	Message    string `json:"message"`
	Occurrence string `json:"occurrence"`
	Key        string `json:"key"`
}

func ms(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func fromMS(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.UnixMilli(v).UTC()
}

func agentSubject(id int64) string { return "agent:" + strconv.FormatInt(id, 10) }
func checkSubject(id int64) string { return "check:" + strconv.FormatInt(id, 10) }

func (s *Service) putRow(kind string, rule int64, subject string, v any) {
	rk, rid := alertstate.RefOf(subject)
	s.batch.Put(alertstate.Key{Kind: kind, Rule: rule, Subject: subject}, rk, rid, v, s.now())
}

func (s *Service) delRow(kind string, rule int64, subject string) {
	s.batch.Delete(alertstate.Key{Kind: kind, Rule: rule, Subject: subject})
}

// ruleSubject strips the "<rule id>|" prefix of the cooldown and dedup map
// keys.
func ruleSubject(k string) (int64, string) {
	id, rest, _ := strings.Cut(k, "|")
	n, _ := strconv.ParseInt(id, 10, 64)
	return n, rest
}

func (s *Service) putCooldown(k string) {
	rule, sub := ruleSubject(k)
	s.putRow(kindCooldown, rule, sub, struct{}{})
}

func (s *Service) putSeen(k string) {
	rule, sub := ruleSubject(k)
	s.batch.Put(alertstate.Key{Kind: kindDedup, Rule: rule, Subject: sub}, "", 0, struct{}{}, s.now())
}

// edgeKey is "<rule>:<version>:<server>"; the row subject drops the rule.
func (s *Service) putEdge(ek string, above bool) {
	rule, sub, _ := strings.Cut(ek, ":")
	id, _ := strconv.ParseInt(rule, 10, 64)
	k := alertstate.Key{Kind: kindEdge, Rule: id, Subject: sub}
	if !above {
		s.batch.Delete(k)
		return
	}
	_, server, _ := strings.Cut(sub, ":")
	sid, _ := strconv.ParseInt(server, 10, 64)
	s.batch.Put(k, alertstate.RefServer, sid, struct{}{}, s.now())
}

func (s *Service) putEscalation(k escKey, p *pendingEscalation) {
	msg, _ := p.ev.Fields["Message"].(string)
	s.batch.Put(alertstate.Key{Kind: kindEscalation, Rule: k.rule, Subject: "server:" + strconv.FormatInt(k.server, 10)},
		alertstate.RefServer, k.server, escalationData{Due: ms(p.due), At: ms(p.ev.At), Message: msg, Occurrence: p.ev.Occurrence, Key: p.ev.Key}, s.now())
}

func (s *Service) delEscalation(k escKey) {
	s.delRow(kindEscalation, k.rule, "server:"+strconv.FormatInt(k.server, 10))
}

func (s *Service) putEpisode(k string, ep *metricEpisode) {
	ep.saved = ep.last
	s.batch.Put(alertstate.Key{Kind: kindEpisode, Rule: ep.rule, Subject: k}, alertstate.RefAgent, ep.agent,
		episodeData{Since: ms(ep.since), Last: ms(ep.last), Fired: ep.fired, Maint: ep.maintLogged, Agent: ep.agent}, s.now())
}

// checkpointEpisode stores the last reading of a long-running episode at
// most every episodeCheckpoint.
func (s *Service) checkpointEpisode(k string, ep *metricEpisode) {
	if ep.last.Sub(ep.saved) >= episodeCheckpoint {
		s.putEpisode(k, ep)
	}
}

func (s *Service) delEpisode(k string, ep *metricEpisode) {
	s.delRow(kindEpisode, ep.rule, k)
}

func holdRef(p *holdPending) (string, int64) {
	if p.trigger == TrigProbeFailure {
		return alertstate.RefCheck, p.id
	}
	return alertstate.RefAgent, p.id
}

func (s *Service) putHold(k string, p *holdPending) {
	rk, rid := holdRef(p)
	s.batch.Put(alertstate.Key{Kind: kindHold, Rule: p.rule, Subject: k}, rk, rid, holdData{Trigger: p.trigger, ID: p.id, Due: ms(p.due)}, s.now())
}

func (s *Service) delHold(k string, p *holdPending) { s.delRow(kindHold, p.rule, k) }

func (s *Service) putAgent(id int64, a *agentAlert) {
	a.stored = true
	s.putRow(kindAgent, 0, agentSubject(id), agentData{Offline: a.offline, Since: ms(a.offlineSince), Until: ms(a.until)})
}

// observedAgent stores an agent the first time it is seen, so an outage
// that begins while Waywatch is stopped is known after the restart.
func (s *Service) observedAgent(id int64, a *agentAlert) {
	if !a.stored {
		s.putAgent(id, a)
	}
}

func (s *Service) delAgent(id int64) { s.delRow(kindAgent, 0, agentSubject(id)) }

func (s *Service) putCheck(id int64, c *checkAlert) {
	s.putRow(kindCheck, 0, checkSubject(id), checkData{Status: c.ev.Status, Since: ms(c.failingSince)})
}

func (s *Service) delCheck(id int64) { s.delRow(kindCheck, 0, checkSubject(id)) }

// flushState writes the pending changes.
func (s *Service) flushState(ctx context.Context) {
	if s.state == nil || s.batch.Len() == 0 {
		return
	}
	if err := s.state.Flush(dbctx(ctx), &s.batch); err != nil {
		s.log.Warn("store notification alert state", "err", err)
	}
}

// restore loads the stored state. Rows of deleted rules and subjects are
// pruned first. Restored agents and checks are unconfirmed until
// resyncInfra (or an event) read their current state.
func (s *Service) restore(ctx context.Context) error {
	if s.state == nil {
		return nil
	}
	now := s.now()
	if _, err := s.state.Prune(ctx, "notification_rules", stateMaxAge, now); err != nil {
		return err
	}
	rows, err := s.state.Load(ctx)
	if err != nil {
		return err
	}
	s.started = now
	cfg := s.cfg.Load()
	for _, row := range rows {
		at := fromMS(row.UpdatedAt)
		switch row.Kind {
		case kindCooldown:
			s.st.cooldown[fmt.Sprintf("%d|%s", row.Rule, row.Subject)] = at
		case kindDedup:
			s.st.seen[fmt.Sprintf("%d|%s", row.Rule, row.Subject)] = at
		case kindEdge:
			s.st.above[fmt.Sprintf("%d:%s", row.Rule, row.Subject)] = true
		case kindEscalation:
			var d escalationData
			sid := row.RefID
			if row.Decode(&d) != nil || s.st.status[sid] != "offline" || cfg.byID[row.Rule] == nil {
				s.batch.Delete(row.Key)
				continue
			}
			ev := &Event{Trigger: TrigServerOffline, ServerID: sid, At: fromMS(d.At), Key: d.Key, Occurrence: d.Occurrence,
				Fields: map[string]any{"Message": d.Message, "OfflineFor": ""}}
			s.st.escalations[escKey{row.Rule, sid}] = &pendingEscalation{due: fromMS(d.Due), ev: ev, restored: true}
		case kindEpisode:
			var d episodeData
			if row.Decode(&d) != nil {
				continue
			}
			ep := &metricEpisode{rule: row.Rule, agent: d.Agent, since: fromMS(d.Since), last: fromMS(d.Last), fired: d.Fired, maintLogged: d.Maint}
			ep.saved = ep.last
			s.st.infra.episodes[row.Subject] = ep
		case kindHold:
			var d holdData
			if row.Decode(&d) != nil {
				continue
			}
			s.st.infra.pending[row.Subject] = &holdPending{rule: row.Rule, trigger: d.Trigger, id: d.ID, due: fromMS(d.Due)}
		case kindAgent:
			var d agentData
			if row.Decode(&d) != nil || row.RefID == 0 {
				continue
			}
			s.st.infra.agents[row.RefID] = &agentAlert{offline: d.Offline, offlineSince: fromMS(d.Since), until: fromMS(d.Until), stored: true}
		case kindCheck:
			var d checkData
			if row.Decode(&d) != nil || row.RefID == 0 {
				continue
			}
			s.st.infra.checks[row.RefID] = &checkAlert{ev: infra.ProbeStatusEvent{CheckID: row.RefID, Status: d.Status}, failingSince: fromMS(d.Since)}
		}
	}
	s.flushState(ctx)
	return nil
}

// checkpoint stores what changes without notifying (the last reading of open
// episodes, how long offline agents were seen offline) so a clean stop
// loses nothing. It runs when the engine stops.
func (s *Service) checkpoint(ctx context.Context) {
	now := s.now()
	for k, ep := range s.st.infra.episodes {
		if ep.last.After(ep.saved) {
			s.putEpisode(k, ep)
		}
	}
	for id, a := range s.st.infra.agents {
		if a.offline && a.confirmed {
			a.until = now
			s.putAgent(id, a)
		}
	}
	s.flushState(ctx)
}

// pruneState removes rows that can no longer matter.
func (s *Service) pruneState(ctx context.Context) {
	if s.state == nil {
		return
	}
	if _, err := s.state.Prune(ctx, "notification_rules", stateMaxAge, s.now()); err != nil && ctx.Err() == nil {
		s.log.Warn("prune notification alert state", "err", err)
	}
}

// resyncInfra compares the engine's view of agents and probe checks with the
// stored infrastructure state and handles the differences as transitions:
// changes that happened while Waywatch was stopped, and hub events that were
// dropped. Agents and checks seen for the first time are recorded without
// notifying.
//
// An agent counts as offline only when it has not reported for its stale
// limit (three report intervals plus 15 s) and Waywatch itself has been
// running at least that long: agents cannot report while Waywatch is down,
// so right after a start every agent would otherwise look offline.
func (s *Service) resyncInfra(ctx context.Context) {
	if s.infraSrc == nil {
		return
	}
	defer s.flushState(ctx)
	now := s.now().UTC()
	s.resyncAt = now
	agents, err := s.infraSrc.ListAgents(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("notifications: read agent states", "err", err)
		}
		return
	}
	seen := map[int64]bool{}
	for _, ag := range agents {
		if ag.RevokedAt != nil {
			continue
		}
		seen[ag.ID] = true
		stale := infra.StaleAfter(ag.IntervalSeconds)
		var last time.Time
		if ag.LastSeenAt != nil {
			last = time.UnixMilli(*ag.LastSeenAt).UTC()
		}
		online := !last.IsZero() && now.Sub(last) <= stale
		offline := !online && now.Sub(s.started) > stale
		a, known := s.st.infra.agents[ag.ID]
		if !known {
			a = s.agent(ag.ID)
		}
		a.name, a.location, a.server = ag.Name, ag.Location, serverOf(ag.ServerID)
		switch {
		case !known:
			if offline {
				a.offline, a.offlineSince, a.until = true, last, now
			}
			if online || offline {
				s.putAgent(ag.ID, a)
			}
		case online && a.offline:
			restored := !a.confirmed
			a.confirmed = true
			s.agentCameBack(ctx, ag.ID, a, now, restored)
		case offline && !a.offline:
			a.confirmed = true
			since := last
			if since.IsZero() {
				since = now
			}
			s.agentWentOffline(ctx, ag.ID, a, since, now)
		case online || offline:
			a.confirmed = true
		}
	}
	for id := range s.st.infra.agents {
		if !seen[id] {
			s.forgetAgent(id)
		}
	}

	checks, err := s.infraSrc.CurrentProbeStatuses(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("notifications: read probe states", "err", err)
		}
		return
	}
	seenChecks := map[int64]bool{}
	for _, p := range checks {
		seenChecks[p.CheckID] = true
		c, known := s.st.infra.checks[p.CheckID]
		switch {
		case p.Status == infra.CheckDisabled:
			if known {
				s.forgetCheck(p.CheckID)
			}
		case !known:
			if p.Status == infra.CheckUnknown {
				continue
			}
			c = s.check(p.CheckID)
			c.ev = p
			if failingStatus(p.Status) {
				c.failingSince = now
			}
			s.putCheck(p.CheckID, c)
		case p.Status == infra.CheckUnknown:
			// No fresh results (for example right after a restart, before
			// the probe agents report again): keep the state unconfirmed.
		case failingStatus(p.Status) == failingStatus(c.ev.Status):
			c.ev.CheckName, c.ev.Kind, c.ev.Target, c.ev.ServerID = p.CheckName, p.Kind, p.Target, p.ServerID
			c.ev.FailingLocations, c.ev.OKLocations = p.FailingLocations, p.OKLocations
			if c.ev.Status != p.Status {
				// partial <-> down: handled like the event.
				s.applyProbeStatus(ctx, p, now, false)
			}
			c.confirmed = true
		default:
			restored := !c.confirmed
			p.Previous = c.ev.Status
			s.applyProbeStatus(ctx, p, now, restored && p.Status == infra.CheckOK)
		}
	}
	for id := range s.st.infra.checks {
		if !seenChecks[id] {
			s.forgetCheck(id)
		}
	}
}
