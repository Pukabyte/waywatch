//go:build darwin

package collect

import (
	"context"
	"encoding/binary"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
)

// macOS: only what sysctl and getfsstat expose without cgo. CPU busy time
// and memory in use need Mach host statistics (cgo), so they are reported as
// unsupported.

type darwinCollector struct {
	nv   *nvidia
	caps caps
}

// New returns the macOS collector.
func New(opt Options) Collector {
	return &darwinCollector{nv: &nvidia{missing: "NVIDIA GPUs are not supported on macOS"}}
}

func (c *darwinCollector) Capabilities() []agentproto.Capability { return c.caps.list() }

func cstr(b []byte) string {
	if i := strings.IndexByte(string(b), 0); i >= 0 {
		return string(b[:i])
	}
	return string(b)
}

func (c *darwinCollector) Collect(ctx context.Context) []agentproto.Value {
	var v values
	c.caps.set(agentproto.CapCPU, false, "", "CPU busy time on macOS needs Mach host statistics, which require cgo; not available in this build")
	if raw, err := unix.SysctlRaw("vm.loadavg"); err == nil && len(raw) >= 24 {
		// struct loadavg { fixpt_t ldavg[3]; long fscale; }
		scale := float64(binary.LittleEndian.Uint64(raw[16:24]))
		if scale > 0 {
			for i, m := range []string{agentproto.Load1, agentproto.Load5, agentproto.Load15} {
				v.add(m, "", float64(binary.LittleEndian.Uint32(raw[i*4:]))/scale)
			}
			c.caps.set(agentproto.CapLoad, true, "sysctl vm.loadavg", "")
		}
	} else {
		c.caps.set(agentproto.CapLoad, false, "sysctl vm.loadavg", "unreadable")
	}
	if total, err := unix.SysctlUint64("hw.memsize"); err == nil {
		v.add(agentproto.MemTotalBytes, "", float64(total))
	}
	c.caps.set(agentproto.CapMemory, false, "sysctl hw.memsize", "only the total is reported; memory in use needs Mach VM statistics (cgo)")
	c.caps.set(agentproto.CapSwap, false, "", "not implemented on macOS")
	if tv, err := unix.SysctlTimeval("kern.boottime"); err == nil {
		boot := time.Unix(tv.Unix())
		v.add(agentproto.UptimeSeconds, "", time.Since(boot).Seconds())
		c.caps.set(agentproto.CapUptime, true, "sysctl kern.boottime", "")
	}
	c.disks(&v)
	c.processes(&v)
	for _, id := range []string{agentproto.CapDiskIO, agentproto.CapTemp} {
		c.caps.set(id, false, "", "not implemented on macOS: needs IOKit, which requires cgo")
	}
	c.caps.set(agentproto.CapNetwork, false, "", "not implemented on macOS in this version")
	c.caps.set(agentproto.CapContainers, false, "", "not supported on macOS: Docker Desktop runs containers inside a VM the agent cannot see")
	c.caps.set(agentproto.CapNVIDIA, false, "", c.nv.missing)
	return v
}

func (c *darwinCollector) disks(v *values) {
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil || n == 0 {
		c.caps.set(agentproto.CapDisk, false, "getfsstat", "unreadable")
		return
	}
	buf := make([]unix.Statfs_t, n)
	n, err = unix.Getfsstat(buf, unix.MNT_NOWAIT)
	if err != nil {
		c.caps.set(agentproto.CapDisk, false, "getfsstat", err.Error())
		return
	}
	count := 0
	for _, st := range buf[:n] {
		fs, point := cstr(st.Fstypename[:]), cstr(st.Mntonname[:])
		switch fs {
		case "apfs", "hfs", "exfat", "msdos", "ntfs", "smbfs", "nfs", "afpfs":
		default:
			continue
		}
		if strings.HasPrefix(point, "/System/Volumes/") && point != "/System/Volumes/Data" || count >= maxMounts {
			continue
		}
		bs := uint64(st.Bsize)
		total, free, avail := st.Blocks*bs, st.Bfree*bs, st.Bavail*bs
		if total == 0 {
			continue
		}
		used := total - min(free, total)
		v.add(agentproto.DiskTotalBytes, point, float64(total))
		v.add(agentproto.DiskUsedBytes, point, float64(used))
		v.add(agentproto.DiskPercent, point, pct(float64(used), float64(used+avail)))
		count++
	}
	c.caps.set(agentproto.CapDisk, count > 0, "getfsstat", "")
}

func (c *darwinCollector) processes(v *values) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		c.caps.set(agentproto.CapTranscodes, false, "sysctl kern.proc.all", err.Error())
		return
	}
	n := 0
	for _, p := range procs {
		if cstr(p.Proc.P_comm[:]) == "ffmpeg" {
			n++
		}
	}
	v.add(agentproto.Transcodes, "", float64(n))
	c.caps.set(agentproto.CapTranscodes, true, "sysctl kern.proc.all", "counts processes named ffmpeg")
}
