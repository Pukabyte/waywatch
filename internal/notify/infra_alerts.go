package notify

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
)

// Temperature, swap, network and container triggers. Like the CPU, memory,
// GPU and disk triggers they are evaluated on every agent.metrics event with
// hold time, once-per-episode firing and re-arming, and they only use values
// the agent actually reports (docs/notifications.md#infrastructure-alerts):
//
//   - temperature: temp.celsius (Linux hwmon and thermal zones, Windows ACPI
//     thermal zones) and gpu.temp_celsius (NVIDIA through nvidia-smi, AMD
//     through sysfs);
//   - swap: swap.percent (Linux /proc/meminfo, Windows paging file);
//   - network: the per-interface rates the agent derives from the kernel's
//     byte and error counters. The agent drops the rate of an interval in
//     which a counter went backwards (reset, interface re-created) and sends
//     no rates in its first sample after a start, so a reset or an agent
//     restart is missing data, never a spike or a zero;
//   - containers: CPU and memory from cgroup v2 (Linux). The agent does not
//     talk to the container runtime, so container state (stopped,
//     restarting, unhealthy) is not available.
const (
	TrigTemperature     Trigger = "high_temperature"
	TrigSwap            Trigger = "high_swap"
	TrigNetThroughput   Trigger = "network_throughput"
	TrigNetErrors       Trigger = "network_errors"
	TrigContainerCPU    Trigger = "container_cpu"
	TrigContainerMemory Trigger = "container_memory"
)

const (
	maxContainerPercent = 10000
	defaultCelsius      = 85
	defaultErrorsPerMin = 1
	maxContainerMiB     = 16 << 20 // 16 TiB
	mib                 = 1 << 20
)

var (
	tempSourceOrder = []string{"sensor", "gpu"}
	directionOrder  = []string{"rx", "tx"}
	directionNames  = map[string]string{"rx": "received", "tx": "sent"}
	tempSourceNames = map[string]string{"sensor": "Temperature sensor", "gpu": "GPU"}
)

func init() {
	resourceTriggers = append(resourceTriggers, TrigTemperature, TrigSwap, TrigNetThroughput, TrigNetErrors, TrigContainerCPU, TrigContainerMemory)
	threshold := func(what string) Field {
		return Field{"ThresholdPercent", "float", "The rule's threshold_percent" + what}
	}
	netFields := []Field{
		{"Interface", "string", "Network interface as reported by the agent"},
		{"Direction", "string", "rx (received) or tx (sent)"},
		{"DirectionName", "string", "received or sent"},
	}
	triggerInfos = append(triggerInfos,
		TriggerInfo{
			ID: TrigTemperature, Name: "High temperature", Severity: SevWarning, Available: true, Infrastructure: true,
			Description: "A temperature sensor or GPU reported by a monitoring agent is at or above threshold_celsius (default 85 °C) for at least hold_minutes. Each sensor and GPU is tracked separately. Hosts without readable sensors (most virtual machines, macOS, many Windows PCs) never match; Windows reports ACPI thermal zones, which are often not the CPU sensor.",
			Fields: with(agentFields,
				Field{"Sensor", "string", "Sensor or GPU label as reported by the agent"},
				Field{"Source", "string", "sensor or gpu"},
				Field{"SourceName", "string", "Temperature sensor or GPU"},
				Field{"Celsius", "float", "Temperature in °C, one decimal"},
				Field{"ThresholdCelsius", "float", "The rule's threshold_celsius"},
				heldField),
			Conditions: []string{"threshold_celsius", "hysteresis", "hold_minutes", "agents", "temp_sources", "sensors"}, DefaultCooldownSeconds: 1800,
			DedupKey: "agent + sensor",
		},
		TriggerInfo{
			ID: TrigSwap, Name: "High swap usage", Severity: SevWarning, Available: true, Infrastructure: true,
			Description: "A monitoring agent reports swap (Windows: paging file) in use at or above threshold_percent (default 90) for at least hold_minutes. Hosts without swap, and macOS hosts, never match.",
			Fields: with(agentFields,
				Field{"Percent", "float", "Swap in use in percent, one decimal"},
				threshold(""),
				Field{"Used", "string", "Swap in use, for example 3.2 GiB; empty when not reported (Windows reports only the percentage)"},
				Field{"Total", "string", "Swap size; empty when not reported"},
				heldField),
			Conditions: []string{"threshold_percent", "hysteresis", "hold_minutes", "agents"}, DefaultCooldownSeconds: 1800,
			DedupKey: "agent",
		},
		TriggerInfo{
			ID: TrigNetThroughput, Name: "High network throughput", Severity: SevWarning, Available: true, Infrastructure: true,
			Description: "Traffic received or sent on a network interface reported by a monitoring agent is at or above min_mbps (Mbit/s, required) for at least hold_minutes. Each interface and direction is tracked separately. The rate is measured by the agent from the interface's byte counters over one report interval; an interval with a counter reset or right after an agent restart has no value and never matches. Not available on macOS.",
			Fields: with(with(agentFields, netFields...),
				Field{"Mbps", "float", "Throughput in Mbit/s, one decimal"},
				Field{"ThresholdMbps", "float", "The rule's min_mbps"},
				heldField),
			Conditions: []string{"min_mbps", "directions", "interfaces", "hysteresis", "hold_minutes", "agents"}, DefaultCooldownSeconds: 1800,
			DedupKey: "agent + interface + direction",
		},
		TriggerInfo{
			ID: TrigNetErrors, Name: "Network interface errors", Severity: SevWarning, Available: true, Infrastructure: true,
			Description: "A network interface reported by a monitoring agent has receive or transmit errors at or above min_errors_per_minute (default 1) for at least hold_minutes. The agent counts the errors of each report interval from the interface's error counters; Waywatch converts them to errors per minute with the agent's report interval. Counter resets and the first interval after an agent restart have no value. Not available on macOS.",
			Fields: with(with(agentFields, netFields...),
				Field{"Errors", "int", "Errors in the last report interval"},
				Field{"ErrorsPerMinute", "float", "Errors per minute, one decimal"},
				Field{"ThresholdPerMinute", "float", "The rule's min_errors_per_minute"},
				heldField),
			Conditions: []string{"min_errors_per_minute", "directions", "interfaces", "hysteresis", "hold_minutes", "agents"}, DefaultCooldownSeconds: 3600,
			DedupKey: "agent + interface + direction",
		},
		TriggerInfo{
			ID: TrigContainerCPU, Name: "High container CPU", Severity: SevWarning, Available: true, Infrastructure: true,
			Description: "A Docker or Podman container on a Linux host uses CPU at or above threshold_percent (100 = one full core; default 90) for at least hold_minutes. Read by the agent from cgroup v2; containers are identified by their short id. Not available on Windows, macOS or cgroup v1 hosts.",
			Fields: with(agentFields,
				Field{"Container", "string", "Short container id (12 characters)"},
				Field{"Percent", "float", "CPU in percent of one core, one decimal"},
				threshold(" (100 = one core)"),
				heldField),
			Conditions: []string{"threshold_percent", "containers", "hysteresis", "hold_minutes", "agents"}, DefaultCooldownSeconds: 1800,
			DedupKey: "agent + container",
		},
		TriggerInfo{
			ID: TrigContainerMemory, Name: "High container memory", Severity: SevWarning, Available: true, Infrastructure: true,
			Description: "A Docker or Podman container on a Linux host uses memory at or above threshold_mib (MiB, required) for at least hold_minutes. The value is the cgroup's memory.current, which includes file cache. Not available on Windows, macOS or cgroup v1 hosts.",
			Fields: with(agentFields,
				Field{"Container", "string", "Short container id (12 characters)"},
				Field{"Used", "string", "Memory in use, for example 1.5 GiB"},
				Field{"UsedMiB", "float", "Memory in use in MiB, one decimal"},
				Field{"ThresholdMiB", "float", "The rule's threshold_mib"},
				heldField),
			Conditions: []string{"threshold_mib", "containers", "hysteresis", "hold_minutes", "agents"}, DefaultCooldownSeconds: 1800,
			DedupKey: "agent + container",
		},
	)
	unavailableTriggers = append(unavailableTriggers, TriggerInfo{ID: "container_state", Name: "Container stopped, restarting or unhealthy",
		Reason: "The monitoring agent reads container CPU and memory from cgroup files and does not use the Docker or Podman API, so it cannot see whether a container stopped, is restarting or is unhealthy."})

	agentWhere := `{{.Agent}}{{if .Location}} ({{.Location}}){{end}}`
	linked := `{{if .ServerName}} Linked server: {{.ServerName}}.{{end}}`
	held := `{{if .HeldFor}} for {{.HeldFor}}{{end}}`
	defaults[TrigTemperature] = defaultTemplate{
		"High temperature on {{.Agent}}: {{.Sensor}} {{.Celsius}} °C",
		"{{.SourceName}} {{.Sensor}} on " + agentWhere + " is at {{.Celsius}} °C, at or above the {{.ThresholdCelsius}} °C threshold" + held + "." + linked,
	}
	defaults[TrigSwap] = defaultTemplate{
		"High swap usage on {{.Agent}}: {{.Percent}}%",
		"Swap in use on " + agentWhere + " is {{.Percent}}%{{if and .Used .Total}} ({{.Used}} of {{.Total}}){{end}}, at or above the {{.ThresholdPercent}}% threshold" + held + "." + linked,
	}
	defaults[TrigNetThroughput] = defaultTemplate{
		"High network traffic on {{.Agent}}: {{.Interface}} {{.Mbps}} Mbit/s {{.DirectionName}}",
		"{{.Interface}} on " + agentWhere + " {{.DirectionName}} {{.Mbps}} Mbit/s, at or above the {{.ThresholdMbps}} Mbit/s threshold" + held + "." + linked,
	}
	defaults[TrigNetErrors] = defaultTemplate{
		"Network errors on {{.Agent}}: {{.Interface}}",
		"{{.Interface}} on " + agentWhere + " has {{.ErrorsPerMinute}} {{if eq .Direction \"rx\"}}receive{{else}}transmit{{end}} errors per minute ({{.Errors}} in the last report), at or above the threshold of {{.ThresholdPerMinute}}" + held + "." + linked,
	}
	defaults[TrigContainerCPU] = defaultTemplate{
		"High container CPU on {{.Agent}}: {{.Container}} {{.Percent}}%",
		"Container {{.Container}} on " + agentWhere + " uses {{.Percent}}% CPU (100% = one core), at or above the {{.ThresholdPercent}}% threshold" + held + "." + linked,
	}
	defaults[TrigContainerMemory] = defaultTemplate{
		"High container memory on {{.Agent}}: {{.Container}} {{.Used}}",
		"Container {{.Container}} on " + agentWhere + " uses {{.Used}} of memory (including file cache), at or above the {{.ThresholdMiB}} MiB threshold" + held + "." + linked,
	}
}

// moreInfraSample returns sample fields of the triggers in this file.
func moreInfraSample(t Trigger, agent map[string]any) (map[string]any, bool) {
	switch t {
	case TrigTemperature:
		return merge(agent, map[string]any{"Sensor": "coretemp Package id 0", "Source": "sensor", "SourceName": "Temperature sensor",
			"Celsius": 91.0, "ThresholdCelsius": 85.0, "HeldFor": "5m"}), true
	case TrigSwap:
		return merge(agent, map[string]any{"Percent": 92.4, "ThresholdPercent": 90.0, "Used": "3.7 GiB", "Total": "4.0 GiB", "HeldFor": "5m"}), true
	case TrigNetThroughput:
		return merge(agent, map[string]any{"Interface": "eth0", "Direction": "tx", "DirectionName": "sent", "Mbps": 940.2,
			"ThresholdMbps": 800.0, "HeldFor": "5m"}), true
	case TrigNetErrors:
		return merge(agent, map[string]any{"Interface": "eth0", "Direction": "rx", "DirectionName": "received", "Errors": int64(12),
			"ErrorsPerMinute": 24.0, "ThresholdPerMinute": 1.0, "HeldFor": ""}), true
	case TrigContainerCPU:
		return merge(agent, map[string]any{"Container": "0123456789ab", "Percent": 187.5, "ThresholdPercent": 150.0, "HeldFor": "5m"}), true
	case TrigContainerMemory:
		return merge(agent, map[string]any{"Container": "0123456789ab", "Used": "1.5 GiB", "UsedMiB": 1536.0, "ThresholdMiB": 1024.0, "HeldFor": "5m"}), true
	}
	return nil, false
}

func finiteNonNeg(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 }

// normalizeMoreInfra validates the keys of the triggers in this file and
// fills their defaults.
func (c *Conditions) normalizeMoreInfra(t Trigger) error {
	var err error
	if c.TempSources, err = cleanList("temp_sources", c.TempSources, tempSourceOrder); err != nil {
		return err
	}
	if c.Directions, err = cleanList("directions", c.Directions, directionOrder); err != nil {
		return err
	}
	for _, l := range []struct {
		name string
		p    *[]string
	}{{"sensors", &c.Sensors}, {"interfaces", &c.Interfaces}, {"containers", &c.Containers}} {
		if *l.p, err = cleanList(l.name, *l.p, nil); err != nil {
			return err
		}
	}
	for _, v := range []float64{c.ThresholdCelsius, c.MinErrorsPerMinute, c.ThresholdMiB, c.Hysteresis} {
		if !finiteNonNeg(v) {
			return errors.New("thresholds must be non-negative numbers")
		}
	}
	switch t {
	case TrigTemperature:
		if c.ThresholdCelsius == 0 {
			c.ThresholdCelsius = defaultCelsius
		}
		if c.ThresholdCelsius < 1 || c.ThresholdCelsius > 150 {
			return errors.New("threshold_celsius must be between 1 and 150")
		}
	case TrigNetThroughput:
		// At least 0.1, like the network_throughput rule condition: the
		// message shows one decimal, so a smaller threshold read "0 Mbit/s,
		// at or above the 0.01 Mbit/s threshold".
		if c.MinMbps < 0.1 || c.MinMbps > 1_000_000 || math.IsNaN(c.MinMbps) {
			return errors.New("min_mbps is required and must be between 0.1 and 1000000 Mbit/s")
		}
	case TrigNetErrors:
		if c.MinErrorsPerMinute == 0 {
			c.MinErrorsPerMinute = defaultErrorsPerMin
		}
		if c.MinErrorsPerMinute < 0.01 || c.MinErrorsPerMinute > 1_000_000 {
			return errors.New("min_errors_per_minute must be between 0.01 and 1000000")
		}
	case TrigContainerMemory:
		if c.ThresholdMiB < 1 || c.ThresholdMiB > maxContainerMiB {
			return fmt.Errorf("threshold_mib is required and must be between 1 and %d MiB", maxContainerMiB)
		}
	}
	return nil
}

// checkHysteresis requires the re-arm level to stay above zero.
func (c *Conditions) checkHysteresis(t Trigger) error {
	if c.Hysteresis == 0 {
		return nil
	}
	var thr float64
	switch t {
	case TrigHostCPU, TrigHostMemory, TrigGPU, TrigSwap, TrigContainerCPU:
		thr = c.ThresholdPercent
	case TrigTemperature:
		thr = c.ThresholdCelsius
	case TrigNetThroughput:
		thr = c.MinMbps
	case TrigNetErrors:
		thr = c.MinErrorsPerMinute
	case TrigContainerMemory:
		thr = c.ThresholdMiB
	default:
		return nil // rejected later: the trigger does not take hysteresis
	}
	if c.Hysteresis >= thr {
		return errors.New("hysteresis must be smaller than the threshold")
	}
	return nil
}

// labelMatch reports whether a container id matches a filter entry: either
// may be the shorter prefix of the other (agents report 12-character ids).
func containerMatch(filter []string, id string) bool {
	if len(filter) == 0 {
		return true
	}
	id = strings.ToLower(id)
	for _, f := range filter {
		f = strings.ToLower(f)
		if strings.HasPrefix(f, id) || strings.HasPrefix(id, f) {
			return true
		}
	}
	return false
}

func wanted(filter []string, order []string) []string {
	if len(filter) == 0 {
		return order
	}
	out := []string{}
	for _, o := range order {
		if slices.Contains(filter, o) {
			out = append(out, o)
		}
	}
	return out
}

// moreReadings evaluates a sample for the triggers in this file.
func moreReadings(t Trigger, c *Conditions, v sampleValues, interval int) []reading {
	var out []reading
	switch t {
	case TrigTemperature:
		metrics := map[string]string{"sensor": agentproto.TempCelsius, "gpu": agentproto.GPUTempCelsius}
		for _, src := range wanted(c.TempSources, tempSourceOrder) {
			for _, label := range v.labels(metrics[src]) {
				if len(c.Sensors) > 0 && !containsFold(c.Sensors, label) {
					continue
				}
				x, _ := v.get(metrics[src], label)
				rd := reading{subject: "temp:" + src + ":" + label, known: true, fields: map[string]any{"Sensor": label, "Source": src,
					"SourceName": tempSourceNames[src], "Celsius": round1(x), "ThresholdCelsius": c.ThresholdCelsius}}
				rd.over, rd.held = level(x, c.ThresholdCelsius, c.Hysteresis)
				out = append(out, rd)
			}
		}
	case TrigSwap:
		pct, ok := v.get(agentproto.SwapPercent, "")
		rd := reading{subject: "swap", known: ok}
		if ok {
			used, total := "", ""
			if x, ok := v.get(agentproto.SwapUsedBytes, ""); ok {
				used = formatBytes(x)
			}
			if x, ok := v.get(agentproto.SwapTotalBytes, ""); ok {
				total = formatBytes(x)
			}
			rd.over, rd.held = level(pct, c.ThresholdPercent, c.Hysteresis)
			rd.fields = map[string]any{"Percent": round1(pct), "ThresholdPercent": c.ThresholdPercent, "Used": used, "Total": total}
		}
		out = append(out, rd)
	case TrigNetThroughput, TrigNetErrors:
		metrics := map[string]string{"rx": agentproto.NetRxBPS, "tx": agentproto.NetTxBPS}
		if t == TrigNetErrors {
			metrics = map[string]string{"rx": agentproto.NetRxErrors, "tx": agentproto.NetTxErrors}
		}
		if interval <= 0 {
			interval = agentproto.DefaultIntervalSecond
		}
		for _, dir := range wanted(c.Directions, directionOrder) {
			for _, iface := range v.labels(metrics[dir]) {
				if len(c.Interfaces) > 0 && !containsFold(c.Interfaces, iface) {
					continue
				}
				x, _ := v.get(metrics[dir], iface)
				rd := reading{subject: "net:" + dir + ":" + iface, known: finiteNonNeg(x),
					fields: map[string]any{"Interface": iface, "Direction": dir, "DirectionName": directionNames[dir]}}
				if !rd.known {
					out = append(out, rd)
					continue
				}
				if t == TrigNetThroughput {
					mbps := x * 8 / 1e6
					rd.over, rd.held = level(mbps, c.MinMbps, c.Hysteresis)
					rd.fields["Mbps"], rd.fields["ThresholdMbps"] = round1(mbps), c.MinMbps
				} else {
					perMin := x * 60 / float64(interval)
					rd.over, rd.held = level(perMin, c.MinErrorsPerMinute, c.Hysteresis)
					rd.fields["Errors"], rd.fields["ErrorsPerMinute"], rd.fields["ThresholdPerMinute"] = int64(math.Round(x)), round1(perMin), c.MinErrorsPerMinute
				}
				out = append(out, rd)
			}
		}
	case TrigContainerCPU, TrigContainerMemory:
		metric := agentproto.ContainerCPU
		if t == TrigContainerMemory {
			metric = agentproto.ContainerMem
		}
		for _, id := range v.labels(metric) {
			if !containerMatch(c.Containers, id) {
				continue
			}
			x, _ := v.get(metric, id)
			rd := reading{subject: "container:" + id, known: true, fields: map[string]any{"Container": id}}
			if t == TrigContainerCPU {
				rd.over, rd.held = level(x, c.ThresholdPercent, c.Hysteresis)
				rd.fields["Percent"], rd.fields["ThresholdPercent"] = round1(x), c.ThresholdPercent
			} else {
				m := x / mib
				rd.over, rd.held = level(m, c.ThresholdMiB, c.Hysteresis)
				rd.fields["Used"], rd.fields["UsedMiB"], rd.fields["ThresholdMiB"] = formatBytes(x), round1(m), c.ThresholdMiB
			}
			out = append(out, rd)
		}
	}
	return out
}
