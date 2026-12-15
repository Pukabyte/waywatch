//go:build !linux && !windows && !darwin

package collect

import (
	"context"
	"runtime"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
)

// New returns a collector that reports host metrics as unsupported on this
// operating system. The probe role still works.
func New(opt Options) Collector { return unsupported{} }

type unsupported struct{}

func (unsupported) Collect(context.Context) []agentproto.Value { return nil }

func (unsupported) Capabilities() []agentproto.Capability {
	return []agentproto.Capability{{ID: agentproto.CapCPU, Supported: false,
		Reason: "host metrics are not implemented for " + runtime.GOOS + "; the probe role is available"}}
}
