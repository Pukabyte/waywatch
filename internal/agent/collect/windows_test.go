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

// TestDXGIAdapterVendorsLive enumerates this machine's display adapters and
// checks that their LUIDs are spelled like the GPU Engine counter instances.
func TestDXGIAdapterVendorsLive(t *testing.T) {
	m, err := dxgiAdapterVendors()
	if err != nil {
		t.Skipf("DXGI not usable here: %v", err)
	}
	t.Logf("adapters: %v", m)
	for luid, vendor := range m {
		if _, _, _, _, ok := parseGPUEngineInstance("pid_1_luid_" + luid + "_phys_0_eng_0_engtype_3D"); !ok || len(luid) != 21 {
			t.Errorf("LUID %q (vendor 0x%04X) not in counter form", luid, vendor)
		}
	}
	// Every adapter the GPU Engine counters name should be known to DXGI.
	c := New(Options{NvidiaSMI: "off"}).(*winCollector)
	c.Collect(context.Background())
	for _, x := range c.Collect(context.Background()) {
		if luid, ok := adapterLabelLUID(x.Label); ok && x.Metric == agentproto.GPUUtilPercent {
			if _, known := m[luid]; !known {
				t.Errorf("counter adapter %s not found by DXGI (%v)", luid, m)
			}
		}
	}
}

func TestLUIDKey(t *testing.T) {
	if got := luidKey(0, 0x13B2C); got != "0x00000000_0x00013B2C" {
		t.Fatal(got)
	}
	if got := luidKey(-1, 1); got != "0xFFFFFFFF_0x00000001" {
		t.Fatal(got)
	}
}
