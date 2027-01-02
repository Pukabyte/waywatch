# Source-managed API request alerts

Waywatch can display and manage **one externally collected account API-volume alert**. This is an optional integration bridge, not a new native automated-rule condition or a log collector. An operator must supply a collector that reads the configured account's real request telemetry, excludes actual media delivery, evaluates rolling thresholds, and implements notifications and incident lifecycle. Without that collector, configuring the UI alone does not create monitoring.

## Bridge files

Set `WAYWATCH_API_MONITOR_DIR=/api-monitor` and mount only a dedicated bridge directory into the container. Do not mount host logs, credentials, or a collector's private database into Waywatch. The directory and `config.json` must permit the Waywatch runtime user to atomically replace configuration; configuration writes use mode 0600. After the first save in Waywatch, `config.json` therefore belongs to the user Waywatch runs as (UID 65532 in the container image) and nobody else can read it, so run the collector as that same user or as root. The collector should publish `status.json` atomically and make it readable by Waywatch. `identity.json` is operator-provisioned metadata; no HTTP endpoint writes it.

Identity example (`identity.json`):

```json
{"username":"sample-account","server_id":7,"account_id":82,"service_id":301}
```

`server_id` and `account_id` are positive integers, at most 2147483647; username is nonempty, at most 128 bytes and contains no line breaks or NUL. `service_id` is optional, nonnegative and bounded the same way. Omit it (or use 0) when there is no billing-service association. The server ID refers to Waywatch's configured server. Missing identity makes the integration unavailable. A malformed identity is shown as a problem to accounts that may see every server. No account identity is built into the feature.

Configuration example (`config.json`):

```json
{"enabled":true,"thresholds":{"5m":1000,"1h":5000,"24h":5000,"preview_5m":25},"cooldown_seconds":21600,"quiet_seconds":600}
```

All four thresholds must be integers 1..1000000000. Cooldown is 60..604800 seconds; quiet period 60..86400 seconds. Unknown configuration/identity fields are rejected. An omitted/null enabled value imports legacy configurations as enabled; new collectors should always supply a boolean. PATCH is a full configuration replacement, not a partial merge. `config.json` must exist from the start: while it is missing or invalid, Waywatch shows what is wrong, sends nothing to the collector and refuses changes, so correct the file by hand.

Status example (`status.json`):

```json
{"checked_utc":"2027-01-01T12:00:00Z","last_successful_utc":"2027-01-01T12:00:00Z","collector_healthy":true,"counts":{"5m":10,"1h":90,"24h":90,"preview_5m":0},"crossed":[],"coverage_seconds":3600,"full_24h_coverage":false,"pending_delivery":false}
```

Publish counts as null on failed or unknown collection, not fabricated zeros. Include sanitized `error_summary` or `error:{"type":"SourceUnavailable","at":1798804800}` when appropriate, and retain the true last successful timestamp. An optional `incident_id` (legacy alias `active_incident_id`) links to the existing review incident. Extra status fields are ignored and never echoed unfiltered. Never include raw request paths, addresses, viewer records, API keys, webhook URLs or signed artwork URLs in bridge status.

## Management and delivery

The **Rules → Automated rules** table includes a display-only **Source-managed** row, sorted alongside native rules. Its **Manage** action opens `/rules/api-requests`; it is not sent to Waywatch's native execution engine, so native edit/delete/enforcement actions are not offered. The detail page shows counts, status, partial coverage, configuration and enable controls. Periodic status refresh preserves unsaved form edits.

Both the row and the detail page show when the alert cannot work:

| Shown | Meaning |
|---|---|
| Not reporting | `checked_utc` is missing, unreadable, or more than 3 minutes away from the browser's clock. Write `status.json` at least once a minute, in failed checks too. |
| Collection failed | The last report is recent, but `collector_healthy` is false. |
| Needs attention | `identity.json` or `config.json` is missing a value, is not valid or cannot be read. |

Authenticated GET/PATCH `/api/v1/api-monitors/account` reads or replaces configuration. Reads require `rules.view` and access to the identity's server. Writes require global `rules.manage`, normal CSRF protection and create an administrative audit entry attributed to the configured account. Identity and status are read-only through HTTP.

The collector must apply saved settings on its next check. With alerts disabled it should keep collecting status while suppressing notification/incident delivery, and safely discard stale pending notifications. Cooldown, quiet resolution, retry idempotency, coverage detection, account attribution and delivery are collector responsibilities. The supplied UI describes a staff notification/private-incident workflow; it does not add bans or playback enforcement. Do not enable it without a compatible collector.

Collectors may include `server_id`, `account_id` and `service_id` in status reports. If a supplied identity field differs from `identity.json`, Waywatch hides the report counts and incident and shows an unhealthy status until a matching report arrives. Include these fields when changing an installation to another account.
