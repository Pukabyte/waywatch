package collect

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
)

// The Linux collector reads procfs, sysfs and cgroupfs. It has no build tag
// so its logic can be tested on any platform against fixture trees; disk
// usage needs statfs, which only the Linux build provides.

// statfsFunc returns total, free-for-root and available-to-users bytes.
type statfsFunc func(path string) (total, free, avail uint64, err error)

// Limits keep reports bounded on hosts with many devices.
const (
	maxMounts     = 32
	maxDisks      = 32
	maxIfaces     = 32
	maxSensors    = 32
	maxContainers = 64
	maxDRMEngines = 32
)

type procCollector struct {
	opt    Options
	statfs statfsFunc
	// readlink resolves /proc/<pid>/fd/<n>; replaceable in tests.
	readlink func(string) (string, error)
	now      func() time.Time
	nv       *nvidia
	caps     caps

	prevAt     time.Time
	prevCPU    *cpuTimes
	prevDisk   map[string]diskCounters
	prevNet    map[string]netCounters
	prevCgroup map[string]uint64 // container id -> usage_usec
	prevDRM    map[string]drmSample
}

// drmSample is one client's cumulative counter for one engine: busy
// nanoseconds (most drivers) or busy cycles against total cycles (xe).
type drmSample struct {
	cyclesBased            bool
	ns, cycles, total, cap uint64
}

func newProcCollector(opt Options, statfs statfsFunc) *procCollector {
	opt.defaults()
	return &procCollector{opt: opt, statfs: statfs, readlink: os.Readlink, now: time.Now, nv: newNvidia(opt.NvidiaSMI)}
}

func (p *procCollector) proc(parts ...string) string {
	return filepath.Join(append([]string{p.opt.ProcPath}, parts...)...)
}

func (p *procCollector) sys(parts ...string) string {
	return filepath.Join(append([]string{p.opt.SysPath}, parts...)...)
}

// Capabilities implements Collector.
func (p *procCollector) Capabilities() []agentproto.Capability { return p.caps.list() }

// Collect implements Collector.
func (p *procCollector) Collect(ctx context.Context) []agentproto.Value {
	now := p.now()
	var elapsed float64
	if !p.prevAt.IsZero() {
		elapsed = now.Sub(p.prevAt).Seconds()
	}
	p.prevAt = now
	var v values
	p.cpu(&v)
	p.load(&v)
	p.memory(&v)
	p.uptime(&v)
	p.disks(&v)
	p.diskIO(&v, elapsed)
	p.network(&v, elapsed)
	p.temperatures(&v)
	p.nv.collect(ctx, &v, &p.caps)
	p.gpusSysfs(&v)
	p.processes(&v, elapsed)
	p.containers(&v, elapsed)
	p.caps.set(agentproto.CapVAAPI, false, "",
		"VA-API is a library interface, not a metrics source; Intel/AMD video engine use is reported through DRM fdinfo (gpu_drm_engines)")
	return v
}

func (p *procCollector) cpu(v *values) {
	b, err := os.ReadFile(p.proc("stat"))
	if err != nil {
		p.caps.set(agentproto.CapCPU, false, "/proc/stat", err.Error())
		return
	}
	t, err := parseProcStat(b)
	if err != nil {
		p.caps.set(agentproto.CapCPU, false, "/proc/stat", err.Error())
		return
	}
	p.caps.set(agentproto.CapCPU, true, "/proc/stat", "")
	if prev := p.prevCPU; prev != nil {
		dt, ok1 := delta(t.total, prev.total)
		di, ok2 := delta(t.idle, prev.idle)
		dw, ok3 := delta(t.iowait, prev.iowait)
		if ok1 && ok2 && ok3 && dt > 0 {
			v.add(agentproto.CPUPercent, "", pct(float64(dt-min(di, dt)), float64(dt)))
			v.add(agentproto.CPUIOWaitPercent, "", pct(float64(dw), float64(dt)))
		}
	}
	p.prevCPU = &t
}

func (p *procCollector) load(v *values) {
	b, err := os.ReadFile(p.proc("loadavg"))
	if err == nil {
		var l [3]float64
		if l, err = parseLoadavg(b); err == nil {
			v.add(agentproto.Load1, "", l[0])
			v.add(agentproto.Load5, "", l[1])
			v.add(agentproto.Load15, "", l[2])
			p.caps.set(agentproto.CapLoad, true, "/proc/loadavg", "")
			return
		}
	}
	p.caps.set(agentproto.CapLoad, false, "/proc/loadavg", err.Error())
}

func (p *procCollector) memory(v *values) {
	b, err := os.ReadFile(p.proc("meminfo"))
	if err != nil {
		p.caps.set(agentproto.CapMemory, false, "/proc/meminfo", err.Error())
		p.caps.set(agentproto.CapSwap, false, "/proc/meminfo", err.Error())
		return
	}
	m := parseMeminfo(b)
	total, okT := m["MemTotal"]
	avail, okA := m["MemAvailable"]
	switch {
	case okT && okA && total > 0:
		used := total - min(avail, total)
		v.add(agentproto.MemTotalBytes, "", float64(total))
		v.add(agentproto.MemUsedBytes, "", float64(used))
		v.add(agentproto.MemPercent, "", pct(float64(used), float64(total)))
		p.caps.set(agentproto.CapMemory, true, "/proc/meminfo", "used = MemTotal - MemAvailable")
	case okT:
		v.add(agentproto.MemTotalBytes, "", float64(total))
		p.caps.set(agentproto.CapMemory, false, "/proc/meminfo", "kernel does not report MemAvailable (older than 3.14); only the total is reported")
	default:
		p.caps.set(agentproto.CapMemory, false, "/proc/meminfo", "MemTotal missing")
	}
	st, okST := m["SwapTotal"]
	sf, okSF := m["SwapFree"]
	if okST && okSF {
		used := st - min(sf, st)
		v.add(agentproto.SwapTotalBytes, "", float64(st))
		v.add(agentproto.SwapUsedBytes, "", float64(used))
		if st > 0 {
			v.add(agentproto.SwapPercent, "", pct(float64(used), float64(st)))
		}
		p.caps.set(agentproto.CapSwap, true, "/proc/meminfo", "")
	} else {
		p.caps.set(agentproto.CapSwap, false, "/proc/meminfo", "SwapTotal/SwapFree missing")
	}
}

func (p *procCollector) uptime(v *values) {
	b, err := os.ReadFile(p.proc("uptime"))
	if err == nil {
		var up float64
		if up, err = parseUptime(b); err == nil {
			v.add(agentproto.UptimeSeconds, "", up)
			p.caps.set(agentproto.CapUptime, true, "/proc/uptime", "")
			return
		}
	}
	p.caps.set(agentproto.CapUptime, false, "/proc/uptime", err.Error())
}

// Real, block-backed or network file systems. Pseudo file systems (proc,
// tmpfs, overlay, cgroup, ...) are skipped.
var diskFS = map[string]bool{
	"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "zfs": true, "bcachefs": true,
	"vfat": true, "exfat": true, "ntfs": true, "ntfs3": true, "fuseblk": true, "f2fs": true, "jfs": true,
	"reiserfs": true, "nfs": true, "nfs4": true, "cifs": true, "smb3": true, "9p": true, "virtiofs": true,
}

var skipFuse = []string{"fuse.lxcfs", "fuse.portal", "fuse.gvfsd-fuse", "fuse.snapfuse", "fuse.xdg-document-portal"}

func wantMount(m mount) bool {
	if !diskFS[m.fstype] && !(strings.HasPrefix(m.fstype, "fuse.") && !slices.Contains(skipFuse, m.fstype)) {
		return false
	}
	return !hasPrefixAny(m.point, "/proc", "/sys", "/dev", "/run", "/snap", "/var/lib/docker", "/var/lib/containers", "/var/lib/kubelet")
}

func (p *procCollector) disks(v *values) {
	if p.statfs == nil {
		p.caps.set(agentproto.CapDisk, false, "", "statfs is not available in this build")
		return
	}
	src := p.proc("self", "mounts")
	if p.opt.RootFS != "" {
		src = p.proc("1", "mounts")
	}
	b, err := os.ReadFile(src)
	if err != nil {
		p.caps.set(agentproto.CapDisk, false, src, err.Error())
		return
	}
	seen := map[string]bool{}
	n := 0
	for _, m := range parseMounts(b) {
		if !wantMount(m) || seen[m.source] || n >= maxMounts {
			continue
		}
		seen[m.source] = true
		total, free, avail, err := p.statfs(filepath.Join(p.opt.RootFS, m.point))
		if err != nil || total == 0 {
			continue
		}
		used := total - min(free, total)
		n++
		v.add(agentproto.DiskTotalBytes, m.point, float64(total))
		v.add(agentproto.DiskUsedBytes, m.point, float64(used))
		// Like df: used / (used + available to unprivileged users).
		v.add(agentproto.DiskPercent, m.point, pct(float64(used), float64(used+avail)))
	}
	reason := ""
	if n == 0 {
		reason = "no block-backed or network file systems found in " + src
	}
	p.caps.set(agentproto.CapDisk, n > 0, "statfs on mounts from "+src, reason)
}

func skipBlockDevice(name string) bool {
	return hasPrefixAny(name, "loop", "ram", "zram", "sr", "fd", "nbd")
}

func (p *procCollector) diskIO(v *values, elapsed float64) {
	b, err := os.ReadFile(p.proc("diskstats"))
	if err != nil {
		p.caps.set(agentproto.CapDiskIO, false, "/proc/diskstats", err.Error())
		return
	}
	cur := parseDiskstats(b)
	p.caps.set(agentproto.CapDiskIO, true, "/proc/diskstats", "latency = time spent on completed I/Os / number of I/Os in the interval")
	names := make([]string, 0, len(cur))
	for name := range cur {
		if skipBlockDevice(name) {
			continue
		}
		// Whole disks have a directory in /sys/block; partitions do not.
		if _, err := os.Stat(p.sys("block", name)); err != nil {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) > maxDisks {
		names = names[:maxDisks]
	}
	if p.prevDisk != nil && elapsed > 0 {
		for _, name := range names {
			c, prev := cur[name], p.prevDisk[name]
			if _, ok := p.prevDisk[name]; !ok {
				continue
			}
			rs, ok1 := delta(c.readSectors, prev.readSectors)
			ws, ok2 := delta(c.writeSectors, prev.writeSectors)
			r, ok3 := delta(c.reads, prev.reads)
			w, ok4 := delta(c.writes, prev.writes)
			rms, ok5 := delta(c.readMS, prev.readMS)
			wms, ok6 := delta(c.writeMS, prev.writeMS)
			io, ok7 := delta(c.ioMS, prev.ioMS)
			if !(ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && ok7) {
				continue
			}
			v.add(agentproto.DiskReadBPS, name, float64(rs*512)/elapsed)
			v.add(agentproto.DiskWriteBPS, name, float64(ws*512)/elapsed)
			if r > 0 {
				v.add(agentproto.DiskReadLatMS, name, float64(rms)/float64(r))
			}
			if w > 0 {
				v.add(agentproto.DiskWriteLatMS, name, float64(wms)/float64(w))
			}
			v.add(agentproto.DiskUtilPercent, name, pct(float64(io), elapsed*1000))
		}
	}
	p.prevDisk = cur
}

func skipIface(name string) bool {
	return name == "lo" || hasPrefixAny(name, "veth", "docker", "br-", "cali", "flannel", "cni", "virbr")
}

func (p *procCollector) network(v *values, elapsed float64) {
	b, err := os.ReadFile(p.proc("net", "dev"))
	if err != nil {
		p.caps.set(agentproto.CapNetwork, false, "/proc/net/dev", err.Error())
		return
	}
	cur := parseNetDev(b)
	p.caps.set(agentproto.CapNetwork, true, "/proc/net/dev", "interfaces of the agent's network namespace; container bridges and veth pairs are skipped")
	names := make([]string, 0, len(cur))
	for name := range cur {
		if !skipIface(name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) > maxIfaces {
		names = names[:maxIfaces]
	}
	if p.prevNet != nil && elapsed > 0 {
		for _, name := range names {
			prev, ok := p.prevNet[name]
			if !ok {
				continue
			}
			c := cur[name]
			rx, ok1 := delta(c.rxBytes, prev.rxBytes)
			tx, ok2 := delta(c.txBytes, prev.txBytes)
			re, ok3 := delta(c.rxErrs, prev.rxErrs)
			te, ok4 := delta(c.txErrs, prev.txErrs)
			if !(ok1 && ok2 && ok3 && ok4) {
				continue
			}
			v.add(agentproto.NetRxBPS, name, float64(rx)/elapsed)
			v.add(agentproto.NetTxBPS, name, float64(tx)/elapsed)
			v.add(agentproto.NetRxErrors, name, float64(re))
			v.add(agentproto.NetTxErrors, name, float64(te))
		}
	}
	p.prevNet = cur
}

func readTrim(path string) (string, error) {
	b, err := os.ReadFile(path)
	return strings.TrimSpace(string(b)), err
}

var tempInput = regexp.MustCompile(`^temp(\d+)_input$`)

func (p *procCollector) temperatures(v *values) {
	n := 0
	hw, _ := filepath.Glob(p.sys("class", "hwmon", "hwmon*"))
	sort.Strings(hw)
	for _, dir := range hw {
		name, _ := readTrim(filepath.Join(dir, "name"))
		if name == "" {
			name = filepath.Base(dir)
		}
		// GPU sensors are reported with the GPU.
		if name == "amdgpu" || name == "nouveau" {
			continue
		}
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			m := tempInput.FindStringSubmatch(e.Name())
			if m == nil || n >= maxSensors {
				continue
			}
			s, err := readTrim(filepath.Join(dir, e.Name()))
			if err != nil {
				continue
			}
			milli, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				continue
			}
			label, _ := readTrim(filepath.Join(dir, "temp"+m[1]+"_label"))
			if label == "" {
				label = "temp" + m[1]
			}
			v.add(agentproto.TempCelsius, name+" "+label, float64(milli)/1000)
			n++
		}
	}
	zones, _ := filepath.Glob(p.sys("class", "thermal", "thermal_zone*"))
	sort.Strings(zones)
	for _, dir := range zones {
		if n >= maxSensors {
			break
		}
		s, err := readTrim(filepath.Join(dir, "temp"))
		if err != nil {
			continue
		}
		milli, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			continue
		}
		typ, _ := readTrim(filepath.Join(dir, "type"))
		v.add(agentproto.TempCelsius, "zone "+filepath.Base(dir)+" "+typ, float64(milli)/1000)
		n++
	}
	if n == 0 {
		p.caps.set(agentproto.CapTemp, false, "/sys/class/hwmon, /sys/class/thermal",
			"no readable temperature sensors (common in VMs and containers without the host's /sys)")
		return
	}
	p.caps.set(agentproto.CapTemp, true, "/sys/class/hwmon, /sys/class/thermal", "")
}

var cardDir = regexp.MustCompile(`^card\d+$`)

// gpusSysfs reads AMD GPUs from amdgpu's documented sysfs files and records
// what is (not) available for Intel.
func (p *procCollector) gpusSysfs(v *values) {
	cards, _ := filepath.Glob(p.sys("class", "drm", "card*"))
	sort.Strings(cards)
	var amd, intel int
	for _, card := range cards {
		if !cardDir.MatchString(filepath.Base(card)) {
			continue
		}
		dev := filepath.Join(card, "device")
		ue, err := os.ReadFile(filepath.Join(dev, "uevent"))
		if err != nil {
			continue
		}
		u := parseUevent(ue)
		switch u["DRIVER"] {
		case "amdgpu":
			label := "amdgpu " + filepath.Base(card)
			if slot := u["PCI_SLOT_NAME"]; slot != "" {
				label += " " + slot
			}
			got := false
			if b, err := os.ReadFile(filepath.Join(dev, "gpu_busy_percent")); err == nil {
				if n, err := parseUintFile(b); err == nil {
					v.add(agentproto.GPUUtilPercent, label, float64(n))
					got = true
				}
			}
			if b, err := os.ReadFile(filepath.Join(dev, "mem_info_vram_used")); err == nil {
				if n, err := parseUintFile(b); err == nil {
					v.add(agentproto.GPUMemUsedBytes, label, float64(n))
				}
			}
			if b, err := os.ReadFile(filepath.Join(dev, "mem_info_vram_total")); err == nil {
				if n, err := parseUintFile(b); err == nil {
					v.add(agentproto.GPUMemTotalBytes, label, float64(n))
				}
			}
			if temps, _ := filepath.Glob(filepath.Join(dev, "hwmon", "hwmon*", "temp1_input")); len(temps) > 0 {
				if b, err := os.ReadFile(temps[0]); err == nil {
					if n, err := parseIntFile(b); err == nil {
						v.add(agentproto.GPUTempCelsius, label, float64(n)/1000)
					}
				}
			}
			if got {
				amd++
			}
		case "i915", "xe":
			intel++
		}
	}
	if amd > 0 {
		p.caps.set(agentproto.CapAMD, true, "/sys/class/drm/card*/device (gpu_busy_percent, mem_info_vram_*, hwmon)",
			"amdgpu sysfs has no encoder/decoder utilization; per-engine use (enc/dec) comes from DRM fdinfo")
	} else {
		p.caps.set(agentproto.CapAMD, false, "/sys/class/drm", "no amdgpu device with gpu_busy_percent found")
	}
	if intel > 0 {
		p.caps.set(agentproto.CapIntel, false, "/sys/class/drm",
			"overall Intel GPU busy time is only available from perf events (intel_gpu_top), which need CAP_PERFMON or perf_event_paranoid <= 0; per-engine use (Quick Sync video engines) of processes readable by the agent comes from DRM fdinfo")
	} else {
		p.caps.set(agentproto.CapIntel, false, "/sys/class/drm", "no Intel GPU (i915/xe driver) found")
	}
}

var pidDir = regexp.MustCompile(`^\d+$`)

// processes counts ffmpeg processes and reads DRM fdinfo engine usage of
// every process the agent may inspect.
func (p *procCollector) processes(v *values, elapsed float64) {
	entries, err := os.ReadDir(p.opt.ProcPath)
	if err != nil {
		p.caps.set(agentproto.CapTranscodes, false, p.opt.ProcPath, err.Error())
		return
	}
	hidepid := false
	if b, err := os.ReadFile(p.proc("self", "mounts")); err == nil {
		for _, m := range parseMounts(b) {
			if m.fstype == "proc" && filepath.Clean(m.point) == "/proc" && strings.Contains(m.opts, "hidepid=") && !strings.Contains(m.opts, "hidepid=0") {
				hidepid = true
			}
		}
	}
	transcodes := 0
	drm := map[string]drmSample{}
	clientsSeen := map[string]bool{}
	drmReadable := 0
	for _, e := range entries {
		if !pidDir.MatchString(e.Name()) {
			continue
		}
		comm, err := readTrim(p.proc(e.Name(), "comm"))
		if err != nil {
			continue
		}
		if comm == "ffmpeg" {
			transcodes++
		}
		fds, err := os.ReadDir(p.proc(e.Name(), "fd"))
		if err != nil {
			continue // other users' processes are not readable
		}
		for _, fd := range fds {
			target, err := p.readlink(p.proc(e.Name(), "fd", fd.Name()))
			if err != nil || !strings.HasPrefix(target, "/dev/dri/") {
				continue
			}
			b, err := os.ReadFile(p.proc(e.Name(), "fdinfo", fd.Name()))
			if err != nil {
				continue
			}
			c, ok := parseDRMFdinfo(b)
			if !ok {
				continue
			}
			drmReadable++
			// The same client can be shared by several descriptors.
			ck := c.pdev + "|" + c.clientID
			if clientsSeen[ck] {
				continue
			}
			clientsSeen[ck] = true
			for eng, ns := range c.engineNS {
				// Capacity: several engines of one class share the counter.
				drm[ck+"|"+eng] = drmSample{ns: ns, cap: max(c.capacity[eng], 1)}
			}
			for eng, cyc := range c.cycles {
				drm[ck+"|"+eng] = drmSample{cyclesBased: true, cycles: cyc, total: c.totalCycles[eng]}
			}
		}
	}
	v.add(agentproto.Transcodes, "", float64(transcodes))
	if hidepid {
		p.caps.set(agentproto.CapTranscodes, false, "/proc/*/comm",
			"/proc is mounted with hidepid; other users' ffmpeg processes are invisible, so the count may be too low")
	} else {
		p.caps.set(agentproto.CapTranscodes, true, "/proc/*/comm", "counts processes named ffmpeg (Jellyfin and Emby both use ffmpeg)")
	}

	// Per (device, engine) utilization from the deltas.
	if p.prevDRM != nil && elapsed > 0 {
		busy := map[string]float64{}
		for key, cur := range drm {
			prev, ok := p.prevDRM[key]
			if !ok {
				continue
			}
			parts := strings.SplitN(key, "|", 3)
			dk := parts[0] + "/" + parts[2]
			if cur.cyclesBased {
				dc, ok1 := delta(cur.cycles, prev.cycles)
				dt, ok2 := delta(cur.total, prev.total)
				if ok1 && ok2 && dt > 0 {
					busy[dk] += float64(dc) / float64(dt) * 100
				}
				continue
			}
			dn, ok := delta(cur.ns, prev.ns)
			if !ok {
				continue
			}
			busy[dk] += float64(dn) / (elapsed * 1e9) * 100 / float64(max(cur.cap, 1))
		}
		keys := make([]string, 0, len(busy))
		for k := range busy {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for i, k := range keys {
			if i >= maxDRMEngines {
				break
			}
			v.add(agentproto.GPUEnginePercent, k, min(busy[k], 100))
		}
	}
	p.prevDRM = drm
	if drmReadable > 0 {
		p.caps.set(agentproto.CapDRMEngines, true, "/proc/*/fdinfo (drm-engine-*)",
			"covers only processes the agent may inspect (same user, or CAP_SYS_PTRACE); run the agent as the media server's user to see its transcodes")
	} else {
		p.caps.set(agentproto.CapDRMEngines, false, "/proc/*/fdinfo (drm-engine-*)",
			"no readable process has a GPU open, or the kernel/driver has no DRM usage stats (needs Linux 5.19+ for i915, 6.x for amdgpu/xe)")
	}
}

var containerScope = regexp.MustCompile(`^(?:docker|libpod|cri-containerd|crio)-([0-9a-f]{64})\.scope$`)
var containerID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// containers reads per-container CPU and memory from cgroup v2 files. It
// needs no Docker socket: cgroupfs is world-readable on the host, and a
// containerized agent can be given the host's /sys/fs/cgroup read-only.
func (p *procCollector) containers(v *values, elapsed float64) {
	root := p.sys("fs", "cgroup")
	if _, err := os.Stat(filepath.Join(root, "cgroup.controllers")); err != nil {
		p.caps.set(agentproto.CapContainers, false, root, "cgroup v2 not found (cgroup v1 hosts are not supported)")
		return
	}
	found := map[string]string{} // id -> dir
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > 6 || len(found) >= maxContainers {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			name := e.Name()
			sub := filepath.Join(dir, name)
			if m := containerScope.FindStringSubmatch(name); m != nil {
				found[m[1]] = sub
				continue
			}
			if containerID.MatchString(name) && filepath.Base(dir) == "docker" {
				found[name] = sub
				continue
			}
			walk(sub, depth+1)
		}
	}
	walk(root, 0)
	cur := map[string]uint64{}
	ids := make([]string, 0, len(found))
	for id := range found {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		dir := found[id]
		label := id[:12]
		if b, err := os.ReadFile(filepath.Join(dir, "memory.current")); err == nil {
			if n, err := parseUintFile(b); err == nil {
				v.add(agentproto.ContainerMem, label, float64(n))
			}
		}
		if b, err := os.ReadFile(filepath.Join(dir, "cpu.stat")); err == nil {
			if usec, ok := parseKeyValue(b)["usage_usec"]; ok {
				cur[id] = usec
				if prev, ok := p.prevCgroup[id]; ok && elapsed > 0 {
					if d, ok := delta(usec, prev); ok {
						v.add(agentproto.ContainerCPU, label, float64(d)/(elapsed*1e6)*100)
					}
				}
			}
		}
	}
	p.prevCgroup = cur
	if len(found) == 0 {
		p.caps.set(agentproto.CapContainers, false, root,
			"no Docker/Podman container cgroups visible; when the agent runs in a container, mount the host's /sys/fs/cgroup read-only")
		return
	}
	p.caps.set(agentproto.CapContainers, true, root+" (cpu.stat, memory.current)",
		fmt.Sprintf("%d containers; labelled by short container id (names need the Docker API, which the agent does not use)", len(found)))
}
