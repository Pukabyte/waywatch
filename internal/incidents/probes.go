package incidents

import (
	"fmt"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/infra"
)

// reachabilityKinds are the probe kinds whose failure means "cannot reach
// the server from here". TLS, range and throughput checks measure quality,
// not availability, so they never open an outage incident.
var reachabilityKinds = map[string]bool{
	agentproto.ProbeHTTP:    true,
	agentproto.ProbeTCP:     true,
	agentproto.ProbeDNS:     true,
	agentproto.ProbeLatency: true,
}

// probeObservation turns one remote probe result into an availability
// observation. Only checks linked to a media server count. Each agent and
// check is its own source, labelled with the agent's location, so a failure
// seen from one region opens a regional incident without touching the
// server's overall status or another region's state.
func probeObservation(e events.Event) (Observation, bool) {
	r, ok := e.Data.(infra.ProbeResultEvent)
	if !ok || r.ServerID == nil || *r.ServerID <= 0 || !reachabilityKinds[r.Kind] {
		return Observation{}, false
	}
	at := time.UnixMilli(r.TS)
	if r.TS <= 0 {
		at = e.At
	}
	region := strings.TrimSpace(r.Location)
	if len(region) > 64 {
		region = region[:64]
	}
	o := Observation{
		ServerID: *r.ServerID,
		Source:   truncate(fmt.Sprintf("probe:%d/%d %s", r.AgentID, r.CheckID, r.AgentName), 64),
		Region:   region,
		At:       at,
		Down:     !r.OK,
		Detail:   truncate(r.Error, 300),
	}
	return o, validObservation(o)
}
