# Prometheus metrics

Waywatch can expose its state at `/metrics` in the Prometheus text exposition
format (version 0.0.4). The endpoint is **off by default**. The exposition is
written by hand (`internal/promtext`), so it adds no dependency.

How the numbers are counted (plays, watch time, bandwidth estimates) is defined
in [metrics.md](metrics.md). Home Assistant users can skip Prometheus and read
a flat summary instead: [home-assistant.md](home-assistant.md).

## Enabling and authentication

Turn it on under **Settings > Metrics** (permission `settings.manage`), or
with the API:

```sh
curl -X PATCH https://waywatch.example/api/v1/settings/metrics \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" \
  -d '{"enabled": true, "allow_unauthenticated": false}'
```

| State | `GET /metrics` answers |
|---|---|
| Disabled (default) | `404`. No exposition is served; lightweight in-memory provider counters still accumulate. |
| Enabled, no credentials | `401` with `WWW-Authenticate: Bearer realm="waywatch"` |
| Enabled, token without `metrics.view` | `403` |
| Enabled, token with `metrics.view` | `200`, the exposition |
| Enabled with `allow_unauthenticated` | `200` for anyone who can reach Waywatch |

- Scrapers authenticate with an **API token** that has the `metrics.view`
  permission, sent as `Authorization: Bearer <token>`. **Settings > Metrics >
  Create scrape token** makes a token with only that permission, valid for a
  year. Any API token holding `metrics.view` works as well.
- `metrics.view` is granted to the built-in **admin** (all permissions) and
  **operator** roles. Viewers do not get it.
- **Unauthenticated scraping** is a separate opt-in that only applies while
  the endpoint is enabled. Use it only when the endpoint is reachable from
  your monitoring network alone. Disabling the endpoint also clears the
  opt-in.
- Accounts restricted to specific servers cannot change these settings,
  because the endpoint covers every server.
- Requests are rate-limited per client address (120 per minute). Each scrape
  is computed on demand; database-backed values are cached for 30 seconds, so
  scraping more often than that does not add database work.

## Sample scrape configuration

```yaml
scrape_configs:
  - job_name: waywatch
    scrape_interval: 30s
    scheme: https
    metrics_path: /metrics
    authorization:
      type: Bearer
      credentials_file: /etc/prometheus/waywatch.token
    static_configs:
      - targets: ['waywatch.example:443']
```

Without a token (only with `allow_unauthenticated`), drop the
`authorization` block. Settings > Metrics shows this configuration with your
address filled in.

## Example Grafana dashboard

[`grafana-dashboard.json`](grafana-dashboard.json) is an example dashboard
that uses only the metrics below: server health, streams by method, bandwidth,
plays per hour, poll failures, library items, integration health and
notification deliveries. Import it in Grafana (Dashboards > New > Import) and
pick your Prometheus data source. It is a starting point, not a maintained
product.

## Cardinality

Labels identify **media servers** and **integrations** (both configured by an
administrator, so their number is small) and a few closed sets:

| Label | Values |
|---|---|
| `server_id`, `server_name`, `provider` | One set per configured server. `provider` is `emby`, `jellyfin`, `plex` or `silo`. |
| `state` | `playing`, `paused`, `unknown` |
| `method` | `direct_play`, `direct_stream`, `transcode`, `unknown` |
| `library_kind` | `movies`, `tvshows`, `music`, `books`, `mixed`, `other` |
| `status` (notifications) | `queued`, `retrying`, `sent`, `failed`, `suppressed`, `dropped` |
| `channel_kind` | One per notification channel type in use |
| `integration_id`, `integration_name`, `kind` | One set per configured integration |
| `status` (integrations) | `ok`, `warning`, `error`, `unknown` |
| `version`, `goversion` | One value per server, integration or build |
| `collector` | `servers`, `polls`, `plays`, `libraries`, `notifications`, `integrations` |

No metric carries a user, item, title, device, client, IP address or session
label. Renaming a server or integration starts new series (the name is a
label); the id label stays the same, so join on the id where it matters.

## Metric reference

Types: **gauge** (a value that goes up and down) and **counter** (only
increases, except as noted). Server labels below means
`server_id`, `server_name`, `provider`. Integration labels means
`integration_id`, `integration_name`, `kind`.

### Build and process

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `waywatch_build_info` | gauge | `version`, `goversion` | Always 1. |
| `waywatch_metrics_collector_success` | gauge | `collector` | 1 when that part of the exposition was read successfully, 0 when it failed (its metrics are then missing from this scrape). |
| `process_start_time_seconds` | gauge | none | Process start time, Unix seconds. |
| `go_goroutines` | gauge | none | Goroutines that currently exist. |
| `go_threads` | gauge | none | OS threads created. |
| `go_memstats_alloc_bytes` | gauge | none | Bytes in allocated heap objects still in use. |
| `go_memstats_heap_inuse_bytes` | gauge | none | Bytes in in-use heap spans. |
| `go_memstats_sys_bytes` | gauge | none | Bytes obtained from the operating system. |
| `go_memstats_last_gc_time_seconds` | gauge | none | When the last garbage collection finished, Unix seconds (absent before the first). |
| `waywatch_go_gc_cycles_total` | counter | none | Completed garbage collection cycles. |
| `waywatch_database_size_bytes` | gauge | none | Size of the SQLite database file plus its write-ahead log. |

The `go_*` and `process_start_time_seconds` names and meanings match the
official Go client so existing dashboards work. They are computed from
`runtime.ReadMemStats` on each scrape.

### Media servers

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `waywatch_server_info` | gauge | server labels, `version` | Always 1, one per configured server. `version` is what the server reports. |
| `waywatch_server_enabled` | gauge | server labels | 1 when Waywatch polls the server. |
| `waywatch_server_up` | gauge | server labels | 1 when the latest poll reached the server, 0 when it is offline, degraded or not checked yet. Only for enabled servers. |
| `waywatch_server_realtime_connected` | gauge | server labels | 1 while a push event connection to the server is open. |
| `waywatch_server_last_observed_timestamp_seconds` | gauge | server labels | Time of the latest successful session poll. |
| `waywatch_server_last_poll_success` | gauge | server labels | 1 when the latest poll succeeded. |
| `waywatch_server_last_poll_timestamp_seconds` | gauge | server labels | Time of the latest poll, successful or not. |
| `waywatch_server_last_poll_duration_seconds` | gauge | server labels | Duration of the latest poll, when it succeeded. |
| `waywatch_server_polls_last_hour` | gauge | server labels | Polls in the last hour. |
| `waywatch_server_poll_failures_last_hour` | gauge | server labels | Failed polls in the last hour. |

### Live streams

From the tracker's latest session list for each server (no database query).

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `waywatch_streams` | gauge | server labels, `state`, `method` | Current streams. Every state and method combination is exported (zero when none), so `sum by (method)` never has gaps. Transcodes are `method="transcode"`. |
| `waywatch_stream_bandwidth_bits_per_second` | gauge | server labels | Sum of reported bitrates of current streams: the output bitrate when transcoding, the source bitrate otherwise. |
| `waywatch_streams_bitrate_unknown` | gauge | server labels | Current streams whose bitrate the server does not report; they add nothing to the bandwidth. When this is above zero, the bandwidth is a lower bound. |

### History

From Waywatch's database, cached for 30 seconds.

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `waywatch_plays_total` | counter | server labels, `method` | Plays recorded in history, including imported plays. It **decreases** when history is deleted; `rate()` treats that as a counter reset. |
| `waywatch_watched_seconds_total` | counter | server labels | Watched time recorded in history (see [metrics.md](metrics.md) for how watched time is measured). Same caveat on deletion. |
| `waywatch_media_users` | gauge | server labels | Media server user accounts known to Waywatch. |
| `waywatch_libraries` | gauge | server labels, `library_kind` | Libraries. |
| `waywatch_library_items` | gauge | server labels, `library_kind` | Items as reported at the last library sync. Libraries whose count the server does not report are left out of the sum. |

### Notifications

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `waywatch_notification_deliveries_last_24h` | gauge | `status`, `channel_kind` | Delivery decisions in the last 24 hours. A rolling window, not a counter: the delivery log is pruned, so a lifetime total could not be kept accurate. |

### Integrations

See [integrations.md](integrations.md).

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `waywatch_integration_info` | gauge | integration labels, `version` | Always 1, one per configured integration. |
| `waywatch_integration_enabled` | gauge | integration labels | 1 when Waywatch checks the integration periodically. |
| `waywatch_integration_up` | gauge | integration labels | 1 when the latest check reached the service and was authorised. Only for enabled integrations. |
| `waywatch_integration_status` | gauge | integration labels, `status` | One series per status (`ok`, `warning`, `error`, `unknown`); the current one is 1. Only for enabled integrations. |
| `waywatch_integration_last_check_timestamp_seconds` | gauge | integration labels | Time of the latest check. |
| `waywatch_integration_last_check_duration_seconds` | gauge | integration labels | Duration of the latest check. |
| `waywatch_integration_<statistic>` | gauge | integration labels | One family per statistic below. Exported only while the integration is enabled **and** its latest check succeeded, so a failing service never shows stale numbers. |

| Statistic metric | Unit | Reported by |
|---|---|---|
| `waywatch_integration_health_warnings` | count | Sonarr, Radarr, Lidarr, Prowlarr |
| `waywatch_integration_health_errors` | count | Sonarr, Radarr, Lidarr, Prowlarr |
| `waywatch_integration_queue_items` | count | Sonarr, Radarr, Lidarr |
| `waywatch_integration_queue_has_errors` | 0/1 | Sonarr, Radarr, Lidarr |
| `waywatch_integration_queue_has_warnings` | 0/1 | Sonarr, Radarr, Lidarr |
| `waywatch_integration_missing_items` | count | Sonarr (episodes), Radarr (movies), Lidarr (albums) |
| `waywatch_integration_disk_free_min_bytes` | bytes | Sonarr, Radarr, Lidarr |
| `waywatch_integration_indexers` | count | Prowlarr |
| `waywatch_integration_indexers_enabled` | count | Prowlarr |
| `waywatch_integration_indexers_failing` | count | Prowlarr |
| `waywatch_integration_requests_total` | count | Seerr |
| `waywatch_integration_requests_pending` | count | Seerr |
| `waywatch_integration_requests_approved` | count | Seerr |
| `waywatch_integration_requests_processing` | count | Seerr |
| `waywatch_integration_requests_available` | count | Seerr |
| `waywatch_integration_requests_declined` | count | Seerr |
| `waywatch_integration_requests_completed` | count | Seerr (not Overseerr or older Jellyseerr) |
| `waywatch_integration_issues_open` | count | Seerr |
| `waywatch_integration_update_available` | 0/1 | Seerr (when its version check is on) |
| `waywatch_integration_download_rate_bytes_per_second` | bytes/s | SABnzbd, NZBGet, qBittorrent, Transmission |
| `waywatch_integration_upload_rate_bytes_per_second` | bytes/s | qBittorrent, Transmission |
| `waywatch_integration_downloads` | count | SABnzbd, NZBGet, qBittorrent, Transmission |
| `waywatch_integration_downloads_active` | count | NZBGet, qBittorrent, Transmission |
| `waywatch_integration_downloads_paused` | count | NZBGet, qBittorrent, Transmission |
| `waywatch_integration_downloads_seeding` | count | Transmission |
| `waywatch_integration_downloads_errored` | count | qBittorrent, Transmission |
| `waywatch_integration_remaining_bytes` | bytes | SABnzbd, NZBGet |
| `waywatch_integration_paused` | 0/1 | SABnzbd, NZBGet |
| `waywatch_integration_monitors_up` | count | Uptime Kuma |
| `waywatch_integration_monitors_down` | count | Uptime Kuma |
| `waywatch_integration_monitors_pending` | count | Uptime Kuma |
| `waywatch_integration_monitors_maintenance` | count | Uptime Kuma |
| `waywatch_integration_tunnel_healthy` | 0/1 | Cloudflare Tunnel |
| `waywatch_integration_tunnel_connectors` | count | Cloudflare Tunnel |
| `waywatch_integration_tunnel_connections` | count | Cloudflare Tunnel |

The authoritative list is `statList` in `internal/integrations/stats.go`;
`GET /api/v1/integrations/kinds` returns it with each statistic's help text.

## Example queries

```promql
# Servers that are down
waywatch_server_up == 0

# Transcodes per server
sum by (server_name) (waywatch_streams{method="transcode"})

# Total bandwidth in Mbit/s
sum(waywatch_stream_bandwidth_bits_per_second) / 1e6

# Plays per hour
sum by (server_name) (increase(waywatch_plays_total[1h]))

# Integrations that are failing or unreachable
waywatch_integration_status{status="error"} == 1 or waywatch_integration_up == 0
```

## What is not exported, and why

- **Per-user, per-item, per-device, per-IP and per-session series.** They would
  grow without bound and expose personal data. Use Waywatch's own history and
  analytics for that.
- **HTTP request metrics for Waywatch's API.** Not collected today; adding them
  would mean instrumenting every handler for little monitoring value.
- **A lifetime notification delivery counter.** The delivery log is pruned
  (30 days, at most 10,000 rows), so only a 24-hour window can be reported
  exactly.

## Provider operation attribution

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `waywatch_provider_operations_total` | counter | server labels, `operation`, `source`, `outcome` | Completed observed operations since process start; source `api` or `local_db`, outcome `success` or `error`. |
| `waywatch_provider_operation_duration_seconds` | histogram | server labels, `operation`, `source`, `outcome`, bucket `le` | End-to-end duration of those operations, with cumulative `_bucket`, `_sum` and `_count` samples. |

API observations cover configured provider `httpx.Client` attempts, including
separate page requests and retries. They exclude websocket frames, discovery
before a server is configured, direct HTTP outside that helper and individual
SQL statements. HTTP redirects within one client call are not separate observed
operations. A failed local read and its API fallback count separately.

`local_db` measures adapter-level reads, including schema validation and any
nested API enrichment the local reader requires. It is not database CPU time.
API duration can therefore overlap a local operation; do not sum durations to
estimate total wall time. Counters are process-local and reset on restart;
provider replacement/deletion can also end a series.

Operations are fixed logical endpoint classes. Labels never include raw URLs,
queries, file paths, item/user/device identifiers, tokens or database connection
strings. Existing metrics authentication and endpoint settings are unchanged.

Current local coverage is Plex's instrumented libraries, inventory, recently
added, users and devices, plus Emby/Silo catalog-page attempts. Native Emby
Playback Reporting queries and Silo's other local readers are not individually
counted. Calls sharing an endpoint (for example catalog listing versus a
recently-added query) share its logical route class; query parameters do not
become labels. This is attribution for the instrumented boundaries, not a
complete count of every packet or database query.
