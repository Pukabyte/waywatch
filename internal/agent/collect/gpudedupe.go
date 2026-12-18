package collect

import (
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
)

// pciVendorNVIDIA is NVIDIA's PCI vendor id, as DXGI reports it in
// DXGI_ADAPTER_DESC.VendorId.
const pciVendorNVIDIA = 0x10DE

// dropNvidiaAdapterTotals removes the adapter-wide GPU values the Windows GPU
// Engine counters produced for NVIDIA adapters, when nvidia-smi reported the
// same GPUs in this sample. Without this, one NVIDIA GPU is reported twice
// (as "0 <product name>" from nvidia-smi and as "adapter <LUID> phys 0" from
// the counters), so a GPU alert fires twice for one card. Per-engine busy
// time (gpu.engine_percent) has no nvidia-smi equivalent and is kept.
//
// vendors maps an adapter LUID as the counters spell it
// ("0x00000000_0x00013B2C") to its PCI vendor id. Adapters missing from the
// map are kept, so a failed adapter lookup never hides a GPU.
func dropNvidiaAdapterTotals(in values, vendors map[string]uint32) (out values, dropped bool) {
	out = in[:0:0]
	for _, x := range in {
		switch x.Metric {
		case agentproto.GPUUtilPercent, agentproto.GPUEncPercent, agentproto.GPUDecPercent, agentproto.GPUMemUsedBytes:
			if luid, ok := adapterLabelLUID(x.Label); ok && vendors[luid] == pciVendorNVIDIA {
				dropped = true
				continue
			}
		}
		out = append(out, x)
	}
	return out, dropped
}

// adapterLabelLUID returns the LUID of an "adapter <LUID> phys <n>" label.
func adapterLabelLUID(label string) (string, bool) {
	rest, ok := strings.CutPrefix(label, "adapter ")
	if !ok {
		return "", false
	}
	luid, _, ok := strings.Cut(rest, " phys ")
	if !ok || luid == "" {
		return "", false
	}
	return luid, true
}
