package collect

import (
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
)

// The labels and adapters below are those of a Windows 11 PC with a GeForce
// RTX 2080 Ti (nvidia-smi present) and a second, idle display adapter.
func TestDropNvidiaAdapterTotals(t *testing.T) {
	const nv, other = "0x00000000_0x00013B2C", "0x00000000_0x00017D45"
	in := values{
		{Metric: agentproto.GPUUtilPercent, Label: "adapter " + nv + " phys 0", Value: 36.8},
		{Metric: agentproto.GPUEncPercent, Label: "adapter " + nv + " phys 0", Value: 36.8},
		{Metric: agentproto.GPUDecPercent, Label: "adapter " + nv + " phys 0", Value: 0},
		{Metric: agentproto.GPUMemUsedBytes, Label: "adapter " + nv + " phys 0", Value: 3.1e9},
		{Metric: agentproto.GPUEnginePercent, Label: "adapter " + nv + " phys 0/VideoEncode", Value: 36.8},
		{Metric: agentproto.GPUUtilPercent, Label: "adapter " + other + " phys 0", Value: 0},
		{Metric: agentproto.GPUMemUsedBytes, Label: "adapter " + other + " phys 0", Value: 0},
		{Metric: agentproto.CPUPercent, Label: "", Value: 20},
	}
	vendors := map[string]uint32{nv: pciVendorNVIDIA, other: 0x1414}

	out, dropped := dropNvidiaAdapterTotals(in, vendors)
	if !dropped {
		t.Fatal("nothing dropped")
	}
	want := map[string]bool{
		agentproto.GPUEnginePercent + "|adapter " + nv + " phys 0/VideoEncode": true,
		agentproto.GPUUtilPercent + "|adapter " + other + " phys 0":            true,
		agentproto.GPUMemUsedBytes + "|adapter " + other + " phys 0":           true,
		agentproto.CPUPercent + "|":                                            true,
	}
	if len(out) != len(want) {
		t.Fatalf("got %d values, want %d: %v", len(out), len(want), out)
	}
	for _, x := range out {
		if !want[x.Metric+"|"+x.Label] {
			t.Errorf("unexpected %s{%s}", x.Metric, x.Label)
		}
	}
	if len(in) != 8 || in[0].Metric != agentproto.GPUUtilPercent {
		t.Fatal("input modified")
	}

	// Unknown adapters (the lookup failed) are kept.
	out, dropped = dropNvidiaAdapterTotals(in, nil)
	if dropped || len(out) != len(in) {
		t.Fatalf("dropped without vendor information: %v", out)
	}
}

func TestAdapterLabelLUID(t *testing.T) {
	for label, want := range map[string]string{
		"adapter 0x00000000_0x00013B2C phys 0":             "0x00000000_0x00013B2C",
		"adapter 0x00000000_0x00013B2C phys 0/VideoEncode": "0x00000000_0x00013B2C",
		"0 NVIDIA GeForce RTX 2080 Ti":                     "",
		"adapter  phys 0":                                  "",
		"adapter 0x1":                                      "",
	} {
		got, ok := adapterLabelLUID(label)
		if got != want || ok != (want != "") {
			t.Errorf("%q: got %q %v, want %q", label, got, ok, want)
		}
	}
}
