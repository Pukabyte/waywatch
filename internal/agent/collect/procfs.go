package collect

// Parsers for Linux procfs, sysfs and cgroup file formats. They are pure
// functions over the file contents so they can be tested on any platform
// with fixtures in testdata/.

import (
	"bufio"
	"bytes"
	"errors"
	"strconv"
	"strings"
)

// cpuTimes are the aggregate jiffies from the first line of /proc/stat.
type cpuTimes struct {
	total, idle, iowait uint64
}

// parseProcStat reads the "cpu" line of /proc/stat. Fields: user nice system
// idle iowait irq softirq steal guest guest_nice. guest and guest_nice are
// already included in user and nice, so they are not added to the total.
func parseProcStat(b []byte) (cpuTimes, error) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 5 || f[0] != "cpu" {
			continue
		}
		var v [8]uint64
		for i := 0; i < 8 && i+1 < len(f); i++ {
			n, err := strconv.ParseUint(f[i+1], 10, 64)
			if err != nil {
				return cpuTimes{}, err
			}
			v[i] = n
		}
		var t cpuTimes
		for _, x := range v {
			t.total += x
		}
		t.idle = v[3] + v[4]
		t.iowait = v[4]
		return t, nil
	}
	return cpuTimes{}, errors.New("no cpu line in /proc/stat")
}

// parseLoadavg reads the three load averages from /proc/loadavg.
func parseLoadavg(b []byte) ([3]float64, error) {
	var out [3]float64
	f := strings.Fields(string(b))
	if len(f) < 3 {
		return out, errors.New("short /proc/loadavg")
	}
	for i := range 3 {
		v, err := strconv.ParseFloat(f[i], 64)
		if err != nil {
			return out, err
		}
		out[i] = v
	}
	return out, nil
}

// parseMeminfo returns /proc/meminfo values in bytes (the file uses kB).
func parseMeminfo(b []byte) map[string]uint64 {
	out := map[string]uint64{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		key, rest, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) == 0 {
			continue
		}
		n, err := strconv.ParseUint(f[0], 10, 64)
		if err != nil {
			continue
		}
		if len(f) > 1 && f[1] == "kB" {
			n *= 1024
		}
		out[key] = n
	}
	return out
}

// parseUptime returns the first field of /proc/uptime in seconds.
func parseUptime(b []byte) (float64, error) {
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0, errors.New("empty /proc/uptime")
	}
	return strconv.ParseFloat(f[0], 64)
}

// diskCounters are cumulative values from /proc/diskstats.
type diskCounters struct {
	reads, readSectors, readMS    uint64
	writes, writeSectors, writeMS uint64
	ioMS                          uint64
}

// parseDiskstats reads /proc/diskstats. Columns after major, minor and name:
// reads completed, reads merged, sectors read, ms reading, writes completed,
// writes merged, sectors written, ms writing, I/Os in progress, ms doing I/O,
// weighted ms (newer kernels append discard and flush columns). Sectors are
// always 512 bytes in this file.
func parseDiskstats(b []byte) map[string]diskCounters {
	out := map[string]diskCounters{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 14 {
			continue
		}
		var v [11]uint64
		ok := true
		for i := range 11 {
			n, err := strconv.ParseUint(f[3+i], 10, 64)
			if err != nil {
				ok = false
				break
			}
			v[i] = n
		}
		if !ok {
			continue
		}
		out[f[2]] = diskCounters{reads: v[0], readSectors: v[2], readMS: v[3], writes: v[4], writeSectors: v[6], writeMS: v[7], ioMS: v[9]}
	}
	return out
}

// netCounters are cumulative values from /proc/net/dev.
type netCounters struct {
	rxBytes, rxErrs, txBytes, txErrs uint64
}

// parseNetDev reads /proc/net/dev. After "iface:" there are 8 receive
// columns (bytes packets errs drop fifo frame compressed multicast) and 8
// transmit columns (bytes packets errs drop fifo colls carrier compressed).
func parseNetDev(b []byte) map[string]netCounters {
	out := map[string]netCounters{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		name, rest, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		f := strings.Fields(rest)
		if name == "" || len(f) < 16 {
			continue
		}
		var v [16]uint64
		good := true
		for i := range 16 {
			n, err := strconv.ParseUint(f[i], 10, 64)
			if err != nil {
				good = false
				break
			}
			v[i] = n
		}
		if good {
			out[name] = netCounters{rxBytes: v[0], rxErrs: v[2], txBytes: v[8], txErrs: v[10]}
		}
	}
	return out
}

// mount is one entry of /proc/mounts.
type mount struct {
	source, point, fstype, opts string
}

// parseMounts reads /proc/mounts (or /proc/1/mounts). Spaces and other
// special characters in paths are octal-escaped (\040).
func parseMounts(b []byte) []mount {
	var out []mount
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 4 {
			continue
		}
		out = append(out, mount{source: unescapeOctal(f[0]), point: unescapeOctal(f[1]), fstype: f[2], opts: f[3]})
	}
	return out
}

func unescapeOctal(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// parseKeyValue reads "key value" lines (cgroup cpu.stat, memory.stat).
func parseKeyValue(b []byte) map[string]uint64 {
	out := map[string]uint64{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 2 {
			continue
		}
		if n, err := strconv.ParseUint(f[1], 10, 64); err == nil {
			out[f[0]] = n
		}
	}
	return out
}

// drmClient is one DRM file descriptor's usage from /proc/<pid>/fdinfo/<fd>
// (kernel Documentation/gpu/drm-usage-stats.rst).
type drmClient struct {
	driver, pdev, clientID string
	// engineNS: cumulative busy time per engine (i915, amdgpu, ...).
	engineNS map[string]uint64
	// capacity: number of engines of that class (drm-engine-capacity-<name>).
	capacity map[string]uint64
	// cycles and totalCycles: xe reports busy GPU cycles against a total.
	cycles, totalCycles map[string]uint64
}

// parseDRMFdinfo parses one fdinfo file; ok is false when it is not a DRM
// client with usage statistics.
func parseDRMFdinfo(b []byte) (drmClient, bool) {
	c := drmClient{engineNS: map[string]uint64{}, capacity: map[string]uint64{}, cycles: map[string]uint64{}, totalCycles: map[string]uint64{}}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		key, val, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		switch {
		case key == "drm-driver":
			c.driver = val
		case key == "drm-pdev":
			c.pdev = val
		case key == "drm-client-id":
			c.clientID = val
		case strings.HasPrefix(key, "drm-engine-capacity-"):
			if n, err := strconv.ParseUint(val, 10, 64); err == nil {
				c.capacity[strings.TrimPrefix(key, "drm-engine-capacity-")] = n
			}
		case strings.HasPrefix(key, "drm-engine-"):
			num, unit, _ := strings.Cut(val, " ")
			if unit != "ns" {
				continue
			}
			if n, err := strconv.ParseUint(num, 10, 64); err == nil {
				c.engineNS[strings.TrimPrefix(key, "drm-engine-")] = n
			}
		case strings.HasPrefix(key, "drm-total-cycles-"):
			if n, err := strconv.ParseUint(val, 10, 64); err == nil {
				c.totalCycles[strings.TrimPrefix(key, "drm-total-cycles-")] = n
			}
		case strings.HasPrefix(key, "drm-cycles-"):
			if n, err := strconv.ParseUint(val, 10, 64); err == nil {
				c.cycles[strings.TrimPrefix(key, "drm-cycles-")] = n
			}
		}
	}
	if c.driver == "" || c.clientID == "" || (len(c.engineNS) == 0 && len(c.cycles) == 0) {
		return c, false
	}
	if c.pdev == "" {
		c.pdev = c.driver
	}
	return c, true
}

// parseUevent reads KEY=VALUE lines (sysfs uevent files).
func parseUevent(b []byte) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			out[k] = v
		}
	}
	return out
}

func parseUintFile(b []byte) (uint64, error) {
	return strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
}

func parseIntFile(b []byte) (int64, error) {
	return strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
}
