package infra

import (
	"context"
	"slices"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
)

// CurrentHostMetrics returns the newest stored sample of every agent with
// the metrics role that is not revoked, in the shape of the agent.metrics
// event. Agents without a sample in the raw retention window are left out.
// Consumers that cache hub events use it to start from the current state.
func (s *Service) CurrentHostMetrics(ctx context.Context) ([]AgentMetricsEvent, error) {
	agents, err := s.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	out := []AgentMetricsEvent{}
	for _, a := range agents {
		if a.RevokedAt != nil || !slices.Contains(a.Roles, agentproto.RoleMetrics) {
			continue
		}
		ts, vals, err := s.Latest(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		if ts == 0 || len(vals) == 0 {
			continue
		}
		out = append(out, AgentMetricsEvent{AgentID: a.ID, Name: a.Name, Location: a.Location, ServerID: a.ServerID,
			IntervalSeconds: a.IntervalSeconds, TS: ts, Values: vals})
	}
	return out, nil
}

// CurrentProbeStatuses returns the current overall status of every check in
// the shape of the probe.status event (Previous is empty).
func (s *Service) CurrentProbeStatuses(ctx context.Context) ([]ProbeStatusEvent, error) {
	checks, err := s.ListChecks(ctx)
	if err != nil {
		return nil, err
	}
	statuses, err := s.CheckStatuses(ctx, checks)
	if err != nil {
		return nil, err
	}
	out := make([]ProbeStatusEvent, 0, len(checks))
	for _, c := range checks {
		out = append(out, statusEvent(c, statuses[c.ID], ""))
	}
	return out, nil
}

// statusEvent builds the probe.status payload for a check.
func statusEvent(c ProbeCheck, st CheckStatus, prev string) ProbeStatusEvent {
	ev := ProbeStatusEvent{CheckID: c.ID, CheckName: c.Name, Kind: c.Kind, Target: c.Target, ServerID: c.ServerID,
		Status: st.Status, Previous: prev, FailingLocations: []string{}, OKLocations: []string{}}
	if ev.Status == "" {
		ev.Status = CheckUnknown
	}
	for _, r := range st.Regions {
		switch r.Status {
		case CheckDown, CheckPartial:
			ev.FailingLocations = append(ev.FailingLocations, r.Location)
		case CheckOK:
			ev.OKLocations = append(ev.OKLocations, r.Location)
		}
	}
	return ev
}
