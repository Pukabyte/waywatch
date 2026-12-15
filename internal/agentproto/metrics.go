package agentproto

// Metric names. Rates are computed by the agent from two consecutive
// readings, so the first sample after start has no rate values (absent, not
// zero).
const (
	CPUPercent       = "cpu.percent"        // busy share of all CPUs, 0-100
	CPUIOWaitPercent = "cpu.iowait_percent" // Linux only
	Load1            = "load.1"
	Load5            = "load.5"
	Load15           = "load.15"
	MemUsedBytes     = "mem.used_bytes" // total minus available
	MemTotalBytes    = "mem.total_bytes"
	MemPercent       = "mem.percent"
	SwapUsedBytes    = "swap.used_bytes"
	SwapTotalBytes   = "swap.total_bytes"
	SwapPercent      = "swap.percent"
	DiskUsedBytes    = "disk.used_bytes" // label: mount point / drive
	DiskTotalBytes   = "disk.total_bytes"
	DiskPercent      = "disk.percent"
	DiskReadBPS      = "diskio.read_bytes_per_sec" // label: block device
	DiskWriteBPS     = "diskio.write_bytes_per_sec"
	DiskReadLatMS    = "diskio.read_latency_ms" // mean time per completed read
	DiskWriteLatMS   = "diskio.write_latency_ms"
	DiskUtilPercent  = "diskio.util_percent"  // time the device was busy
	NetRxBPS         = "net.rx_bytes_per_sec" // label: interface
	NetTxBPS         = "net.tx_bytes_per_sec"
	NetRxErrors      = "net.rx_errors" // errors since the previous sample
	NetTxErrors      = "net.tx_errors"
	UptimeSeconds    = "host.uptime_seconds"
	TempCelsius      = "temp.celsius"          // label: sensor
	GPUUtilPercent   = "gpu.util_percent"      // label: GPU
	GPUMemUsedBytes  = "gpu.mem_used_bytes"    // label: GPU
	GPUMemTotalBytes = "gpu.mem_total_bytes"   // label: GPU
	GPUTempCelsius   = "gpu.temp_celsius"      // label: GPU
	GPUEncPercent    = "gpu.encoder_percent"   // label: GPU
	GPUDecPercent    = "gpu.decoder_percent"   // label: GPU
	GPUEnginePercent = "gpu.engine_percent"    // label: device/engine (DRM fdinfo, Windows GPU Engine counters)
	Transcodes       = "proc.transcodes"       // running ffmpeg processes
	ContainerCPU     = "container.cpu_percent" // label: container id; 100 = one full core
	ContainerMem     = "container.mem_bytes"   // label: container id
)

// MetricInfo documents a metric for the API and UI.
type MetricInfo struct {
	Name        string `json:"name"`
	Unit        string `json:"unit"` // percent, bytes, bytes_per_second, ms, celsius, seconds, count, load
	Description string `json:"description"`
	Group       string `json:"group"`
}

// Catalog lists every metric the server accepts. Reports with other names
// are dropped.
var Catalog = []MetricInfo{
	{CPUPercent, "percent", "CPU busy time across all cores", "cpu"},
	{CPUIOWaitPercent, "percent", "CPU time waiting for I/O", "cpu"},
	{Load1, "load", "Load average, 1 minute", "load"},
	{Load5, "load", "Load average, 5 minutes", "load"},
	{Load15, "load", "Load average, 15 minutes", "load"},
	{MemUsedBytes, "bytes", "Memory in use (total minus available)", "memory"},
	{MemTotalBytes, "bytes", "Installed memory visible to the OS", "memory"},
	{MemPercent, "percent", "Memory in use", "memory"},
	{SwapUsedBytes, "bytes", "Swap in use", "swap"},
	{SwapTotalBytes, "bytes", "Swap size", "swap"},
	{SwapPercent, "percent", "Swap (Windows: paging file) in use", "swap"},
	{DiskUsedBytes, "bytes", "Used space per file system", "disk"},
	{DiskTotalBytes, "bytes", "Size per file system", "disk"},
	{DiskPercent, "percent", "Used space per file system", "disk"},
	{DiskReadBPS, "bytes_per_second", "Bytes read per second per disk", "diskio"},
	{DiskWriteBPS, "bytes_per_second", "Bytes written per second per disk", "diskio"},
	{DiskReadLatMS, "ms", "Average time per read", "diskio"},
	{DiskWriteLatMS, "ms", "Average time per write", "diskio"},
	{DiskUtilPercent, "percent", "Time the disk was busy", "diskio"},
	{NetRxBPS, "bytes_per_second", "Bytes received per second per interface", "network"},
	{NetTxBPS, "bytes_per_second", "Bytes sent per second per interface", "network"},
	{NetRxErrors, "count", "Receive errors since the previous sample", "network"},
	{NetTxErrors, "count", "Transmit errors since the previous sample", "network"},
	{UptimeSeconds, "seconds", "Time since the host booted", "host"},
	{TempCelsius, "celsius", "Temperature sensors (hwmon, thermal zones)", "temperature"},
	{GPUUtilPercent, "percent", "GPU utilization", "gpu"},
	{GPUMemUsedBytes, "bytes", "GPU memory in use", "gpu"},
	{GPUMemTotalBytes, "bytes", "GPU memory size", "gpu"},
	{GPUTempCelsius, "celsius", "GPU temperature", "gpu"},
	{GPUEncPercent, "percent", "Hardware video encoder utilization", "gpu"},
	{GPUDecPercent, "percent", "Hardware video decoder utilization", "gpu"},
	{GPUEnginePercent, "percent", "Per-engine GPU busy time (render, video, enhance)", "gpu"},
	{Transcodes, "count", "Running ffmpeg processes", "transcoding"},
	{ContainerCPU, "percent", "Container CPU (100 = one core)", "containers"},
	{ContainerMem, "bytes", "Container memory in use", "containers"},
}

var known = func() map[string]bool {
	m := make(map[string]bool, len(Catalog))
	for _, c := range Catalog {
		m[c.Name] = true
	}
	return m
}()

// KnownMetric reports whether name is in the catalog.
func KnownMetric(name string) bool { return known[name] }

// Capability ids reported by agents.
const (
	CapCPU        = "cpu"
	CapLoad       = "load"
	CapMemory     = "memory"
	CapSwap       = "swap"
	CapDisk       = "disk_usage"
	CapDiskIO     = "disk_io"
	CapNetwork    = "network"
	CapUptime     = "uptime"
	CapTemp       = "temperature"
	CapNVIDIA     = "gpu_nvidia"
	CapAMD        = "gpu_amd"
	CapIntel      = "gpu_intel"
	CapDRMEngines = "gpu_drm_engines"
	CapWinGPU     = "gpu_windows_engines"
	CapVAAPI      = "vaapi"
	CapTranscodes = "transcodes"
	CapContainers = "containers"
	CapProbe      = "probe"
)
