# Notifications

Waywatch turns what it observes on your media servers into notifications.
**Rules** decide which events notify whom. **Channels** are the destinations,
such as Discord or email. Everything is configured through the API under
`/api/v1/notifications` (see the OpenAPI document at `/api/v1/openapi.json`).

Waywatch only offers notifications for events it can actually observe. Spec
items that need subsystems Waywatch does not have yet are listed as
unavailable, with the reason, in
[What is not implemented](#what-is-not-implemented-and-why).

## Concepts

| Term | Meaning |
|---|---|
| Trigger | The kind of event, for example `play_started`. One per rule. |
| Rule | Trigger + server routing + conditions + channels + templates + cooldown + quiet-hours bypass + escalation. |
| Channel | A configured destination. Secret settings are stored encrypted. |
| Delivery | One attempt to notify one channel. Every decision is written to the delivery log: `queued`, `retrying`, `sent`, `failed`, `suppressed` or `dropped`. |

### Flow

1. The in-process event hub publishes what the trackers observe. The
   notification engine subscribes without blocking the hub.
2. Each event is matched against the enabled rules of its trigger:
   - **Per-server routing:** `server_ids` lists servers, or is `null` for every
     server. Infrastructure alerts are routed by the server their agent or
     probe check is linked to; see
     [Routing infrastructure alerts](#routing-infrastructure-alerts).
   - **Conditions** are filters and thresholds.
3. **Deduplication:** the same rule never handles the same occurrence twice
   within 24 hours. Examples of one occurrence: one play's start, or one
   certificate on one day.
4. **Cooldown:** after a rule notifies for a *dedup key*, further events of
   that rule with the same key are suppressed for `cooldown_seconds`. The
   cooldown starts only when at least one delivery was queued.
5. **Quiet hours** are evaluated per channel. Rules with `bypass_quiet_hours`
   are delivered anyway. Suppressed deliveries are logged with reason
   `quiet_hours`.
   **Maintenance windows** (see [incidents.md](incidents.md)) suppress
   `server.offline` and `server.restored` for the servers they cover, including
   escalations, the infrastructure triggers of agents and probe checks
   linked to those servers, and the CDN triggers of their endpoint groups.
   These are logged as `suppressed` with reason
   `maintenance`.
6. Deliveries go into a bounded queue. A pool of workers sends them.

Cooldown, deduplication, hold timers, pending escalations and the state of
each alert episode are stored in the database and survive a restart (see
[Alert state across restarts](#alert-state-across-restarts)). Deliveries still queued or waiting for a retry at shutdown are
logged as `dropped` with reason `shutdown`, or `restart` if the process was
killed.

### Dedup keys

| Trigger | Dedup key (cooldown scope) |
|---|---|
| `play_started`, `play_stopped`, `play_completed` | server + user name (case-insensitive) |
| `server_offline`, `server_restored` | server |
| `excessive_transcoding`, `bandwidth_exceeded` | server |
| `new_user` | server + user id |
| `new_device` | server + device id |
| `new_media` | server (each library sync pass notifies at most once) |
| `tls_certificate_expiring` | server |
| `rule_matched` | automated rule + subject |
| `high_cpu`, `high_memory` | agent |
| `high_gpu` | agent + GPU + measurement |
| `low_disk` | agent + mount point |
| `high_temperature` | agent + source (`sensor` or `gpu`) + label |
| `high_swap` | agent |
| `network_throughput`, `network_errors` | agent + interface + direction |
| `container_cpu`, `container_memory` | agent + container |
| `agent_offline`, `agent_online` | agent |
| `probe_failure` | probe check + status (`partial` and `down` cool down separately) |
| `probe_recovered` | probe check |
| `cdn_degraded`, `cdn_recovered` | endpoint group + CDN endpoint |

### Delivery guarantees and limits

| Limit | Value |
|---|---|
| Queue (queued + waiting for retry) | 256 deliveries. When full, new deliveries are logged as `dropped` / `queue_full`. |
| Workers | 4 concurrent sends |
| Timeout | 20 s per attempt (SMTP 30 s at most) |
| Attempts | 5 including the first |
| Backoff | Exponential from 10 s, capped at 10 min, with jitter (random between half and the full delay) |
| `Retry-After` | Honoured when longer than the backoff. Discord's JSON `retry_after`, Telegram's `parameters.retry_after` and the HTTP `Retry-After` header (Slack, ntfy, Teams, others) are all read. A wait above 15 min fails the delivery with reason `rate_limited`. |
| Retried | Network errors, timeouts, HTTP 408, 429 and 5xx, SMTP 4xx |
| Not retried | Other 4xx (including Discord 404 for a deleted webhook) and SMTP 5xx |
| Delivery log | Pruned hourly to the last 30 days and at most 10 000 rows |
| In-app notifications | Kept 90 days, at most 2 000 |

### Alert state across restarts

The notification engine stores its alert state in the `alert_state` table
(migration 0018). It writes only when the state changes: a delivery, a hold
that starts or ends, an episode that fires or re-arms, an agent or check that
changes status. The last reading of a long episode is saved at most every 10
minutes, and everything is saved when Waywatch stops cleanly.

| State | After a restart |
|---|---|
| Cooldowns, deduplication, transcoding and bandwidth threshold crossings | Continue where they were. A rule does not notify again for something it already notified about. |
| Resource episodes that already notified (`high_cpu`, `low_disk`, …) | Stay notified until a report re-arms them, so a host that is still hot does not notify again. |
| Resource holds that had not notified yet | Continue only when the first report after the restart is still over the threshold and arrives within the report gap (three report intervals plus 15 s) of the last stored reading. Otherwise the hold starts again: Waywatch cannot know what happened while it was stopped. After a crash the stored reading can be up to 10 minutes old, so holds usually start again. |
| `agent_offline` and `probe_failure` holds | Keep their due time, but fire only after the agent's or check's current state has been read again and it is still failing. |
| Pending `server_offline` escalations | Kept; sent after the server's first poll if it is still offline, dropped if it came back. |
| Agents and probe checks | Compared with their current state at start and about once a minute. An agent that stopped reporting while Waywatch was down notifies `agent_offline` once Waywatch has itself been running for that agent's stale limit (agents cannot report while Waywatch is down). An agent or check that was failing before the stop and is fine now notifies the recovery with an empty `.DownFor`, because the end of the outage is unknown; `hold_minutes` is compared with the part of the outage Waywatch saw. |

A server that was offline before the restart is still offline afterwards: its
first failed poll (which reports `degraded`) does not end the outage or
notify `server_offline` a second time.

Rows of deleted rules, revoked or deleted agents, deleted probe checks and
deleted servers are removed at start and every hour, as are cooldowns older
than 7 days and deduplication and episode rows older than their window. The
table is listed in the retention settings as "Alert state" (fixed, see
[privacy.md](privacy.md#retention)).

## Triggers

`GET /api/v1/notifications/triggers` returns every trigger with its
availability, template fields, applicable conditions, default cooldown and
dedup key.

| Trigger | Source | Default cooldown | Conditions |
|---|---|---|---|
| `play_started` | A new play observed by the session tracker | 0 | `users`, `exclude_users`, `item_types`, `methods`, `clients` |
| `play_stopped` | A play ended, any outcome | 0 | the above + `outcomes`, `min_watched_minutes` |
| `play_completed` | A play ended with outcome `completed` (it also fires `play_stopped`) | 0 | the above without `outcomes` |
| `server_offline` | Two consecutive failed polls (status `offline`; one failure is `degraded` and does not notify) | 5 min | none. Supports escalation. |
| `server_restored` | Status returns to `online` after `offline` | 5 min | none |
| `excessive_transcoding` | Live snapshot: transcoding sessions (playing or paused) ≥ `min_transcodes` (default 3) | 15 min | `min_transcodes`, `min_source_height`, `max_output_height` |
| `bandwidth_exceeded` | Live snapshot: summed estimated bitrate of *playing* sessions ≥ `min_mbps` (required) | 15 min | `min_mbps` |
| `new_user` | Inventory sync (about every 6 h) or playback finds an account not seen before | 0 | none |
| `new_device` | Playback on a device not seen before on that server | 0 | `users`, `exclude_users`, `clients` |
| `new_media` | A [library sync](library.md) found items that were not on the server before. One notification per sync pass and server (about every 6 h by default), listing the first 25 additions. The first complete sync of a server records the existing library and never notifies; items that come back after being removed are not announced. Needs a server that can list library items. | 0 | none |
| `tls_certificate_expiring` | Certificate of an `https` server URL expires within `days_before` (default 14) days, or has expired | 24 h | `days_before` |
| `rule_matched` | An [automated rule](rules.md) with a Notify action matched (never in dry run). The automated rule delivers to its own channels; notification rules on this trigger receive the same event. | 0 | none |
| `high_cpu` | A [monitoring agent](agent.md) reports host CPU utilization ≥ `threshold_percent` (default 90) | 30 min | `threshold_percent`, `hold_minutes`, `agents` |
| `high_memory` | An agent reports memory in use ≥ `threshold_percent` (default 90) | 30 min | `threshold_percent`, `hold_minutes`, `agents` |
| `high_gpu` | An agent reports a GPU busy measurement ≥ `threshold_percent` (default 90): utilization, video encoder, video decoder or engine busy time. Each GPU and measurement is tracked separately. | 30 min | `threshold_percent`, `hold_minutes`, `agents`, `gpu_metrics` |
| `low_disk` | A mount point reported by an agent is ≥ `threshold_percent` full, or has less than `min_free_gib` free (size minus used). With neither set, 90 % is used. Each mount point is tracked separately. | 6 h | `threshold_percent`, `min_free_gib`, `hold_minutes`, `agents`, `mounts` |
| `agent_offline` | An agent stopped reporting (no report for three report intervals plus 15 s) | 5 min | `hold_minutes`, `agents` |
| `agent_online` | An agent that was offline reports again | 5 min | `hold_minutes`, `agents` |
| `probe_failure` | A [probe check](agent.md#probes)'s overall status becomes `partial` (some locations fail while others succeed: a regional problem, severity warning) or `down` (every reporting location fails, severity critical). A change from `partial` to `down` notifies again. | 15 min | `hold_minutes`, `checks`, `probe_statuses` |
| `probe_recovered` | A check that was `partial` or `down` succeeds again from every reporting location | 5 min | `hold_minutes`, `checks` |
| `high_temperature` | A temperature sensor or GPU reported by an agent is ≥ `threshold_celsius` (default 85 °C). Each sensor and GPU is tracked separately. | 30 min | `threshold_celsius`, `hysteresis`, `hold_minutes`, `agents`, `temp_sources`, `sensors` |
| `high_swap` | An agent reports swap (Windows: paging file) in use ≥ `threshold_percent` (default 90) | 30 min | `threshold_percent`, `hysteresis`, `hold_minutes`, `agents` |
| `network_throughput` | Traffic received or sent on an interface ≥ `min_mbps` (required). Each interface and direction is tracked separately. | 30 min | `min_mbps`, `directions`, `interfaces`, `hysteresis`, `hold_minutes`, `agents` |
| `network_errors` | Receive or transmit errors on an interface ≥ `min_errors_per_minute` (default 1) | 1 h | `min_errors_per_minute`, `directions`, `interfaces`, `hysteresis`, `hold_minutes`, `agents` |
| `container_cpu` | A container's CPU ≥ `threshold_percent` (100 = one full core, up to 10000; default 90) | 30 min | `threshold_percent`, `containers`, `hysteresis`, `hold_minutes`, `agents` |
| `container_memory` | A container's memory ≥ `threshold_mib` (required) | 30 min | `threshold_mib`, `containers`, `hysteresis`, `hold_minutes`, `agents` |

`container_state` (container stopped, restarting or unhealthy) is listed as
unavailable: see [Infrastructure alerts](#infrastructure-alerts).
| `cdn_degraded` | An endpoint of kind CDN in an [endpoint group](cdn.md) was beyond `cdn_limit`, or worse than the group's origin in the same comparison by more than `cdn_slower_percent`, in `consecutive_runs` comparisons in a row (default 3), spanning at least `hold_minutes`. Fires once per episode. Measured from the Waywatch host, not from viewers. | 1 h | `cdn_metric`, `cdn_limit`, `cdn_slower_percent`, `consecutive_runs`, `hold_minutes` |
| `cdn_recovered` | A CDN endpoint the rule saw degraded is within the same conditions again in the newest comparison | 5 min | as `cdn_degraded` |

Notes:

- **Threshold triggers** (`excessive_transcoding` and `bandwidth_exceeded`)
  fire when the value crosses the threshold, then re-arm once it drops below.
  The bandwidth figure is an **estimate**: the bitrate each server reports for
  the delivered stream (or the source when no output bitrate is reported). It
  is not a network measurement.
- **New users and devices.** The first successful inventory sync of a server
  sets a baseline (`servers.inventory_baseline_at`). Accounts that already
  existed when the server was added are never announced. Before the baseline
  exists, first sightings are stored silently.
  - Devices are only learned from playback, so the first plays after adding a
    server can still announce devices that already existed. Each device is
    announced once.
  - Servers whose platform cannot list users get their baseline at the first
    sync, and their users are learned from playback.
- **TLS check.** Two minutes after start and then every 12 hours, Waywatch
  performs a TLS handshake with each enabled `https` server URL and reads the
  leaf certificate's expiry date.
  - It sends no application data. It skips chain verification so that expired
    or privately issued certificates remain readable.
  - It follows the same address policy as media-server connections.
  - Failed handshakes are not notified, because `server_offline` covers
    reachability.
  - With the default 24 h cooldown, you get about one reminder per day.
- **Host resources** (`high_cpu`, `high_memory`, `high_gpu`, `low_disk` and
  the [infrastructure alerts](#infrastructure-alerts) below) are evaluated on
  every agent report.
  - A rule fires **once per episode**: the reading must be over the threshold
    in every report for `hold_minutes` (0 notifies on the first report over
    it). It re-arms only when a report shows the value below the threshold,
    or with `hysteresis` below the threshold minus the hysteresis, so a value
    hovering around the threshold does not notify again and again.
  - **Missing data is never zero.** A host that does not report a value (for
    example a host without a GPU, a GPU whose driver does not expose encoder
    use, or a file system without byte counts) never matches it. A report
    without the value restarts a pending hold. It does not end an episode
    that already notified, so a flapping metric does not notify twice.
  - A gap longer than three report intervals plus 15 s restarts a pending
    hold.
- **Agent reachability.** `agent_offline` uses the same rule as the agent
  status on the Infrastructure page. With `hold_minutes`, Waywatch checks about
  every 30 s whether the agent is still offline, counting from its last report.
  `agent_online` with `hold_minutes` only notifies after outages at least that
  long, so it pairs with an offline rule using the same hold time. Revoking an
  agent does not notify and cancels a pending offline notification.
- **Probe failures.** `probe_statuses` limits a rule to `partial` or `down`.
  The default message says whether the failure is regional or from every
  location, and names the failing locations and the last error. With
  `hold_minutes`, the check must still be failing when the hold ends, counted
  from its first failure. A check whose results went stale (`unknown`) keeps
  its state but does not notify; a disabled check clears it.
- **CDN degradation** is evaluated after every stored comparison of an
  endpoint group, manual or scheduled; see [cdn.md](cdn.md#degradation) for
  the evaluation and its confidence. A comparison that could not measure
  never counts as degraded and never ends an episode. Alerts carry the
  group's server, so server-limited rules match them and the server's
  maintenance windows suppress them; an episode suppressed by maintenance
  notifies after the window if it still holds.
- About once a minute, and at start, Waywatch compares agent and probe
  states with what it last stored. Changes found that way, including ones
  that happened while Waywatch was stopped, notify like live ones; agents and
  checks seen for the first time are recorded without notifying. See
  [Alert state across restarts](#alert-state-across-restarts).

### Infrastructure alerts

`high_temperature`, `high_swap`, `network_throughput`, `network_errors`,
`container_cpu` and `container_memory` use metrics the [monitoring
agent](agent.md#host-metrics-by-platform) already reports. They work like
`high_cpu`: hold time, once per episode, re-arming (with optional
`hysteresis`), the `agents` filter, routing by linked server and maintenance
suppression. A host that does not report a value never matches it, and a
report without it restarts a pending hold.

| Trigger | Linux | Windows | macOS |
|---|---|---|---|
| `high_temperature` (sensors) | hwmon and thermal zones in `/sys` | ACPI thermal zones, when the firmware exposes them; often not the CPU package sensor | No |
| `high_temperature` (GPUs) | NVIDIA (`nvidia-smi`), AMD (sysfs hwmon) | NVIDIA (`nvidia-smi`) | No |
| `high_swap` | `/proc/meminfo` | Paging file use in %; `.Used` and `.Total` are empty | No |
| `network_throughput`, `network_errors` | `/proc/net/dev` (veth and bridges skipped) | Network Interface performance counters | No |
| `container_cpu`, `container_memory` | cgroup v2 (Docker, Podman, containerd, CRI-O); cgroup v1 unsupported | No | No |

- **Network rates** are computed by the agent from the kernel's cumulative
  byte and error counters over one report interval. When a counter goes
  backwards (counter reset, interface re-created, wrap) the agent drops that
  interval for the interface, and the first report after an agent start has
  no rates. Both are missing data: they restart a pending hold and never look
  like a spike or a drop to zero.
- **Network errors** are the errors counted in one report interval, converted
  to errors per minute with the agent's report interval (`.Errors` is the raw
  count).
- **Containers** are identified by their short id (12 characters); a
  `containers` entry matches by prefix. CPU is a percentage of one core, so a
  container busy on four cores reports 400. Memory is the cgroup's
  `memory.current`, which includes file cache.
- **Container state** (stopped, restarting, unhealthy) is not available: the
  agent reads cgroup files and does not use the Docker or Podman API.
  `container_state` is listed as unavailable with this reason. A container
  that stops simply disappears from the reports.

The same metrics are available as [automated rule](rules.md) conditions
(`host_temperature`, `host_swap`, `network_throughput`, `network_errors`,
`container_cpu`, `container_memory`), which can notify.

### Routing infrastructure alerts

Notification rules are routed by media server, but agents and probe checks
are not media servers. Waywatch routes their alerts like this:

- An agent can be **linked to a media server** (the server the host runs:
  Infrastructure > agent > Edit, or `PATCH /api/v1/agents/{id}` with
  `server_id`). Probe checks already have an optional media server.
- Alerts about a linked agent or check carry that server. Rules that list
  servers match them, the server's maintenance windows suppress them, and
  `.ServerName` is set in templates.
- Alerts about agents and checks that are **not linked** carry no server. They
  match only rules whose `server_ids` is `null` (all servers), are not covered
  by maintenance windows, and are only shown to accounts that are not
  restricted to specific servers.
- `agents` and `checks` further limit a rule to specific agents or checks. An
  empty list means all, including ones added later.

### Conditions

| Key | Type | Meaning |
|---|---|---|
| `users` | string[] | Only these user names (case-insensitive) |
| `exclude_users` | string[] | Never these user names |
| `item_types` | string[] | `movie`, `episode`, `track`, `audiobook`, `video`, `livetv`, `other` |
| `methods` | string[] | `direct_play`, `direct_stream`, `transcode`, `unknown` |
| `clients` | string[] | Client application names (case-insensitive) |
| `outcomes` | string[] | `completed`, `abandoned`, `interrupted`, `estimated`, `unknown` |
| `min_watched_minutes` | int | Ignore plays watched for less than this |
| `min_transcodes` | int | 1–1000 |
| `min_source_height`, `max_output_height` | int | 0–20000 pixels |
| `min_mbps` | number | Mbit/s, required for `bandwidth_exceeded` and `network_throughput` (`network_throughput`: at least 0.1) |
| `days_before` | int | 1–365 |
| `threshold_percent` | number | 1–100. Host triggers: default 90. `low_disk`: 0 turns the percentage off when `min_free_gib` is set. `container_cpu`: 1–10000 (100 = one core). |
| `min_free_gib` | number | 0–1 000 000 GiB free space (`low_disk`) |
| `hold_minutes` | int | 0–1440. Resource triggers: how long the reading must stay over the threshold. `agent_offline`, `probe_failure`: how long the problem must last. `agent_online`, `probe_recovered`: the minimum outage that notifies when it ends. |
| `agents` | int[] | Only these agent ids |
| `mounts` | string[] | Only these mount points or drives, as the agent reports them (case-insensitive) |
| `gpu_metrics` | string[] | `utilization`, `encoder`, `decoder`, `engine`; empty means all |
| `checks` | int[] | Only these probe check ids |
| `probe_statuses` | string[] | `partial`, `down`; empty means both |
| `threshold_celsius` | number | 1–150 °C, default 85 (`high_temperature`) |
| `temp_sources` | string[] | `sensor`, `gpu`; empty means both |
| `sensors` | string[] | Only these sensor or GPU labels, as the agent reports them (case-insensitive) |
| `interfaces` | string[] | Only these network interfaces, as the agent reports them (case-insensitive) |
| `directions` | string[] | `rx` (received), `tx` (sent); empty means both |
| `min_errors_per_minute` | number | 0.01–1 000 000, default 1 (`network_errors`) |
| `containers` | string[] | Only these container ids; an id prefix matches |
| `threshold_mib` | number | 1–16 777 216 MiB, required for `container_memory` |
| `hysteresis` | number | Re-arm margin in the threshold's unit (%, °C, Mbit/s, errors per minute, MiB) for `high_cpu`, `high_memory`, `high_gpu` and the infrastructure alerts. After a notification the reading must fall below threshold minus hysteresis to re-arm. Must be smaller than the threshold; 0 re-arms below the threshold. |
| `cdn_metric` | string | `throughput` (single-connection, default) or `ttfb` (time to first byte) |
| `cdn_limit` | number | 0–100 000. Throughput below this many Mbit/s, or first byte above this many ms; 0 turns it off |
| `cdn_slower_percent` | number | 0–1000. Worse than the group's origin endpoint in the same comparison by more than this; 0 turns it off. `cdn_limit` or `cdn_slower_percent` is required |
| `consecutive_runs` | int | 1–20 comparisons in a row, default 3 |

`min_source_height` and `max_output_height` limit `excessive_transcoding` and the
play triggers to video that is actually re-encoded and downscaled. Set them to
`2000` and `1080` to be told only about 4K video transcoded down to 1080p or
lower. Audio-only transcodes, 4K re-encoded at 4K, and streams where the server
does not report the delivered height never match. With these set,
`excessive_transcoding` counts only the matching sessions toward
`min_transcodes`, and its session list shows only them.

Unknown agent and check ids are rejected. The trigger list response includes
`agents` and `checks` (id, name, location or kind, linked server) for accounts
with `notifications.manage`, `rules.manage` or `infrastructure.manage`;
accounts restricted to specific servers only see the agents and checks linked
to those servers.

A condition that does not apply to the rule's trigger is rejected.

### Escalation

`escalation: {"after_minutes": N, "channel_ids": [...]}` is accepted only for
`server_offline` rules. When the rule matches an outage, Waywatch checks
again after N minutes, then about every 30 s. If the server is still
offline, it sends one extra notification to the escalation channels:
`.Escalation` is true, `.OfflineFor` is set, and the severity is `critical`.

- It fires **at most once per outage** and is cancelled when the server comes
  back.
- Cooldown and deduplication do not apply to it. Quiet hours do, unless the
  rule bypasses them.
- Pending escalations are stored and survive a restart. After a restart an
  escalation waits for the first poll of its server: it is sent only if the
  server is still offline, and dropped if it came back in the meantime.

### Quiet hours

These are set per channel:
`"quiet_hours": {"enabled": true, "start": "22:00", "end": "07:00", "timezone": "Europe/Berlin"}`.

- The time zone is an IANA name; it defaults to `UTC`, and `Local` is not
  accepted.
- If `end` is earlier than `start`, the window runs overnight.
- During the window, deliveries are logged as `suppressed` / `quiet_hours`
  and are **not** delivered later.
- Rules with `bypass_quiet_hours: true` are delivered anyway. Use this for
  critical events such as `server_offline`.

## Templates

Templates use Go [`text/template`](https://pkg.go.dev/text/template). A rule
may override any of these templates; an empty string uses the trigger's
default:

```json
"template": {
  "title": "{{.User}} is watching {{.FullTitle}}",
  "body": "on {{.Device}} ({{.Client}}), {{.Method}}",
  "discord": {
    "mode": "embed | text | both",
    "content": "plain message text (text/both); empty = title + body",
    "embed": {
      "title": "...", "description": "...", "url": "...", "color": "#3498db",
      "footer": "...", "fields": [{"name": "User", "value": "{{.User}}", "inline": true}]
    }
  }
}
```

Every channel has a sensible default: the defaults are listed in
`internal/notify/template.go`. Discord defaults to an embed coloured by
severity (info blue, success green, warning yellow, critical red). It has a
Waywatch author line with the icon, a severity emoji in the title, Platform
and Alert fields, and the server name in the footer. Messages are sent as
"Waywatch" with the Waywatch icon as the avatar unless the channel sets
`username` or `avatar_url`. Discord (and ntfy, for its notification icon)
fetch that icon from `raw.githubusercontent.com`; Waywatch itself does not.
Set `avatar_url` to your own image to avoid that.

### Fields

Available in every template:

| Field | Type | Meaning |
|---|---|---|
| `.Trigger` / `.TriggerName` | string | Trigger id and display name |
| `.Severity` | string | `info`, `success`, `warning`, `critical` |
| `.ServerID` / `.ServerName` / `.Provider` | int / string / string | The server |
| `.At` | time | When the event happened (UTC); use `date` |
| `.Test`, `.Sample`, `.Escalation` | bool | Labels for test messages, previews and escalations |

Additional fields per trigger:

| Trigger | Fields |
|---|---|
| `play_started` | `.User .Title .SeriesTitle .FullTitle .ItemType .Client .Device .Method .PlayID` |
| `play_stopped`, `play_completed` | the above + `.Outcome .Watched` (e.g. `1h 05m`) `.WatchedMinutes .Completion` (e.g. `87%`, empty if unknown) |
| `server_offline` | `.Message` (last connection error) `.OfflineFor` (escalations) |
| `server_restored` | `.DownFor` (empty if unknown, e.g. after a restart) |
| `excessive_transcoding` | `.Transcodes .Threshold .Sessions` |
| `bandwidth_exceeded` | `.Mbps .ThresholdMbps .Streams .Sessions` |
| `new_user` | `.User .Source` (`inventory` or `playback`) |
| `new_device` | `.Device .Client .AppVersion .User` |
| `new_media` | `.Count .Movies .Episodes .Series .Other .More .Items` (each item: `.Label .Type .Title .SeriesTitle .SeasonNumber .EpisodeNumber .Year`) |
| `tls_certificate_expiring` | `.Host .NotAfter .DaysLeft .Expired .Subject .Issuer` |
| `rule_matched` | `.RuleID .RuleName .Condition .ConditionName .Subject .Summary .Value .Threshold .Unit .ActionsText .Sessions` |
| `high_cpu` | agent fields + `.Percent .ThresholdPercent .HeldFor` |
| `high_memory` | agent fields + `.Percent .ThresholdPercent .Used .Total .HeldFor` |
| `high_gpu` | agent fields + `.GPU .Metric .MetricName .Percent .ThresholdPercent .HeldFor` |
| `low_disk` | agent fields + `.Mount .UsedPercent .Free .Total .ThresholdPercent .MinFreeGiB .Reason .HeldFor` |
| `agent_offline` | agent fields + `.OfflineFor` |
| `agent_online` | agent fields + `.DownFor` |
| `probe_failure` | check fields + `.Status .Scope .FailingLocations .OKLocations .Failing .Locations .LastError .FailingFor` |
| `probe_recovered` | check fields + `.Previous .DownFor` |
| `high_temperature` | agent fields + `.Sensor .Source .SourceName .Celsius .ThresholdCelsius .HeldFor` |
| `high_swap` | agent fields + `.Percent .ThresholdPercent .Used .Total .HeldFor` (Windows reports only the percentage) |
| `network_throughput` | agent fields + `.Interface .Direction .DirectionName .Mbps .ThresholdMbps .HeldFor` |
| `network_errors` | agent fields + `.Interface .Direction .DirectionName .Errors .ErrorsPerMinute .ThresholdPerMinute .HeldFor` |
| `container_cpu` | agent fields + `.Container .Percent .ThresholdPercent .HeldFor` |
| `container_memory` | agent fields + `.Container .Used .UsedMiB .ThresholdMiB .HeldFor` |
| `cdn_degraded` | CDN fields + `.Limit .SlowerPercent .Runs .Reason .Confidence .DegradedFor` |
| `cdn_recovered` | CDN fields + `.DegradedFor` |

Agent fields are `.Agent .AgentID .Location`; check fields are `.Check
.CheckID .Kind .KindName .Target`. Sizes use binary units (`48.0 GiB`). Values
the agent did not report are empty strings, never `0`. `.ServerName` is empty
for agents and checks that are not linked to a media server.

CDN fields are `.Group .GroupID .Endpoint .EndpointID .Origin .Metric
.MetricName .Value .OriginValue .ObservedFrom`. `.Value` and `.OriginValue`
are formatted (`12.4 Mbit/s`, `180 ms`) and empty when not measured;
`.Confidence` is `likely` or `suspected`.

`.Sessions` is a list whose items have `.User .Title .Client .Device .Method
.State .Mbps` plus the stream detail `.Why .Video .Audio .Subtitles .Container
.Hardware .Speed`. Play events carry the same detail fields.

Transcoding notifications explain themselves. `.Why` turns the server's reason
codes into words ("audio codec not supported by the client"), and `.Video` and
`.Audio` say which stream is re-encoded and to what ("Audio: transcoding
TrueHD 7.1 to AAC stereo", "Video: untouched (H.264 1080p)"). Parts a server
does not report are left empty, never guessed. Plex does not report reason
codes, so on Plex you get the per-stream decisions without a "why".

The default Discord embed also lays these out as fields: one per transcoding
session, plus user, device, method and outcome on play events, host and expiry
on certificate alerts, and so on. Setting your own `fields` replaces them. IP addresses are never part of notification data.

### Sandbox

- Templates cannot touch files, the environment or the network. The function
  map holds only:
  - `upper`, `lower`, `trim`
  - `truncate N s`
  - `default fallback v`
  - `join sep list`
  - `date layout time`, which formats in UTC
  - `printf`, with widths and precisions limited to three digits
  - the safe builtins
- `call` is disabled.
- `define`, `block` and `template` are rejected. `range` is only allowed over
  `.Sessions` and `.Items` (at most 25 entries), nested at most two levels deep, so execution is always bounded.
- Each template source is at most 4 KiB. Output is capped at 8 KiB and
  execution at 1 s.
- Unknown fields are errors (`missingkey=error`). Templates are rendered
  against the sample event of the rule's trigger when the rule is saved, so
  typos are reported immediately.
- If a custom template still fails at send time, the default is used and the
  problem is recorded in the delivery's `last_error`.
- **Escaping:** in custom templates, every *value* is escaped for the
  channel's markup before it is inserted, while the template's literal text is
  left alone:
  - Slack: `& < >`
  - Telegram: HTML or MarkdownV2 escaping, according to `parse_mode`

  Default templates are rendered with raw values and the whole output is then
  escaped. Discord messages are sent with `allowed_mentions: {"parse": []}`,
  so names such as `@everyone` cannot ping anyone.
- **Discord limits** are enforced by truncation:
  - content 2000
  - embed title 256, description 4096
  - up to 25 fields; field name 256, field value 1024
  - footer 2048
  - 6000 characters in total. Above that, the description is shortened
    first, then fields are dropped from the end.

### Preview and test

- `POST /api/v1/notifications/preview` renders a template against a
  **sample event** and returns the exact payload that would be sent, minus
  secrets. The sample uses `Sample Server`, `sample-user`, `Sample Episode`
  and so on, and titles are prefixed `[Test]`. Real data is never used and
  nothing is sent.
- `POST /api/v1/notifications/channels/{id}/test` sends a labelled test
  message immediately: one attempt, with the result in the response and in
  the delivery log. With `{"trigger": "...", "template": {...}}` it sends that
  trigger's sample rendering instead. Test messages are limited to 6 per
  channel per minute.

## Channels

`GET /api/v1/notifications/channel-kinds` lists every kind and its fields.
Fields marked *secret* are stored encrypted with Waywatch's secret key (as
media server API keys are). The API never returns them; it returns
`has_secret` and `secret_fields` (the names of the secret fields that are
set).

- On `PATCH`, a secret left empty keeps the stored value. To remove an
  optional secret, list it in `clear_secrets`.
- Errors never include destination URLs or tokens: URL errors are stripped,
  and any remaining occurrence of a secret value or its URL components is
  replaced by `[redacted]`.

All HTTP channels use Waywatch's SSRF-safe client (browser push is stricter; see [Browser push](#browser-push)):

- LAN and loopback destinations are allowed, because self-hosted Gotify, ntfy
  and webhooks usually live there.
- Link-local and cloud-metadata addresses are always refused.
- Redirects must stay on the same host, and TLS certificates are always
  verified.

| Kind | Settings (secret marked *) | Notes |
|---|---|---|
| `discord` | `webhook_url`*, `username`, `avatar_url` | Execute-webhook with `?wait=true` so success is confirmed. https only. |
| `slack` | `webhook_url`*, `bot_token`, `channel_id` | Incoming webhook, `{"text": "*title*\nbody"}`, ≤ 4000 characters. https only. `bot_token` (`xoxb-…`, scope `files:write`) and `channel_id` (such as `C0123456789`) go together and are only used to upload [report pictures](reports.md#pictures-in-chat), which webhooks cannot carry; the bot must be in the channel. |
| `teams` | `webhook_url`* | Teams **Workflows** webhook ("Post to a channel when a webhook request is received") with an Adaptive Card 1.4 (`TextBlock` title + body). https only. |
| `telegram` | `bot_token`*, `chat_id`, `parse_mode` (empty, `HTML`, `MarkdownV2`), `message_thread_id`, `disable_notification`, `disable_link_preview`, `api_base_url` | `sendMessage` with JSON. Text ≤ 4096 characters. Plain text by default. |
| `email` | `host`, `port` (587), `security` (`starttls` default, `tls`, `none`), `username`, `password`*, `from`, `to` (≤ 20) | Notes below the table. |
| `gotify` | `server_url`, `token`*, `priority` (0–10, default 5), `markdown` | `POST /message` with `X-Gotify-Key`. |
| `ntfy` | `server_url` (default `https://ntfy.sh`), `topic`*, `token`* or `username` + `password`*, `priority` (1–5), `tags`, `markdown` | JSON published to the server root, with the Waywatch icon as the notification icon. The topic is a secret because anyone who knows an ntfy.sh topic can read it. Message ≤ 4000 bytes. |
| `pushover` | `api_token`*, `user_key`*, `device`, `priority` (-2 to 2), `sound`, `retry_seconds` (≥ 30) and `expire_seconds` (≤ 10800) for priority 2, `api_base_url` | `POST /1/messages.json` with a JSON body. Message ≤ 1024 characters, title ≤ 250. A response needs HTTP 2xx and `"status":1`; 4xx answers are permanent, 429 and 5xx are retried. |
| `matrix` | `homeserver_url`, `room_id`, `access_token`*, `notice` | `PUT /_matrix/client/v3/rooms/{roomId}/send/m.room.message/{txnId}` with a Bearer token and a plain `m.text` (or `m.notice`) event: title, blank line, body. The room must be given as an internal id (`!abc:example.org`), not an alias. Encrypted rooms are not supported: nothing is encrypted. `M_LIMIT_EXCEEDED` is retried after `retry_after_ms`. |
| `webhook` | `url`*, `header_name`, `header_value`*, `signing_secret`* | Generic JSON webhook. Body and signature are described below the table. |
| `inapp` | none | Stored in Waywatch and shown in the web UI. |
| `browser_push` | `subject`, `ttl_seconds` (default 86400), `urgency` | Web Push to the browsers people turned on. See [Browser push](#browser-push). |

**Email.** Uses `net/smtp`, with the same address policy applied to the dial:

- STARTTLS is required when chosen; there is no silent downgrade.
- Certificates are verified.
- Credentials are never sent unencrypted, except to localhost.
- The message is UTF-8 quoted-printable, with an encoded subject and
  `Auto-Submitted: auto-generated`.
- Header injection is prevented.

**Generic webhook.** The body is:

```json
{"version":1,"trigger":"play_started","severity":"info","title":"...","body":"...",
 "server_id":1,"server_name":"Home","at":"2026-12-01T20:00:00Z",
 "test":false,"sample":false,"escalation":false,"data":{...trigger fields...}}
```

The request also carries `X-Waywatch-Event: <trigger>`. With a signing
secret, it adds `X-Waywatch-Timestamp: <unix>` and
`X-Waywatch-Signature: sha256=<hex HMAC-SHA256(secret, timestamp + "." + body)>`.
Reject old timestamps to prevent replay.

### In-app notifications

- In-app notifications are shared by every account that holds
  `notifications.view` and may see the server, while read state is kept per
  account.
- Server-scoped accounts only see notifications about their servers, plus
  test messages, which are not tied to a server. Alerts about agents and probe
  checks that are not linked to a server are only shown to accounts without a
  server restriction.
- New notifications are pushed over the existing SSE stream (`/api/v1/stream`)
  as the `notification` event. That event is only sent to accounts with
  `notifications.view`.
- `GET /api/v1/notifications/inbox` lists them, and
  `POST /api/v1/notifications/inbox/read` marks them read.

### Browser push

A `browser_push` channel shows notifications on people's devices, even when
Waywatch is not open. It uses the standard Web Push protocol:

- [RFC 8030](https://www.rfc-editor.org/rfc/rfc8030) for delivery;
- [RFC 8291](https://www.rfc-editor.org/rfc/rfc8291) for end-to-end
  encryption, with the `aes128gcm` content coding of
  [RFC 8188](https://www.rfc-editor.org/rfc/rfc8188);
- [RFC 8292](https://www.rfc-editor.org/rfc/rfc8292) (VAPID) to identify
  this Waywatch instance.

Everything is implemented with the Go standard library; there is no
third-party account or service to sign up for.

**Setting it up**

1. An administrator creates a **Browser push** channel and enters a
   `subject`: a `mailto:` address or an `https://` URL. It is sent to the push
   services with every message, so they can reach the operator about
   problems. Then add the channel to rules, as for any channel.
2. Each person opens **Notifications → Inbox** on each device and selects
   **Enable browser notifications on this device**. The browser asks for
   permission. The list below the button shows the account's browsers, with
   **Send test** and **Remove**.

Until a channel exists, nobody can subscribe. The VAPID key pair is created
the first time it is needed after that. Its private key is encrypted with
`secret.key`.

**Who receives a notification.** Exactly the accounts that would see it in
the in-app inbox:

- the account is enabled and holds `notifications.view`;
- for a notification about a server, the account may see that server
  (server-scoped accounts receive only their servers);
- test messages, which are not tied to a server, reach every such account;
- other notifications not tied to a server (reports covering every server,
  alerts about agents and probe checks that are not linked to a server) reach
  only accounts without a server restriction.

This is checked when the notification is sent, so a change of role or
scope applies immediately.

**Requirements and limits**

- **HTTPS.** Browsers offer push only on secure pages: `https://`, or
  `http://localhost` on the same computer. On a plain `http://` address the
  page explains this instead of showing the button.
- **iPhone and iPad** (iOS 16.4 or later): Waywatch must first be added to
  the Home Screen and opened from there.
- **Blocked notifications:** if notifications are blocked for the site, the
  page says so. Allow them in the browser's site settings.
- **Devices per account:** at most 10.
- **Expiry and sign-out:**
  - a browser that the push service reports as gone (HTTP 404 or 410) is
    removed automatically;
  - signing out from the menu turns notifications off on that browser;
  - when the page finds that its browser is no longer on the account's
    list (for example, it was removed from another device), it unsubscribes
    the browser locally too.

**What is sent**

- The payload holds only what the inbox shows: title, text (shortened so
  the JSON stays under 3000 bytes), severity, trigger, time, and the
  same-origin link `/notifications?tab=inbox`. It never contains secrets.
- It is padded to a multiple of 256 bytes before encryption, so the push
  service learns only an approximate size.
- Request headers:
  - `TTL` comes from `ttl_seconds`, from 0 to 4 weeks.
  - `Urgency` comes from `urgency`. When empty, it is `high` for warning and
    critical notifications and `normal` otherwise.
- The service worker shows the notification and never stores it. Clicking
  it focuses an open Waywatch window, or opens one, at the inbox. Critical
  notifications stay on screen until dismissed.

**Delivery and errors**

- One delivery covers every eligible browser; the log note reads, for
  example, "Delivered to 2 of 3 browsers".
- A delivery is retried only when **no** browser received it and at least
  one failure was temporary (network, 408, 429 or 5xx). This means a retry
  never repeats a notification on a browser that already has it; browsers
  with a temporary failure miss that one notification.
- HTTP 401 or 403 means the push service rejected the signature. This
  usually happens when the browser subscribed with an older key: turn
  notifications off and on again on that device.
- Each browser's last delivery and last error are shown in its list entry.

**Network policy.** Push services are public internet hosts, so this
channel does **not** use the LAN-friendly client of the other channels:

- only `https://` endpoints on public addresses are accepted;
- private, loopback and link-local addresses are refused at connection time;
- redirects are not followed, and TLS is always verified.

What the push services see is described in
[privacy.md](privacy.md#browser-push-notifications).

**API** (each account manages its own browsers; needs `notifications.view`):

| Method and path | Purpose |
|---|---|
| `GET /api/v1/notifications/push` | Whether a channel exists, the VAPID public key, the account's browsers |
| `POST /api/v1/notifications/push/subscriptions` | Subscribe: the body is `PushSubscription.toJSON()` plus an optional `label` |
| `POST /api/v1/notifications/push/unsubscribe` | Remove the account's entry for `{"endpoint": "..."}` |
| `DELETE /api/v1/notifications/push/subscriptions/{id}` | Remove one of the account's browsers |
| `POST /api/v1/notifications/push/subscriptions/{id}/test` | Send a test notification to one browser (6 per minute) |

Endpoints and keys are never returned by the API. Each browser is
identified by `endpoint_hash`, the SHA-256 of its endpoint. Subscribing and
removing browsers is recorded in the audit log.

## Permissions

| Action | Permission |
|---|---|
| View triggers, channels, rules, the delivery log, previews, inbox | `notifications.view` |
| Turn browser notifications on or off for one's own browsers, send them a test | `notifications.view` |
| Create, change, delete or test channels and rules | `notifications.manage` (and an account *not* restricted to specific servers) |

Rules and channels are global. A server-scoped account could otherwise route
another server's events to a destination it controls, so scoped accounts
cannot change them.

- Scoped accounts see only rules restricted to their servers, and only
  delivery-log rows of their servers.
- The audit log records channel and rule changes and test sends. It never
  records secret values; for secrets it records only which fields changed.

## What is not implemented, and why

| Spec item | Status |
|---|---|
| Playback errors, repeated buffering | Not offered. None of the supported server APIs report them. |
| Microsoft Teams Office 365 connectors | Not supported: Microsoft retired them in May 2026. Use a Workflows webhook. |
| Container stopped, restarting or unhealthy | Listed as unavailable. The agent reads container CPU and memory from cgroup files and does not use the Docker or Podman API, so it cannot see container state or health. |
| CDN degradation episode state | Whether an ongoing CDN degradation episode already notified is kept in memory, so after a restart an ongoing episode notifies once more and a recovery during the downtime is not announced. |

## Unverified

The payload formats follow the official documentation listed below. They are
covered by tests against local HTTP and SMTP test servers. **Discord**
messages are also in use on a live installation; the other channels have
**not** been tried against the live services. The following were not
confirmed:

- **Teams Workflows.** The exact payload expected by the "Post to a channel
  when a webhook request is received" template is not formally documented.
  Waywatch sends the Adaptive Card message envelope that Microsoft's docs
  describe for Workflows webhooks.
  - A `202 Accepted` response means the flow was triggered, not that the
    message was posted.
- **Discord.** The unit of the `Retry-After` header is not specified, so
  Waywatch prefers the JSON `retry_after` (seconds, float).
- **ntfy and Gotify.** The docs do not describe a 429 / `Retry-After`
  contract; Waywatch treats them like any HTTP endpoint.
- **Pushover and Matrix.** Both were written from the published API documentation and tested only against local fixture servers. They have not been tried against pushover.net or a real homeserver. Pushover also accepts the legacy form-encoded body; Waywatch uses the documented JSON form. For Matrix, only unencrypted rooms are supported, and a retry after a lost response can post the message twice because each attempt uses a fresh transaction id.
- **Browser push.** The encryption reproduces the RFC 8291 Appendix A test
  vector byte for byte. The VAPID verifier used by the tests accepts the
  signed example of RFC 8292. The tests also run a TLS fake push service that
  checks the signature and decrypts every message as a browser would.
  Delivery through the real Google, Mozilla, Apple and Microsoft push
  services, and how each browser displays the notification, have not been
  tried yet.

## Sources

- Discord: [Execute Webhook](https://docs.discord.com/developers/resources/webhook), [embed limits](https://docs.discord.com/developers/resources/message), [rate limits](https://docs.discord.com/developers/topics/rate-limits)
- Telegram: [Bot API sendMessage and formatting options](https://core.telegram.org/bots/api#sendmessage), [Bots FAQ (limits)](https://core.telegram.org/bots/faq)
- Gotify: [Push messages](https://gotify.net/docs/pushmsg), [message extras](https://gotify.net/docs/msgextras), [API spec](https://raw.githubusercontent.com/gotify/server/master/docs/spec.json)
- ntfy: [Publishing](https://docs.ntfy.sh/publish/) (JSON publishing, authentication, limits)
- Slack: [Incoming webhooks](https://docs.slack.dev/messaging/sending-messages-using-incoming-webhooks/), [rate limits](https://docs.slack.dev/apis/web-api/rate-limits/)
- Microsoft Teams: [Retirement of Office 365 connectors](https://devblogs.microsoft.com/microsoft365dev/retirement-of-office-365-connectors-within-microsoft-teams/), [Create incoming webhooks with Workflows](https://learn.microsoft.com/en-us/microsoftteams/platform/webhooks-and-connectors/how-to/add-incoming-webhook), [card reference](https://learn.microsoft.com/en-us/microsoftteams/platform/task-modules-and-cards/cards/cards-reference), [Request trigger (202)](https://learn.microsoft.com/en-us/azure/connectors/connectors-native-reqres)
- Pushover: [Message API](https://pushover.net/api) (parameters, limits, priorities, response format)
- Matrix: [Client-Server API, sending events](https://spec.matrix.org/v1.11/client-server-api/#put_matrixclientv3roomsroomidsendeventtypetxnid), [m.room.message](https://spec.matrix.org/v1.11/client-server-api/#mroommessage), [rate limiting](https://spec.matrix.org/v1.11/client-server-api/#rate-limiting)
- Web Push: [RFC 8030](https://www.rfc-editor.org/rfc/rfc8030), [RFC 8291](https://www.rfc-editor.org/rfc/rfc8291), [RFC 8292](https://www.rfc-editor.org/rfc/rfc8292)
- Go: [net/smtp](https://pkg.go.dev/net/smtp), [text/template](https://pkg.go.dev/text/template)
