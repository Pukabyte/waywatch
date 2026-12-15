# External integrations: API research for Waywatch

Researched 2026-12-14 from each project's official documentation, published
API specification or source code. Nothing below was checked against a live
instance; the integrations built on it are marked unverified
(see [../integrations.md](../integrations.md)). Versions are the latest
releases at the time of research.

The test fixtures in `internal/integrations/testdata/` were written by hand
from these sources (see the README there).

---

## Servarr: Sonarr, Radarr, Lidarr, Prowlarr

**Sources.** The OpenAPI documents committed in each repository:

- Sonarr: <https://github.com/Sonarr/Sonarr/blob/develop/src/Sonarr.Api.V3/openapi.json>
- Radarr: <https://github.com/Radarr/Radarr/blob/develop/src/Radarr.Api.V3/openapi.json>
- Lidarr: <https://github.com/Lidarr/Lidarr/blob/develop/src/Lidarr.Api.V1/openapi.json>
- Prowlarr: <https://github.com/Prowlarr/Prowlarr/blob/develop/src/Prowlarr.Api.V1/openapi.json>
- Health check meanings: <https://wiki.servarr.com/sonarr/system>

**Findings.**

- Base paths: Sonarr and Radarr `/api/v3`; Lidarr and Prowlarr `/api/v1`.
  Sonarr v5 (pre-release) adds `/api/v5` and still serves v3.
- Authentication: `X-Api-Key` header (the `apikey` query parameter and a bearer
  token are also accepted; Waywatch uses the header so the key stays out of
  URLs).
- `GET system/status` → `SystemResource`: `appName`, `instanceName`,
  `version`, among others.
- `GET health` → `HealthResource[]`: `source`, `type` (`ok`, `notice`,
  `warning`, `error`), `message`, `wikiUrl`.
- `GET queue/status` → `QueueStatusResource`: `totalCount`, `count`,
  `unknownCount`, `errors` (bool), `warnings` (bool). Not in Prowlarr.
- `GET wanted/missing?page=1&pageSize=1&monitored=true` → paging resource
  with `totalRecords`. Lidarr counts albums, Sonarr episodes, Radarr movies.
- `GET diskspace` → `DiskSpaceResource[]`: `path`, `label`, `freeSpace`,
  `totalSpace` (bytes). Pseudo file systems can report zero total space. Not
  in Prowlarr.
- Prowlarr: `GET indexer` → `IndexerResource[]` with `enable` (bool);
  `GET indexerstatus` → `IndexerStatusResource[]`, which lists only indexers
  currently disabled after failures (`disabledTill`).

## Seerr, Jellyseerr, Overseerr

**Sources.**

- Seerr: <https://github.com/seerr-team/seerr> and its `seerr-api.yml`
  (<https://github.com/seerr-team/seerr/blob/develop/seerr-api.yml>)
- Jellyseerr 2.7.3: <https://github.com/seerr-team/seerr/blob/v2.7.3/jellyseerr-api.yml>
- Overseerr: <https://github.com/sct/overseerr/blob/develop/overseerr-api.yml>
- Merger announcement: <https://docs.seerr.dev/blog/seerr-release/>

**Findings.**

- Overseerr is archived (last release v1.35.0). Jellyseerr was renamed Seerr
  (`seerr-team/seerr`), which merged both projects.
- All three: base path `/api/v1`, `X-Api-Key` header.
- `GET /status` (no authentication): `version`, `commitTag`,
  `updateAvailable` and `commitsBehind` (in Seerr only when its version check
  is on), `restartRequired`.
- `GET /request/count` (authenticated): `total`, `movie`, `tv`, `pending`,
  `approved`, `declined`, `processing`, `available`; Seerr adds `completed`.
- `GET /issue/count`: `total`, `video`, `audio`, `subtitles`, `others`,
  `open`, `closed`.

## SABnzbd

**Sources.** API documentation for 5.3:
<https://sabnzbd.org/wiki/configuration/5.3/api>; source at 5.2.0:
<https://github.com/sabnzbd/sabnzbd/blob/5.2.0/sabnzbd/api.py>,
<https://github.com/sabnzbd/sabnzbd/blob/5.2.0/sabnzbd/nzbqueue.py>,
<https://github.com/sabnzbd/sabnzbd/blob/5.2.0/sabnzbd/interface.py>.

**Findings.**

- `GET /api?mode=queue&output=json&apikey=…&limit=1` returns `{"queue": {…}}`
  with `version`, `paused` (bool), `status`, `kbpersec` (KiB/s, string),
  `mbleft` and `mb` (MiB, strings, paused jobs excluded), `noofslots` (all
  jobs), `noofslots_total` (non-paused jobs only). No upload rate.
- A wrong key answers `403` with a plain-text body; other errors are
  `{"status": false, "error": "…"}` with HTTP 200.
- Requests by host name must match `host_whitelist`
  (<https://sabnzbd.org/hostname-check>).

## NZBGet

**Sources.** nzbgetcom fork, v26.3:
<https://github.com/nzbgetcom/nzbget/blob/v26.3/docs/api/API.md>,
<https://github.com/nzbgetcom/nzbget/blob/develop/docs/api/STATUS.md>,
<https://github.com/nzbgetcom/nzbget/blob/develop/docs/api/LISTGROUPS.md>,
<https://github.com/nzbgetcom/nzbget/blob/develop/docs/api/VERSION.md>,
<https://nzbget.com/documentation/api/>.

**Findings.**

- JSON-RPC over `POST /jsonrpc` with HTTP Basic authentication. Response
  `{"version": "1.1", "id": …, "result": …}` or `"error": {name, code,
  message}`. Wrong credentials answer 401.
- `version` → string. `status` → `DownloadRateLo/Hi` (24.2+),
  `DownloadRate`, `RemainingSizeLo/Hi`, `RemainingSizeMB`, `DownloadPaused`,
  `ServerStandBy` and more. `listgroups(0)` → queue entries with `Status`
  (`QUEUED`, `PAUSED`, `DOWNLOADING`, `FETCHING`, `PP_*`, …).
- The restricted user (`RestrictedUsername`) can read but not control.

## qBittorrent

**Sources.** <https://github.com/qbittorrent/qBittorrent/wiki/WebUI-API-(qBittorrent-5.0)>,
<https://github.com/qbittorrent/qBittorrent/blob/master/WebAPI_Changelog.md>,
source at release-5.3.1: `src/webui/api/authcontroller.cpp`,
`transfercontroller.cpp`, `torrentscontroller.cpp`,
`src/webui/webapplication.cpp`, `src/base/torrentfilter.cpp`,
`src/base/utils/apikey.cpp` under
<https://github.com/qbittorrent/qBittorrent/blob/release-5.3.1/>.

**Findings.**

- Login: `POST /api/v2/auth/login` (form `username`, `password`). Before 5.2:
  200 with `Ok.` or `Fails.`; from 5.2.0: 204 on success, 401 on failure. 403
  when the address is banned after failed logins. Session cookie `SID` (or
  `QBT_SID_<port>` in newer builds).
- API keys (5.2.0+, prefix `qbt_`) are sent as `Authorization: Bearer`.
- Requests with a `Referer` or `Origin` that does not match are refused; host
  header validation can answer 401 behind remapped ports.
- `GET /api/v2/app/version` → plain text such as `v5.3.1`.
- `GET /api/v2/transfer/info` → `dl_info_speed`, `up_info_speed` (bytes/s),
  `connection_status` (`connected`, `firewalled`, `disconnected`).
- `GET /api/v2/torrents/count` (4.6.1+) → plain-text number.
- `GET /api/v2/torrents/info?filter=…`; 5.x filters include `downloading`,
  `errored`, `stopped` and others (`paused` became `stopped`). States include
  `downloading`, `stalledDL`, `metaDL`, `forcedMetaDL`, `forcedDL`,
  `stoppedDL` (5.x) / `pausedDL` (4.x), `error`, `missingFiles`.

## Transmission

**Sources.** <https://github.com/transmission/transmission/blob/main/docs/rpc-spec.md>
(and the 4.0.6 and 4.1.5 tags), `libtransmission/rpc-server.cc`,
`libtransmission/rpcimpl.cc`, `libtransmission/api-compat.cc`.

**Findings.**

- `POST /transmission/rpc` (path configurable with `rpc-url`). The first
  request answers 409 with `X-Transmission-Session-Id`; repeat with that
  header. 401 for bad credentials, 403 for addresses outside `rpc-whitelist`.
- 4.1.0 (RPC version 6.0.0) speaks JSON-RPC 2.0 with snake_case method and
  field names (`session_stats`, `torrent_count`) and announces itself with
  `X-Transmission-Rpc-Version` on the 409. The legacy format (`session-stats`,
  `torrentCount`) still works but is deprecated.
- `session-stats`: `torrentCount`, `downloadSpeed`, `uploadSpeed` (bytes/s),
  plus active and paused torrent counts; snake_case (`torrent_count`,
  `download_speed`, `upload_speed`) in JSON-RPC mode.
- `torrent-get` with `fields: [status, error]`: status 0 stopped, 4
  downloading, 6 seeding (others are check and queue states); `error` non-zero
  on error.

## Uptime Kuma

**Sources.** <https://github.com/louislam/uptime-kuma/wiki/Prometheus-Integration>,
<https://github.com/louislam/uptime-kuma/wiki/Prometheus-API-Keys>,
<https://github.com/louislam/uptime-kuma/wiki/Migration-From-v2-To-v3>,
<https://github.com/louislam/uptime-kuma/wiki/Status-Page>, source at 2.5.13:
`server/prometheus.js`, `server/auth.js`,
`server/routers/status-page-router.js` under
<https://github.com/louislam/uptime-kuma/tree/2.5.13/server>.

**Findings.**

- `GET /metrics` with HTTP Basic, the API key as password (any user name).
  `monitor_status` per monitor: 1 up, 0 down, 2 pending, 3 maintenance. Labels
  include `monitor_name`, `monitor_type` (`group` for groups) and, from 2.0,
  `monitor_id`. Paused monitors have no series.
- Uptime Kuma 3 requires the Prometheus API to be enabled (404 otherwise).
- `GET /api/status-page/heartbeat/{slug}` (no authentication) returns
  `heartbeatList` per monitor, oldest first. Used by Uptime Kuma's status
  pages but not documented as a public API.
- There is no other documented read API (the app uses Socket.IO).

## Cloudflare Tunnel

**Sources.**
<https://developers.cloudflare.com/api/resources/zero_trust/subresources/tunnels/subresources/cloudflared/methods/get/>,
<https://developers.cloudflare.com/api/resources/zero_trust/subresources/tunnels/subresources/cloudflared/subresources/connections/methods/get/>,
<https://developers.cloudflare.com/fundamentals/api/reference/limits/>,
<https://developers.cloudflare.com/fundamentals/api/get-started/account-owned-tokens/>.

**Findings.**

- `GET /client/v4/accounts/{account_id}/cfd_tunnel/{tunnel_id}` → `status`:
  `healthy`, `degraded`, `down`, `inactive`.
- `GET …/cfd_tunnel/{tunnel_id}/connections` → connectors, each with
  `conns[]` (edge connections).
- Bearer API token with Account > Cloudflare Tunnel > Read. Responses use the
  envelope `{success, errors, messages, result}`.
- Rate limit: 1,200 requests per 5 minutes per user.

## S3-compatible storage (not implemented)

**Sources.** <https://docs.aws.amazon.com/AmazonS3/latest/API/API_HeadBucket.html>,
<https://docs.aws.amazon.com/AmazonS3/latest/API/API_ListObjectsV2.html>,
<https://docs.aws.amazon.com/AmazonS3/latest/userguide/cloudwatch-monitoring.html>,
<https://docs.aws.amazon.com/IAM/latest/UserGuide/reference_sigv-create-signed-request.html>.

**Findings.** `HeadBucket` returns only a status code (no body, so no reason
on failure). Bucket size and object count need a full `ListObjectsV2` walk
(1,000 keys per request) or CloudWatch storage metrics, which are AWS-only and
updated daily. Every request needs SigV4 signing. Not worth implementing for a
reachable or not answer.

## Prometheus text format

**Source.** <https://prometheus.io/docs/instrumenting/exposition_formats/#text-based-format>.
Used by Waywatch's own `/metrics` writer and by the Uptime Kuma parser
(`internal/promtext`).
