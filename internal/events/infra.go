package events

import "strings"

// Infrastructure topics, published by internal/infra. Payload types are
// infra.AgentStatusEvent, infra.AgentMetricsEvent, infra.ProbeResultEvent
// and infra.ProbeStatusEvent. Event.ServerID is set when the agent or the
// probe check is linked to a media server.
const (
	// TopicAgentStatus: an agent was enrolled, came online, went offline
	// (no report for three intervals) or was revoked.
	TopicAgentStatus = "agent.status"
	// TopicAgentMetrics: the newest sample of an accepted agent report.
	// It feeds the notification and rules engines' latest-value caches and
	// is never forwarded to browsers.
	TopicAgentMetrics = "agent.metrics"
	// TopicProbeResult: one probe check result from one agent.
	TopicProbeResult = "probe.result"
	// TopicProbeStatus: a check's aggregate status changed (ok, partial,
	// down, unknown). "partial" means some locations fail while others
	// succeed: a regional problem, not an outage of the whole target.
	TopicProbeStatus = "probe.status"
)

// IsInfraTopic reports whether topic is published by infrastructure
// monitoring (agents and probes).
func IsInfraTopic(topic string) bool {
	return strings.HasPrefix(topic, "agent.") || strings.HasPrefix(topic, "probe.")
}
