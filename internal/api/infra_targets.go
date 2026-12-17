package api

import (
	"net/http"
	"slices"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
	"github.com/TaakoOfficial/waywatch/internal/auth"
)

// infraTarget is an agent or probe check that notification and automated
// rules can be limited to.
type infraTarget struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Location string `json:"location,omitempty"` // agents
	Kind     string `json:"kind,omitempty"`     // checks
	ServerID *int64 `json:"server_id"`
	Metrics  bool   `json:"metrics,omitempty"` // agents: has the host metrics role
}

// infraTargetsFor lists the agents (not revoked) and probe checks the caller
// may pick in rule editors. Accounts limited to specific servers only see
// the agents and checks linked to those servers.
func (s *Server) infraTargetsFor(r *http.Request) (agents, checks []infraTarget, err error) {
	agents, checks = []infraTarget{}, []infraTarget{}
	if s.Infra == nil {
		return agents, checks, nil
	}
	p := principal(r)
	visible := func(id *int64) bool { return p.ServerScope == nil || (id != nil && p.CanServer(*id)) }
	list, err := s.Infra.ListAgents(r.Context())
	if err != nil {
		return nil, nil, err
	}
	for _, a := range list {
		if a.RevokedAt != nil || !visible(a.ServerID) {
			continue
		}
		agents = append(agents, infraTarget{ID: a.ID, Name: a.Name, Location: a.Location, ServerID: a.ServerID,
			Metrics: slices.Contains(a.Roles, agentproto.RoleMetrics)})
	}
	cl, err := s.Infra.ListChecks(r.Context())
	if err != nil {
		return nil, nil, err
	}
	for _, c := range cl {
		if visible(c.ServerID) {
			checks = append(checks, infraTarget{ID: c.ID, Name: c.Name, Kind: c.Kind, ServerID: c.ServerID})
		}
	}
	return agents, checks, nil
}

// infraTargetsAllowed reports whether p may see infrastructure targets at
// all. Names of agents and checks are shown to accounts that manage
// notifications or rules, or infrastructure.
func infraTargetsAllowed(p *auth.Principal) bool {
	return p.Can(auth.PermNotificationsManage) || p.Can(auth.PermRulesManage) || p.Can(auth.PermInfraManage)
}
