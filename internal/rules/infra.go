package rules

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/infra"
)

// Infrastructure conditions. They read the latest sample each monitoring
// agent reported and the current overall status of each probe check, kept
// in a cache fed by the event hub. They can only notify.
const (
	CondHostCPU       ConditionKind = "host_cpu"
	CondHostMemory    ConditionKind = "host_memory"
	CondHostGPU       ConditionKind = "host_gpu"
	CondDiskSpace     ConditionKind = "disk_space"
	CondProbeFailures ConditionKind = "probe_failures"
)

// InfraSource provides the current infrastructure state (implemented by
// infra.Service). The engine uses it to start from the stored state and to
// resynchronize its cache, since hub subscribers may drop events.
type InfraSource interface {
	CurrentHostMetrics(ctx context.Context) ([]infra.AgentMetricsEvent, error)
	CurrentProbeStatuses(ctx context.Context) ([]infra.ProbeStatusEvent, error)
}

// HostState is the latest sample of one monitoring agent.
type HostState struct {
	AgentID  int64
	Name     string
	Location string
	ServerID int64 // linked media server, 0 when not linked
	Interval int   // report interval in seconds
	At       time.Time
	Values   map[string]map[string]float64 // metric -> label -> value
}

// ProbeState is the current overall status of one probe check.
type ProbeState struct {
	CheckID  int64
	Name     string
	Kind     string
	Target   string
	ServerID int64  // linked media server, 0 when not linked
	Status   string // ok, partial, down, unknown, disabled
	Failing  []string
	OK       []string
}

// value returns a metric, and false when the host did not report it.
func (h *HostState) value(metric, label string) (float64, bool) {
	v, ok := h.Values[metric][label]
	return v, ok
}

func (h *HostState) labels(metric string) []string {
	out := make([]string, 0, len(h.Values[metric]))
	for l := range h.Values[metric] {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

// current reports whether the sample is recent enough to evaluate. Older
// samples are "no data", never a value.
func (h *HostState) current(now time.Time) bool {
	return !h.At.IsZero() && now.Sub(h.At) <= infra.StaleAfter(h.Interval)
}

func (h *HostState) label() string {
	if h.Location != "" {
		return fmt.Sprintf("%s (%s)", h.Name, h.Location)
	}
	return h.Name
}

func hostFromEvent(m infra.AgentMetricsEvent) *HostState {
	h := &HostState{AgentID: m.AgentID, Name: m.Name, Location: m.Location, Interval: m.IntervalSeconds,
		At: time.UnixMilli(m.TS), Values: map[string]map[string]float64{}}
	if m.ServerID != nil {
		h.ServerID = *m.ServerID
	}
	for _, v := range m.Values {
		if h.Values[v.Metric] == nil {
			h.Values[v.Metric] = map[string]float64{}
		}
		h.Values[v.Metric][v.Label] = v.Value
	}
	return h
}

func probeFromEvent(p infra.ProbeStatusEvent) *ProbeState {
	ps := &ProbeState{CheckID: p.CheckID, Name: p.CheckName, Kind: p.Kind, Target: p.Target, Status: p.Status,
		Failing: slices.Clone(p.FailingLocations), OK: slices.Clone(p.OKLocations)}
	if p.ServerID != nil {
		ps.ServerID = *p.ServerID
	}
	return ps
}

var gpuMetrics = []struct{ key, metric, name string }{
	{"utilization", agentproto.GPUUtilPercent, "utilization"},
	{"encoder", agentproto.GPUEncPercent, "video encoder"},
	{"decoder", agentproto.GPUDecPercent, "video decoder"},
	{"engine", agentproto.GPUEnginePercent, "engine"},
}

const gib = 1024 * 1024 * 1024

var (
	hostFilters  = []string{FilterServers, FilterAgents}
	probeFilters = []string{FilterServers, FilterChecks}
	infraNote    = "Agents that are not linked to a media server only match rules that cover every server. A metric the agent does not report, or a sample older than three report intervals, never matches."
)

func init() {
	pct := func(key, label, desc string) ParamDef {
		return ParamDef{Key: key, Label: label, Type: ParamFloat, Min: 1, Max: 100, Default: 90.0, Unit: "%", Description: desc}
	}
	Register(ConditionDef{
		Kind: CondHostCPU, Name: "Host CPU utilization", Category: "infrastructure", Available: true, Subject: "agent",
		Description: "The CPU utilization a monitoring agent reported for its host is at or above the limit.",
		Params:      []ParamDef{pct("max_percent", "CPU at or above", "The rule fires when the host's total CPU utilization reaches this.")},
		Filters:     hostFilters, Actions: []ActionKind{ActNotify}, Hold: true, DefaultCooldownSeconds: 1800,
		Note: infraNote, Evaluate: evalHostCPU,
	})
	Register(ConditionDef{
		Kind: CondHostMemory, Name: "Host memory utilization", Category: "infrastructure", Available: true, Subject: "agent",
		Description: "The memory in use on a monitoring agent's host is at or above the limit.",
		Params:      []ParamDef{pct("max_percent", "Memory at or above", "The rule fires when the share of memory in use reaches this.")},
		Filters:     hostFilters, Actions: []ActionKind{ActNotify}, Hold: true, DefaultCooldownSeconds: 1800,
		Note: infraNote, Evaluate: evalHostMemory,
	})
	Register(ConditionDef{
		Kind: CondHostGPU, Name: "GPU utilization", Category: "infrastructure", Available: true, Subject: "agent and GPU",
		Description: "A GPU on a monitoring agent's host is busy at or above the limit. Only GPUs and engines the agent reports are evaluated; a host without a GPU never matches. On Windows, an NVIDIA GPU is reported once, by nvidia-smi; the Windows GPU Engine counters add only its per-engine busy time.",
		Params: []ParamDef{
			pct("max_percent", "Busy at or above", "The rule fires when the chosen GPU measurement reaches this."),
			{Key: "metric", Label: "Measurement", Type: ParamEnum, Default: "any",
				Options: []Option{{"any", "Any reported measurement"}, {"utilization", "GPU utilization"}, {"encoder", "Video encoder"},
					{"decoder", "Video decoder"}, {"engine", "GPU engine"}},
				Description: "Which GPU measurement counts. Encoder and decoder use are only reported by some GPUs and drivers."},
		},
		Filters: hostFilters, Actions: []ActionKind{ActNotify}, Hold: true, DefaultCooldownSeconds: 1800,
		Note: infraNote, Evaluate: evalHostGPU,
	})
	Register(ConditionDef{
		Kind: CondDiskSpace, Name: "Low disk space", Category: "infrastructure", Available: true, Subject: "agent and mount point",
		Description: "A mount point on a monitoring agent's host is fuller than the percentage limit or has less free space than the absolute limit. Each mount point is evaluated separately.",
		Params: []ParamDef{
			{Key: "max_used_percent", Label: "Used at or above", Type: ParamFloat, Min: 0, Max: 100, Default: 90.0, Unit: "%",
				Description: "The rule fires when a mount point is this full. 0 turns the percentage limit off."},
			{Key: "min_free_gib", Label: "Free space below", Type: ParamFloat, Min: 0, Max: 1_000_000, Default: 0.0, Unit: "GiB",
				Description: "The rule fires when a mount point has less free space than this. 0 turns the absolute limit off."},
			{Key: "mounts", Label: "Only these mount points", Type: ParamList,
				Description: "Mount points or drive letters exactly as the agent reports them (for example / or C:). Empty evaluates every mount point."},
		},
		Filters: hostFilters, Actions: []ActionKind{ActNotify}, Hold: true, DefaultCooldownSeconds: 21600,
		Note: infraNote, Evaluate: evalDiskSpace, Check: checkDiskParams,
	})
	Register(ConditionDef{
		Kind: CondProbeFailures, Name: "Monitoring probe failures", Category: "infrastructure", Available: true, Subject: "probe check",
		Description: "A remote probe check is failing. A check fails regionally (partial) when some locations fail and others succeed, and is down when every reporting location fails.",
		Params: []ParamDef{
			{Key: "scope", Label: "Fire when", Type: ParamEnum, Default: "any",
				Options:     []Option{{"any", "Failing from any location (partial or down)"}, {"all", "Failing from every location (down)"}},
				Description: "Whether a regional failure is enough or every reporting location must fail."},
			{Key: "min_failing_locations", Label: "Failing locations", Type: ParamInt, Min: 1, Max: 100, Default: 1.0, Unit: "locations",
				Description: "The rule fires when at least this many locations fail."},
		},
		Filters: probeFilters, Actions: []ActionKind{ActNotify}, Hold: true, DefaultCooldownSeconds: 900,
		Note:     "Checks whose results are too old (unknown) or that are disabled never match. Checks that are not linked to a media server only match rules that cover every server.",
		Evaluate: evalProbeFailures,
	})
}

func checkDiskParams(p Params) error {
	if p.Float("max_used_percent") <= 0 && p.Float("min_free_gib") <= 0 {
		return invalid("set a percentage limit, a free space limit, or both")
	}
	return nil
}

// hostAllowed applies the server and agent filters. Unlinked agents (server
// 0) only pass rules that cover every server.
func (r *Rule) hostAllowed(h *HostState) bool {
	return r.serverAllowed(h.ServerID) && (len(r.Filters.AgentIDs) == 0 || slices.Contains(r.Filters.AgentIDs, h.AgentID))
}

// hosts returns the agents the rule applies to that have a current sample,
// in id order.
func (w *World) hosts(r *Rule) []*HostState {
	out := make([]*HostState, 0, len(w.Hosts))
	for _, h := range w.Hosts {
		if r.hostAllowed(h) && h.current(w.Now) {
			out = append(out, h)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AgentID < out[j].AgentID })
	return out
}

func fmtPct(v float64) string { return strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0") + "%" }

func fmtGiB(b float64) string { return strings.TrimSuffix(fmt.Sprintf("%.1f", b/gib), ".0") + " GiB" }

func hostMatch(h *HostState, key string, value, limit float64, unit, summary string) Match {
	return Match{SubjectKey: fmt.Sprintf("agent:%d%s", h.AgentID, key), Subject: h.label(), ServerID: h.ServerID,
		Value: round1(value), Threshold: limit, Unit: unit, Summary: summary, Sessions: []Session{}, Targets: []Session{}}
}

func evalHostPercent(r *Rule, w *World, metric, what string) []Match {
	limit := r.Params.Float("max_percent")
	var out []Match
	for _, h := range w.hosts(r) {
		v, ok := h.value(metric, "")
		if !ok || v < limit {
			continue
		}
		out = append(out, hostMatch(h, "", v, limit, "%",
			fmt.Sprintf("%s %s is at %s (limit %s).", h.label(), what, fmtPct(v), fmtPct(limit))))
	}
	return out
}

func evalHostCPU(r *Rule, w *World) []Match {
	return evalHostPercent(r, w, agentproto.CPUPercent, "CPU utilization")
}

func evalHostMemory(r *Rule, w *World) []Match {
	return evalHostPercent(r, w, agentproto.MemPercent, "memory use")
}

func evalHostGPU(r *Rule, w *World) []Match {
	limit := r.Params.Float("max_percent")
	want := r.Params.String("metric")
	var out []Match
	for _, h := range w.hosts(r) {
		for _, g := range gpuMetrics {
			if want != "any" && want != g.key {
				continue
			}
			for _, label := range h.labels(g.metric) {
				v, _ := h.value(g.metric, label)
				if v < limit {
					continue
				}
				out = append(out, hostMatch(h, ":gpu:"+g.key+":"+label, v, limit, "%",
					fmt.Sprintf("%s: %s %s is at %s (limit %s).", h.label(), label, g.name, fmtPct(v), fmtPct(limit))))
			}
		}
	}
	return out
}

func evalDiskSpace(r *Rule, w *World) []Match {
	maxUsed := r.Params.Float("max_used_percent")
	minFree := r.Params.Float("min_free_gib")
	mounts := r.Params.Strings("mounts")
	var out []Match
	for _, h := range w.hosts(r) {
		seen := map[string]bool{}
		var list []string
		for _, m := range []string{agentproto.DiskPercent, agentproto.DiskUsedBytes, agentproto.DiskTotalBytes} {
			for _, l := range h.labels(m) {
				if !seen[l] {
					seen[l] = true
					list = append(list, l)
				}
			}
		}
		sort.Strings(list)
		for _, mount := range list {
			if len(mounts) > 0 && !containsFold(mounts, mount) {
				continue
			}
			pct, hasPct := h.value(agentproto.DiskPercent, mount)
			used, hasUsed := h.value(agentproto.DiskUsedBytes, mount)
			total, hasTotal := h.value(agentproto.DiskTotalBytes, mount)
			free := math.Max(total-used, 0)
			var why []string
			value, limit, unit := 0.0, 0.0, ""
			if minFree > 0 && hasUsed && hasTotal && free < minFree*gib {
				why = append(why, fmt.Sprintf("%s free (limit %s GiB)", fmtGiB(free), fmtNum(minFree)))
				value, limit, unit = round1(free/gib), minFree, "GiB free"
			}
			if maxUsed > 0 && hasPct && pct >= maxUsed {
				why = append(why, fmt.Sprintf("%s used (limit %s)", fmtPct(pct), fmtPct(maxUsed)))
				value, limit, unit = pct, maxUsed, "% used"
			}
			if len(why) == 0 {
				continue
			}
			out = append(out, hostMatch(h, ":disk:"+mount, value, limit, unit,
				fmt.Sprintf("%s on %s: %s.", mount, h.label(), strings.Join(why, "; "))))
		}
	}
	return out
}

func evalProbeFailures(r *Rule, w *World) []Match {
	need := r.Params.Int("min_failing_locations")
	all := r.Params.String("scope") == "all"
	ids := make([]int64, 0, len(w.Probes))
	for id := range w.Probes {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var out []Match
	for _, id := range ids {
		p := w.Probes[id]
		if !r.serverAllowed(p.ServerID) || (len(r.Filters.CheckIDs) > 0 && !slices.Contains(r.Filters.CheckIDs, id)) {
			continue
		}
		switch p.Status {
		case infra.CheckDown:
		case infra.CheckPartial:
			if all {
				continue
			}
		default:
			continue
		}
		n := len(p.Failing)
		if n < need {
			continue
		}
		total := n + len(p.OK)
		var s string
		if p.Status == infra.CheckDown {
			s = fmt.Sprintf("%s fails from every reporting location (%s).", p.Name, strings.Join(p.Failing, ", "))
		} else {
			s = fmt.Sprintf("%s fails from %d of %d locations (%s); it succeeds from %s.", p.Name, n, total,
				strings.Join(p.Failing, ", "), strings.Join(p.OK, ", "))
		}
		out = append(out, Match{SubjectKey: fmt.Sprintf("check:%d", id), Subject: p.Name, ServerID: p.ServerID,
			Value: float64(n), Threshold: float64(need), Unit: "failing locations", Summary: s,
			Sessions: []Session{}, Targets: []Session{}})
	}
	return out
}

// ---------------------------------------------------------------- engine cache

const infraRefresh = time.Minute

// UseInfra connects the engine to the infrastructure service. Call it
// before Start; without it the infrastructure conditions never match.
func (e *Engine) UseInfra(src InfraSource) { e.infra = src }

func isInfraCondition(k ConditionKind) bool {
	switch k {
	case CondHostCPU, CondHostMemory, CondHostGPU, CondDiskSpace, CondProbeFailures:
		return true
	}
	return slices.Contains(moreInfraConditions, k)
}

func (e *Engine) usesInfra() bool {
	for _, r := range *e.rules.Load() {
		if r.Enabled && isInfraCondition(r.Condition) {
			return true
		}
	}
	return false
}

// observeInfra updates the cache from a hub event. It runs on the loop
// goroutine and never does I/O.
func (e *Engine) observeInfra(ev events.Event) {
	switch d := ev.Data.(type) {
	case infra.AgentMetricsEvent:
		if prev := e.hosts[d.AgentID]; prev != nil && time.UnixMilli(d.TS).Before(prev.At) {
			return
		}
		e.hosts[d.AgentID] = hostFromEvent(d)
	case infra.AgentStatusEvent:
		if d.Status == infra.StatusRevoked {
			delete(e.hosts, d.AgentID)
		}
	case infra.ProbeStatusEvent:
		e.probes[d.CheckID] = probeFromEvent(d)
	}
}

// refreshInfra reloads the stored state when infrastructure rules exist,
// at most once a minute. Hub subscribers may drop events under load, and
// nothing is published for the state found at startup.
func (e *Engine) refreshInfra(ctx context.Context, now time.Time) {
	if e.infra == nil || !e.usesInfra() || (!e.infraAt.IsZero() && now.Sub(e.infraAt) < infraRefresh) {
		return
	}
	hosts, probes, err := loadInfra(ctx, e.infra)
	if err != nil {
		if ctx.Err() == nil {
			e.log.Warn("rules: load infrastructure state", "err", err)
		}
		return
	}
	// A sample that arrived over the hub after the stored state was read is
	// newer; keep it. Agents the source no longer lists (revoked, or role
	// removed) are dropped.
	for id, h := range hosts {
		if c := e.hosts[id]; c != nil && c.At.After(h.At) {
			hosts[id] = c
		}
	}
	e.hosts, e.probes, e.infraAt = hosts, probes, now
}

func loadInfra(ctx context.Context, src InfraSource) (map[int64]*HostState, map[int64]*ProbeState, error) {
	hm, err := src.CurrentHostMetrics(ctx)
	if err != nil {
		return nil, nil, err
	}
	ps, err := src.CurrentProbeStatuses(ctx)
	if err != nil {
		return nil, nil, err
	}
	hosts := make(map[int64]*HostState, len(hm))
	for _, m := range hm {
		hosts[m.AgentID] = hostFromEvent(m)
	}
	probes := make(map[int64]*ProbeState, len(ps))
	for _, p := range ps {
		probes[p.CheckID] = probeFromEvent(p)
	}
	return hosts, probes, nil
}
