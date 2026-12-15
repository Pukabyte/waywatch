package integrations

// StatKey names one statistic an integration can report. Every key is
// exported to Prometheus as waywatch_integration_<key> (a gauge with the
// labels integration_id, integration_name and kind), so the catalogue below
// is the complete, documented list. Keys never carry per-item, per-user or
// per-path information.
type StatKey string

// Unit of a statistic, used for display.
type Unit string

// Units.
const (
	UnitCount       Unit = "count"
	UnitBytes       Unit = "bytes"
	UnitBytesPerSec Unit = "bytes_per_second"
	UnitBool        Unit = "bool"
)

// StatSpec documents a statistic.
type StatSpec struct {
	Key   StatKey `json:"key"`
	Label string  `json:"label"`
	Unit  Unit    `json:"unit"`
	Help  string  `json:"help"`
}

// Statistic keys.
const (
	StatHealthWarnings     StatKey = "health_warnings"
	StatHealthErrors       StatKey = "health_errors"
	StatQueueItems         StatKey = "queue_items"
	StatQueueErrors        StatKey = "queue_has_errors"
	StatQueueWarnings      StatKey = "queue_has_warnings"
	StatMissingItems       StatKey = "missing_items"
	StatDiskFreeMinBytes   StatKey = "disk_free_min_bytes"
	StatIndexers           StatKey = "indexers"
	StatIndexersEnabled    StatKey = "indexers_enabled"
	StatIndexersFailing    StatKey = "indexers_failing"
	StatRequestsTotal      StatKey = "requests_total"
	StatRequestsPending    StatKey = "requests_pending"
	StatRequestsApproved   StatKey = "requests_approved"
	StatRequestsProcessing StatKey = "requests_processing"
	StatRequestsAvailable  StatKey = "requests_available"
	StatRequestsDeclined   StatKey = "requests_declined"
	StatRequestsCompleted  StatKey = "requests_completed"
	StatIssuesOpen         StatKey = "issues_open"
	StatUpdateAvailable    StatKey = "update_available"
	StatDownloadRate       StatKey = "download_rate_bytes_per_second"
	StatUploadRate         StatKey = "upload_rate_bytes_per_second"
	StatDownloadsTotal     StatKey = "downloads"
	StatDownloadsActive    StatKey = "downloads_active"
	StatDownloadsPaused    StatKey = "downloads_paused"
	StatDownloadsSeeding   StatKey = "downloads_seeding"
	StatDownloadsErrored   StatKey = "downloads_errored"
	StatRemainingBytes     StatKey = "remaining_bytes"
	StatPaused             StatKey = "paused"
	StatMonitorsUp         StatKey = "monitors_up"
	StatMonitorsDown       StatKey = "monitors_down"
	StatMonitorsPending    StatKey = "monitors_pending"
	StatMonitorsMaint      StatKey = "monitors_maintenance"
	StatTunnelHealthy      StatKey = "tunnel_healthy"
	StatTunnelConnectors   StatKey = "tunnel_connectors"
	StatTunnelConnections  StatKey = "tunnel_connections"
)

var statList = []StatSpec{
	{StatHealthWarnings, "Health warnings", UnitCount, "Health checks the service reports at warning level"},
	{StatHealthErrors, "Health errors", UnitCount, "Health checks the service reports at error level"},
	{StatQueueItems, "Queue", UnitCount, "Items in the service's download queue"},
	{StatQueueErrors, "Queue errors", UnitBool, "1 when queue items have errors"},
	{StatQueueWarnings, "Queue warnings", UnitBool, "1 when queue items have warnings"},
	{StatMissingItems, "Missing", UnitCount, "Monitored items without a file (the service's Wanted > Missing list)"},
	{StatDiskFreeMinBytes, "Lowest free disk", UnitBytes, "Smallest free space among the disks the service reports"},
	{StatIndexers, "Indexers", UnitCount, "Configured indexers"},
	{StatIndexersEnabled, "Enabled indexers", UnitCount, "Enabled indexers"},
	{StatIndexersFailing, "Failing indexers", UnitCount, "Indexers the service has temporarily disabled after failures"},
	{StatRequestsTotal, "Requests", UnitCount, "Media requests of every status"},
	{StatRequestsPending, "Pending requests", UnitCount, "Requests waiting for approval"},
	{StatRequestsApproved, "Approved requests", UnitCount, "Approved requests"},
	{StatRequestsProcessing, "Processing requests", UnitCount, "Approved requests not yet available"},
	{StatRequestsAvailable, "Available requests", UnitCount, "Requests whose media is available"},
	{StatRequestsDeclined, "Declined requests", UnitCount, "Declined requests"},
	{StatRequestsCompleted, "Completed requests", UnitCount, "Completed requests (reported by Seerr only)"},
	{StatIssuesOpen, "Open issues", UnitCount, "Open issues reported by users"},
	{StatUpdateAvailable, "Update available", UnitBool, "1 when the service reports that an update is available"},
	{StatDownloadRate, "Download", UnitBytesPerSec, "Current download rate in bytes per second"},
	{StatUploadRate, "Upload", UnitBytesPerSec, "Current upload rate in bytes per second"},
	{StatDownloadsTotal, "Downloads", UnitCount, "Items in the download client (queue or torrent list)"},
	{StatDownloadsActive, "Active", UnitCount, "Items currently downloading"},
	{StatDownloadsPaused, "Paused", UnitCount, "Paused items"},
	{StatDownloadsSeeding, "Seeding", UnitCount, "Torrents currently seeding"},
	{StatDownloadsErrored, "Errored", UnitCount, "Items in an error state"},
	{StatRemainingBytes, "Remaining", UnitBytes, "Bytes left to download in the queue"},
	{StatPaused, "Paused globally", UnitBool, "1 when all downloads are paused"},
	{StatMonitorsUp, "Monitors up", UnitCount, "Monitors whose latest heartbeat is up"},
	{StatMonitorsDown, "Monitors down", UnitCount, "Monitors whose latest heartbeat is down"},
	{StatMonitorsPending, "Monitors pending", UnitCount, "Monitors whose latest heartbeat is pending"},
	{StatMonitorsMaint, "In maintenance", UnitCount, "Monitors in maintenance"},
	{StatTunnelHealthy, "Tunnel healthy", UnitBool, "1 when Cloudflare reports the tunnel as healthy"},
	{StatTunnelConnectors, "Connectors", UnitCount, "cloudflared connectors running for the tunnel"},
	{StatTunnelConnections, "Edge connections", UnitCount, "Connections between the tunnel's connectors and Cloudflare's edge"},
}

var statSpecs = func() map[StatKey]StatSpec {
	m := make(map[StatKey]StatSpec, len(statList))
	for _, s := range statList {
		m[s.Key] = s
	}
	return m
}()

// Stats returns the catalogue of statistics in display order.
func Stats() []StatSpec { return append([]StatSpec(nil), statList...) }

// StatInfo returns the specification of k.
func StatInfo(k StatKey) (StatSpec, bool) {
	s, ok := statSpecs[k]
	return s, ok
}
