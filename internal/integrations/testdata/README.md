# Integration test fixtures: DERIVED FROM DOCUMENTED SCHEMAS, not captured

Every file here was **written by hand from each service's published API
documentation, OpenAPI document or source code**. None was captured from a
live instance. Names, IDs, hosts and numbers are fake. Sources are listed in
`docs/research/integrations.md`.

| File | Endpoint | Schema source |
|---|---|---|
| `servarr_system_status.json` | `GET /api/v3/system/status` | `SystemResource`, Sonarr `src/Sonarr.Api.V3/openapi.json` |
| `servarr_health.json` | `GET /api/v3/health` | `HealthResource[]` (`type`: ok, notice, warning, error) |
| `servarr_queue_status.json` | `GET /api/v3/queue/status` | `QueueStatusResource` |
| `servarr_diskspace.json` | `GET /api/v3/diskspace` | `DiskSpaceResource[]` (one entry with zero total space, as pseudo file systems report) |
| `servarr_wanted_missing.json` | `GET /api/v3/wanted/missing?page=1&pageSize=1` | `EpisodeResourcePagingResource` |
| `prowlarr_indexer.json` | `GET /api/v1/indexer` | `IndexerResource[]`, trimmed to the fields read |
| `prowlarr_indexerstatus.json` | `GET /api/v1/indexerstatus` | `IndexerStatusResource[]` (lists only disabled indexers) |
| `seerr_status.json` | `GET /api/v1/status` | `seerr-api.yml` |
| `seerr_request_count.json` | `GET /api/v1/request/count` | `seerr-api.yml` (with `completed`, Seerr only) |
| `overseerr_request_count.json` | `GET /api/v1/request/count` | `overseerr-api.yml` (no `completed`) |
| `seerr_requests.json` | `GET /api/v1/request?take=50&skip=0&filter=all` | `MediaRequest`, `MediaInfo`, `User` in `seerr-api.yml`; `type`, `media.imdbId`, `media.mediaAddedAt`, `requestedBy.displayName` from the Seerr entities (`server/entity/MediaRequest.ts`, `Media.ts`, `User.ts`) |
| `seerr_movie_603.json`, `seerr_tv_1399.json` | `GET /api/v1/movie/{id}`, `/tv/{id}` | `MovieDetails` (`title`, `releaseDate`), `TvDetails` (`name`, `firstAirDate`), trimmed |
| `seerr_issue_count.json` | `GET /api/v1/issue/count` | `seerr-api.yml` |
| `sabnzbd_queue.json` | `GET /api?mode=queue&output=json` | SABnzbd API wiki 5.3; types from `sabnzbd/api.py` (5.2.0) |
| `nzbget_status.json` | JSON-RPC `status` | NZBGet `docs/api/STATUS.md` |
| `nzbget_listgroups.json` | JSON-RPC `listgroups` | NZBGet `docs/api/LISTGROUPS.md`, trimmed |
| `qbittorrent_transfer_info.json` | `GET /api/v2/transfer/info` | qBittorrent WebUI API wiki (5.0) example |
| `qbittorrent_torrents_*.json` | `GET /api/v2/torrents/info?filter=...` | Same wiki, trimmed to hash, name, state |
| `transmission_session_stats_legacy.json` | `session-stats` (legacy format) | `docs/rpc-spec.md` at 4.0.6 |
| `transmission_session_stats_jsonrpc.json` | `session_stats` (JSON-RPC 2.0) | `docs/rpc-spec.md` at 4.1.5 |
| `uptimekuma_metrics.txt` | `GET /metrics` | `server/prometheus.js` (2.x labels) |
| `uptimekuma_heartbeat.json` | `GET /api/status-page/heartbeat/{slug}` | `server/routers/status-page-router.js` (2.5.13) |
| `cloudflare_tunnel.json` | `GET /client/v4/accounts/{a}/cfd_tunnel/{t}` | Cloudflare API reference example (status changed to `degraded`) |
| `cloudflare_connections.json` | `GET .../cfd_tunnel/{t}/connections` | Cloudflare API reference |
