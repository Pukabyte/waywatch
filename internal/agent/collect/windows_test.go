//go:build windows

package collect

import (
	"context"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
)

func TestGPUEngineInstanceNames(t *testing.T) {
	l, p, e, typ, ok := parseGPUEngineInstance("pid_1234_luid_0x00000000_0x0000D1B5_phys_0_eng_3_engtype_VideoDecode")
	if !ok || l != "0x00000000_0x0000D1B5" || p != "0" || e != "3" || typ != "VideoDecode" {
		t.Fatalf("%q %q %q %q %v", l, p, e, typ, ok)
	}
	if _, _, _, _, ok := parseGPUEngineInstance("_Total"); ok {
		t.Fatal("accepted _Total")
	}
	if l, p, ok := parseGPUAdapterInstance("luid_0x00000000_0x0000D1B5_phys_0"); !ok || l != "0x00000000_0x0000D1B5" || p != "0" {
		t.Fatal("adapter instance")
	}
}

// TestWindowsCollectorLive reads this machine's real counters.
func TestWindowsCollectorLive(t *testing.T) {
	c := New(Options{NvidiaSMI: "off"})
	c.Collect(context.Background())
	vals := c.Collect(context.Background())
	got := map[string]bool{}
	for _, v := range vals {
		got[v.Metric] = true
	}
	for _, m := range []string{agentproto.MemTotalBytes, agentproto.UptimeSeconds, agentproto.DiskTotalBytes, agentproto.Transcodes} {
		if !got[m] {
			t.Errorf("%s missing", m)
		}
	}
}
