package notify

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
	"github.com/TaakoOfficial/waywatch/internal/infra"
)

// Infrastructure triggers. They are fed by monitoring agents and remote
// probes (package infra) through the event hub:
//
//   - agent.metrics: the newest sample of each agent report, for the host
//     CPU, memory, GPU and disk thresholds;
//   - agent.status: agents going offline and coming back;
//   - probe.status and probe.result: probe checks failing and recovering.
//
// Routing: an agent may be linked to the media server on its host, and a
// probe check to the server it tests. Their events carry that server id, so
// they follow the rule's server list and the server's maintenance windows.
// Events of unlinked agents and checks carry no server: they only match rules
// that cover every server (server_ids null).
const (
	TrigHostCPU        Trigger = "high_cpu"
	TrigHostMemory     Trigger = "high_memory"
	TrigGPU            Trigger = "high_gpu"
	TrigDiskLow        Trigger = "low_disk"
	TrigAgentOffline   Trigger = "agent_offline"
	TrigAgentOnline    Trigger = "agent_online"
	TrigProbeFailure   Trigger = "probe_failure"
	TrigProbeRecovered Trigger = "probe_recovered"
)

func isInfraTrigger(t Trigger) bool {
	switch t {
	case TrigAgentOffline, TrigAgentOnline, TrigProbeFailure, TrigProbeRecovered:
		return true
	}
	return slices.Contains(resourceTriggers, t)
}

// resourceTriggers are evaluated on every agent.metrics event. More are
// appended in infra_alerts.go.
var resourceTriggers = []Trigger{TrigHostCPU, TrigHostMemory, TrigGPU, TrigDiskLow}

// GPU metric choices for high_gpu, in display order.
var gpuMetricOrder = []string{"utilization", "encoder", "decoder", "engine"}

var gpuMetricInfo = map[string]struct{ metric, name string }{
	"utilization": {agentproto.GPUUtilPercent, "GPU utilization"},
	"encoder":     {agentproto.GPUEncPercent, "Video encoder"},
	"decoder":     {agentproto.GPUDecPercent, "Video decoder"},
	"engine":      {agentproto.GPUEnginePercent, "GPU engine"},
}

var validProbeStatuses = []string{infra.CheckPartial, infra.CheckDown}

const (
	maxInfraIDs     = 100
	maxHoldMinutes  = 1440
	gib             = 1 << 30
	defaultPercent  = 90
	noLocationLabel = "(no location label)"
)

var agentFields = []Field{
	{"Agent", "string", "Agent name"},
	{"AgentID", "int", "Waywatch agent id"},
	{"Location", "string", "The agent's location label; empty when none is set"},
}

var heldField = Field{"HeldFor", "string", "How long the condition has held, for example 5m; empty when the rule has no hold time"}

var checkFields = []Field{
	{"Check", "string", "Probe check name"},
	{"CheckID", "int", "Waywatch probe check id"},
	{"Kind", "string", "http, dns, tcp, latency, tls, http_range or throughput"},
	{"KindName", "string", "Human-readable check kind, for example HTTP health"},
	{"Target", "string", "URL, host name or host:port the check tests"},
}

func with(base []Field, more ...Field) []Field {
	return append(append([]Field{}, base...), more...)
}

func init() {
	triggerInfos = append(triggerInfos,
		TriggerInfo{
			ID: TrigHostCPU, Name: "High CPU utilization", Severity: SevWarning, Available: true, Infrastructure: true,
			Description: "A monitoring agent reports host CPU utilization at or above threshold_percent (default 90) for at least hold_minutes. Fires once per episode and re-arms when a report shows CPU below the threshold. Hosts that do not report CPU utilization never match.",
			Fields: with(agentFields,
				Field{"Percent", "float", "CPU utilization in percent, one decimal"},
				Field{"ThresholdPercent", "float", "The rule's threshold_percent"},
				heldField),
			Conditions: []string{"threshold_percent", "hysteresis", "hold_minutes", "agents"}, DefaultCooldownSeconds: 1800,
			DedupKey: "agent",
		},
		TriggerInfo{
			ID: TrigHostMemory, Name: "High memory utilization", Severity: SevWarning, Available: true, Infrastructure: true,
			Description: "A monitoring agent reports memory in use (total minus available) at or above threshold_percent (default 90) for at least hold_minutes. Fires once per episode and re-arms when a report shows memory below the threshold. Hosts that do not report memory use never match.",
			Fields: with(agentFields,
				Field{"Percent", "float", "Memory in use in percent, one decimal"},
				Field{"ThresholdPercent", "float", "The rule's threshold_percent"},
				Field{"Used", "string", "Memory in use, for example 14.9 GiB; empty when not reported"},
				Field{"Total", "string", "Installed memory, for example 16 GiB; empty when not reported"},
				heldField),
			Conditions: []string{"threshold_percent", "hysteresis", "hold_minutes", "agents"}, DefaultCooldownSeconds: 1800,
			DedupKey: "agent",
		},
		TriggerInfo{
			ID: TrigGPU, Name: "High GPU utilization", Severity: SevWarning, Available: true, Infrastructure: true,
			Description: "A GPU busy metric reported by a monitoring agent is at or above threshold_percent (default 90) for at least hold_minutes: overall utilization, the hardware video encoder or decoder, or per-engine busy time (gpu_metrics; all of them when empty). Each GPU and metric is tracked separately. Metrics the host's GPU or driver does not report never match. On Windows, an NVIDIA GPU is reported once, by nvidia-smi; the Windows GPU Engine counters add only its per-engine busy time (engine).",
			Fields: with(agentFields,
				Field{"GPU", "string", "GPU or engine label as reported by the agent"},
				Field{"Metric", "string", "utilization, encoder, decoder or engine"},
				Field{"MetricName", "string", "Human-readable metric, for example Video encoder"},
				Field{"Percent", "float", "Busy percentage, one decimal"},
				Field{"ThresholdPercent", "float", "The rule's threshold_percent"},
				heldField),
			Conditions: []string{"threshold_percent", "hysteresis", "hold_minutes", "agents", "gpu_metrics"}, DefaultCooldownSeconds: 1800,
			DedupKey: "agent + GPU + metric",
		},
		TriggerInfo{
			ID: TrigDiskLow, Name: "Low disk space", Severity: SevWarning, Available: true, Infrastructure: true,
			Description: "A file system reported by a monitoring agent has used space at or above threshold_percent, or less than min_free_gib GiB free (size minus used), for at least hold_minutes. Without either, threshold_percent defaults to 90. Each mount point or drive is tracked separately; a value the agent does not report never matches.",
			Fields: with(agentFields,
				Field{"Mount", "string", "Mount point or drive"},
				Field{"UsedPercent", "string", "Used space, for example 93.1%; empty when not reported"},
				Field{"Free", "string", "Free space (size minus used), for example 48.0 GiB; empty when not reported"},
				Field{"Total", "string", "File system size; empty when not reported"},
				Field{"ThresholdPercent", "float", "The rule's threshold_percent (0 when not set)"},
				Field{"MinFreeGiB", "float", "The rule's min_free_gib (0 when not set)"},
				Field{"Reason", "string", "Which threshold was crossed, for example 93.1% used (threshold 90%)"},
				heldField),
			Conditions: []string{"threshold_percent", "min_free_gib", "hold_minutes", "agents", "mounts"}, DefaultCooldownSeconds: 21600,
			DedupKey: "agent + mount",
		},
		TriggerInfo{
			ID: TrigAgentOffline, Name: "Monitoring agent offline", Severity: SevWarning, Available: true, Infrastructure: true,
			Description: "A monitoring agent stopped reporting (no report for three report intervals plus 15 seconds). With hold_minutes, notifies only once it has been silent that long. Revoking an agent does not notify.",
			Fields: with(agentFields,
				Field{"OfflineFor", "string", "Time since the agent's last report, for example 3m"}),
			Conditions: []string{"hold_minutes", "agents"}, DefaultCooldownSeconds: 300,
			DedupKey: "agent",
		},
		TriggerInfo{
			ID: TrigAgentOnline, Name: "Monitoring agent back online", Severity: SevSuccess, Available: true, Infrastructure: true,
			Description: "A monitoring agent that was offline reports again. With hold_minutes, only after it was offline at least that long, so it pairs with an agent offline rule using the same hold time.",
			Fields: with(agentFields,
				Field{"DownFor", "string", "How long the agent was offline; empty if unknown (for example after a restart)"}),
			Conditions: []string{"hold_minutes", "agents"}, DefaultCooldownSeconds: 300,
			DedupKey: "agent",
		},
		TriggerInfo{
			ID: TrigProbeFailure, Name: "Network probe failures", Severity: SevWarning, Available: true, Infrastructure: true,
			Description: "A probe check's overall status became partial (failing from some locations while others succeed: a regional problem) or down (failing from every reporting location; critical). With hold_minutes, notifies only once the check has been failing that long, counted from its first failure. A change from partial to down notifies again.",
			Fields: with(checkFields,
				Field{"Status", "string", "partial (some locations fail) or down (every reporting location fails)"},
				Field{"Scope", "string", "regional or all locations"},
				Field{"FailingLocations", "string", "Locations where the check fails, comma-separated"},
				Field{"OKLocations", "string", "Locations where the check succeeds, comma-separated; empty when down"},
				Field{"Failing", "int", "Number of failing locations"},
				Field{"Locations", "int", "Number of locations with a current result"},
				Field{"LastError", "string", "The most recent error reported for this check, with its location; may be empty"},
				Field{"FailingFor", "string", "How long the check has been failing, for example 4m"}),
			Conditions: []string{"hold_minutes", "checks", "probe_statuses"}, DefaultCooldownSeconds: 900,
			DedupKey: "check + status",
		},
		TriggerInfo{
			ID: TrigProbeRecovered, Name: "Network probe recovered", Severity: SevSuccess, Available: true, Infrastructure: true,
			Description: "A probe check that was failing (partial or down) succeeds again from every reporting location. With hold_minutes, only after it was failing at least that long.",
			Fields: with(checkFields,
				Field{"Previous", "string", "partial or down: the status before it recovered; empty if unknown"},
				Field{"DownFor", "string", "How long the check was failing; empty if unknown (for example after a restart)"}),
			Conditions: []string{"hold_minutes", "checks"}, DefaultCooldownSeconds: 300,
			DedupKey: "check",
		},
	)

	agentWhere := `{{.Agent}}{{if .Location}} ({{.Location}}){{end}}`
	linked := `{{if .ServerName}} Linked server: {{.ServerName}}.{{end}}`
	held := `{{if .HeldFor}} for {{.HeldFor}}{{end}}`
	defaults[TrigHostCPU] = defaultTemplate{
		"High CPU on {{.Agent}}: {{.Percent}}%",
		"CPU utilization on " + agentWhere + " is {{.Percent}}%, at or above the {{.ThresholdPercent}}% threshold" + held + "." + linked,
	}
	defaults[TrigHostMemory] = defaultTemplate{
		"High memory use on {{.Agent}}: {{.Percent}}%",
		"Memory in use on " + agentWhere + " is {{.Percent}}%{{if and .Used .Total}} ({{.Used}} of {{.Total}}){{end}}, at or above the {{.ThresholdPercent}}% threshold" + held + "." + linked,
	}
	defaults[TrigGPU] = defaultTemplate{
		"{{.MetricName}} at {{.Percent}}% on {{.Agent}}",
		"{{.MetricName}} of {{.GPU}} on " + agentWhere + " is {{.Percent}}%, at or above the {{.ThresholdPercent}}% threshold" + held + "." + linked,
	}
	defaults[TrigDiskLow] = defaultTemplate{
		"Low disk space on {{.Agent}}: {{.Mount}}",
		"{{.Mount}} on " + agentWhere + ": {{.Reason}}" + held + ".{{if .Free}} {{.Free}} free{{if .Total}} of {{.Total}}{{end}}.{{end}}" + linked,
	}
	defaults[TrigAgentOffline] = defaultTemplate{
		"Monitoring agent offline: {{.Agent}}",
		agentWhere + " has not reported to Waywatch for {{.OfflineFor}}. No host metrics or probe results arrive from it until it reports again." + linked,
	}
	defaults[TrigAgentOnline] = defaultTemplate{
		"Monitoring agent back online: {{.Agent}}",
		agentWhere + " is reporting to Waywatch again{{if .DownFor}} after {{.DownFor}} offline{{end}}." + linked,
	}
	defaults[TrigProbeFailure] = defaultTemplate{
		`{{if eq .Status "down"}}Probe failing from every location{{else}}Probe failing regionally{{end}}: {{.Check}}`,
		`{{.Check}} ({{.KindName}}, {{.Target}}) ` +
			`{{if eq .Status "down"}}fails from every reporting location: {{.FailingLocations}}.` +
			`{{else}}fails from {{.Failing}} of {{.Locations}} locations ({{.FailingLocations}}) and succeeds from {{.OKLocations}}. This looks like a regional problem: the target is reachable from elsewhere.{{end}}` +
			`{{if .FailingFor}} Failing for {{.FailingFor}}.{{end}}{{if .LastError}} Last error: {{.LastError}}{{end}}` + linked,
	}
	defaults[TrigProbeRecovered] = defaultTemplate{
		"Probe recovered: {{.Check}}",
		"{{.Check}} ({{.KindName}}, {{.Target}}) succeeds again from every reporting location{{if .DownFor}} after failing for {{.DownFor}}{{end}}." + linked,
	}
}

// infraSample returns clearly labelled sample fields for previews.
func infraSample(t Trigger) (map[string]any, bool) {
	agent := map[string]any{"Agent": "sample-agent", "AgentID": int64(0), "Location": "Sample Location"}
	check := map[string]any{"Check": "Sample check", "CheckID": int64(0), "Kind": agentproto.ProbeHTTP, "KindName": probeKindName(agentproto.ProbeHTTP),
		"Target": "https://media.example.invalid/health"}
	switch t {
	case TrigHostCPU:
		return merge(agent, map[string]any{"Percent": 96.5, "ThresholdPercent": 90.0, "HeldFor": "5m"}), true
	case TrigHostMemory:
		return merge(agent, map[string]any{"Percent": 93.2, "ThresholdPercent": 90.0, "Used": "14.9 GiB", "Total": "16.0 GiB", "HeldFor": "5m"}), true
	case TrigGPU:
		return merge(agent, map[string]any{"GPU": "Sample GPU 0", "Metric": "encoder", "MetricName": "Video encoder", "Percent": 97.0,
			"ThresholdPercent": 90.0, "HeldFor": "5m"}), true
	case TrigDiskLow:
		return merge(agent, map[string]any{"Mount": "/srv/sample", "UsedPercent": "95.2%", "Free": "48.0 GiB", "Total": "1.0 TiB",
			"ThresholdPercent": 90.0, "MinFreeGiB": 0.0, "Reason": "95.2% used (threshold 90%)", "HeldFor": ""}), true
	case TrigAgentOffline:
		return merge(agent, map[string]any{"OfflineFor": "3m"}), true
	case TrigAgentOnline:
		return merge(agent, map[string]any{"DownFor": "12m"}), true
	case TrigProbeFailure:
		return merge(check, map[string]any{"Status": infra.CheckPartial, "Scope": "regional", "FailingLocations": "Sample Region A",
			"OKLocations": "Sample Region B, Sample Region C", "Failing": int64(1), "Locations": int64(3),
			"LastError": "Sample Region A: sample error: connection timed out", "FailingFor": "4m"}), true
	case TrigProbeRecovered:
		return merge(check, map[string]any{"Previous": infra.CheckPartial, "DownFor": "18m"}), true
	}
	return moreInfraSample(t, agent)
}

func probeKindName(kind string) string {
	for _, k := range infra.ProbeKindList() {
		if k.Kind == kind {
			return k.Label
		}
	}
	return kind
}

// ---------------------------------------------------------------- conditions

func cleanIDs(name string, in []int64) ([]int64, error) {
	if len(in) > maxInfraIDs {
		return nil, fmt.Errorf("%s: at most %d entries", name, maxInfraIDs)
	}
	var out []int64
	for _, id := range in {
		if id <= 0 {
			return nil, fmt.Errorf("%s: invalid id %d", name, id)
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, nil
}

// normalizeInfra validates the infrastructure keys and fills the default
// thresholds. Keys that do not apply to t are rejected by the caller.
func (c *Conditions) normalizeInfra(t Trigger) error {
	var err error
	if c.Agents, err = cleanIDs("agents", c.Agents); err != nil {
		return err
	}
	if c.Checks, err = cleanIDs("checks", c.Checks); err != nil {
		return err
	}
	if c.Mounts, err = cleanList("mounts", c.Mounts, nil); err != nil {
		return err
	}
	if c.GPUMetrics, err = cleanList("gpu_metrics", c.GPUMetrics, gpuMetricOrder); err != nil {
		return err
	}
	if c.ProbeStatuses, err = cleanList("probe_statuses", c.ProbeStatuses, validProbeStatuses); err != nil {
		return err
	}
	if c.HoldMinutes < 0 || c.HoldMinutes > maxHoldMinutes {
		return fmt.Errorf("hold_minutes must be between 0 and %d", maxHoldMinutes)
	}
	if math.IsNaN(c.ThresholdPercent) || math.IsNaN(c.MinFreeGiB) {
		return errors.New("thresholds must be numbers")
	}
	if err := c.normalizeMoreInfra(t); err != nil {
		return err
	}
	switch t {
	case TrigContainerCPU:
		// 100 % is one full core, so busy multi-core containers exceed 100.
		if c.ThresholdPercent == 0 {
			c.ThresholdPercent = defaultPercent
		}
		if c.ThresholdPercent < 1 || c.ThresholdPercent > maxContainerPercent {
			return fmt.Errorf("threshold_percent must be between 1 and %d for container CPU (100 = one core)", maxContainerPercent)
		}
		return c.checkHysteresis(t)
	case TrigHostCPU, TrigHostMemory, TrigGPU, TrigSwap:
		if c.ThresholdPercent == 0 {
			c.ThresholdPercent = defaultPercent
		}
	case TrigDiskLow:
		if c.ThresholdPercent == 0 && c.MinFreeGiB == 0 {
			c.ThresholdPercent = defaultPercent
		}
		if c.MinFreeGiB < 0 || c.MinFreeGiB > 1_000_000 {
			return errors.New("min_free_gib must be between 0 and 1000000 GiB")
		}
	}
	if c.ThresholdPercent != 0 && (c.ThresholdPercent < 1 || c.ThresholdPercent > 100) {
		return errors.New("threshold_percent must be between 1 and 100")
	}
	return c.checkHysteresis(t)
}

// ---------------------------------------------------------------- engine state

// infraState is the notification engine's view of agents and probe checks.
// It is owned by the event loop goroutine.
type infraState struct {
	episodes map[string]*metricEpisode // resource thresholds: rule version | agent | subject
	agents   map[int64]*agentAlert
	checks   map[int64]*checkAlert
	pending  map[string]*holdPending // agent offline and probe failure hold times
}

func newInfraState() infraState {
	return infraState{episodes: map[string]*metricEpisode{}, agents: map[int64]*agentAlert{}, checks: map[int64]*checkAlert{},
		pending: map[string]*holdPending{}}
}

// metricEpisode is one continuous stretch of readings at or above a
// rule's threshold.
type metricEpisode struct {
	rule, agent int64
	since, last time.Time
	fired       bool
	maintLogged bool
	// saved is the last time stored in the database (see persist.go): last
	// is checkpointed at most every episodeCheckpoint.
	saved time.Time
}

type agentAlert struct {
	name, location string
	server         int64
	offlineSince   time.Time
	offline        bool
	// until is the latest time Waywatch saw the agent still offline. It
	// bounds an outage that ended while Waywatch was stopped.
	until time.Time
	// confirmed is false for state restored at startup until the current
	// state was read again (resynchronisation or an agent.status event).
	// Pending hold times of unconfirmed agents wait.
	confirmed bool
	stored    bool // a row exists in alert_state
}

type checkAlert struct {
	ev           infra.ProbeStatusEvent
	failingSince time.Time
	lastErr      string
	confirmed    bool // see agentAlert.confirmed
}

type holdPending struct {
	rule    int64
	trigger Trigger
	id      int64
	due     time.Time
}

func pendingKey(rule int64, t Trigger, id int64) string { return fmt.Sprintf("%d|%s|%d", rule, t, id) }

func (s *Service) dropPending(t Trigger, id int64) {
	for k, p := range s.st.infra.pending {
		if p.trigger == t && p.id == id {
			delete(s.st.infra.pending, k)
			s.delHold(k, p)
		}
	}
}

func (s *Service) schedule(r *Rule, t Trigger, id int64, due time.Time) {
	k := pendingKey(r.ID, t, id)
	if _, ok := s.st.infra.pending[k]; !ok {
		p := &holdPending{rule: r.ID, trigger: t, id: id, due: due}
		s.st.infra.pending[k] = p
		s.putHold(k, p)
	}
}

func serverOf(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func holdOf(r *Rule) time.Duration { return time.Duration(r.Conditions.HoldMinutes) * time.Minute }

// withInfraServer fills the server name of events linked to a media server.
// Unlinked events keep an empty server name and provider.
func (s *Service) withInfraServer(ctx context.Context, ev *Event) *Event {
	if ev.ServerID > 0 {
		return s.withServer(ctx, ev)
	}
	return ev
}

// fireInfra applies the rule's routing, filters and the maintenance window
// of the linked server, then fires. Suppressed decisions are logged.
func (s *Service) fireInfra(ctx context.Context, r *Rule, ev *Event) {
	if !r.Enabled || !serverAllowed(r, ev.ServerID) || !r.Conditions.match(ev) {
		return
	}
	if s.inMaintenance(ev, ev.At) {
		s.logDecision(ctx, r, nil, ev, StatusSuppressed, "maintenance", false)
		return
	}
	s.fire(ctx, r, ev)
}

// ---------------------------------------------------------------- host resources

// reading is one evaluated subject of an agent sample, for example the
// CPU or one mount point.
type reading struct {
	subject string // within the agent, e.g. "cpu" or "disk:/srv"
	known   bool   // the metrics the rule needs were reported
	over    bool   // at or above the threshold
	// held is true when an episode that already notified continues: the
	// value is below the threshold but not yet below the re-arm level
	// (threshold minus hysteresis). Without hysteresis it is always false.
	held   bool
	fields map[string]any
}

// level compares v with an "at or above" threshold and its re-arm level.
func level(v, threshold, hysteresis float64) (over, held bool) {
	if v >= threshold {
		return true, false
	}
	return false, hysteresis > 0 && v >= threshold-hysteresis
}

type sampleValues map[string]map[string]float64 // metric -> label -> value

func indexValues(list []infra.LatestValue) sampleValues {
	out := sampleValues{}
	for _, v := range list {
		m := out[v.Metric]
		if m == nil {
			m = map[string]float64{}
			out[v.Metric] = m
		}
		m[v.Label] = v.Value
	}
	return out
}

func (v sampleValues) get(metric, label string) (float64, bool) {
	x, ok := v[metric][label]
	return x, ok
}

func (v sampleValues) labels(metrics ...string) []string {
	set := map[string]bool{}
	for _, m := range metrics {
		for l := range v[m] {
			set[l] = true
		}
	}
	out := make([]string, 0, len(set))
	for l := range set {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

// formatBytes renders a size with binary units, for example 14.9 GiB.
func formatBytes(b float64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
	i := 0
	for b >= 1024 && i < len(units)-1 {
		b /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f B", b)
	}
	return fmt.Sprintf("%.1f %s", b, units[i])
}

func fmtPercent(v float64) string { return trimFloat(round1(v)) + "%" }

func trimFloat(v float64) string { return strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0") }

// readings evaluates a sample for one rule. Metrics the host does not
// report produce no reading or a reading marked unknown, never a zero.
func readings(t Trigger, c *Conditions, v sampleValues, interval int) []reading {
	switch t {
	case TrigHostCPU:
		pct, ok := v.get(agentproto.CPUPercent, "")
		rd := reading{subject: "cpu", known: ok}
		if ok {
			rd.over, rd.held = level(pct, c.ThresholdPercent, c.Hysteresis)
			rd.fields = map[string]any{"Percent": round1(pct), "ThresholdPercent": c.ThresholdPercent}
		}
		return []reading{rd}
	case TrigHostMemory:
		pct, ok := v.get(agentproto.MemPercent, "")
		rd := reading{subject: "memory", known: ok}
		if ok {
			used, total := "", ""
			if x, ok := v.get(agentproto.MemUsedBytes, ""); ok {
				used = formatBytes(x)
			}
			if x, ok := v.get(agentproto.MemTotalBytes, ""); ok {
				total = formatBytes(x)
			}
			rd.over, rd.held = level(pct, c.ThresholdPercent, c.Hysteresis)
			rd.fields = map[string]any{"Percent": round1(pct), "ThresholdPercent": c.ThresholdPercent, "Used": used, "Total": total}
		}
		return []reading{rd}
	case TrigGPU:
		want := c.GPUMetrics
		if len(want) == 0 {
			want = gpuMetricOrder
		}
		var out []reading
		for _, key := range gpuMetricOrder {
			if !slices.Contains(want, key) {
				continue
			}
			info := gpuMetricInfo[key]
			for _, label := range v.labels(info.metric) {
				pct, _ := v.get(info.metric, label)
				rd := reading{subject: "gpu:" + key + ":" + label, known: true,
					fields: map[string]any{"GPU": label, "Metric": key, "MetricName": info.name, "Percent": round1(pct), "ThresholdPercent": c.ThresholdPercent}}
				rd.over, rd.held = level(pct, c.ThresholdPercent, c.Hysteresis)
				out = append(out, rd)
			}
		}
		return out
	case TrigDiskLow:
		var out []reading
		for _, mount := range v.labels(agentproto.DiskPercent, agentproto.DiskTotalBytes, agentproto.DiskUsedBytes) {
			if len(c.Mounts) > 0 && !containsFold(c.Mounts, mount) {
				continue
			}
			out = append(out, diskReading(c, v, mount))
		}
		return out
	}
	return moreReadings(t, c, v, interval)
}

func diskReading(c *Conditions, v sampleValues, mount string) reading {
	pct, hasPct := v.get(agentproto.DiskPercent, mount)
	used, hasUsed := v.get(agentproto.DiskUsedBytes, mount)
	total, hasTotal := v.get(agentproto.DiskTotalBytes, mount)
	free := math.Max(total-used, 0)
	freeKnown := hasUsed && hasTotal
	rd := reading{subject: "disk:" + mount}
	var why []string
	if c.ThresholdPercent > 0 && hasPct {
		rd.known = true
		if pct >= c.ThresholdPercent {
			rd.over = true
			why = append(why, fmt.Sprintf("%s used (threshold %s%%)", fmtPercent(pct), trimFloat(c.ThresholdPercent)))
		}
	}
	if c.MinFreeGiB > 0 && freeKnown {
		rd.known = true
		if free < c.MinFreeGiB*gib {
			rd.over = true
			why = append(why, fmt.Sprintf("%s free (threshold %s GiB)", formatBytes(free), trimFloat(c.MinFreeGiB)))
		}
	}
	f := map[string]any{"Mount": mount, "UsedPercent": "", "Free": "", "Total": "", "ThresholdPercent": c.ThresholdPercent,
		"MinFreeGiB": c.MinFreeGiB, "Reason": strings.Join(why, "; ")}
	if hasPct {
		f["UsedPercent"] = fmtPercent(pct)
	}
	if freeKnown {
		f["Free"] = formatBytes(free)
	}
	if hasTotal {
		f["Total"] = formatBytes(total)
	}
	rd.fields = f
	return rd
}

func agentAllowed(r *Rule, id int64) bool {
	return len(r.Conditions.Agents) == 0 || slices.Contains(r.Conditions.Agents, id)
}

func (s *Service) agent(id int64) *agentAlert {
	a := s.st.infra.agents[id]
	if a == nil {
		a = &agentAlert{confirmed: true}
		s.st.infra.agents[id] = a
	}
	return a
}

// agentMetrics evaluates the resource thresholds against an agent sample.
func (s *Service) agentMetrics(ctx context.Context, m infra.AgentMetricsEvent) {
	a := s.agent(m.AgentID)
	a.name, a.location, a.server = m.Name, m.Location, serverOf(m.ServerID)
	s.observedAgent(m.AgentID, a)
	cfg := s.cfg.Load()
	n := 0
	for _, t := range resourceTriggers {
		n += len(cfg.rules[t])
	}
	if n == 0 || m.TS <= 0 {
		return
	}
	ts := time.UnixMilli(m.TS).UTC()
	gap := infra.StaleAfter(m.IntervalSeconds)
	vals := indexValues(m.Values)
	for _, t := range resourceTriggers {
		for _, r := range cfg.rules[t] {
			if !r.Enabled || !serverAllowed(r, a.server) || !agentAllowed(r, m.AgentID) {
				continue
			}
			seen := map[string]bool{}
			for _, rd := range readings(t, &r.Conditions, vals, m.IntervalSeconds) {
				seen[rd.subject] = true
				s.stepEpisode(ctx, r, m, rd, ts, gap)
			}
			// A sensor, interface, mount or container missing from this
			// sample (for example a rate dropped after a counter reset) is
			// missing data: its pending hold starts again.
			prefix := edgeKey(r, m.AgentID) + "|"
			for k, ep := range s.st.infra.episodes {
				if sub, ok := strings.CutPrefix(k, prefix); ok && !seen[sub] && !ep.fired {
					s.dropEpisode(k)
				}
			}
		}
	}
}

// stepEpisode applies hold, once-per-episode firing and re-arming to one
// reading. A reading without data resets a pending hold but never ends an
// episode that already fired: only a reading below the threshold (or, with
// hysteresis, below the re-arm level) re-arms.
//
// The same rule covers a restart: an episode restored from the database
// continues only when the first reading after the restart is still over the
// threshold and arrives within the report gap of the last reading stored
// before the stop; otherwise a pending hold starts again. An episode that
// already notified stays notified until a reading re-arms it.
func (s *Service) stepEpisode(ctx context.Context, r *Rule, m infra.AgentMetricsEvent, rd reading, ts time.Time, gap time.Duration) {
	k := edgeKey(r, m.AgentID) + "|" + rd.subject
	ep := s.st.infra.episodes[k]
	if !rd.known {
		if ep != nil && !ep.fired {
			s.dropEpisode(k)
		}
		return
	}
	if !rd.over {
		if ep != nil && !(ep.fired && rd.held) {
			s.dropEpisode(k)
		}
		return
	}
	if ep == nil || (!ep.fired && ts.Sub(ep.last) > gap) {
		ep = &metricEpisode{rule: r.ID, agent: m.AgentID, since: ts, last: ts}
		s.st.infra.episodes[k] = ep
		s.putEpisode(k, ep)
	}
	if ts.After(ep.last) {
		ep.last = ts
	}
	if ep.fired {
		s.checkpointEpisode(k, ep)
		return
	}
	held := ts.Sub(ep.since)
	if held < holdOf(r) {
		s.checkpointEpisode(k, ep)
		return
	}
	ev := s.resourceEvent(ctx, r, m, rd, ts, ep.since, held)
	if s.inMaintenance(ev, ts) {
		// Not marked fired: if the condition still holds after the
		// window, the next report notifies.
		if !ep.maintLogged {
			ep.maintLogged = true
			s.putEpisode(k, ep)
			s.logDecision(ctx, r, nil, ev, StatusSuppressed, "maintenance", false)
		}
		return
	}
	ep.fired = true
	s.putEpisode(k, ep)
	s.fire(ctx, r, ev)
}

func (s *Service) dropEpisode(k string) {
	if ep := s.st.infra.episodes[k]; ep != nil {
		delete(s.st.infra.episodes, k)
		s.delEpisode(k, ep)
	}
}

func agentEventFields(name, location string, id int64) map[string]any {
	return map[string]any{"Agent": name, "AgentID": id, "Location": location}
}

func (s *Service) resourceEvent(ctx context.Context, r *Rule, m infra.AgentMetricsEvent, rd reading, ts, since time.Time, held time.Duration) *Event {
	f := merge(agentEventFields(m.Name, m.Location, m.AgentID), rd.fields)
	f["HeldFor"] = ""
	if r.Conditions.HoldMinutes > 0 {
		f["HeldFor"] = humanDuration(held)
	}
	ev := &Event{Trigger: r.Trigger, ServerID: serverOf(m.ServerID), At: ts,
		Key:        fmt.Sprintf("agent:%d:%s", m.AgentID, rd.subject),
		Occurrence: fmt.Sprintf("%s:agent:%d:%s:%d", r.Trigger, m.AgentID, rd.subject, since.UnixMilli()),
		Fields:     f, agentID: m.AgentID}
	return s.withInfraServer(ctx, ev)
}

// ---------------------------------------------------------------- agent reachability

func (s *Service) agentStatusEvent(ctx context.Context, t Trigger, id int64, a *agentAlert, at time.Time, extra map[string]any) *Event {
	ev := &Event{Trigger: t, ServerID: a.server, At: at, Key: fmt.Sprintf("agent:%d", id),
		Occurrence: fmt.Sprintf("%s:agent:%d:%d", t, id, a.offlineSince.UnixMilli()),
		Fields:     merge(agentEventFields(a.name, a.location, id), extra), agentID: id}
	return s.withInfraServer(ctx, ev)
}

func (s *Service) agentOfflineEvent(ctx context.Context, id int64, a *agentAlert, at time.Time) *Event {
	return s.agentStatusEvent(ctx, TrigAgentOffline, id, a, at, map[string]any{"OfflineFor": humanDuration(at.Sub(a.offlineSince))})
}

// agentStatus handles agents going offline and coming back. It is
// idempotent: a transition the engine already knows about (for example one
// found by resyncInfra before the event arrived) is not handled twice.
func (s *Service) agentStatus(ctx context.Context, e infra.AgentStatusEvent, at time.Time) {
	if e.Status == infra.StatusRevoked {
		s.forgetAgent(e.AgentID)
		return
	}
	a := s.agent(e.AgentID)
	a.name, a.location, a.server = e.Name, e.Location, serverOf(e.ServerID)
	switch {
	case e.Status == infra.StatusOffline && e.Previous == infra.StatusOnline:
		a.confirmed = true
		if a.offline {
			return
		}
		since := at
		if e.LastSeenAt > 0 && e.LastSeenAt <= at.UnixMilli() {
			since = time.UnixMilli(e.LastSeenAt).UTC()
		}
		s.agentWentOffline(ctx, e.AgentID, a, since, at)
	case e.Status == infra.StatusOnline:
		a.confirmed = true
		s.agentCameBack(ctx, e.AgentID, a, at, false)
	default:
		// enrolled: remember the agent so a later outage is known.
		s.observedAgent(e.AgentID, a)
	}
}

// agentWentOffline records an outage that began at since (the last report)
// and notifies or schedules the offline rules.
func (s *Service) agentWentOffline(ctx context.Context, id int64, a *agentAlert, since, at time.Time) {
	a.offline, a.offlineSince, a.until = true, since, at
	s.putAgent(id, a)
	for _, r := range s.cfg.Load().rules[TrigAgentOffline] {
		if !r.Enabled {
			continue
		}
		if due := a.offlineSince.Add(holdOf(r)); at.Before(due) {
			s.schedule(r, TrigAgentOffline, id, due)
			continue
		}
		s.fireInfra(ctx, r, s.agentOfflineEvent(ctx, id, a, at))
	}
}

// agentCameBack ends an outage. whileStopped is set when the agent came back
// while Waywatch was not running: the outage lasted at least until a.until
// (the last time Waywatch saw it offline), but its end is unknown, so
// DownFor is empty and hold_minutes is compared with that lower bound.
func (s *Service) agentCameBack(ctx context.Context, id int64, a *agentAlert, at time.Time, whileStopped bool) {
	s.dropPending(TrigAgentOffline, id)
	if !a.offline {
		return
	}
	since, until := a.offlineSince, a.until
	a.offline = false
	defer func() {
		a.offlineSince, a.until = time.Time{}, time.Time{}
		s.putAgent(id, a)
	}()
	down, lasted := "", time.Duration(0)
	if !since.IsZero() {
		lasted = at.Sub(since)
		down = humanDuration(lasted)
	}
	if whileStopped {
		down = ""
		lasted = 0
		if !since.IsZero() && until.After(since) {
			lasted = until.Sub(since)
		}
	}
	for _, r := range s.cfg.Load().rules[TrigAgentOnline] {
		if !r.Enabled {
			continue
		}
		if h := holdOf(r); h > 0 && (since.IsZero() || lasted < h) {
			continue
		}
		s.fireInfra(ctx, r, s.agentStatusEvent(ctx, TrigAgentOnline, id, a, at, map[string]any{"DownFor": down}))
	}
}

// forgetAgent drops a revoked or deleted agent and its pending holds.
func (s *Service) forgetAgent(id int64) {
	if _, ok := s.st.infra.agents[id]; ok {
		delete(s.st.infra.agents, id)
		s.delAgent(id)
	}
	s.dropPending(TrigAgentOffline, id)
}

// ---------------------------------------------------------------- probes

func failingStatus(st string) bool { return st == infra.CheckPartial || st == infra.CheckDown }

func (s *Service) check(id int64) *checkAlert {
	c := s.st.infra.checks[id]
	if c == nil {
		c = &checkAlert{confirmed: true}
		s.st.infra.checks[id] = c
	}
	return c
}

func joinLocations(list []string) string {
	out := make([]string, len(list))
	for i, l := range list {
		if strings.TrimSpace(l) == "" {
			l = noLocationLabel
		}
		out[i] = l
	}
	return strings.Join(out, ", ")
}

func checkEventFields(p infra.ProbeStatusEvent) map[string]any {
	return map[string]any{"Check": p.CheckName, "CheckID": p.CheckID, "Kind": p.Kind, "KindName": probeKindName(p.Kind), "Target": p.Target}
}

func (s *Service) probeFailureEvent(ctx context.Context, c *checkAlert, at time.Time) *Event {
	p := c.ev
	scope := "regional"
	sev := SevWarning
	if p.Status == infra.CheckDown {
		scope, sev = "all locations", SevCritical
	}
	f := merge(checkEventFields(p), map[string]any{
		"Status": p.Status, "Scope": scope, "FailingLocations": joinLocations(p.FailingLocations), "OKLocations": joinLocations(p.OKLocations),
		"Failing": int64(len(p.FailingLocations)), "Locations": int64(len(p.FailingLocations) + len(p.OKLocations)),
		"LastError": c.lastErr, "FailingFor": humanDuration(at.Sub(c.failingSince)),
	})
	ev := &Event{Trigger: TrigProbeFailure, ServerID: serverOf(p.ServerID), At: at,
		Key:        fmt.Sprintf("check:%d:%s", p.CheckID, p.Status),
		Occurrence: fmt.Sprintf("probe_failure:%d:%s:%d", p.CheckID, p.Status, c.failingSince.UnixMilli()),
		Fields:     f, checkID: p.CheckID, probeStatus: p.Status, sev: sev}
	return s.withInfraServer(ctx, ev)
}

// probeStatus handles changes of a check's overall status.
func (s *Service) probeStatus(ctx context.Context, p infra.ProbeStatusEvent, at time.Time) {
	s.applyProbeStatus(ctx, p, at, false)
}

// applyProbeStatus is probeStatus; whileStopped marks a recovery found at
// startup that happened while Waywatch was not running (its duration is
// unknown).
func (s *Service) applyProbeStatus(ctx context.Context, p infra.ProbeStatusEvent, at time.Time, whileStopped bool) {
	c := s.check(p.CheckID)
	c.confirmed = true
	prevFailing := failingStatus(c.ev.Status) || failingStatus(p.Previous) || !c.failingSince.IsZero()
	prevStatus := c.ev.Status
	if !failingStatus(prevStatus) {
		prevStatus = p.Previous
	}
	changed := c.ev.Status != p.Status
	c.ev = p
	cfg := s.cfg.Load()
	switch {
	case failingStatus(p.Status):
		if c.failingSince.IsZero() {
			c.failingSince = at
			changed = true
		}
		if changed {
			s.putCheck(p.CheckID, c)
		}
		for _, r := range cfg.rules[TrigProbeFailure] {
			if !r.Enabled {
				continue
			}
			if due := c.failingSince.Add(holdOf(r)); at.Before(due) {
				s.schedule(r, TrigProbeFailure, p.CheckID, due)
				continue
			}
			s.fireInfra(ctx, r, s.probeFailureEvent(ctx, c, at))
		}
	case p.Status == infra.CheckOK:
		since := c.failingSince
		c.failingSince, c.lastErr = time.Time{}, ""
		s.dropPending(TrigProbeFailure, p.CheckID)
		if changed || !since.IsZero() {
			s.putCheck(p.CheckID, c)
		}
		if !prevFailing {
			return
		}
		down := ""
		if !since.IsZero() && !whileStopped {
			down = humanDuration(at.Sub(since))
		}
		if !failingStatus(prevStatus) {
			prevStatus = ""
		}
		for _, r := range cfg.rules[TrigProbeRecovered] {
			if !r.Enabled {
				continue
			}
			if h := holdOf(r); h > 0 && (since.IsZero() || at.Sub(since) < h) {
				continue
			}
			ev := &Event{Trigger: TrigProbeRecovered, ServerID: serverOf(p.ServerID), At: at,
				Key:        fmt.Sprintf("check:%d", p.CheckID),
				Occurrence: fmt.Sprintf("probe_recovered:%d:%d", p.CheckID, at.UnixMilli()),
				Fields:     merge(checkEventFields(p), map[string]any{"Previous": prevStatus, "DownFor": down}), checkID: p.CheckID}
			s.fireInfra(ctx, r, s.withInfraServer(ctx, ev))
		}
	case p.Status == infra.CheckDisabled:
		s.forgetCheck(p.CheckID)
	default:
		// unknown (no fresh results): the failure state is kept, and pending
		// hold times check the status again when they are due.
		if changed {
			s.putCheck(p.CheckID, c)
		}
	}
}

func (s *Service) forgetCheck(id int64) {
	if _, ok := s.st.infra.checks[id]; ok {
		delete(s.st.infra.checks, id)
		s.delCheck(id)
	}
	s.dropPending(TrigProbeFailure, id)
}

// probeResult remembers the latest error of each check for the message.
func (s *Service) probeResult(r infra.ProbeResultEvent) {
	if r.OK || r.Error == "" {
		return
	}
	loc := r.Location
	if strings.TrimSpace(loc) == "" {
		loc = noLocationLabel
	}
	s.check(r.CheckID).lastErr = truncateRunes(loc+": "+r.Error, 300)
}

// checkInfraHolds fires agent offline and probe failure notifications whose
// hold time has passed, if the agent or check is still failing. A hold
// restored at startup waits until the current state of its agent or check
// was read again, so it never fires on the state from before the stop.
func (s *Service) checkInfraHolds(ctx context.Context) {
	defer s.flushState(ctx)
	now := s.now().UTC()
	cfg := s.cfg.Load()
	for k, p := range s.st.infra.pending {
		if now.Before(p.due) {
			continue
		}
		switch p.trigger {
		case TrigAgentOffline:
			if a := s.st.infra.agents[p.id]; a != nil && !a.confirmed {
				continue
			}
		case TrigProbeFailure:
			if c := s.st.infra.checks[p.id]; c != nil && !c.confirmed {
				continue
			}
		}
		delete(s.st.infra.pending, k)
		s.delHold(k, p)
		r := cfg.byID[p.rule]
		if r == nil || !r.Enabled || r.Trigger != p.trigger {
			continue
		}
		switch p.trigger {
		case TrigAgentOffline:
			if a := s.st.infra.agents[p.id]; a != nil && a.offline {
				a.until = now
				s.putAgent(p.id, a)
				s.fireInfra(ctx, r, s.agentOfflineEvent(ctx, p.id, a, now))
			}
		case TrigProbeFailure:
			if c := s.st.infra.checks[p.id]; c != nil && failingStatus(c.ev.Status) {
				s.fireInfra(ctx, r, s.probeFailureEvent(ctx, c, now))
			}
		}
	}
}

// sweepInfra bounds the infrastructure state. Stored rows are pruned
// separately (pruneState).
func (s *Service) sweepInfra() {
	now := s.now()
	for k, ep := range s.st.infra.episodes {
		if now.Sub(ep.last) > dedupWindow {
			delete(s.st.infra.episodes, k)
		}
	}
	if len(s.st.infra.episodes) > maxStateKeys {
		clear(s.st.infra.episodes)
	}
	if len(s.st.infra.pending) > maxStateKeys {
		clear(s.st.infra.pending)
	}
}
