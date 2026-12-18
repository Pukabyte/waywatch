//go:build windows

package collect

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
)

// Windows metrics come from documented Win32 APIs called without cgo:
// Performance Data Helper (pdh.dll) counters for CPU, disks, network,
// paging file, thermal zones and GPU engines; GlobalMemoryStatusEx;
// GetDiskFreeSpaceExW; GetTickCount64; and a Toolhelp process snapshot.

var (
	kernel32                  = windows.NewLazySystemDLL("kernel32.dll")
	procGlobalMemoryStatusEx  = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetTickCount64        = kernel32.NewProc("GetTickCount64")
	pdh                       = windows.NewLazySystemDLL("pdh.dll")
	procPdhOpenQueryW         = pdh.NewProc("PdhOpenQueryW")
	procPdhAddEnglishCounterW = pdh.NewProc("PdhAddEnglishCounterW")
	procPdhCollectQueryData   = pdh.NewProc("PdhCollectQueryData")
	procPdhGetFormattedArrayW = pdh.NewProc("PdhGetFormattedCounterArrayW")
)

const (
	pdhFmtDouble    = 0x00000200
	pdhFmtNoCap100  = 0x00008000
	pdhMoreData     = 0x800007D2
	pdhCStatusValid = 0x00000000
	pdhCStatusNew   = 0x00000001
	driveFixed      = 3
)

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

// pdhItem mirrors PDH_FMT_COUNTERVALUE_ITEM_W on 64-bit Windows: a name
// pointer followed by PDH_FMT_COUNTERVALUE {DWORD CStatus; double value}.
type pdhItem struct {
	Name    *uint16
	CStatus uint32
	_       uint32
	Value   float64
}

type pdhQuery struct {
	h        uintptr
	counters map[string]uintptr
}

func openPDH() (*pdhQuery, error) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return nil, errors.New("performance counters are only read on 64-bit Windows")
	}
	if err := procPdhOpenQueryW.Find(); err != nil {
		return nil, err
	}
	var h uintptr
	if r, _, _ := procPdhOpenQueryW.Call(0, 0, uintptr(unsafe.Pointer(&h))); r != 0 {
		return nil, fmt.Errorf("PdhOpenQuery failed: 0x%x", r)
	}
	return &pdhQuery{h: h, counters: map[string]uintptr{}}, nil
}

func (q *pdhQuery) add(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	var c uintptr
	if r, _, _ := procPdhAddEnglishCounterW.Call(q.h, uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&c))); r != 0 {
		return fmt.Errorf("counter %s unavailable (0x%x)", path, r)
	}
	q.counters[path] = c
	return nil
}

func (q *pdhQuery) collect() error {
	if r, _, _ := procPdhCollectQueryData.Call(q.h); r != 0 {
		return fmt.Errorf("PdhCollectQueryData failed: 0x%x", r)
	}
	return nil
}

// values returns instance -> value for a counter. Instances whose value is
// not valid yet (rate counters need two collections) are omitted.
func (q *pdhQuery) values(path string) map[string]float64 {
	c, ok := q.counters[path]
	if !ok {
		return nil
	}
	var size, count uint32
	r, _, _ := procPdhGetFormattedArrayW.Call(c, pdhFmtDouble|pdhFmtNoCap100, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), 0)
	if uint32(r) != pdhMoreData || size == 0 {
		return nil
	}
	buf := make([]byte, size)
	r, _, _ = procPdhGetFormattedArrayW.Call(c, pdhFmtDouble|pdhFmtNoCap100, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&buf[0])))
	if r != 0 {
		return nil
	}
	items := unsafe.Slice((*pdhItem)(unsafe.Pointer(&buf[0])), count)
	out := make(map[string]float64, count)
	for _, it := range items {
		if it.CStatus != pdhCStatusValid && it.CStatus != pdhCStatusNew {
			continue
		}
		out[windows.UTF16PtrToString(it.Name)] = it.Value
	}
	return out
}

const (
	cntCPU        = `\Processor(_Total)\% Processor Time`
	cntPaging     = `\Paging File(_Total)\% Usage`
	cntDiskRead   = `\PhysicalDisk(*)\Disk Read Bytes/sec`
	cntDiskWrite  = `\PhysicalDisk(*)\Disk Write Bytes/sec`
	cntDiskRLat   = `\PhysicalDisk(*)\Avg. Disk sec/Read`
	cntDiskWLat   = `\PhysicalDisk(*)\Avg. Disk sec/Write`
	cntDiskIdle   = `\PhysicalDisk(*)\% Idle Time`
	cntNetRx      = `\Network Interface(*)\Bytes Received/sec`
	cntNetTx      = `\Network Interface(*)\Bytes Sent/sec`
	cntNetRxErr   = `\Network Interface(*)\Packets Received Errors`
	cntNetTxErr   = `\Network Interface(*)\Packets Outbound Errors`
	cntThermal    = `\Thermal Zone Information(*)\Temperature`
	cntGPUEngine  = `\GPU Engine(*)\Utilization Percentage`
	cntGPUDedUsed = `\GPU Adapter Memory(*)\Dedicated Usage`
)

type winCollector struct {
	q       *pdhQuery
	pdhErr  error
	missing map[string]error
	nv      *nvidia
	caps    caps
	prevErr map[string]float64
	first   bool

	// PCI vendor per adapter LUID (DXGI), to drop the counters' duplicate
	// of GPUs nvidia-smi reports. Refreshed when an unknown LUID shows up,
	// at most every vendorRefresh.
	vendors   map[string]uint32
	vendorsAt time.Time
}

const vendorRefresh = 10 * time.Minute

// New returns the Windows collector.
func New(opt Options) Collector {
	c := &winCollector{nv: newNvidia(opt.NvidiaSMI), missing: map[string]error{}, first: true}
	c.q, c.pdhErr = openPDH()
	if c.q != nil {
		for _, p := range []string{cntCPU, cntPaging, cntDiskRead, cntDiskWrite, cntDiskRLat, cntDiskWLat, cntDiskIdle,
			cntNetRx, cntNetTx, cntNetRxErr, cntNetTxErr, cntThermal, cntGPUEngine, cntGPUDedUsed} {
			if err := c.q.add(p); err != nil {
				c.missing[p] = err
			}
		}
	}
	return c
}

func (c *winCollector) Capabilities() []agentproto.Capability { return c.caps.list() }

func (c *winCollector) pdhReason(paths ...string) string {
	if c.pdhErr != nil {
		return c.pdhErr.Error()
	}
	for _, p := range paths {
		if err := c.missing[p]; err != nil {
			return err.Error()
		}
	}
	return ""
}

func (c *winCollector) Collect(ctx context.Context) []agentproto.Value {
	var v values
	collected := false
	if c.q != nil {
		collected = c.q.collect() == nil
	}
	get := func(p string) map[string]float64 {
		if !collected {
			return nil
		}
		return c.q.values(p)
	}

	// CPU
	if r := c.pdhReason(cntCPU); r != "" {
		c.caps.set(agentproto.CapCPU, false, "PDH "+cntCPU, r)
	} else {
		if x, ok := get(cntCPU)["_Total"]; ok {
			v.add(agentproto.CPUPercent, "", min(max(x, 0), 100))
		}
		c.caps.set(agentproto.CapCPU, true, "PDH "+cntCPU, "")
	}
	c.caps.set(agentproto.CapLoad, false, "", "Windows has no load average")

	// Memory
	var ms memoryStatusEx
	ms.Length = uint32(unsafe.Sizeof(ms))
	if r, _, err := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms))); r != 0 && ms.TotalPhys > 0 {
		used := ms.TotalPhys - min(ms.AvailPhys, ms.TotalPhys)
		v.add(agentproto.MemTotalBytes, "", float64(ms.TotalPhys))
		v.add(agentproto.MemUsedBytes, "", float64(used))
		v.add(agentproto.MemPercent, "", pct(float64(used), float64(ms.TotalPhys)))
		c.caps.set(agentproto.CapMemory, true, "GlobalMemoryStatusEx", "used = total physical - available physical")
	} else {
		c.caps.set(agentproto.CapMemory, false, "GlobalMemoryStatusEx", fmt.Sprint(err))
	}

	// Paging file as swap
	if r := c.pdhReason(cntPaging); r != "" {
		c.caps.set(agentproto.CapSwap, false, "PDH "+cntPaging, r)
	} else {
		if x, ok := get(cntPaging)["_Total"]; ok {
			v.add(agentproto.SwapPercent, "", min(max(x, 0), 100))
		}
		c.caps.set(agentproto.CapSwap, true, "PDH "+cntPaging, "paging file use as a percentage; sizes in bytes are not reported")
	}

	// Uptime
	if r, _, err := procGetTickCount64.Call(); r != 0 {
		v.add(agentproto.UptimeSeconds, "", float64(r)/1000)
		c.caps.set(agentproto.CapUptime, true, "GetTickCount64", "")
	} else {
		c.caps.set(agentproto.CapUptime, false, "GetTickCount64", fmt.Sprint(err))
	}

	c.disks(&v)
	c.diskIO(&v, get)
	c.network(&v, get)
	c.thermal(&v, get)
	var engines, nv values
	c.gpuEngines(&engines, get)
	c.nv.collect(ctx, &nv, &c.caps)
	if len(nv) > 0 {
		var dropped bool
		engines, dropped = dropNvidiaAdapterTotals(engines, c.adapterVendors(engines))
		if dropped {
			c.caps.set(agentproto.CapWinGPU, true, "PDH GPU Engine, GPU Adapter Memory",
				"works for Intel, AMD and NVIDIA adapters; labels use the adapter LUID; GPU temperature is not exposed by these counters; "+
					"for NVIDIA adapters only per-engine busy time is reported here, utilization, encoder, decoder and memory come from nvidia-smi")
		}
	}
	v = append(append(v, engines...), nv...)
	c.processes(&v)
	c.caps.set(agentproto.CapContainers, false, "",
		"not supported on Windows: Docker Desktop runs containers inside a VM the agent cannot see; run the agent on the Linux host or VM instead")
	c.caps.set(agentproto.CapVAAPI, false, "", "VA-API is Linux only; GPU video engine use is reported from the GPU Engine counters")
	c.first = false
	return v
}

func (c *winCollector) disks(v *values) {
	buf := make([]uint16, 512)
	n, err := windows.GetLogicalDriveStrings(uint32(len(buf)), &buf[0])
	if err != nil || n == 0 {
		c.caps.set(agentproto.CapDisk, false, "GetLogicalDriveStrings", fmt.Sprint(err))
		return
	}
	count := 0
	// The buffer holds NUL-separated roots ("C:\", "D:\", ...).
	start := 0
	for i := 0; i < int(n); i++ {
		if buf[i] != 0 {
			continue
		}
		root := windows.UTF16ToString(buf[start:i])
		start = i + 1
		if root == "" || count >= maxMounts {
			continue
		}
		p, _ := windows.UTF16PtrFromString(root)
		if windows.GetDriveType(p) != driveFixed {
			continue
		}
		var availCaller, total, free uint64
		if err := windows.GetDiskFreeSpaceEx(p, &availCaller, &total, &free); err != nil || total == 0 {
			continue
		}
		used := total - min(free, total)
		v.add(agentproto.DiskTotalBytes, root, float64(total))
		v.add(agentproto.DiskUsedBytes, root, float64(used))
		v.add(agentproto.DiskPercent, root, pct(float64(used), float64(total)))
		count++
	}
	c.caps.set(agentproto.CapDisk, count > 0, "GetDiskFreeSpaceExW (fixed drives)", map[bool]string{true: "", false: "no fixed drives found"}[count > 0])
}

func sortedKeys(m map[string]float64) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		if k != "_Total" {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func (c *winCollector) diskIO(v *values, get func(string) map[string]float64) {
	if r := c.pdhReason(cntDiskRead, cntDiskWrite); r != "" {
		c.caps.set(agentproto.CapDiskIO, false, "PDH PhysicalDisk", r)
		return
	}
	rd, wr, rl, wl, idle := get(cntDiskRead), get(cntDiskWrite), get(cntDiskRLat), get(cntDiskWLat), get(cntDiskIdle)
	for i, name := range sortedKeys(rd) {
		if i >= maxDisks {
			break
		}
		v.add(agentproto.DiskReadBPS, name, rd[name])
		if x, ok := wr[name]; ok {
			v.add(agentproto.DiskWriteBPS, name, x)
		}
		if x, ok := rl[name]; ok {
			v.add(agentproto.DiskReadLatMS, name, x*1000)
		}
		if x, ok := wl[name]; ok {
			v.add(agentproto.DiskWriteLatMS, name, x*1000)
		}
		if x, ok := idle[name]; ok {
			v.add(agentproto.DiskUtilPercent, name, 100-min(max(x, 0), 100))
		}
	}
	c.caps.set(agentproto.CapDiskIO, true, "PDH PhysicalDisk (bytes/sec, Avg. Disk sec/Read and /Write, % Idle Time)", "")
}

func (c *winCollector) network(v *values, get func(string) map[string]float64) {
	if r := c.pdhReason(cntNetRx, cntNetTx); r != "" {
		c.caps.set(agentproto.CapNetwork, false, "PDH Network Interface", r)
		return
	}
	rx, tx, rxe, txe := get(cntNetRx), get(cntNetTx), get(cntNetRxErr), get(cntNetTxErr)
	names := map[string]float64{}
	for _, m := range []map[string]float64{rx, rxe} {
		for k := range m {
			names[k] = 0
		}
	}
	cur := map[string]float64{}
	for i, name := range sortedKeys(names) {
		if i >= maxIfaces {
			break
		}
		if x, ok := rx[name]; ok {
			v.add(agentproto.NetRxBPS, name, x)
		}
		if x, ok := tx[name]; ok {
			v.add(agentproto.NetTxBPS, name, x)
		}
		// Error counters are cumulative; report the change since the last sample.
		for _, e := range []struct {
			metric string
			m      map[string]float64
		}{{agentproto.NetRxErrors, rxe}, {agentproto.NetTxErrors, txe}} {
			x, ok := e.m[name]
			if !ok {
				continue
			}
			key := e.metric + "|" + name
			cur[key] = x
			if prev, ok := c.prevErr[key]; ok && x >= prev {
				v.add(e.metric, name, x-prev)
			}
		}
	}
	c.prevErr = cur
	c.caps.set(agentproto.CapNetwork, true, "PDH Network Interface", "")
}

func (c *winCollector) thermal(v *values, get func(string) map[string]float64) {
	if r := c.pdhReason(cntThermal); r != "" {
		c.caps.set(agentproto.CapTemp, false, "PDH Thermal Zone Information", r)
		return
	}
	n := 0
	zones := get(cntThermal)
	for _, name := range sortedKeys(zones) {
		k := zones[name]
		if k <= 0 || n >= maxSensors {
			continue
		}
		v.add(agentproto.TempCelsius, "zone "+name, k-273.15)
		n++
	}
	if n == 0 && !c.first {
		c.caps.set(agentproto.CapTemp, false, "PDH Thermal Zone Information", "the firmware exposes no ACPI thermal zone readings")
		return
	}
	c.caps.set(agentproto.CapTemp, true, "PDH Thermal Zone Information (ACPI thermal zones; often not the CPU package sensor)", "")
}

// gpuEngines aggregates "\GPU Engine(*)\Utilization Percentage". Instance
// names look like pid_1234_luid_0x00000000_0x0000D1B5_phys_0_eng_3_engtype_VideoDecode.
// Utilization is summed over processes per engine; per engine type the
// busiest engine is reported, and the adapter's overall utilization is the
// busiest engine (the same definition Task Manager uses).
func (c *winCollector) gpuEngines(v *values, get func(string) map[string]float64) {
	if r := c.pdhReason(cntGPUEngine); r != "" {
		c.caps.set(agentproto.CapWinGPU, false, "PDH GPU Engine", r+" (needs Windows 10 1709+ with a WDDM 2.x driver)")
		return
	}
	perEngine := map[string]float64{} // luid|phys|eng|type
	for inst, x := range get(cntGPUEngine) {
		luid, phys, eng, typ, ok := parseGPUEngineInstance(inst)
		if !ok {
			continue
		}
		perEngine[luid+"|"+phys+"|"+eng+"|"+typ] += x
	}
	type key struct{ adapter, typ string }
	busiest := map[key]float64{}
	overall := map[string]float64{}
	for k, x := range perEngine {
		f := strings.Split(k, "|")
		adapter := "adapter " + f[0] + " phys " + f[1]
		x = min(x, 100)
		busiest[key{adapter, f[3]}] = max(busiest[key{adapter, f[3]}], x)
		overall[adapter] = max(overall[adapter], x)
	}
	for a, x := range overall {
		v.add(agentproto.GPUUtilPercent, a, x)
	}
	for k, x := range busiest {
		switch k.typ {
		case "VideoEncode":
			v.add(agentproto.GPUEncPercent, k.adapter, x)
		case "VideoDecode":
			v.add(agentproto.GPUDecPercent, k.adapter, x)
		}
		v.add(agentproto.GPUEnginePercent, k.adapter+"/"+k.typ, x)
	}
	if c.missing[cntGPUDedUsed] == nil {
		for inst, x := range get(cntGPUDedUsed) {
			if luid, phys, ok := parseGPUAdapterInstance(inst); ok {
				v.add(agentproto.GPUMemUsedBytes, "adapter "+luid+" phys "+phys, x)
			}
		}
	}
	c.caps.set(agentproto.CapWinGPU, true, "PDH GPU Engine, GPU Adapter Memory",
		"works for Intel, AMD and NVIDIA adapters; labels use the adapter LUID; GPU temperature is not exposed by these counters")
}

// adapterVendors returns the cached LUID to PCI vendor map, refreshing it
// when the counters name an adapter it does not know (adapters can appear
// after a driver update; LUIDs change at boot).
func (c *winCollector) adapterVendors(engines values) map[string]uint32 {
	stale := c.vendors == nil
	for _, x := range engines {
		if luid, ok := adapterLabelLUID(x.Label); ok {
			if _, known := c.vendors[luid]; !known {
				stale = true
				break
			}
		}
	}
	if stale && (c.vendorsAt.IsZero() || time.Since(c.vendorsAt) >= vendorRefresh) {
		c.vendorsAt = time.Now()
		if m, err := dxgiAdapterVendors(); err == nil || len(m) > 0 {
			c.vendors = m
		}
	}
	return c.vendors
}

func parseGPUEngineInstance(s string) (luid, phys, eng, typ string, ok bool) {
	_, rest, found := strings.Cut(s, "luid_")
	if !found {
		return
	}
	l, rest, found := strings.Cut(rest, "_phys_")
	if !found {
		return
	}
	p, rest, found := strings.Cut(rest, "_eng_")
	if !found {
		return
	}
	e, t, found := strings.Cut(rest, "_engtype_")
	if !found {
		return
	}
	return l, p, e, t, true
}

func parseGPUAdapterInstance(s string) (luid, phys string, ok bool) {
	_, rest, found := strings.Cut(s, "luid_")
	if !found {
		return
	}
	l, p, found := strings.Cut(rest, "_phys_")
	if !found {
		return
	}
	return l, p, true
}

func (c *winCollector) processes(v *values) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		c.caps.set(agentproto.CapTranscodes, false, "CreateToolhelp32Snapshot", err.Error())
		return
	}
	defer windows.CloseHandle(snap)
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	n := 0
	for err = windows.Process32First(snap, &pe); err == nil; err = windows.Process32Next(snap, &pe) {
		if strings.EqualFold(windows.UTF16ToString(pe.ExeFile[:]), "ffmpeg.exe") {
			n++
		}
	}
	v.add(agentproto.Transcodes, "", float64(n))
	c.caps.set(agentproto.CapTranscodes, true, "Toolhelp process snapshot", "counts processes named ffmpeg.exe")
}
