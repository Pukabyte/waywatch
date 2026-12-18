package rules

import (
	"fmt"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
)

// Temperature, swap, network and container conditions. Like the other host
// conditions they read the newest sample of each agent and only use values
// the agent reports; see docs/rules.md and docs/notifications.md for which
// operating systems report what.
const (
	CondHostTemperature   ConditionKind = "host_temperature"
	CondHostSwap          ConditionKind = "host_swap"
	CondNetworkThroughput ConditionKind = "network_throughput"
	CondNetworkErrors     ConditionKind = "network_errors"
	CondContainerCPU      ConditionKind = "container_cpu"
	CondContainerMemory   ConditionKind = "container_memory"
	CondContainerState    ConditionKind = "container_state"
)

var moreInfraConditions = []ConditionKind{CondHostTemperature, CondHostSwap, CondNetworkThroughput, CondNetworkErrors, CondContainerCPU, CondContainerMemory}

func init() {
	direction := ParamDef{Key: "direction", Label: "Direction", Type: ParamEnum, Default: "any",
		Options:     []Option{{"any", "Received or sent"}, {"rx", "Received"}, {"tx", "Sent"}},
		Description: "Which direction counts. Each direction is evaluated separately."}
	interfaces := ParamDef{Key: "interfaces", Label: "Only these interfaces", Type: ParamList,
		Description: "Interface names exactly as the agent reports them (for example eth0). Empty evaluates every interface."}
	containers := ParamDef{Key: "containers", Label: "Only these containers", Type: ParamList,
		Description: "Container ids (the 12-character short id or the full id). Empty evaluates every container."}
	netNote := "The agent measures rates from the interface counters over one report interval. An interval in which a counter went backwards (reset, interface re-created) and the first interval after an agent restart have no value and never match. Not available on macOS. " + infraNote
	containerNote := "Linux hosts with cgroup v2 only (read from cgroup files, not the container runtime). " + infraNote
	Register(ConditionDef{
		Kind: CondHostTemperature, Name: "High temperature", Category: "infrastructure", Available: true, Subject: "agent and sensor",
		Description: "A temperature sensor or GPU on a monitoring agent's host is at or above the limit. Each sensor and GPU is evaluated separately.",
		Params: []ParamDef{
			{Key: "max_celsius", Label: "Temperature at or above", Type: ParamFloat, Min: 1, Max: 150, Default: 85.0, Unit: "°C",
				Description: "The rule fires when a sensor reaches this."},
			{Key: "source", Label: "Sensors", Type: ParamEnum, Default: "any",
				Options:     []Option{{"any", "Host sensors and GPUs"}, {"sensor", "Host sensors only"}, {"gpu", "GPUs only"}},
				Description: "Linux reports hwmon and thermal zone sensors, Windows ACPI thermal zones (often not the CPU sensor); NVIDIA and AMD GPUs report their own."},
			{Key: "sensors", Label: "Only these sensors", Type: ParamList,
				Description: "Sensor or GPU labels exactly as the agent reports them. Empty evaluates every sensor."},
		},
		Filters: hostFilters, Actions: []ActionKind{ActNotify}, Hold: true, DefaultCooldownSeconds: 1800,
		Note: "Hosts without readable sensors (most virtual machines, macOS) never match. " + infraNote, Evaluate: evalHostTemperature,
	})
	Register(ConditionDef{
		Kind: CondHostSwap, Name: "High swap usage", Category: "infrastructure", Available: true, Subject: "agent",
		Description: "The swap (Windows: paging file) in use on a monitoring agent's host is at or above the limit.",
		Params: []ParamDef{{Key: "max_percent", Label: "Swap at or above", Type: ParamFloat, Min: 1, Max: 100, Default: 90.0, Unit: "%",
			Description: "The rule fires when the share of swap in use reaches this."}},
		Filters: hostFilters, Actions: []ActionKind{ActNotify}, Hold: true, DefaultCooldownSeconds: 1800,
		Note: "Hosts without swap and macOS hosts never match. " + infraNote, Evaluate: evalHostSwap,
	})
	Register(ConditionDef{
		Kind: CondNetworkThroughput, Name: "High network throughput", Category: "infrastructure", Available: true, Subject: "agent, interface and direction",
		Description: "Traffic received or sent on a network interface of a monitoring agent's host is at or above the limit.",
		Params: []ParamDef{
			{Key: "min_mbps", Label: "Throughput at or above", Type: ParamFloat, Min: 0.1, Max: 1_000_000, Unit: "Mbit/s",
				Description: "The rule fires when an interface carries this much traffic in one direction."},
			direction, interfaces,
		},
		Filters: hostFilters, Actions: []ActionKind{ActNotify}, Hold: true, DefaultCooldownSeconds: 1800,
		Note: netNote, Evaluate: evalNetworkThroughput,
	})
	Register(ConditionDef{
		Kind: CondNetworkErrors, Name: "Network interface errors", Category: "infrastructure", Available: true, Subject: "agent, interface and direction",
		Description: "A network interface of a monitoring agent's host has receive or transmit errors at or above the limit.",
		Params: []ParamDef{
			{Key: "min_errors_per_minute", Label: "Errors at or above", Type: ParamFloat, Min: 0.01, Max: 1_000_000, Default: 1.0, Unit: "per minute",
				Description: "The agent counts errors per report interval; Waywatch converts them to errors per minute with the agent's report interval."},
			direction, interfaces,
		},
		Filters: hostFilters, Actions: []ActionKind{ActNotify}, Hold: true, DefaultCooldownSeconds: 3600,
		Note: netNote, Evaluate: evalNetworkErrors,
	})
	Register(ConditionDef{
		Kind: CondContainerCPU, Name: "High container CPU", Category: "infrastructure", Available: true, Subject: "agent and container",
		Description: "A Docker or Podman container uses CPU at or above the limit (100% is one full core).",
		Params: []ParamDef{
			{Key: "max_percent", Label: "CPU at or above", Type: ParamFloat, Min: 1, Max: 10000, Default: 90.0, Unit: "% of a core",
				Description: "100 is one full core; a container using two cores is at 200."},
			containers,
		},
		Filters: hostFilters, Actions: []ActionKind{ActNotify}, Hold: true, DefaultCooldownSeconds: 1800,
		Note: containerNote, Evaluate: evalContainerCPU,
	})
	Register(ConditionDef{
		Kind: CondContainerMemory, Name: "High container memory", Category: "infrastructure", Available: true, Subject: "agent and container",
		Description: "A Docker or Podman container uses memory at or above the limit. The value includes the container's file cache.",
		Params: []ParamDef{
			{Key: "max_mib", Label: "Memory at or above", Type: ParamFloat, Min: 1, Max: 16 << 20, Unit: "MiB",
				Description: "The rule fires when a container's memory.current reaches this."},
			containers,
		},
		Filters: hostFilters, Actions: []ActionKind{ActNotify}, Hold: true, DefaultCooldownSeconds: 1800,
		Note: containerNote, Evaluate: evalContainerMemory,
	})
	Register(ConditionDef{
		Kind: CondContainerState, Name: "Container stopped, restarting or unhealthy", Category: "infrastructure", Subject: "agent and container",
		Reason: "The monitoring agent reads container CPU and memory from cgroup files and does not use the Docker or Podman API, so it cannot see whether a container stopped, is restarting or is unhealthy.",
	})
}

func evalHostTemperature(r *Rule, w *World) []Match {
	limit := r.Params.Float("max_celsius")
	src := r.Params.String("source")
	sensors := r.Params.Strings("sensors")
	var out []Match
	for _, h := range w.hosts(r) {
		for _, s := range []struct{ key, metric, name string }{{"sensor", agentproto.TempCelsius, "sensor"}, {"gpu", agentproto.GPUTempCelsius, "GPU"}} {
			if src != "any" && src != s.key {
				continue
			}
			for _, label := range h.labels(s.metric) {
				if len(sensors) > 0 && !containsFold(sensors, label) {
					continue
				}
				v, _ := h.value(s.metric, label)
				if v < limit {
					continue
				}
				out = append(out, hostMatch(h, ":temp:"+s.key+":"+label, v, limit, "°C",
					fmt.Sprintf("%s: %s %s is at %s °C (limit %s °C).", h.label(), s.name, label, fmtNum(round1(v)), fmtNum(limit))))
			}
		}
	}
	return out
}

func evalHostSwap(r *Rule, w *World) []Match {
	return evalHostPercent(r, w, agentproto.SwapPercent, "swap use")
}

func directions(p Params) []string {
	if d := p.String("direction"); d == "rx" || d == "tx" {
		return []string{d}
	}
	return []string{"rx", "tx"}
}

var dirNames = map[string]string{"rx": "received", "tx": "sent"}

func evalNetwork(r *Rule, w *World, errs bool) []Match {
	ifaces := r.Params.Strings("interfaces")
	var out []Match
	for _, h := range w.hosts(r) {
		for _, dir := range directions(r.Params) {
			metric := map[string]string{"rx": agentproto.NetRxBPS, "tx": agentproto.NetTxBPS}[dir]
			if errs {
				metric = map[string]string{"rx": agentproto.NetRxErrors, "tx": agentproto.NetTxErrors}[dir]
			}
			for _, iface := range h.labels(metric) {
				if len(ifaces) > 0 && !containsFold(ifaces, iface) {
					continue
				}
				x, _ := h.value(metric, iface)
				if x < 0 {
					continue
				}
				key := ":net:" + dir + ":" + iface
				if errs {
					interval := h.Interval
					if interval <= 0 {
						interval = agentproto.DefaultIntervalSecond
					}
					perMin := x * 60 / float64(interval)
					limit := r.Params.Float("min_errors_per_minute")
					if perMin < limit {
						continue
					}
					out = append(out, hostMatch(h, key, perMin, limit, "errors/min",
						fmt.Sprintf("%s on %s: %s %s errors per minute (limit %s).", iface, h.label(), fmtNum(round1(perMin)),
							map[string]string{"rx": "receive", "tx": "transmit"}[dir], fmtNum(limit))))
					continue
				}
				mbps := x * 8 / 1e6
				limit := r.Params.Float("min_mbps")
				if mbps < limit {
					continue
				}
				out = append(out, hostMatch(h, key, mbps, limit, "Mbit/s",
					fmt.Sprintf("%s on %s %s %s Mbit/s (limit %s).", iface, h.label(), dirNames[dir], fmtNum(round1(mbps)), fmtNum(limit))))
			}
		}
	}
	return out
}

func evalNetworkThroughput(r *Rule, w *World) []Match { return evalNetwork(r, w, false) }
func evalNetworkErrors(r *Rule, w *World) []Match     { return evalNetwork(r, w, true) }

func containerAllowed(filter []string, id string) bool {
	if len(filter) == 0 {
		return true
	}
	id = strings.ToLower(id)
	for _, f := range filter {
		f = strings.ToLower(strings.TrimSpace(f))
		if f != "" && (strings.HasPrefix(f, id) || strings.HasPrefix(id, f)) {
			return true
		}
	}
	return false
}

func evalContainers(r *Rule, w *World, memory bool) []Match {
	filter := r.Params.Strings("containers")
	metric, limit := agentproto.ContainerCPU, r.Params.Float("max_percent")
	if memory {
		metric, limit = agentproto.ContainerMem, r.Params.Float("max_mib")
	}
	var out []Match
	for _, h := range w.hosts(r) {
		for _, id := range h.labels(metric) {
			if !containerAllowed(filter, id) {
				continue
			}
			v, _ := h.value(metric, id)
			if memory {
				v /= 1 << 20
			}
			if v < limit {
				continue
			}
			unit := "% of a core"
			summary := fmt.Sprintf("Container %s on %s uses %s%% CPU (100%% = one core; limit %s%%).", id, h.label(), fmtNum(round1(v)), fmtNum(limit))
			if memory {
				unit = "MiB"
				summary = fmt.Sprintf("Container %s on %s uses %s MiB of memory (limit %s MiB).", id, h.label(), fmtNum(round1(v)), fmtNum(limit))
			}
			out = append(out, hostMatch(h, ":container:"+id, v, limit, unit, summary))
		}
	}
	return out
}

func evalContainerCPU(r *Rule, w *World) []Match    { return evalContainers(r, w, false) }
func evalContainerMemory(r *Rule, w *World) []Match { return evalContainers(r, w, true) }
