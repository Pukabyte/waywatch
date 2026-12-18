package collect

// Fixtures:
//   - testdata/wsl/proc_*: captured from a real Linux 6.18 kernel (WSL2).
//   - testdata/nvidia-smi-q-x.xml: real `nvidia-smi -q -x` output (driver
//     621.01, DTD v13), trimmed to the elements the agent reads.
//   - hwmon, amdgpu sysfs, DRM fdinfo and cgroup files below are synthesized
//     from the kernel's documented formats (Documentation/hwmon/sysfs-interface,
//     Documentation/gpu/amdgpu/, Documentation/gpu/drm-usage-stats.rst,
//     Documentation/admin-guide/cgroup-v2.rst); they were not captured.

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6*math.Max(1, math.Abs(b)) }

func TestParseRealProcFiles(t *testing.T) {
	cpu, err := parseProcStat(fixture(t, "wsl/proc_stat"))
	if err != nil {
		t.Fatal(err)
	}
	// "cpu  52 0 359 37523 75 0 71 0 0 0"
	if cpu.total != 52+359+37523+75+71 || cpu.idle != 37523+75 || cpu.iowait != 75 {
		t.Fatalf("cpu = %+v", cpu)
	}
	load, err := parseLoadavg(fixture(t, "wsl/proc_loadavg"))
	if err != nil || load[0] < 0 {
		t.Fatalf("loadavg %v %v", load, err)
	}
	mem := parseMeminfo(fixture(t, "wsl/proc_meminfo"))
	if mem["MemTotal"] == 0 || mem["MemAvailable"] == 0 || mem["MemTotal"]%1024 != 0 {
		t.Fatalf("meminfo %v", mem)
	}
	if _, ok := mem["SwapTotal"]; !ok {
		t.Fatal("SwapTotal missing")
	}
	up, err := parseUptime(fixture(t, "wsl/proc_uptime"))
	if err != nil || up <= 0 {
		t.Fatalf("uptime %v %v", up, err)
	}
	disks := parseDiskstats(fixture(t, "wsl/proc_diskstats"))
	if _, ok := disks["sda"]; !ok || len(disks) < 5 {
		t.Fatalf("diskstats %v", disks)
	}
	net := parseNetDev(fixture(t, "wsl/proc_net_dev"))
	// "  eth0:     536       7    0    0    0     0          0         3     1012      14 ..."
	if net["eth0"].rxBytes != 536 || net["eth0"].txBytes != 1012 || len(net) != 2 {
		t.Fatalf("net/dev %+v", net)
	}
	mounts := parseMounts(fixture(t, "wsl/proc_1_mounts"))
	var c, root bool
	for _, m := range mounts {
		if m.point == "/mnt/host/c" {
			c = m.source == `C:\` && m.fstype == "9p"
		}
		if m.point == "/" && m.fstype == "ext4" {
			root = wantMount(m)
		}
		if m.fstype == "proc" && wantMount(m) {
			t.Fatal("proc must be skipped")
		}
	}
	if !c || !root {
		t.Fatalf("mount parsing: octal unescape %v, root %v", c, root)
	}
}

func TestNetDevNoSpaceAfterColon(t *testing.T) {
	// Large counters can touch the colon.
	in := "Inter-|   Receive |  Transmit\n face |bytes ...\n  eth0:12345678901 7 2 0 0 0 0 0 99 14 1 0 0 0 0 0\n"
	n := parseNetDev([]byte(in))
	if n["eth0"].rxBytes != 12345678901 || n["eth0"].rxErrs != 2 || n["eth0"].txBytes != 99 || n["eth0"].txErrs != 1 {
		t.Fatalf("%+v", n)
	}
}

func TestNvidiaXML(t *testing.T) {
	var v values
	n, err := parseNvidiaXML(fixture(t, "nvidia-smi-q-x.xml"), &v)
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	got := map[string]float64{}
	for _, x := range v {
		if x.Label != "0 NVIDIA GeForce RTX 2080 Ti" {
			t.Fatalf("label %q", x.Label)
		}
		got[x.Metric] = x.Value
	}
	want := map[string]float64{
		agentproto.GPUUtilPercent: 31, agentproto.GPUEncPercent: 37, agentproto.GPUDecPercent: 0,
		agentproto.GPUMemUsedBytes: 3382 << 20, agentproto.GPUMemTotalBytes: 11264 << 20, agentproto.GPUTempCelsius: 52.9,
	}
	for k, w := range want {
		if !near(got[k], w) {
			t.Errorf("%s = %v, want %v", k, got[k], w)
		}
	}
	// N/A fields are absent, not zero.
	v = nil
	_, err = parseNvidiaXML([]byte(`<nvidia_smi_log><gpu id="1"><product_name>T4</product_name><utilization><gpu_util>N/A</gpu_util><encoder_util>[N/A]</encoder_util></utilization></gpu></nvidia_smi_log>`), &v)
	if err != nil || len(v) != 0 {
		t.Fatalf("N/A produced values %v %v", v, err)
	}
}

func TestDRMFdinfo(t *testing.T) {
	i915 := "pos:\t0\nflags:\t02100002\nmnt_id:\t26\ndrm-driver:\ti915\ndrm-client-id:\t7\ndrm-pdev:\t0000:00:02.0\n" +
		"drm-engine-render:\t9288864723 ns\ndrm-engine-copy:\t2035071108 ns\ndrm-engine-video:\t1000 ns\ndrm-engine-capacity-video:\t2\ndrm-engine-video-enhance:\t0 ns\n"
	c, ok := parseDRMFdinfo([]byte(i915))
	if !ok || c.driver != "i915" || c.pdev != "0000:00:02.0" || c.engineNS["render"] != 9288864723 || c.capacity["video"] != 2 {
		t.Fatalf("%+v", c)
	}
	xe := "drm-driver:\txe\ndrm-client-id:\t3\ndrm-pdev:\t0000:03:00.0\ndrm-cycles-vcs:\t500\ndrm-total-cycles-vcs:\t1000\n"
	c, ok = parseDRMFdinfo([]byte(xe))
	if !ok || c.cycles["vcs"] != 500 || c.totalCycles["vcs"] != 1000 {
		t.Fatalf("%+v", c)
	}
	if _, ok := parseDRMFdinfo([]byte("pos:\t0\nflags:\t02\n")); ok {
		t.Fatal("non-DRM fdinfo accepted")
	}
}

// fakeTree builds a procfs/sysfs fixture tree from the WSL capture plus
// synthesized GPU, sensor, process and cgroup files.
type fakeTree struct {
	t          *testing.T
	proc, sys  string
	clock      time.Time
	collector  *procCollector
	statfsSeen []string
}

func newFakeTree(t *testing.T) *fakeTree {
	root := t.TempDir()
	f := &fakeTree{t: t, proc: filepath.Join(root, "proc"), sys: filepath.Join(root, "sys"), clock: time.Unix(1_800_000_000, 0)}
	for name, file := range map[string]string{
		"stat": "wsl/proc_stat", "loadavg": "wsl/proc_loadavg", "meminfo": "wsl/proc_meminfo", "uptime": "wsl/proc_uptime",
		"diskstats": "wsl/proc_diskstats", "net/dev": "wsl/proc_net_dev", "self/mounts": "wsl/proc_1_mounts",
	} {
		f.write(filepath.Join(f.proc, name), string(fixture(t, file)))
	}
	for _, d := range []string{"sda", "sde"} {
		f.mkdir(filepath.Join(f.sys, "block", d))
	}
	// hwmon: CPU package sensor.
	f.write(filepath.Join(f.sys, "class/hwmon/hwmon0/name"), "coretemp\n")
	f.write(filepath.Join(f.sys, "class/hwmon/hwmon0/temp1_input"), "45000\n")
	f.write(filepath.Join(f.sys, "class/hwmon/hwmon0/temp1_label"), "Package id 0\n")
	f.write(filepath.Join(f.sys, "class/thermal/thermal_zone0/temp"), "38500\n")
	f.write(filepath.Join(f.sys, "class/thermal/thermal_zone0/type"), "x86_pkg_temp\n")
	// amdgpu card and an Intel card.
	f.write(filepath.Join(f.sys, "class/drm/card0/device/uevent"), "DRIVER=amdgpu\nPCI_SLOT_NAME=0000:03:00.0\n")
	f.write(filepath.Join(f.sys, "class/drm/card0/device/gpu_busy_percent"), "17\n")
	f.write(filepath.Join(f.sys, "class/drm/card0/device/mem_info_vram_used"), "1073741824\n")
	f.write(filepath.Join(f.sys, "class/drm/card0/device/mem_info_vram_total"), "8589934592\n")
	f.write(filepath.Join(f.sys, "class/drm/card0/device/hwmon/hwmon3/temp1_input"), "61000\n")
	f.write(filepath.Join(f.sys, "class/drm/card1/device/uevent"), "DRIVER=i915\nPCI_SLOT_NAME=0000:00:02.0\n")
	f.write(filepath.Join(f.sys, "class/drm/card1-HDMI-A-1/status"), "connected\n")
	// cgroup v2 with one systemd-driver Docker container.
	f.write(filepath.Join(f.sys, "fs/cgroup/cgroup.controllers"), "cpu memory io\n")
	cg := filepath.Join(f.sys, "fs/cgroup/system.slice/docker-"+strings.Repeat("ab", 32)+".scope")
	f.write(filepath.Join(cg, "memory.current"), "268435456\n")
	f.write(filepath.Join(cg, "cpu.stat"), "usage_usec 1000000\nuser_usec 600000\nsystem_usec 400000\n")
	// Processes: an ffmpeg using an Intel GPU (fd 5) and a shell.
	f.write(filepath.Join(f.proc, "100/comm"), "ffmpeg\n")
	f.write(filepath.Join(f.proc, "100/fd/5"), "")
	f.write(filepath.Join(f.proc, "100/fd/6"), "")
	f.write(filepath.Join(f.proc, "100/fdinfo/5"), drmInfo(0, 0))
	f.write(filepath.Join(f.proc, "100/fdinfo/6"), drmInfo(0, 0)) // dup of the same client
	f.write(filepath.Join(f.proc, "200/comm"), "bash\n")

	f.collector = newProcCollector(Options{ProcPath: f.proc, SysPath: f.sys, NvidiaSMI: "off"}, func(p string) (uint64, uint64, uint64, error) {
		f.statfsSeen = append(f.statfsSeen, filepath.ToSlash(p))
		return 1000 << 20, 400 << 20, 300 << 20, nil
	})
	f.collector.now = func() time.Time { return f.clock }
	f.collector.readlink = func(p string) (string, error) {
		if strings.Contains(filepath.ToSlash(p), "/fd/") {
			return "/dev/dri/renderD128", nil
		}
		return "", os.ErrNotExist
	}
	return f
}

func drmInfo(videoNS, renderNS uint64) string {
	return "drm-driver:\ti915\ndrm-client-id:\t7\ndrm-pdev:\t0000:00:02.0\n" +
		"drm-engine-render:\t" + uintString(renderNS) + " ns\ndrm-engine-video:\t" + uintString(videoNS) + " ns\n"
}

func uintString(n uint64) string { return strconv.FormatUint(n, 10) }

func (f *fakeTree) write(path, content string) {
	f.t.Helper()
	f.mkdir(filepath.Dir(path))
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fakeTree) mkdir(path string) {
	if err := os.MkdirAll(path, 0o755); err != nil {
		f.t.Fatal(err)
	}
}

func index(vals []agentproto.Value) map[string]float64 {
	m := map[string]float64{}
	for _, v := range vals {
		m[v.Metric+"{"+v.Label+"}"] = v.Value
	}
	return m
}

func TestProcCollectorEndToEnd(t *testing.T) {
	f := newFakeTree(t)
	ctx := context.Background()
	first := index(f.collector.Collect(ctx))

	// No rates on the first reading: absent, not zero.
	for k := range first {
		for _, rate := range []string{agentproto.CPUPercent, agentproto.DiskReadBPS, agentproto.NetRxBPS, agentproto.ContainerCPU, agentproto.GPUEnginePercent} {
			if strings.HasPrefix(k, rate+"{") {
				t.Fatalf("rate %s present on the first sample", k)
			}
		}
	}
	if first[agentproto.MemTotalBytes+"{}"] == 0 || first[agentproto.Load1+"{}"] < 0 {
		t.Fatal("memory/load missing")
	}
	if first[agentproto.Transcodes+"{}"] != 1 {
		t.Fatalf("transcodes = %v", first[agentproto.Transcodes+"{}"])
	}
	if first[agentproto.TempCelsius+"{coretemp Package id 0}"] != 45 || first[agentproto.TempCelsius+"{zone thermal_zone0 x86_pkg_temp}"] != 38.5 {
		t.Fatalf("temperatures: %v", first)
	}
	amd := "{amdgpu card0 0000:03:00.0}"
	if first[agentproto.GPUUtilPercent+amd] != 17 || first[agentproto.GPUMemUsedBytes+amd] != 1<<30 || first[agentproto.GPUTempCelsius+amd] != 61 {
		t.Fatalf("amdgpu: %v", first)
	}
	if first[agentproto.ContainerMem+"{abababababab}"] != 268435456 {
		t.Fatalf("container memory: %v", first)
	}
	// Disk usage like df: used=600 MiB, avail=300 MiB -> 66.67 %.
	if !near(first[agentproto.DiskPercent+"{/}"], 600.0/900*100) {
		t.Fatalf("disk percent %v", first[agentproto.DiskPercent+"{/}"])
	}
	for _, p := range f.statfsSeen {
		if strings.Contains(p, "/proc") || strings.Contains(p, "/sys") || strings.HasPrefix(p, "/run") {
			t.Fatalf("pseudo file system measured: %s", p)
		}
	}

	// Advance 10 s with known counter deltas.
	f.clock = f.clock.Add(10 * time.Second)
	// cpu: +1000 jiffies total, of which 250 idle and 50 iowait -> 75 % busy, 5 % iowait.
	f.write(filepath.Join(f.proc, "stat"), "cpu  802 0 359 37723 125 0 71 0 0 0\n")
	// sda: +2048 sectors read (1 MiB) in 4 reads taking 20 ms; device busy 500 ms.
	ds := string(fixture(t, "wsl/proc_diskstats"))
	cur := parseDiskstats([]byte(ds))["sda"]
	f.write(filepath.Join(f.proc, "diskstats"), "   8       0 sda "+
		uintString(cur.reads+4)+" 0 "+uintString(cur.readSectors+2048)+" "+uintString(cur.readMS+20)+" "+
		uintString(cur.writes)+" 0 "+uintString(cur.writeSectors)+" "+uintString(cur.writeMS)+" 0 "+uintString(cur.ioMS+500)+" 0 0 0 0 0\n")
	// eth0: +10 000 bytes received, +3 receive errors.
	f.write(filepath.Join(f.proc, "net/dev"), "Inter-|\n face |\n  eth0: 10536 9 3 0 0 0 0 3 1012 14 0 0 0 0 0 0\n")
	// container: +2 s CPU in 10 s -> 20 % of one core.
	f.write(filepath.Join(f.sys, "fs/cgroup/system.slice/docker-"+strings.Repeat("ab", 32)+".scope/cpu.stat"), "usage_usec 3000000\n")
	// Intel video engine: +2.5 s busy of capacity 1 over 10 s -> 25 %.
	f.write(filepath.Join(f.proc, "100/fdinfo/5"), drmInfo(2_500_000_000, 1_000_000_000))
	f.write(filepath.Join(f.proc, "100/fdinfo/6"), drmInfo(2_500_000_000, 1_000_000_000))

	second := index(f.collector.Collect(ctx))
	checks := map[string]float64{
		agentproto.CPUPercent + "{}":                          75,
		agentproto.CPUIOWaitPercent + "{}":                    5,
		agentproto.DiskReadBPS + "{sda}":                      2048 * 512 / 10.0,
		agentproto.DiskReadLatMS + "{sda}":                    5,
		agentproto.DiskUtilPercent + "{sda}":                  5,
		agentproto.NetRxBPS + "{eth0}":                        1000,
		agentproto.NetRxErrors + "{eth0}":                     3,
		agentproto.ContainerCPU + "{abababababab}":            20,
		agentproto.GPUEnginePercent + "{0000:00:02.0/video}":  25,
		agentproto.GPUEnginePercent + "{0000:00:02.0/render}": 10,
	}
	for k, want := range checks {
		got, ok := second[k]
		if !ok || !near(got, want) {
			t.Errorf("%s = %v (present %v), want %v", k, got, ok, want)
		}
	}
	if _, ok := second[agentproto.DiskWriteLatMS+"{sda}"]; ok {
		t.Error("write latency must be absent when no writes completed")
	}

	caps := map[string]agentproto.Capability{}
	for _, c := range f.collector.Capabilities() {
		caps[c.ID] = c
	}
	for _, id := range []string{agentproto.CapCPU, agentproto.CapMemory, agentproto.CapDisk, agentproto.CapDiskIO, agentproto.CapNetwork,
		agentproto.CapTemp, agentproto.CapAMD, agentproto.CapDRMEngines, agentproto.CapContainers, agentproto.CapTranscodes} {
		if !caps[id].Supported {
			t.Errorf("capability %s unsupported: %s", id, caps[id].Reason)
		}
	}
	if caps[agentproto.CapIntel].Supported || !strings.Contains(caps[agentproto.CapIntel].Reason, "CAP_PERFMON") {
		t.Errorf("intel capability: %+v", caps[agentproto.CapIntel])
	}
	if caps[agentproto.CapNVIDIA].Supported {
		t.Error("nvidia disabled but reported supported")
	}
}

func TestCounterResetSkipsRate(t *testing.T) {
	f := newFakeTree(t)
	f.collector.Collect(context.Background())
	f.clock = f.clock.Add(10 * time.Second)
	f.write(filepath.Join(f.proc, "net/dev"), "  eth0: 10 1 0 0 0 0 0 0 10 1 0 0 0 0 0 0\n") // counters went backwards
	got := index(f.collector.Collect(context.Background()))
	if _, ok := got[agentproto.NetRxBPS+"{eth0}"]; ok {
		t.Fatal("rate reported across a counter reset")
	}
	if _, ok := got[agentproto.NetRxErrors+"{eth0}"]; ok {
		t.Fatal("error count reported across a counter reset")
	}
	// The next interval counts from the reset value again.
	f.clock = f.clock.Add(10 * time.Second)
	f.write(filepath.Join(f.proc, "net/dev"), "  eth0: 1010 11 3 0 0 0 0 0 10 1 0 0 0 0 0 0\n")
	got = index(f.collector.Collect(context.Background()))
	if v := got[agentproto.NetRxBPS+"{eth0}"]; v != 100 {
		t.Fatalf("rx rate after reset = %v, want 100", v)
	}
	if v := got[agentproto.NetRxErrors+"{eth0}"]; v != 3 {
		t.Fatalf("rx errors after reset = %v, want 3", v)
	}
}
