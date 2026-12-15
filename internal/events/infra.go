package events

// Infrastructure topics, published by internal/infra. Payload types are
// infra.AgentStatusEvent, infra.ProbeResultEvent and infra.ProbeStatusEvent.
// Event.ServerID is set when a probe check is linked to a media server.
const (
	// TopicAgentStatus: an agent was enrolled, came online, went offline
	// (no report for three intervals) or was revoked.
	TopicAgentStatus = "agent.status"
	// TopicProbeResult: one probe check result from one agent.
	TopicProbeResult = "probe.result"
	// TopicProbeStatus: a check's aggregate status changed (ok, partial,
	// down, unknown). "partial" means some locations fail while others
	// succeed: a regional problem, not an outage of the whole target.
	TopicProbeStatus = "probe.status"
)
