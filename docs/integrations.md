# Integrations

Integrations show the health and a few key numbers of services that sit
around your media servers: library managers, request managers, download
clients, an uptime monitor and a Cloudflare Tunnel. They are read-only:
Waywatch never changes anything on the service.

> **Status: not yet verified against live instances.** Every integration was
> built from the service's published API documentation, OpenAPI document or
> source code (sources in [research/integrations.md](research/integrations.md))
> and is tested against local test servers that replay responses written from
> those schemas. None has been run against a real Sonarr, qBittorrent or other
> instance yet. Use **Test** when adding one and compare the numbers with what
> the service shows. The UI says the same on the Integrations page and in the
> editor (`verified: false` in the API).

## How it works

- **Optional and free when off.** Each integration has its own enabled flag.
  Waywatch starts one polling goroutine per *enabled* integration and nothing
  for disabled ones: no goroutine, no timer, no request.
- **Polling.** Each integration is checked every 30 to 3600 seconds (default
  60), with up to 10 seconds of random start delay so checks do not line up.
  At most 4 checks run at once, each limited to 30 seconds. A failing
  integration backs off: the delay doubles after each consecutive failure, up
  to 15 minutes, and returns to the interval after a success.
- **Status.** `ok`, `warning` (the service works but reports problems, such as
  Sonarr health warnings or a firewalled qBittorrent), `error` (the check
  failed, or the service reports an error-level problem) or `unknown` (not
  checked yet). When a check fails, the last numbers are kept for the record
  but hidden in the UI and not exported to Prometheus.
- **Issues.** Up to 20 problems from the last check, each with a level,
  source and message, for example a Sonarr health check or "2 torrents are in
  an error state". Problems Waywatch hits on an optional endpoint (say, disk
  space cannot be read) appear with source "Waywatch" as warnings instead of
  failing the whole check.
- **Events.** A status change is published on the event hub as
  `integration.status` with the id, name, kind, old and new status and the
  message.
  There is no notification trigger for it yet: notification rules, conditions
  and templates are built around media server events (every trigger is routed
  by server), and integrations have no server. Prometheus alerting on
  `waywatch_integration_up` and `waywatch_integration_status` covers it in the
  meantime.

### Security

- **Secrets** (API keys, passwords, tokens) are encrypted with Waywatch's
  secret box (AES-256-GCM) before they are stored, are never returned by the
  API (only the names of stored secret fields, `secret_fields`) and are never
  logged. Leaving a secret field empty on edit keeps the stored value; clearing
  needs an explicit `clear_secrets` entry.
- **Outbound requests** go through Waywatch's SSRF-guarded HTTP client
  (`internal/security`). Integrations are configured by an administrator, so
  LAN and loopback addresses are allowed; link-local and cloud metadata
  addresses are always refused. The check is done at connect time, so DNS
  rebinding cannot get around it. Redirects are followed only to the same host
  (at most 3). Responses are capped at 4 MiB.
- **TLS** is verified by default. Per integration you can supply a custom CA
  certificate (preferred) or turn verification off; the card then shows "TLS
  not verified".
- Error messages shown in the UI and stored as status never contain the URL's
  query string, response bodies or credentials.
- `Test` and `Check now` are rate-limited to 30 per minute per account.

### Permissions

| Permission | Allows | Built-in roles |
|---|---|---|
| `integrations.view` | See integrations, their status and numbers | admin, operator, viewer |
| `integrations.manage` | Add, edit, test, check, enable, disable and remove | admin |

Integrations are global rather than per media server. Accounts limited to
specific servers can view them (with `integrations.view`) but not change them.

## Implemented integrations

| Integration | Kind | Authentication | Reads |
|---|---|---|---|
| Sonarr | `sonarr` | API key (`X-Api-Key`) | `/api/v3/system/status`, `/health`, `/queue/status`, `/wanted/missing` (monitored, page size 1), `/diskspace` |
| Radarr | `radarr` | API key | Same as Sonarr, `/api/v3` |
| Lidarr | `lidarr` | API key | Same as Sonarr, `/api/v1`; missing counts albums |
| Prowlarr | `prowlarr` | API key | `/api/v1/system/status`, `/health`, `/indexer`, `/indexerstatus` |
| Seerr / Jellyseerr / Overseerr | `seerr` | API key (`X-Api-Key`) | `/api/v1/status`, `/request/count`, `/issue/count` |
| SABnzbd | `sabnzbd` | API key (query parameter) | `/api?mode=queue&output=json&limit=1` |
| NZBGet | `nzbget` | HTTP Basic (restricted user recommended) | JSON-RPC `version`, `status`, `listgroups` at `/jsonrpc` |
| qBittorrent | `qbittorrent` | API key (5.2+) or Web UI login (cookie) | `/api/v2/app/version`, `/transfer/info`, `/torrents/count`, `/torrents/info?filter=downloading` and `filter=errored` |
| Transmission | `transmission` | Optional HTTP Basic; session-id handshake | RPC `session-get` (version only), `session-stats`, `torrent-get` (status and error fields only) |
| Uptime Kuma | `uptimekuma` | API key (Basic, for `/metrics`) or none (status page) | `/metrics`, or `/api/status-page/heartbeat/{slug}` |
| Cloudflare Tunnel | `cloudflare_tunnel` | API token with Cloudflare Tunnel Read | `GET /client/v4/accounts/{account}/cfd_tunnel/{tunnel}` and `/connections` |

The statistics each one reports, with units, are listed in
[prometheus.md](prometheus.md#integrations).

### Notes per integration

**Sonarr, Radarr, Lidarr.** The base URL must include any URL Base you
configured (for example `http://host:8989/sonarr`). Waywatch checks that the
`appName` in `system/status` matches the chosen kind, so a Radarr URL entered
as Sonarr fails with a clear message. Health checks of type `warning` and
`error` become issues; `notice` is ignored. Missing counts monitored items
only. Free disk is the smallest free space among the reported disks with a
non-zero size (pseudo file systems report zero). Sonarr v5 serves `/api/v5`
alongside `/api/v3`; Waywatch uses v3.

**Prowlarr.** `indexers_failing` is the number of entries in
`/indexerstatus`, which lists only indexers Prowlarr has temporarily disabled
after failures.

**Seerr / Jellyseerr / Overseerr.** One integration covers all three: Overseerr
is archived (last release v1.35.0) and Jellyseerr continued as Seerr; their
request and issue count endpoints are the same. `requests_completed` exists in
Seerr only. `update_available` is reported only when the service's own version
check is on. A pending restart becomes a warning.

**SABnzbd.** If you connect by host name, add it to SABnzbd's
`host_whitelist` (Config > Special), or SABnzbd refuses the request. SABnzbd
reports no upload rate. Its `mbleft` excludes paused jobs.

**NZBGet.** Use the restricted user (Settings > Security >
RestrictedUsername), which can read status and the queue but not change
anything. The download rate uses `DownloadRateLo/Hi` (NZBGet 24.2+) and falls
back to `DownloadRate`.

**qBittorrent.** With an API key (qBittorrent 5.2 or later), Waywatch sends it
as a bearer token. Otherwise it logs in with the username and password and
keeps the session cookie, logging in again when the session expires. Waywatch
does not send `Referer` or `Origin` headers. If qBittorrent sits behind a
reverse proxy or a remapped port and answers 401, check its "host header
validation" setting. Too many failed logins make qBittorrent ban the address
(403). A `firewalled` or `disconnected` connection status becomes a warning.

**Transmission.** Waywatch performs the `X-Transmission-Session-Id`
handshake (a 409 answer carries the id) and speaks JSON-RPC 2.0 with
Transmission 4.1 and later (announced by the `X-Transmission-Rpc-Version`
header), or the older RPC format otherwise. Change **RPC path** if
`rpc-url` is not the default. A 403 usually means the address is not in
`rpc-whitelist`.

**Uptime Kuma.** Two modes:

1. **API key** (recommended): reads `/metrics` with the key as the Basic auth
   password, and counts every monitor's latest status (`monitor_status`),
   skipping group monitors. In Uptime Kuma 3 the Prometheus API must be
   switched on first (it answers 404 otherwise). Paused monitors have no
   series and are not counted.
2. **Status page**: without a key, reads the public heartbeat feed of one
   status page (`/api/status-page/heartbeat/{slug}`) and counts the monitors on
   that page by their latest heartbeat. This route is what Uptime Kuma's own
   status pages use; it is not documented as a public API, so it may change
   between versions.

Any monitor down makes the integration a warning ("N monitors down").

**Cloudflare Tunnel.** The address is fixed (`https://api.cloudflare.com`).
Needs the account ID (32 hex characters), the tunnel ID (UUID) and an API
token with Account > Cloudflare Tunnel > Read. Status `healthy` is ok;
`degraded` and `inactive` are warnings, `down` is an error. One check makes two
requests, far below Cloudflare's limit of 1,200 requests per 5 minutes.

## Not implemented, and why

| Service | Reason |
|---|---|
| Prometheus | Waywatch is a Prometheus *target*: see [prometheus.md](prometheus.md). Nothing to poll. |
| Grafana | Grafana reads Waywatch through Prometheus; [grafana-dashboard.json](grafana-dashboard.json) is an example dashboard. |
| S3-compatible storage | The S3 API has no cheap health or usage signal. `HeadBucket` answers only reachable or not, with no reason; bucket size needs a full object listing or a provider-specific metrics service (CloudWatch for AWS). Request signing (SigV4) would be the bulk of the work for a yes/no answer. |
| Cloudflare zones and analytics | Only Tunnel health is implemented. Zone status almost never changes, and traffic analytics are outside what Waywatch monitors. |

The same list, with the same reasons, is returned by
`GET /api/v1/integrations/kinds` (`not_implemented`) and shown at the bottom
of the Integrations page.

## API

All endpoints are under `/api/v1` and listed in the OpenAPI document.

| Method and path | Permission | Purpose |
|---|---|---|
| `GET /integrations/kinds` | `integrations.view` | Kinds with their fields and statistics, the statistic catalogue, and what is not implemented |
| `GET /integrations` | `integrations.view` | All integrations with their latest state |
| `POST /integrations` | `integrations.manage` | Add one; it is checked right away when enabled |
| `POST /integrations/test` | `integrations.manage` | Check settings once without saving them (`id` reuses stored secrets) |
| `GET /integrations/{id}` | `integrations.view` | One integration |
| `PATCH /integrations/{id}` | `integrations.manage` | Replace its settings (empty secrets keep the stored value) |
| `DELETE /integrations/{id}` | `integrations.manage` | Remove it |
| `POST /integrations/{id}/check` | `integrations.manage` | Check now |

Example (create):

```json
{
  "kind": "sonarr",
  "name": "Sonarr",
  "url": "http://192.168.1.10:8989",
  "enabled": true,
  "poll_interval_seconds": 60,
  "tls_skip_verify": false,
  "settings": {},
  "secrets": { "api_key": "…" }
}
```

## Storage

One row per integration in the `integrations` table (migration
`0009_integrations.sql`): settings, encrypted secrets, and only the
**latest** check result (status, message, version, statistics, up to 20
issues, timings). No history is kept, so storage does not grow over time. At
most 100 integrations can be configured.

## Adding an integration

1. Find the service's official API reference and record it in
   `docs/research/integrations.md`.
2. Add `internal/integrations/<kind>.go` with a `Definition` registered in
   `init()`: fields (mark secrets), the statistics it reports (new ones go in
   `stats.go` and `docs/prometheus.md`) and a `Checker`. Use the shared
   client (`newClient`), never `http.Get`.
3. Add fixtures under `internal/integrations/testdata/`, written from the
   documented schema and listed in its README, and tests against an
   `httptest` server, including one that proves the secret does not leak into
   errors.
4. Keep `Verified: false` until it has been run against a live instance.
