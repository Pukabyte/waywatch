<p align="center">
  <img src="docs/images/logo.png" alt="Waywatch" width="600">
</p>

<p align="center"><strong>Every stream. Every server. One view.</strong></p>

Waywatch is a lightweight, self-hosted monitoring and analytics platform for
**Emby**, **Jellyfin**, **Plex** and **Silo** media servers. It shows what is playing
right now across all your servers, keeps an accurate playback history, and
explains how media reaches your viewers (direct play, remux or transcode, and
why).

> [!WARNING]
> Waywatch is in beta. Expect rough edges, and make backups before upgrading.
> The Jellyfin and Emby adapters
> have been checked against one version of each server on a local test
> library; the Plex and Silo adapters only against fixtures built from their
> published APIs. See [Status](#status).

## Highlights

- **One container, one data folder.** Go backend with the web UI embedded, SQLite
  database in WAL mode. No PostgreSQL, Redis or extra containers.
- **Multiple servers, mixed platforms.** Every record keeps its server and
  provider identity; accounts are never merged automatically.
- **Accurate history.** A tested playback state machine excludes paused time and
  skipped content from watch time, survives restarts and outages, and labels
  plays whose observation had gaps as *estimated*. See [docs/metrics.md](docs/metrics.md).
- **Quick search.** Ctrl+K (Cmd+K on a Mac) finds pages, settings, servers, users, movies and shows from anywhere.
- **Scheduled tasks, devices and activity log.** See what a server runs on a schedule, what failed, which devices it knows, and what its own log recorded.
- **Honest capabilities.** Each server's features are detected at connect time;
  unsupported features are shown as unavailable, never faked.
- **Secure by default.** Argon2id passwords, CSRF protection, scoped API tokens,
  server-scoped roles, encrypted media server credentials, audit log, strict
  Content Security Policy, and outbound-request guards against SSRF.
- **Notifications.** Rules for playback, server offline/restored (with
  escalation), excessive transcoding, estimated bandwidth, new users and
  devices, and expiring TLS certificates. Destinations: Discord, Slack,
  Microsoft Teams (Workflows), Telegram, email (SMTP), Gotify, ntfy, generic
  webhooks, browser push and in-app. Includes custom templates with preview,
  quiet hours, cooldowns and retries. See [docs/notifications.md](docs/notifications.md).
- **People, not just accounts.** Link one viewer's accounts on different
  servers by hand (suggestions are never applied automatically), and organise
  users with labels and groups.
- **Library insight.** A bounded per-item library sync powers growth, storage,
  never-watched and least-watched titles, format and codec breakdowns,
  duplicate candidates and format suggestions based on observed transcoding,
  plus "new media added" notifications.
- **Your own overview.** Each account arranges the overview from a catalog of
  widgets; an administrator can set the default layout.
- **Diagnostics and incidents.** Playback findings with their evidence and a
  confidence grade, bounded endpoint tests, automatic and manual incidents,
  maintenance windows, uptime history and an optional public status page.
  CDN and origin addresses can be compared side by side, with cache verdicts
  from documented headers and alerts when a CDN degrades.
- **Infrastructure.** An optional `waywatch-agent` reports host, GPU and
  transcode metrics and runs remote probes from other locations, with alerts
  for host load, temperature, swap, network, containers, low disk space,
  offline agents and failing probes. Alert state survives restarts.
- **Automation and reporting.** Automated rules (dry run by default; stopping
  or messaging viewers needs explicit opt-in), scheduled reports, Prometheus
  metrics, monitoring of Sonarr, Radarr and other services, and history import.
- **Private.** No telemetry, no accounts, no cloud services, no geolocation unless you point it at a local database file.
  You choose whether IP addresses are stored, how long data is kept, and who
  can see addresses.

## Quick start (Docker)

Images are published to `ghcr.io/taakoofficial/waywatch` for each tagged
release (linux/amd64 and linux/arm64); Waywatch is distributed only as this
image. The [releases page](https://github.com/TaakoOfficial/waywatch/releases)
lists the changes and has the monitoring agent for Windows and macOS hosts. The
current version is a beta, so `compose.yml` pins it (`0.1.0-beta.46`): the
`latest` tag only follows final releases.

No folder to prepare, the quickest way to try it:

```sh
docker run -d --name waywatch --restart unless-stopped \
  -p 8181:8181 -v waywatch-data:/data --memory 256m \
  ghcr.io/taakoofficial/waywatch:0.1.0-beta.46
```

Or with Docker Compose and the data in a folder of your own:

```sh
mkdir -p waywatch/data && cd waywatch
curl -O https://raw.githubusercontent.com/TaakoOfficial/waywatch/main/compose.yml
sudo chown -R 65532:65532 data     # the container runs as UID 65532
docker compose up -d
```

Open `http://<host>:8181`, create the administrator account, and add your
first server with its URL and an API key.

## Build from source

Requirements: Go 1.27+, Node.js 24+, pnpm 10+.

```sh
make frontend   # builds the UI into internal/web/dist
make build      # builds bin/waywatch (static, no cgo)
./bin/waywatch --data-dir ./data
```

Builds from source are for development; to run Waywatch, use the image. See
[docs/development.md](docs/development.md).

## Configuration

| Variable | Flag | Default | Purpose |
|---|---|---|---|
| `WAYWATCH_LISTEN` | `--listen` | `:8181` | HTTP listen address |
| `WAYWATCH_DATA_DIR` | `--data-dir` | `/data` in containers, else `./data` | Database, encryption key, backups |
| `WAYWATCH_BASE_URL` | `--base-url` | — | External URL; `https://` turns on Secure cookies |
| `WAYWATCH_TRUSTED_PROXIES` | `--trusted-proxies` | — | CIDRs whose `X-Forwarded-*` headers are trusted |
| `WAYWATCH_SECURE_COOKIES` | — | from base URL | Force the Secure cookie flag |
| `WAYWATCH_POLL_INTERVAL` | `--poll-interval` | `10s` | Base polling interval while streams are active |
| `WAYWATCH_MAX_CONCURRENT_POLLS` | `--max-concurrent-polls` | `8` | Bound on simultaneous outbound requests |
| `WAYWATCH_DB_CACHE_MB` | `--db-cache-mb` | `64` | Memory for the database cache in total, 16 to 1024 MB |
| `WAYWATCH_LOG_LEVEL` | `--log-level` | `info` | `debug`, `info`, `warn`, `error` |
| `WAYWATCH_LOG_FORMAT` | `--log-format` | `text` | `text` or `json` |
| `WAYWATCH_SECRET_KEY` | — | generated `secret.key` | Base64 32-byte key for credential encryption |

> [!IMPORTANT]
> Media server API keys are encrypted with the key in `data/secret.key` (or
> `WAYWATCH_SECRET_KEY`). Back it up together with the database; without it the
> stored API keys cannot be decrypted and servers must be re-entered.

## Status

| Area | State |
|---|---|
| Database, migrations, auth, roles, API tokens, audit log | Implemented, tested |
| Session state machine and history | Implemented, tested |
| Statistics API | Implemented, tested |
| Jellyfin and Emby adapters ([live verification](docs/research/live-verification.md)) | Verified against Jellyfin 12.4.0, Jellyfin 10.11.11 and Emby 4.10.3.0 on Windows with a local test library (sessions, transcodes, stop and message, realtime events, Playback Reporting import, library tracking, account enable/disable); Emby 4.8 and 4.9, other versions, hardware transcoding, reverse proxies and remote clients **untested** |
| Silo adapter | Implemented against the published API and synthesized fixtures; in use on a live server, but **no feature-by-feature check recorded** (Silo has no release that runs without Docker Compose) |
| Plex adapter (sessions, stop with Plex Pass, libraries, artwork, realtime, view history; [docs/research/plex-api.md](docs/research/plex-api.md)) | Implemented from Plex's official API reference against synthesized fixtures; detection and token errors verified against Plex Media Server 1.43.6 (unclaimed); in use on a live server, but **no feature-by-feature check recorded** |
| People, labels and groups; enabling and disabling accounts on Jellyfin and Emby ([docs/users.md](docs/users.md)) | Implemented, tested; account enable/disable verified against Jellyfin 12.4.0, Jellyfin 10.11.11 and Emby 4.10.3.0 |
| Library item tracking and analytics, "new media added" notifications ([docs/library.md](docs/library.md)) | Implemented for Jellyfin, Emby, Plex and Silo; verified against Jellyfin 12.4.0, Jellyfin 10.11.11 and Emby 4.10.3.0; Plex and Silo **not verified live** |
| CDN and origin comparison, `cdn_degraded` alerts ([docs/cdn.md](docs/cdn.md)) | Implemented, tested; cache detection verified against live Cloudflare, Fastly and CloudFront (cache hits only); Akamai, Azure Front Door, Bunny and `cdn_degraded` **not verified live** |
| Web UI (setup, overview, live, history, analytics, users, libraries, devices, servers, settings; installable PWA) | Implemented; type-checked, unit-tested, and covered by the end-to-end suite |
| Customizable overview dashboard (per-account layouts, administrator default; [docs/dashboard.md](docs/dashboard.md)) | Implemented, tested |
| Backups (scheduled and manual, verified) and offline restore | Implemented, tested |
| Two-factor sign-in (TOTP, recovery codes) and offline account recovery (`waywatch recover-account`) | Implemented, tested |
| Notifications (triggers Waywatch can observe today; see [docs/notifications.md](docs/notifications.md)) | Implemented (rules, channels, templates with preview, delivery log, in-app inbox); tested against local test servers; **live service verification pending** |
| Browser push notifications (Web Push with VAPID, per-device subscriptions) | Implemented; encryption and delivery tested against a local test push service, the subscribe flow with a stand-in push manager; **delivery through browser vendors' push services not yet verified** |
| Infrastructure alerts (host CPU, memory, GPU, temperature, swap, network, container CPU/memory, low disk, agent offline/online, probe failure/recovery) as notification triggers and rule conditions; alert state kept across restarts | Implemented, tested; verified on a real Windows 11 host (CPU, memory, GPU, GPU temperature, disk, swap, network throughput, agent offline/online, probes); interface errors, sensor temperatures and Linux hosts **not checked on real sensors**; container state and macOS temperature/network not available |
| Privacy and data retention (IP storage and masking, retention policies, selective deletion, forget user; [docs/privacy.md](docs/privacy.md)) | Implemented, tested |
| Scheduled reports (HTML/CSV/JSON, delivered through notification channels; [docs/reports.md](docs/reports.md)) | Implemented, tested; "recently added" and email/chat delivery **not yet verified against live services** |
| History import (Playback Reporting, Silo history, Plex view history, Tautulli, Jellystat v1, Waywatch export, mapped CSV; [docs/imports.md](docs/imports.md)) | Implemented, tested against source-derived fixtures; **live verification pending** |
| Streaming diagnostics and bounded endpoint tests ([docs/diagnostics.md](docs/diagnostics.md)) | Implemented, tested |
| Incidents, uptime, maintenance windows, opt-in public status page ([docs/incidents.md](docs/incidents.md)) | Implemented, tested |
| Monitoring agent (`waywatch-agent`) and remote probes ([docs/agent.md](docs/agent.md)) | Implemented; Linux, Windows and partial macOS metrics; run end to end on Windows, and as a launchd daemon on a GitHub-hosted macOS runner in CI; Linux GPU/container collectors tested with fixtures; the agent image is built in CI but **has not been run on a real host** |
| Automated rules with dry run and opt-in enforcement ([docs/rules.md](docs/rules.md)) | Implemented, tested; stream stop/message only tested against a fake controller |
| Prometheus metrics, opt-in ([docs/prometheus.md](docs/prometheus.md)) | Implemented, tested |
| External integrations (Sonarr, Radarr, Lidarr, Prowlarr, Seerr, SABnzbd, NZBGet, qBittorrent, Transmission, Uptime Kuma, Cloudflare Tunnel; [docs/integrations.md](docs/integrations.md)) | Implemented from published API docs; **not yet verified against live instances** |
| End-to-end browser tests (Playwright, production build, fake Jellyfin test fixture) | Implemented; runs in CI |
| API reference in the web interface (Settings → About), generated from the route table and handlers | Implemented, tested |
| CI on Linux, Windows and macOS; release dry run; agent container smoke test | Workflows in place; see the latest CI run for their status |
| Performance: benchmarks, synthetic datasets (100k, 1M and 5M plays) and a load test tool ([docs/performance.md](docs/performance.md)) | Measured on one Windows development machine, with the single-request benchmarks at 1M plays also run on a GitHub-hosted Linux runner; load and memory **not measured on Linux, and nothing measured in a container**. On Windows, play rollups and a trigram search index keep year-long and all-time statistics, filtered history and text search under 200 ms at 1M plays; at 5M plays the slowest single request took 0.74 s |
| Internal security audit ([docs/security-audit.md](docs/security-audit.md)) | 13 findings addressed, with regression tests for the fixes; **no independent third-party audit** |

## Documentation

Start at the [documentation index](docs/README.md).

- Running Waywatch: [Installation](docs/installation.md) · [Reverse proxy](docs/reverse-proxy.md) · [Configuration reference](docs/configuration.md) · [Upgrading, backups and restore](docs/upgrading.md) · [Troubleshooting](docs/troubleshooting.md)
- Features: [Overview dashboard](docs/dashboard.md) · [Users and people](docs/users.md) · [Library](docs/library.md) · [CDN comparison](docs/cdn.md) · [Notifications](docs/notifications.md) · [Rules](docs/rules.md) · [Reports](docs/reports.md) · [Diagnostics](docs/diagnostics.md) · [Incidents and status page](docs/incidents.md) · [Monitoring agent and probes](docs/agent.md) · [Prometheus](docs/prometheus.md) · [Integrations](docs/integrations.md) · [History import](docs/imports.md) · [Privacy and data retention](docs/privacy.md)
- Optional operator integration: [Source-managed API request alerts](docs/api-request-monitor.md) require an external per-account request collector; Waywatch provides configuration and status management.
- Reference: [Capability matrix](docs/capability-matrix.md) · [Metric definitions](docs/metrics.md) · [REST API](docs/api.md) · [Performance](docs/performance.md) · [Architecture](docs/architecture.md) · [Development](docs/development.md)
- Security: [Security policy](SECURITY.md) · [Security audit](docs/security-audit.md)
- Research: [Jellyfin](docs/research/jellyfin-api.md), [Emby](docs/research/emby-api.md), [Silo](docs/research/silo-api.md), [competitors](docs/research/competitors.md), [import formats](docs/research/import-formats.md)
- [Contributing](CONTRIBUTING.md) · [Changelog](CHANGELOG.md)

## Contributing and bug reports

Contributions are welcome: bug reports, fixes, new features, adapters,
translations and documentation. Please read [CONTRIBUTING.md](CONTRIBUTING.md)
first, and open an issue before starting on a larger change so we can agree on
the approach. Report security problems privately as described in
[SECURITY.md](SECURITY.md).

## License

Waywatch is **source-available** under the
[PolyForm Noncommercial License 1.0.0](LICENSE.md). You may use, study, modify
and share it for any noncommercial purpose: running it for yourself, your
family and friends, a hobby or a nonprofit is fine. Selling it, offering it as
a paid service or using it for commercial advantage is not permitted under this
license. Because commercial use is restricted, this is not an OSI-approved open
source license.

Third-party components keep their own licenses; see
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

Waywatch is an independent project, not affiliated with Emby, Jellyfin, Silo or
Tautulli.
