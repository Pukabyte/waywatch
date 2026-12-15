// Package collect gathers host metrics for the Waywatch agent. Each platform
// reports only what it can actually read without elevated privileges; a
// metric that cannot be read is absent (never zero) and the capability list
// says why.
package collect

import (
	"context"
	"sort"
	"strings"
	"sync"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
)

// Options configure collection.
type Options struct {
	// ProcPath and SysPath locate procfs and sysfs (Linux). Containers that
	// mount the host's /proc and /sys elsewhere set these.
	ProcPath string
	SysPath  string
	// RootFS prefixes mount points before measuring disk usage, and switches
	// the mount list to <ProcPath>/1/mounts (the host's when the container
	// shares the host PID namespace). Empty means the agent's own view.
	RootFS string
	// NvidiaSMI is the nvidia-smi executable; empty looks it up on PATH.
	// "off" disables NVIDIA collection.
	NvidiaSMI string
}

func (o *Options) defaults() {
	if o.ProcPath == "" {
		o.ProcPath = "/proc"
	}
	if o.SysPath == "" {
		o.SysPath = "/sys"
	}
}

// Collector reads one sample per call. Rates (CPU %, throughput) need two
// readings, so they appear from the second call on.
type Collector interface {
	Collect(ctx context.Context) []agentproto.Value
	Capabilities() []agentproto.Capability
}

// caps is a concurrency-safe capability list keyed by id.
type caps struct {
	mu sync.Mutex
	m  map[string]agentproto.Capability
}

func (c *caps) set(id string, supported bool, source, reason string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]agentproto.Capability{}
	}
	c.m[id] = agentproto.Capability{ID: id, Supported: supported, Source: source, Reason: reason}
}

func (c *caps) list() []agentproto.Capability {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]agentproto.Capability, 0, len(c.m))
	for _, v := range c.m {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// values accumulates measurements.
type values []agentproto.Value

func (v *values) add(metric, label string, x float64) {
	if x != x { // NaN
		return
	}
	if len(label) > agentproto.MaxLabelLen {
		label = label[:agentproto.MaxLabelLen]
	}
	*v = append(*v, agentproto.Value{Metric: metric, Label: label, Value: x})
}

func pct(part, total float64) float64 {
	if total <= 0 {
		return 0
	}
	p := part / total * 100
	if p < 0 {
		return 0
	}
	if p > 100 {
		return 100
	}
	return p
}

// delta returns cur-prev, or false when the counter went backwards (reset,
// wrap or device replaced).
func delta(cur, prev uint64) (uint64, bool) {
	if cur < prev {
		return 0, false
	}
	return cur - prev, true
}

func hasPrefixAny(s string, prefixes ...string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}
