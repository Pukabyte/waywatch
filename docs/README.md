# Waywatch documentation

## Running Waywatch

- [Installation](installation.md): Docker Compose, first run, adding
  Jellyfin, Emby, Plex and Silo servers
- [Reverse proxy](reverse-proxy.md): nginx, Caddy, Traefik, HAProxy and
  Cloudflare Tunnel, live updates, the status page and `/metrics`
- [Configuration reference](configuration.md): every environment variable,
  flag and default, for the server and the agent
- [Upgrading, backups and restore](upgrading.md): upgrades, migrations,
  restoring, the secret key
- [Backup, restore and migration](backup-and-migration.md): what to back up,
  restoring, moving host, changing the base URL, disaster recovery
- [Troubleshooting](troubleshooting.md): symptoms, causes and fixes
- [Privacy and data retention](privacy.md): what is stored, for how long,
  and how to delete it

## Features

- [Capability matrix](capability-matrix.md): what each media server supports
- [Users, linked people, labels and groups](users.md): linking accounts
  across servers, labels and groups, enabling and disabling accounts
- [Metric definitions](metrics.md): how plays, watch time and statistics are
  counted
- [Appearance](appearance.md): themes, accent colours and density
- [Overview dashboard](dashboard.md): widgets, layouts and the default layout
- [Notifications](notifications.md)
- [Automated rules](rules.md)
- [Source-managed API request alerts](api-request-monitor.md): optional one-account bridge requiring an external collector
- [Scheduled reports](reports.md)
- [Library tracking](library.md): per-item sync, library analytics, new
  media notifications
- [Diagnostics](diagnostics.md)
- [CDN and origin comparisons](cdn.md): endpoint groups, cache headers,
  history and CDN degradation alerts
- [Incidents, uptime and the public status page](incidents.md)
- [Monitoring agent and remote probes](agent.md)
- [Check that a download is genuine](verify-downloads.md)
- [Single sign-on](single-sign-on.md)
- [Prometheus metrics](prometheus.md) and the
  [example Grafana dashboard](grafana-dashboard.json)
- [External integrations](integrations.md)
- [History import](imports.md)
- [Local database (optional, faster scans)](local-database.md)

## Integrations

Connecting Waywatch to other tools:

- [External integrations](integrations.md): Sonarr, Radarr, Prowlarr, Seerr,
  download clients and uptime monitors, and the
  [Requests page](integrations.md#requests-and-whether-they-were-watched)
  (who requested what, and whether it was watched)
- [Home Assistant](home-assistant.md): REST sensors and automations from a
  small read-only summary endpoint, no custom component
- [Prometheus metrics](prometheus.md) and the
  [example Grafana dashboard](grafana-dashboard.json); the metric
  definitions are in [metrics.md](metrics.md)
- [Notifications](notifications.md): Discord, Slack, ntfy, Gotify, webhooks and more
- [REST API](api.md): scripts, tokens and the OpenAPI document

## Building on Waywatch

- [REST API](api.md): authentication, permissions, paging, errors, live
  events, the OpenAPI document and the
  [API reference in the web interface](api.md#api-reference-in-the-web-interface)
- [Architecture](architecture.md)
- [Performance](performance.md): measured results, benchmarks and the load
  test tool
- [Security audit](security-audit.md): what was reviewed, findings and
  accepted risks
- [Development](development.md): running locally, tests, migrations,
  releases

## Research

Background research the adapters and importers are built on:
[live verification against Jellyfin and Emby, and what could not be run for Plex and Silo](research/live-verification.md),
[Jellyfin API](research/jellyfin-api.md), [Emby API](research/emby-api.md),
[Plex API](research/plex-api.md), [Silo API](research/silo-api.md),
[library item listings](research/library-items.md),
[import formats](research/import-formats.md),
[integrations](research/integrations.md), [competitors](research/competitors.md),
[CDN and cache headers](research/cdn-headers.md).

## Project

[README](../README.md) · [Changelog](../CHANGELOG.md) ·
[Security policy](../SECURITY.md) · [Contributing](../CONTRIBUTING.md) ·
[License](../LICENSE.md)

The Jellyfin and Emby adapters were verified against Jellyfin 12.4.0 and
Emby 4.10.3.0 on Windows with a local test library
([live verification](research/live-verification.md)). The Plex adapter was
run only against an unclaimed Plex Media Server, which allows nothing beyond
detection without a plex.tv account. The Plex and Silo adapters,
integrations and notification delivery to external services are implemented
from published documentation and tested against local fixtures and test
servers, but have not been verified against live services. The pages above
say so where it matters.
