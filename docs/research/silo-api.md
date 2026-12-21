# Silo media server: API research for Waywatch

Researched 2026-12-14 from source. Everything below comes from reading the code and committed
contract files of `github.com/Silo-Server/silo-server` at commit
`8e36c6bc6cb9520caf3571298eb342cf3e4df6d5` (2026-12-14 16:09 -0500, HEAD of `main` when cloned).
No Silo code was built or run, and nothing was checked against a live server.
A recheck on 2026-12-18 (HEAD `cdb2cc736016bf3fc5ee5f8b58459b3f8c6f6e0f`) found still no
releases or tags and Docker Compose as the only documented install, so Silo could not be
run for live verification ([live-verification.md](live-verification.md#silo)).

**Citations.** `path:Lx-Ly` is a path inside that repository at that commit. To open one on
GitHub, use
`https://github.com/Silo-Server/silo-server/blob/8e36c6bc6cb9520caf3571298eb342cf3e4df6d5/<path>#L<x>-L<y>`.
"OpenAPI `opId`" means the operation with that `operationId` in
`contracts/api/v2/openapi.json`. That file is generated from the Go types, CI checks that it
matches them, and the server serves the same bytes at `/api/v2/openapi.json`
(`docs/architecture/api-contract.md`, section "Source of truth"). For field names and types it is
the most authoritative artifact. Each operation carries `x-silo-class` (its auth class) and, when
relevant, `x-silo-permission` or `x-silo-raw-protocol`.

**UNVERIFIED** marks anything not confirmed in code.

---

## 1. What Silo is

| Topic | Finding | Source |
|---|---|---|
| Product | Self-hosted media server for films, series, audiobooks, ebooks, podcasts and manga. The 1.0 scope covers only movies and series; books are beta. | `README.md` (top, "1.0 release scope") |
| Language and runtime | Go backend (module `github.com/Silo-Server/silo-server`, `go 1.27.5`) with a React 19 web UI. Requires PostgreSQL (with pgvector) and Redis; Meilisearch is optional. Deployed as a Docker "omnibus" image. | `go.mod:1-3`, `README.md` badges and Quick start |
| HTTP stack | chi router, with the native v2 API built on Huma v2 (`github.com/danielgtaylor/huma/v2 v2.38.0`) | `go.mod`, `docs/architecture/api-contract.md` "Decision" |
| **License** | **`AGPL-3.0-or-later`**, plus an additional permission under AGPL section 7 to link with OS-vendor "Platform Libraries". `LICENSE` contains the GNU AGPL v3 text. The "or later" comes from `PLATFORM-EXCEPTION.md` ("version 3 or (at your option) any later version"), the README, `TRADEMARK.md` and `CONTRIBUTING.md`. GitHub's license detection reports `agpl-3.0`. Source files carry no SPDX headers (none found). | `LICENSE:1-2`, `PLATFORM-EXCEPTION.md:1-16`, `README.md:200-212`, `CONTRIBUTING.md:567-575`, `TRADEMARK.md:1-5` |
| Trademark | The "Silo" name and logo are trademarks of Silo Media L.L.C. and are not covered by the AGPL. Referential use such as "compatible with Silo" is permitted. | `README.md:207-212`, `TRADEMARK.md` |
| Releases | **None.** The repository has 0 git tags and `gh release list` returns nothing. `docs/release-versioning.md` says "There is no historical Silo release series yet: the repository has no release tags". Default-branch container images are tagged `build-N`, `latest` and the full commit SHA. Build numbers are explicitly "not release versions". The latest `build-N` number was not determined because the GHCR API needs a token. | `docs/release-versioning.md:1-60` |
| Cadence and maturity | Pre-release; the README warns "APIs, configuration, and database migrations may change before the first stable release". The repo was created 2026-05-23 (first commit 2026-05-22). There are 5,612 commits, roughly 1,500 per month in Oct-Nov 2026, and 1,299 in the 30 days before research. The repo has 1,397 stars and is not archived. The `/api/v2` contract is "accepted for Silo 1.0; implemented, not yet locked". `/api/v1` is retired and answers with a tombstone, except the `/api/v1/health` and `/api/v1/ready` probes. | `README.md` warning, `git log`, `gh repo view`, `docs/architecture/api-contract.md:3-4` |
| Website | `https://siloserver.org/` (marketing pages plus the user manual at `/docs`) returns 200. The documented public contract alias `https://siloserver.org/api/v2/openapi.json` returns **403**; the contract doc calls publishing it "a post-1.0 follow-up". | HTTP probe; `docs/architecture/api-contract.md` "Source of truth" |

**Licensing implication for Waywatch.** Silo is copyleft (AGPL). Do not copy Silo source,
including its Go DTO definitions with their `doc:` strings, or its fixtures into Waywatch unless
Waywatch is AGPL-compatible. Writing a client against the HTTP API, and hand-written structs that
mirror the JSON field names, is ordinary interoperability. This report and the fixtures are
written from scratch, and the fixtures use invented values.

---

## 2. API surfaces

Silo has three client-facing HTTP surfaces:

1. **The native API, `/api/v2`.** It runs on the main listener, which uses container port 8080 by
   default (`server.listen` default `:8080`, `internal/config/db_loader.go:156`). The default
   Compose file maps host port 8090 to it (`docker-compose.yml:77`).
2. **The Jellyfin compatibility API ("jellycompat").** It runs on its own listener, default
   `:8096` (`internal/config/db_loader.go:454-462`; `docker-compose.yml:78`; `Dockerfile:196`).
   It is enabled by default (`jellyfinCompatEnabledOrLegacyDefault`,
   `internal/config/db_loader.go:61-70`).
3. **An Audiobookshelf compatibility API** (beta) on its own listener, default `:13378`
   (`internal/config/db_loader.go:444-451`). It is not relevant to Waywatch.

### 2a. What the compatibility API is compatible with

- **Jellyfin.** `docs/jellycompat-api.md:1-9`: "a supported subset of the Jellyfin protocol ...
  The reference contract is Jellyfin 12.1". `/System/Info` and `/System/Info/Public` report the
  configured emulated version, which is `12.1.0` on new installs
  (`DefaultJellyfinCompatEmulatedServerVersion = "12.1.0"`, `internal/config/config.go:566`).
  Servers set up before migration `20260923181531` keep `10.11.6` or whatever the admin set
  (`docs/jellycompat-api.md:1243-1250`).
  - The Jellyfin version numbers are Silo's own claims. Whether Jellyfin 12.x exists upstream was
    not independently verified (**UNVERIFIED**).
- **Emby only incidentally.** The README calls it a "Jellyfin/Emby-compatible API". In code, the
  compat router strips a leading `/emby` or `/jellyfin` path segment
  (`internal/jellycompat/path_normalization.go:113-126`) and accepts the `X-Emby-Authorization`,
  `X-Emby-Token` and `X-Mediabrowser-Token` headers (`internal/jellycompat/router.go:59-67`). No
  separate Emby contract or Emby version emulation exists; it identifies itself as Jellyfin.
- **It impersonates Jellyfin.** `ProductName` is hard-coded to `"Jellyfin Server"`, and
  `/System/Ping` returns `"Jellyfin Server"` (`internal/jellycompat/handlers_system.go:51-53`,
  `:120-131`).

**How complete compat is for monitoring: effectively unusable.**

| Monitoring need | Compat behavior | Source |
|---|---|---|
| `GET /Sessions` (all live sessions) | Returns **only the plays owned by the calling token** (`ListActiveForToken`), not server-wide sessions. `controllableByUserId` returns `[]`. No `TranscodingInfo` and no `RemoteEndPoint` are emitted. `PlayState` has `PositionTicks`, `IsPaused` and `PlayMethod` (`DirectPlay`/`DirectStream`/`Transcode`). | `internal/jellycompat/handlers_sessions.go:26-58, 71-160` |
| `GET /Users` (all users) | Returns **only the caller's own user** as a one-element list ("listing all users would leak identities across households"). | `internal/jellycompat/handlers_auth.go:440-459` |
| Session commands (`/Sessions/{id}/Playing/Stop`, `/Message`) | Not routed | Route list `internal/jellycompat/testdata/media_routes.txt` (no such routes) |
| Activity log, scheduled tasks, `/Devices` | Not routed. The doc says "`/Devices`, `/Playlists`, and SyncPlay group operations are not served". | `media_routes.txt`; `docs/jellycompat-api.md:1256-1258` |
| `/Items/Counts`, `/Library/VirtualFolders` | Routed, but scoped to what the caller can see | `media_routes.txt:22,47`; `internal/jellycompat/handlers_items.go:1187-1200` |
| WebSocket `/socket` | Routed (Jellyfin-style socket). Not analysed in depth; it is the caller's own client socket, not an admin feed (**UNVERIFIED** in detail). | `media_routes.txt:167`; `docs/realtime-api.md:28-31` |
| Auth | `AuthenticateByName` and Quick Connect. `sa_` API keys are accepted, but **scoped keys are refused** on compat. | `docs/jellycompat-api.md:1026-1060`; `docs/api-keys-api.md:207-208` |

Conclusion: Waywatch's existing Jellyfin provider would connect to a Silo compat port but would
see only its own playback and its own user. Monitor Silo through the native API.

### 2b. Native API: base path, versioning, auth

- **Base path:** `/api/v2` (`const Prefix = "/api/v2"`, `internal/apiv2/router.go:48`;
  `const APIMajor = 2`, `:55`).
- **Versioning:** one major version, carried in the path. `GET /api/v2/system/info` returns
  `api_major: 2` and a `contract_digest` (SHA-256 of the served OpenAPI). Features are discovered
  through per-domain `.../capabilities` documents. The server docs say never to feature-detect on
  `server_version` (`internal/apiv2/system.go:16-28`). `/api/v1` is retired
  (`docs/architecture/api-contract.md:3-16`).
- **Errors:** RFC 9457 Problem Details (`application/problem+json`). `type` URIs start with
  `https://siloserver.org/docs/api/v2/problems/` (`internal/apiv2/problem.go:23`, `:139`,
  `:233-251`).
- **Pagination:** `{"items":[...],"page":{"has_more":bool,"next_cursor"?:string}}` with opaque
  cursors bound to the operation, caller and filters (see the schemas below).
- **IDs:** every native identifier is a JSON **string**. Account IDs are numeric strings. Session
  IDs are UUIDv4 (`internal/playback/session.go:760`). Profile IDs are UUIDs
  (`internal/userdb/profiles.go:37`, `internal/userdb/helpers.go:9-12`).
- **Timestamps:** RFC 3339 UTC with millisecond precision.

**Auth scheme.** There is one OpenAPI security scheme, `bearerAuth` (HTTP bearer). It accepts
either a login-session JWT access token or an API key, sent as `Authorization: Bearer sa_...`
(`components.securitySchemes.bearerAuth` in `openapi.json`; `docs/api-keys-api.md:6-11`).

Each operation declares an auth class (`internal/apiv2/registry.go:21-43`; `x-silo-class` in the
OpenAPI):

| Class | Meaning |
|---|---|
| `public` | No auth |
| `authenticated` | Valid token or key, then the rate limiter |
| `profile_scoped` | Authenticated, plus an `X-Profile-Id` (and `X-Profile-Token` when the profile has a PIN) |
| `acting_admin` | Authenticated with the **admin role**. A declared `X-Profile-Id` must be the primary profile; an absent one is accepted. |
| `permission_gated` | Authenticated, plus one named permission |

**API keys** (`docs/api-keys-api.md`; `internal/auth/api_key_scopes.go`):

- **Format and lifetime.** Keys are `sa_`-prefixed. A key never expires. It acts as the account
  that owns it, so admin routes need a key owned by an admin account.
- **Creation by an admin.** `POST /api/v2/admin/api-keys` (`createAdminAPIKey`, `acting_admin`)
  takes body `{"label": string (required), "scopes"?: [string], "user_id"?: string}` and returns
  **201** with `AdminAPIKeyCreated` {`id`, `key`, `label`, `user_id`, `profile_id`, `scopes`,
  `rate_tier`, `created_at`}. The full key appears only in this response
  (`docs/api-keys-api.md:84-107`; `internal/apiv2/admin_api_keys.go:69`).
- **Personal creation.** `POST /api/v2/api-keys` (`createPersonalAPIKey`) **requires a JWT
  login session**; API-key credentials get 403. While `auth.user_api_keys` is off (the default),
  creation needs an admin account acting through its primary profile
  (`docs/api-keys-api.md:123-163`).
- **Scopes.** An unscoped key reaches everything its owner can. A scoped key is an allowlist and
  gets 403 everywhere else. Scope catalog: `internal/auth/api_key_scopes.go:13-72, 94-145`.
  Route allowlists: `internal/api/middleware/api_key_scopes.go:46-175`. Scopes relevant to
  Waywatch:
  - **`admin:monitor:read`** is described as "read-only server monitoring for an outside tool"
    (`internal/auth/api_key_scopes.go:30-36`; route list
    `internal/api/middleware/api_key_scopes.go:127-163`; doc `docs/api-keys-api.md:248-300`).
    - It needs an admin-owned key.
    - It admits `GET` on: `/admin/sessions` (plus `capabilities`, `command-capabilities` and
      `summary`), `/events/capabilities`, `/admin/playback-history` (plus `capabilities` and
      `/{session_id}`), `/admin/insights/*`, and
      `/admin/stats/{timeseries,playback-activity,top-activity,downloads}`.
    - It also admits `/admin/users`, `/admin/users/capabilities`, `/admin/users/{id}`, and
      `/admin/users/{id}/{profiles,devices,ips,downloads,downloads/summary,watch-summary}`.
    - It also admits `/admin/devices` (plus `capabilities`), `/admin/ips`, several
      `/admin/downloads/*` reads, `/admin/system/resources` (plus `capabilities`),
      `/admin/nodes/summary`, `/admin/nodes/capabilities`, `/admin/server/status`,
      `/admin/catalog/{items,capabilities}`, the `/admin/requests*` reads and
      `/admin/issues/counts`.
    - It admits exactly one write, `POST /events/ws-ticket`.
    - With a scoped key, stats and insights reads ignore `?refresh` and answer from the shared
      cache. `/admin/system/resources` omits disk `path` for scoped keys.
  - **`admin:sessions:control`** admits `POST /admin/sessions/{id}/{pause,resume,stop,message,terminate}`
    and `GET /admin/sessions/command-capabilities`
    (`internal/api/middleware/api_key_scopes.go:167-170`).
  - `admin:sessions:summary:read` is a narrower read of the session summary only.
  - `admin:catalog:paths` lets the catalog listing include file paths.
- **What `admin:monitor:read` does not cover.** Each of these needs an **unscoped** admin key:
  - `GET /api/v2/libraries` (library list)
  - `GET /api/v2/admin/stats` (overall totals)
  - `/admin/system/build` and `/admin/system/hw-accel`
  - `/admin/tasks` and `/admin/jobs`
  - `/admin/logs/*`
  - `/admin/node-sessions` and `/admin/nodes`
  - `/catalog/items/{id}`, which is `profile_scoped`
- **Rate limits.** Keys share the owning account's request allowance. Each key has a `rate_tier`
  of `standard` or `elevated` (`docs/api-keys-api.md:41-45, 114`).

Recommended Waywatch setup: an admin creates an API key with scopes
`["admin:monitor:read"]`, plus `admin:sessions:control` if kill or message is wanted. An unscoped
admin key is needed only for libraries, overall stats, tasks, jobs and build/hardware info.

---

## 3. Native endpoints relevant to monitoring

Field lists come from `contracts/api/v2/openapi.json` component schemas, cross-checked against the
Go structs cited. `?` marks an optional (omitted-when-empty) field, and `T|null` marks a nullable
one. Every endpoint is a `GET` unless stated otherwise.

### 3.1 Server info, version, health

| Endpoint | Auth | Response |
|---|---|---|
| `GET /api/v2/system/info` (`getSystemInfo`) | **public** | `SystemInfo` (`internal/apiv2/system.go:22-35`, registered at `:71-83`) |
| `GET /api/v2/system/identity` (`getServerIdentity`) | **public** | `ServerIdentity` {`server_id`: string}, a stable deployment UUID (`internal/apiv2/system_identity.go:50-52`, registered at `:164`) |
| `GET /api/v2/system/setup` (`getSetupStatus`) | public | {`needs_setup`: bool, `wizard_completed`: bool} (`internal/apiv2/system.go:59-64`) |
| `GET /api/v1/health` | public (kept from v1) | {`status`:"ok", `server_name`?: string, `server_id`?: string}. Liveness only; checks no dependencies. (`internal/api/handlers/health.go:37-41, 90-98`; route in `contracts/api/v2/route-inventory.json`) |
| `GET /api/v1/ready` | public | {`status`: `ok`/`degraded`/`error`/`shutting_down`, `postgres`?, `s3`?, `artwork`?: bool}. Returns 503 when Postgres is down or the server is shutting down. (`internal/api/handlers/health.go:43-66, 147-189`) |
| `GET /api/v2/admin/server/status` (`getAdminServerStatus`) | acting_admin; in monitor scope | `AdminServerStatus` (`internal/apiv2/admin_server_status.go:30`) |
| `GET /api/v2/admin/system/build` (`getAdminBuildInfo`) | acting_admin; **not** in monitor scope | `AdminBuildInfo` {`available`: bool, `build_number`: int64, `built_at`?: date-time, `dirty`: bool, `display`: string, `revision`: string, `vcs_time`?: date-time} (`internal/apiv2/admin_system.go:16`) |
| `GET /api/v2/admin/system/resources` (`getAdminSystemResources`) | acting_admin; in monitor scope | `AdminSystemResources` (`internal/apiv2/admin_system.go:26`) |

`SystemInfo` fields:

- `server_version`: string. The first 8 characters of the git revision, with `+dirty` appended
  for a modified tree, or `"unavailable"` (`internal/buildinfo/buildinfo.go:107-130`).
- `api_major`: int64 (2).
- `contract_digest`: string, 64 hex characters.
- `links`: {`openapi`: string, `capabilities`: string, `identity`: string}.
- `request_origin`?: string.

`AdminServerStatus` fields:

- `started_at`: date-time.
- `health`: {`errors_24h`, `warnings_24h`: int64, and `postgres` and `redis`, each
  {`configured`: bool, `ok`?: bool, `latency_ms`?: number}}.
- `restart_required`: bool, with `restart_required_at`?, `restart_required_reason`? and
  `restart_required_reasons`?.
- `restart_requested`: bool, with `restart_requested_at`?.
- `restart_mark_count`: int64.
- `artwork_storage`: {`backend`?, `locked`, `private_locked`, `status_known`}.

`AdminSystemResources` fields:

- `available`: bool, `stale`: bool, `sampled_at`?: date-time.
- `system`?: {`cores`, `cpu_pct`, `load1`, `mem_used_mb`, `mem_total_mb`, `net_rx_bps`,
  `net_tx_bps`, `disks`: [...]}.
- `gpu`: [{`device`, `vendor`?, `sessions`, `render_busy_pct`?, `video_busy_pct`?,
  `total_busy_pct`?, `vram_used_mb`?, `vram_total_mb`?, `source`}].
- `attribution`?: {...}.

### 3.2 Active sessions (now playing)

`GET /api/v2/admin/sessions` (`listAdminPlaybackSessions`): acting_admin, in monitor scope.

- Query: `limit` (default 50, max 200), `cursor`, `user_id`, `include_egress` (bool; send it only
  when the capabilities report `egress: true`).
- Response: `CollectionAdminPlaybackSession`, which is `{items: [AdminPlaybackSession], page?}`.
- Go struct: `internal/apiv2/admin_sessions.go:35-111`. Mapping: `:130-215`. Registration:
  `:262-343` (class `ClassActingAdmin` at `:267`).
- Rows are "observations" and confer no control authority.

`AdminPlaybackSession`. The required fields (from the OpenAPI `required` list) are marked **R**.

| Field | Type | Notes |
|---|---|---|
| `session_id` **R** | string | UUID |
| `user_id` **R** | string | Account ID |
| `username` **R** | string | |
| `profile_id` **R** | string | |
| `profile_name`? | string | |
| `media_file_id` **R** | string | File actually playing |
| `requested_media_file_id` **R** | string | |
| `media_item_id`? | string | Catalog content ID (the episode, for episodes) |
| `media_title` **R** | string | Empty if the item is gone |
| `media_type` **R** | string | `episode` or a catalog type |
| `series_title`?, `season_number`?, `episode_number`? | string, int64, int64 | Episodes only |
| `poster_url`? | string (uri-reference) | Signed server-relative `getArtwork`/`getItemPoster` path |
| `play_method` **R** | string | Raw method: `direct`, `remux` or `transcode` (`internal/playback/resolver.go:14-20`) |
| `effective_play_method`? | string | `direct`, `remux`, `direct_stream` (copied video, converted audio) or `transcode` |
| `video_decision`?, `audio_decision`? | string | `direct`, `remux` or `transcode` (`internal/api/handlers/playback_sessions.go:589-611`) |
| `reporting_node` **R** | string | API node identity |
| `node_display_name`? | string | |
| `file_duration` **R** | int64\|null | Seconds |
| `started_at` **R**, `updated_at` **R** | date-time | |
| `position_seconds` **R** | number | |
| `position_updated_at`? | date-time | Passed through as `Session.PositionAt` (Waywatch does not extrapolate) |
| `is_paused` **R** | bool | |
| `has_playback_control` **R** | bool | |
| `client_ip`? | string | Remote address |
| `stream_location` **R** | `local` \| `remote` | |
| `client_name`?, `client_version`?, `client_build`?, `client_channel`?, `client_label`?, `client_label_full`?, `client_user_agent`? | string | |
| `device_id`? | string | From `X-Silo-Device-Id`, or the Jellyfin `DeviceId` |
| `device_platform`? | string | From `X-Silo-Device-Platform`; never set on Jellyfin plays |
| `is_jellyfin_client`? | bool | Omitted when false |
| `audio_track_index` **R** | int64 | |
| `transcode_audio` **R** | bool | |
| `stream_bitrate_kbps` **R**, `target_bitrate_kbps` **R**, `source_bitrate_kbps` **R** | int64\|null | |
| `target_resolution`?, `target_video_codec`?, `target_audio_codec`? | string | |
| `target_audio_channels`? | int64 | |
| `transcode_hw_accel`? | string | Backend name. History docs list `vaapi`, `qsv`, `nvenc`, `videotoolbox` and `none`. |
| `tone_map_mode`? | string | `hardware` or `software` (`internal/api/handlers/playback_session_features.go:52-53`) |
| `output_container`? | string | `fmp4`, `mpegts`, or the source container for direct play |
| `output_protocol`? | string | `hls` or `http` |
| `source_container`?, `source_video_codec`?, `source_video_resolution`? | string | Resolution is a size class such as `2160p` |
| `source_video_height`? | int64 | |
| `source_audio_codec`?, `source_audio_language`?, `source_audio_title`?, `source_audio_layout`? | string | |
| `source_audio_channels` **R** | int64\|null | |
| `requested_video_codec`?, `requested_video_resolution`? | string | |
| `adaptation_reasons`? | [string] | The **transcode reasons**. Vocabulary (`internal/playback/adaptation_reasons_v3.go:10-74`), in reporting order: `video_codec_unsupported`, `video_capability_unconfirmed`, `dynamic_range_unsupported`, `resolution_limit`, `bandwidth_limit`, `buffering`, `bandwidth_cap`, `server_bitrate_limit`, `quality_selected`, `subtitle_burn_in`, `direct_play_failed`, `audio_codec_unsupported`, `audio_channels_unsupported`, `device_workaround`, `audio_track_selection`, `container_unsupported`, `subtitle_unsupported`. Absent for direct play and for Jellyfin-protocol sessions. |
| `routing_network_provider`? | string | |
| `routing_workload`?, `routing_execution`?, `routing_egress`? | string | |
| `routing_execution_node_id`?, `routing_execution_node_name`?, `routing_egress_node_id`?, `routing_egress_node_name`? | string | Remote transcode or proxy nodes |
| `subtitle` **R** | object\|null | {`track_id`, `language`\|null, `codec`\|null, `format`\|null, `source`: `embedded`/`external`/`downloaded`, `delivery`: `burn_in`/`embedded`/`hls_rendition`/`sidecar`, `forced`, `hearing_impaired`} (`internal/apiv2/playback_session_subtitle.go:9-18`). Null for Jellyfin-protocol sessions. |
| `lifecycle_seq`? | int64 | Orders the session against realtime events |
| `egress`? | {`bytes`: int64, `measured_at`: date-time, `series`: string} | Only with `include_egress=true` |

Related endpoints:

- **`GET /api/v2/admin/sessions/capabilities`.** Booleans that say which of the optional fields
  rows may carry. It also lists `effective_play_method_values`, `tone_map_mode_values` and
  `adaptation_reason_values`, plus `lifecycle_events` (true when the realtime session events
  exist), `egress`, `state` and `revision` (`internal/apiv2/admin_sessions.go:233-301`).
- **`GET /api/v2/admin/sessions/summary`.** `{count, items:[{user_id, media_title, media_type,
  series_title?, season_number?, episode_number?, is_paused}]}`. Query: `user_id`, `limit` 1-100
  (`internal/apiv2/admin_sessions.go:399-417`).
- **`GET /api/v2/admin/node-sessions`.** Redis observations of transcode-node work: `codec_video`,
  `codec_audio`, `hw_accel`, `resolution`, `tone_map_mode`, `node_name`, `node_url` and so on.
  acting_admin, **not** in monitor scope (OpenAPI `listAdminNodeSessions`).

**Not available:** transcode speed, fps, throttle state and transcode progress. No such field
exists on any session schema; the only `speed` property in the whole contract belongs to download
preparation.

### 3.3 Session control

All of these are `POST` and need `acting_admin`. A scoped key needs `admin:sessions:control`.

| Endpoint | Body | Response |
|---|---|---|
| `/api/v2/admin/sessions/{session_id}/stop`, `/pause`, `/resume` | `AdminPlaybackCommandIdentity` {`command_id`: UUID (required), `sequence`: int64 > 0, at most 2^53-1 (required), `deadline_ms`?: 0-10000 (default 3000), `reason`?: string ≤ 1024} | 202 (applied) or 200 (replayed): `AdminPlaybackCommandReceipt` {`command_id`, `sequence`, `outcome`: `applied`/`replayed`, `delivery`: `dispatched`/`fallback_scheduled`/`acknowledged`} |
| `/api/v2/admin/sessions/{session_id}/message` | The same fields plus `message`: string 1-2048 (required) | Same receipt |
| `/api/v2/admin/sessions/{session_id}/terminate` | {`reason`?: string} | `AdminPlaybackTerminateReceipt` {`session_id`, `authority_revoked`, `already_revoked`, `durable_state`: `stopped`, `client_notified`, `delivery`: `dispatched`/`unavailable`/`failed`/`none`, `command_id`?}. Terminate revokes playback authority durably; stop asks the client to stop. |
| `GET /api/v2/admin/sessions/command-capabilities` | | {`available`, `allowed`, `actions`: [string], `sequenced_commands`, `terminate_revokes_authority`, `state`, `revision`} |

Sources: `internal/apiv2/admin_playback_commands.go:16-102`,
`internal/apiv2/admin_playback_terminate.go:29-45`.

`sequence` is client-allocated per session. A command below the latest applied sequence is
refused (OpenAPI description), so Waywatch must keep a monotonic counter per session.

### 3.4 Users and devices

`GET /api/v2/admin/users` (`listAdminUsers`): acting_admin, in monitor scope.

- Query: `limit` (≤ 200), `cursor`, `identity` (exact match on username or email).
- Response: `AdminUserCollection` of `AdminUser`, defined at `internal/apiv2/admin_users.go:34-63`.
- Every field below is present in every response (none are optional); nullable ones are marked
  `|null`.

`AdminUser` fields:

- Identity: `id` (string), `username`, `email` (`""` when none is set), `role`
  (`admin`|`user`), `enabled` (bool), `is_owner` (bool).
- Permissions: `permissions` ([string]).
- Policy overrides, where null means "inherit": `library_ids` ([string]|null),
  `max_playback_quality` (string|null), `max_streams`, `max_transcodes`,
  `max_remote_stream_bitrate_kbps`, `max_local_stream_bitrate_kbps` and `max_profiles`
  (int|null), and `transcode_allowed`, `audio_transcode_allowed`, `download_allowed`,
  `download_transcode_allowed` and `requests_allowed` (bool|null).
- Access group: `access_group_id` (string|null).
- Sign-in state: `password_login`, `password_change_required`, `local_password_allowed` and
  `break_glass` (bool).
- `effective_policy`: the resolved values of the same policy fields, with ints and bools never
  null; `library_ids` null means every library (`internal/apiv2/admin_users.go:16-30`).
- Timestamps: `created_at` and `updated_at` (date-time), `last_active_at` (date-time|null).

Other user and device endpoints:

- `GET /api/v2/admin/users/{id}` returns the same `AdminUser`.
- These per-user reads are all in the monitor scope; their schemas are in the OpenAPI, not
  expanded here:
  - `GET /api/v2/admin/users/{id}/profiles`
  - `/devices`
  - `/ips`
  - `/watch-summary`
  - `/downloads` and `/downloads/summary`
- `GET /api/v2/admin/devices` (`listAdminDevices`, in monitor scope) returns
  `AdminDeviceMetadata` {`device_id`, `device_name`, `device_platform`, `user_id`, `username`,
  `email`, `last_updated`: date-time|null, `profile_count`, `override_count`, `profiles`: [...]}
  (`internal/apiv2/admin_devices.go:26`).

Users are login accounts. Each account holds household **profiles**, and sessions and history name
both a `user_id` and a `profile_id`. Waywatch's "user" model needs to decide whether it tracks
accounts, profiles, or both.

### 3.5 Libraries and item counts

| Endpoint | Auth | Notes |
|---|---|---|
| `GET /api/v2/libraries` (`listLibraries`) | acting_admin; **not** in monitor scope | `Library` {`id`, `name`, `type` (movies/series/mixed/audiobooks/ebooks/podcasts/manga; free-form), `enabled`, `sort_order`, `paths`: [string], `last_scanned_at`?, `poster_url`?, `scan_warning_code`?/`_message`?/`_at`?, `realtime_monitoring`, plus feature flags}. **No item counts.** (`internal/apiv2/libraries.go:26`, registered at `:623`) |
| `GET /api/v2/user/libraries` (`listUserLibraries`) | profile_scoped. The profile header is optional here: without one it answers for the account. Scopes `libraries:read` and `catalog:read`. | `UserLibrary` {`id`, `name`, `type`, `sort_order`, `poster_url`?, `box_sets_enabled`} (`internal/apiv2/user_libraries.go:20`) |
| `GET /api/v2/admin/stats` (`getAdminDashboardStats`) | acting_admin; **not** in monitor scope | Server-wide totals: `active_streams`, `total_movies`, `total_shows`, `total_items`, `total_files`, `total_movie_files`, `total_show_files`, `total_storage_bytes`, `total_users`, `advisory_titles`, `watch_providers`: [...] (`internal/apiv2/admin_dashboard_stats.go:15`, registered at `:56`) |
| `GET /api/v2/admin/insights/library` (`getAdminInsightsLibrary`) | in monitor scope | Per-library coverage for movie and series libraries: `libraries`: [{`library_id`, `name`, `titles`, `played_titles`, `never_started`, `played_share`, `added_titles`}] plus a `summary`. Query `range` (`7d`/`30d`/`90d`/`1y`/`all`/`custom`), `tz`, `library_id` and others. (`internal/apiv2/admin_insights_library.go:23,49`) **This is the only per-library count a monitor-scoped key can read**, and it covers movies and series only. |

### 3.6 Item details, images, recently added

- **`GET /api/v2/admin/catalog/items` (`listAdminCatalogItems`)**, in monitor scope
  (`internal/apiv2/admin_catalog_items.go:39`, registered at `:144`).
  - Lists movies, series and episodes in enabled libraries.
  - Filters: `library_id`, `type`, **`added_after`** (date-time), and `content_ids` (repeatable,
    up to 200).
  - Rows carry `content_id`, `type`, `title`, `year`?, `added_at`, `library_ids`, `series_id`?,
    `series_title`?, `season_number`?, `episode_number`?, `poster_url`?, `genres`?,
    `content_rating`?, `imdb_id`?, `tmdb_id`?, `tvdb_id`?, ratings, and `versions`: [file
    versions].
  - This is the monitor-scope way both to resolve a session's `media_item_id` and to build a
    "recently added" view.
- **`GET /api/v2/catalog/items/{id}` (`getCatalogItem`)** is `profile_scoped`: it needs an
  `X-Profile-Id` and is not reachable by an `admin:monitor:read`-only key.
- **`GET /api/v2/recommendations/recently-added`** is `profile_scoped` and excludes what the
  acting profile has watched. It is not suitable as a server-wide "recently added" feed.
- **Images.** `poster_url` values are signed, server-relative paths to
  `GET /api/v2/artwork/{key}` or `GET /api/v2/item-posters/{content_id}`. Both are `public` raw
  routes (`x-silo-raw-protocol: artwork-image`) and need no bearer token while the signature is
  valid. `docs/images-api.md:7-11, 140-160` gives up to about 4 hours. The exact signature query
  format was not examined (**UNVERIFIED**); treat the URL as opaque and prefix it with the server
  origin.

### 3.7 Playback history and activity

`GET /api/v2/admin/playback-history` (`listAdminPlaybackHistory`): acting_admin, in monitor scope.
Struct: `internal/apiv2/admin_playback_history.go:60-129`. Registration: `:220`.

- Lists finalized attempts across all accounts, newest ended first.
- Query: `limit` (≤ 200), `cursor`, `user_id`, `profile_id`, `media_item_id`, `series_id`,
  `library_id`, `completed` (`all`/`true`/`false`), `ended_after`, `ended_before`,
  `started_after`, `started_before`, `search`, `play_method` (`all`/`direct`/`remux`/`transcode`),
  `device_platform`, `client_name`, `source_video_codec`, `subtitle_burn_in`, `stream_location`
  and `adaptation_reason`.

`AdminPlaybackHistoryEntry` fields, all present on every entry, with nullability shown:

- **Identity.** `session_id`, `user_id`, `username`, `profile_id`, `profile_name`,
  `media_file_id`, `media_item_id`, `media_title`, `media_type`, `series_title`;
  `season_number` and `episode_number` (int|null); `library_id` and `library_name`
  (string|null).
- **Timing and position.** `started_at` and `ended_at` (date-time); `completed` (bool);
  `end_position_seconds` (number); `duration_seconds` (number|null).
- **Watch-time measurement.** `measured` (bool); `played_seconds`, `start_position_seconds` and
  `paused_seconds` (number|null); `measured_since` and `measured_until` (date-time|null).
- **End and ordering.** `end_reason`: one of `stopped`, `terminated`, `expired`, `aborted`,
  `replaced`, or null. `lifecycle_seq`: int|null.
- **Client.** `client_name`, `client_version`, `client_ip`, `device_id` and `device_platform`
  (all string|null); `compat_origin` (bool|null); `is_jellyfin_client` (bool).
- **Stream decision.** `play_method` (string); `video_decision` and `audio_decision` (`direct`,
  `remux`, `transcode`, or null); `adaptation_reasons` ([string]); `stream_location` (`local`,
  `remote`, or null).
- **Source file.** `source_video_codec`, `source_resolution`, `source_video_range_type`,
  `source_container` and `source_audio_codec` (string|null); `source_hdr` (bool|null);
  `source_bitrate_kbps` and `source_audio_channels` (int|null).
- **Delivered output.** `target_video_codec`, `target_audio_codec` and `target_resolution`
  (string|null); `target_audio_channels` and `target_bitrate_kbps` (int|null);
  `transcode_hw_accel` and `tone_map_mode` (string|null); `output_container` and
  `output_protocol` (string|null).
- **Routing.** `route_facts_recorded` (bool); `reporting_node` and `routing_*` (string|null).
- **Subtitle.** `subtitle` (object|null, same shape as on live sessions).

Related endpoints:

- **`GET /api/v2/admin/playback-history/{session_id}`** returns one entry.
- **`GET /api/v2/admin/playback-history/capabilities`** returns flags: `client_identity`,
  `client_ip`, `device_identity`, `end_reason`, `end_reason_values`, `ended_before`,
  `lifecycle_seq`, `rich_filters`, `route_facts`, `series_filter`, `session_detail`,
  `stream_decisions` and `watch_measurement` (`internal/apiv2/admin_playback_history.go:149-165`).
- **Aggregates (monitor scope):** `/admin/stats/{timeseries,playback-activity,top-activity,downloads}`
  and `/admin/insights/{activity,people,devices,bandwidth,titles,titles/{content_id},library,problems,ai}`.
  Their schemas are in the OpenAPI and were not expanded here.
- **Profile history:** `GET /api/v2/history` is the acting profile's own history
  (profile_scoped), not an admin feed.
- **Audit and application logs:** `GET /api/v2/admin/logs/audit` and `/admin/logs/app` exist
  (acting_admin) but are excluded from the monitor scope.

Silo also imports history from Plex, Emby and Jellyfin (`/api/v2/admin/history-imports/*`). That
is not relevant to reading Silo's own history.

### 3.8 Scheduled tasks and jobs

All of these need an **unscoped** admin key; none are in the monitor scope.

- **`GET /api/v2/admin/tasks` (`listAdminTasks`)** returns `AdminTask` {`key`, `name`,
  `description`, `category`: `library`/`metadata`/`system`, `state`: `idle`/`running`/`cancelling`,
  `progress`: number, `started_at`?, `next_run_at`?, `manual_only`, `execution_scope`:
  `process`, `triggers`: [{`type`: `interval`/`daily`/`weekly`/`startup`, `interval_ms`?,
  `time_of_day`?, `day_of_week`?, `max_runtime_ms`?}], `last_execution`?: {`task_key`,
  `started_at`, `completed_at`, `duration_ms`, `status`: `completed`/`failed`/`cancelled`,
  `error_message`?, ...}} (`internal/apiv2/admin_tasks.go:71`, registered at `:165`).
  - Task state is **process-local**; with several API nodes each reports its own.
- **`GET /api/v2/admin/tasks/{key}/history`**, **`/metrics`** and **`/triggers`** add per-task
  detail.
- **`GET /api/v2/admin/jobs` (`listAdminJobs`)** lists retained admin jobs: `AdminTaskJob`
  {`id`, `kind`, `state`, `terminal`, `cancelable`, `created_at`, `started_at`?, `finished_at`?,
  `progress`?: {`current`, `total`, `unit`}, `failure`?: {`type`, `title`, `detail`, `retryable`},
  `library_id`?, `library_name`?, plus many kind-specific results}
  (`internal/apiv2/admin_task_jobs.go:71`, registered at `:111`).

---

## 4. Realtime

**Yes. Silo has a native WebSocket event feed designed for an outside monitor.** Spec:
`docs/realtime-api.md`. Frame types: `internal/events/types.go:8-185`. Socket endpoints:
`internal/apiv2/events_socket.go:30-113`.

Flow for an API key holding `admin:monitor:read`, sent with **no** `X-Profile-Id`
(`docs/realtime-api.md:96-126`):

1. `GET /api/v2/events/capabilities` (authenticated). Returns `schema_version`,
   `subscribe_frame`, `declared_channels`, `subscribe_grace_period_seconds` (5),
   `max_requested_channels` (32), `channels`: [...], `allowed` and `state`.
2. `POST /api/v2/events/ws-ticket` (`createEventsSocketTicket`). Returns {`ticket`: opaque,
   `expires_in`: 30, `max_connection_seconds`: **14400** for API keys (300 for login sessions),
   `protocol`: `"silo.events.v2"`}. The ticket is single-use, consumed atomically through Redis
   `GETDEL`.
3. Open the WebSocket at `GET /api/v2/events/ws`, offering exactly these subprotocols in this
   order: `silo.events.v2`, `silo.ticket.<ticket>`. **Tokens and tickets never go in the URL.**
   Declare channels with a `?channels=` query; a declared connection gets
   `required_action: "none"` (`internal/api/handlers/events_capability.go:8-32`). Any `Origin`
   header, or none, is accepted. The server supports `permessage-deflate`.
4. The server sends `{"type":"hello","schema_version":1,"connection_id":"<ulid>","available_channels":[...],"required_action":"subscribe"|"none"}`.
   - Without `?channels=`, the client must send
     `{"type":"subscribe","request_id"?:"...","channels":["sessions","catalog","downloads"]}`
     within the grace period.
   - The server replies `{"type":"subscribed","request_id"?,"channels":[...],"rejected"?:[{"channel","code","message"}]}`,
     then sends `snapshot` frames `{"type":"snapshot","channel","timestamp","data"}`.
5. Events arrive as `{"type":"event","channel","event","event_id","timestamp","data"}`. Other
   frames are `{"type":"error","code","message"}` and `{"type":"access_changed"}`.

Channels and lifetime:

- **Channels a monitor key may use:** `sessions`, `catalog` and `downloads` only. `jobs`,
  `tasks` and `scans` are refused for keys because they carry paths and payloads
  (`docs/realtime-api.md:112-116`).
- **Lifetime:** at most 4 h per connection. The key is rechecked every 15 s.
- **Close codes:** `4001` `access_changed` (mint a new ticket and reconnect), `4002`
  `credential_invalid` (final: the key was deleted or the account disabled), `4003`
  `lifetime_ended` (reconnect), `4004` `authority_unavailable` (back off and retry), `1008`,
  `1009` (`docs/realtime-api.md:403-432`).

**`sessions` channel events** (`docs/realtime-api.md:263-317`;
`internal/apiv2/admin_playback_lifecycle.go:8-29`; event names at
`internal/api/handlers/playback_lifecycle.go:43-48`):

- `session.started`, `session.paused`, `session.resumed` and `session.stopped`.
  - Their `data` is `AdminPlaybackLifecycleEvent` {`session_id`, `seq`: int64, `at`: instant,
    `state`: `playing`/`paused`/`stopped`, `end_reason`?: string, `session`?:
    `AdminPlaybackSession` (on start, pause and resume; never includes `egress`), `history`?:
    `AdminPlaybackHistoryEntry` (on stop)}.
  - `event_id` is `playback-lifecycle:<seq>`.
- `sessions.replaced`, with `data: null`, is a cue to re-read `GET /admin/sessions`.
- **Position updates are not pushed.** Poll `GET /admin/sessions` for position. Waywatch
  decided not to extrapolate from `position_updated_at`; it uses the timestamp to tell a
  repeated report from a fresh one.
- Delivery is **at most once with no replay.** The documented reconciliation:
  - Re-list on subscribe and after each `sessions.replaced`.
  - Per session, the higher `lifecycle_seq`/`seq` wins.
  - A history entry with `end_reason` is final.
  - A session missing from the list with no history entry yet: poll
    `/admin/playback-history?ended_after=...`.
- `GET /admin/sessions/capabilities` reports `lifecycle_events: true` when the server emits
  these events.

The **`catalog` channel** carries `catalog.item.changed` {`library_id`?, `content_id`, `change`:
`added`/`removed`/`files_changed`/`metadata_updated`}, plus `catalog.library.changed` and others
(`docs/realtime-api.md:209-261`). Re-list `/admin/catalog/items?content_ids=` to get the details.

**Webhooks (outbound):**

- Admin "server channels" (`/api/v2/admin/notifications/server-channels`) and personal webhooks
  carry only new-content and media-request notices. The event flags are `notify_new_movies`,
  `notify_new_episodes`, `notify_new_audiobooks`, `notify_new_ebooks` and
  `notify_request_{submitted,approved,declined,fulfilled}` (OpenAPI
  `createAdminNotificationServerChannel` request body; `docs/notifications-api.md:500-520`).
- Generic webhooks are HMAC-signed and must use HTTPS.
- **No playback start or stop webhook was found.**
- The inbound "webhook-sync" and autoscan webhooks receive Plex/Sonarr/Radarr events; they do not
  emit Silo events.

**SSE:** none found.

---

## 5. Detecting Silo vs Jellyfin or Emby (unauthenticated)

The robust probe is **`GET {base}/api/v2/system/info`**. It is public and needs no auth
(`x-silo-class: public`; `internal/apiv2/system.go:71-76`).

- **Silo** answers 200 JSON with `api_major` (2), a 64-hex `contract_digest`, and
  `links.openapi == "/api/v2/openapi.json"`.
- **Jellyfin and Emby** have no `/api/v2/...` routes. Expect 404, or their web UI fallback; their
  exact behavior was not tested (**UNVERIFIED**).

Corroborating signals:

- `GET /api/v2/system/identity` returns `{"server_id":"<uuid>"}`.
- `GET /api/v1/health` returns `{"status":"ok","server_name"?,"server_id"?}`
  (`internal/api/handlers/health.go:37-41`).
- An unauthenticated `GET /api/v2/admin/sessions` returns `application/problem+json` with a
  `type` that starts with `https://siloserver.org/docs/api/v2/problems/`
  (`internal/apiv2/problem.go:23`, `:139`).
- `GET /api/v2/openapi.json` returns `info.title == "Silo API"`.

**Caveat: the Jellyfin-compat port impersonates Jellyfin.** It is a separate listener (default
8096). `/System/Info/Public` there returns `{"LocalAddress","ServerName","Version":"12.1.0" (or
the configured value),"ProductName":"Jellyfin Server","Id","StartupWizardCompleted"}`
(`internal/jellycompat/handlers_system.go:13-25, 124-131`).

- The compat listener does not route `/api/v2/system/info`; it routes only `/api/v2/artwork/*`
  (`media_routes.txt`).
- So a user who points Waywatch at the compat port looks like a Jellyfin server that sees only
  its own sessions.
- No reliable unauthenticated signal on the compat port was found to tell it apart from real
  Jellyfin. Waywatch should ask for the native URL (default host port 8090 in Compose) and probe
  `/api/v2/system/info` there.

No distinctive response header was identified. The `X-Silo-*` headers found are request headers
that clients send. `X-Request-ID` is returned (`api-contract.md` foundation) but is not
Silo-specific.

---

## 6. Feature availability for Waywatch

| Feature | Native (`admin:monitor:read` key) | Native (unscoped admin key only) | Jellyfin compat | Notes |
|---|---|---|---|---|
| Server identity and version | `/system/info` (public) | `/admin/system/build` (adds `build_number`) | `/System/Info` (fake Jellyfin version) | |
| Health | `/api/v1/health`, `/api/v1/ready` (public); `/admin/server/status` | | | |
| Host CPU, memory, GPU and network | `/admin/system/resources` | | no | |
| Live sessions (all users) | `/admin/sessions` | | **no** (own sessions only) | |
| Position and paused state | yes | | own sessions only | |
| Client, device, IP | yes | | partial, own sessions only | |
| Play method and transcode decision | yes | | own sessions only | |
| Codecs, hardware accel, tone-map, transcode reasons | yes | | no | |
| Transcode speed, fps, progress | **unavailable** | **unavailable** | no | |
| Bandwidth (bytes sent) | `include_egress=true`, when stream telemetry is enabled | | no | |
| Stop, pause, resume, message, terminate | needs `admin:sessions:control` | yes | **no** | |
| Users (accounts) | `/admin/users` | | own user only | Accounts hold multiple profiles |
| Profiles | `/admin/users/{id}/profiles` | | no | |
| Devices | `/admin/devices`, `/admin/users/{id}/devices` | | no | |
| Library list | no | `/libraries` | `/Library/VirtualFolders` (caller-visible) | |
| Item counts | per-library titles via `/admin/insights/library` (movies and series only) | `/admin/stats` totals | `/Items/Counts` (caller-visible) | |
| Item details and posters | `/admin/catalog/items?content_ids=` with signed `poster_url` | `/catalog/items/{id}` needs a profile | caller-scoped | |
| Recently added | `/admin/catalog/items?added_after=` and `catalog` events | | `/Items/Latest` (caller-scoped) | |
| Playback history | `/admin/playback-history` (rich) | | no | |
| Activity stats and insights | `/admin/stats/*`, `/admin/insights/*` | `/admin/stats` | no | |
| Scheduled tasks and jobs | no | `/admin/tasks`, `/admin/jobs` | no | |
| Logs and audit | no | `/admin/logs/*` (plus a log WebSocket for login sessions only) | no | |
| Realtime session events | events WebSocket, `sessions` channel | | no admin feed | |
| Realtime task, job and scan events | no (login sessions only) | no (login sessions only) | no | |
| Outbound playback webhooks | **unavailable** | **unavailable** | no | |

---

## 7. Fixtures

Files in `internal/providers/silo/testdata/`:

- `system_info.synthesized.json`: `SystemInfo`
- `server_identity.synthesized.json`: `ServerIdentity`
- `admin_sessions.synthesized.json`: `CollectionAdminPlaybackSession`. It holds one **direct
  play** movie session and one **transcode** episode session: HEVC 2160p HDR to H.264 1080p,
  VAAPI, hardware tone-mapping, TrueHD 7.1 to AAC 2.0, burned-in PGS subtitle, paused.
- `admin_users.synthesized.json`: `AdminUserCollection`, with one owner admin and one restricted
  user.

These fixtures are **synthesized from the source code, not captured from a live server.** All
IDs, names, IPs (RFC 5737 documentation ranges) and hashes are invented. Each file was validated
against its component schema in `contracts/api/v2/openapi.json`: required properties, types,
enums, and no unknown properties.

The following values are plausible but **UNVERIFIED** against real output:

- `device_platform` strings (`android_tv`, `web`)
- the `reporting_node` format
- `routing_execution`/`routing_egress` values (`local`/`api`, taken from history field examples)
- the `client_label*` formats
- the subtitle codec name `hdmv_pgs_subtitle`
- the `source_audio_layout` strings
- `server_version` (8-character revision format confirmed; the value is invented)

`poster_url` was deliberately left out because the signed path format was not verified.

No fixture was written for the Jellyfin-compat `/Sessions` DTO, because Waywatch should not rely
on that surface.

---

## 8. Not verified / open questions

- The behavior of a live server: nothing here was run or exercised.
- Whether Jellyfin 12.x is a real upstream release; Silo only claims to emulate it.
- How real Jellyfin and Emby respond to `GET /api/v2/system/info`; 404 is expected but was not
  tested.
- The latest published `build-N` container number; the GHCR API needs auth.
- The signature format of the signed artwork URLs.
- The exact contents of the compat `/socket` messages.
- The schemas of `/admin/insights/*`, `/admin/stats/timeseries|playback-activity|top-activity`,
  `/admin/users/{id}/watch-summary|ips|profiles` and `/admin/ips`. They exist in the OpenAPI but
  were not expanded here.
- The contract is "not yet locked" before 1.0. Field additions are expected, and clients are told
  to decode leniently and gate on the capability documents. Re-check
  `contracts/api/v2/openapi.json` before implementing.

---

## 9. Data storage (local database)

Read on 2026-12-21 from `main` of `github.com/Silo-Server/silo-server`, commit
`a12a0d609bc0908f49ae41b0b2cb502a98d132fb` (every link below is pinned to it). Silo is
open source, so the schema and the API handlers were read from source, not inferred.

NOT VERIFIED: nothing was run against a real Silo database or a live PostgreSQL. The SQL
was written from the handlers' own queries and checked only against fakes (see Tests).

### 9.1 Storage and migrations

- Silo stores its data in **PostgreSQL** (pgvector), schema `public`, plus Redis. Migrations
  are goose files: [`migrations/sql/`](https://github.com/Silo-Server/silo-server/tree/a12a0d609bc0908f49ae41b0b2cb502a98d132fb/migrations/sql)
  (836 files; baseline
  [`001_schema.sql`](https://github.com/Silo-Server/silo-server/blob/a12a0d609bc0908f49ae41b0b2cb502a98d132fb/migrations/sql/001_schema.sql),
  later ones are `ALTER`s such as `20260912231314_rename_tables_for_consistency.sql`, which
  renamed `playback_history_admin` to `admin_playback_history`). The tables are named with
  the `public.` prefix in the migrations.
- The Silo adapter reads this database when `Config.LocalDB` is a `postgres://` or
  `postgresql://` URL (`localdb.OpenPostgres`: sessions forced
  `default_transaction_read_only=on`, 30 s statement timeout, two connections at most).
  Any other `LocalDB` value (a SQLite path) does not apply to Silo and is ignored: API only.
  The role in the URL only needs `SELECT` on the tables in 9.3. The URL is never logged.
- Every local read goes through `localdb.Try`: a connection, schema, query, scan or
  unexpected-value failure logs one warning a minute (without the URL) and the API read
  runs instead. The handle is opened lazily, the schema (tables and columns of 9.3) is
  probed once per handle and feature, and after any failure (including a failed probe) it is
  not reopened for one minute. Local queries wait 25 ms after the previous one, and pages
  are keyset pages (no `OFFSET`).

### 9.2 What is read locally and what stays on the API

| Read | Where | Why |
| --- | --- | --- |
| Library item listing | local | Port of Silo's own `ListAdminCatalogItems`; ids and fields rebuilt exactly (9.4). |
| Libraries | local, plus `ItemCount` | `media_folders` order (`sort_order, id`) is what the API lists. The count (movies + series + episodes the item listing would return) is added for enabled movie, series and mixed libraries only; the API reports none. |
| Recently added | local | Same windows as the API (30 then 365 days); the API sorts a content_id-ordered, page-capped sample, local takes the true newest. |
| Users | local | `users` + `user_last_activity`, id order like `ListAdminUsersPage`. |
| Playback history import | local | Silo's own `admin_playback_history` projection, same post-processing (9.4). |
| Devices | API | Silo builds devices per account from per-account stores (`ReadAdminDevices` fans out over `ForUser` stores and merges in memory), not from one table. |
| Live sessions, events, commands, images, tasks | API | In memory or not catalog data. |

### 9.3 Tables and columns read

- Items: `media_items(content_id, type, title, year, genres, imdb_id, tmdb_id, tvdb_id)`,
  `episodes(content_id, series_id, title, season_number, episode_number, air_date, imdb_id, tmdb_id, tvdb_id)`,
  `media_item_libraries(content_id, media_folder_id, first_seen_at)`,
  `episode_libraries(episode_id, media_folder_id, first_seen_at)`,
  `media_folders(id, enabled)`,
  `media_files(id, content_id, episode_id, media_folder_id, resolution, codec_video, codec_audio, hdr, container, bitrate, file_size, video_tracks, audio_tracks, missing_since, extra_id)`,
  `item_people(id, content_id, person_id, kind, sort_order)`, `people(id, name)`.
- Libraries: `media_folders(id, name, type, enabled, sort_order)` and the membership tables above.
- Users: `users(id, username, role, enabled)`, `user_last_activity(user_id, last_active_at)`
  ([`20261029133717_add_user_last_activity.sql`](https://github.com/Silo-Server/silo-server/blob/a12a0d609bc0908f49ae41b0b2cb502a98d132fb/migrations/sql/20261029133717_add_user_last_activity.sql)).
- History: `admin_playback_history(session_id, user_id, profile_id, profile_name, media_item_id, media_file_id, effective_media_file_id, play_method, started_at, ended_at, watched_seconds, duration_seconds, completed, played_seconds, measured, paused_seconds, client_ip, device_id, device_platform, client_name, client_version, video_decision, audio_decision, end_reason, target_video_codec, target_resolution, target_audio_codec, target_audio_channels, output_container, target_bitrate_kbps, transcode_hw_accel, adaptation_reasons, audio_track_index)`
  joined by primary key to `users`, `media_items`, `episodes`, `media_files(id, media_folder_id, resolution, codec_video, codec_audio, audio_channels, container, bitrate, hdr, video_tracks, audio_tracks)`.
  Baseline and additions: `001_schema.sql` (`playback_history_admin`), `008_activity_session_details.sql`
  (`client_ip inet`, `audio_track_index`), `20261115044039_add_playback_session_adaptation_reasons.sql`
  (`adaptation_reasons text[]`), `20261122044513_playback_analytics_history_and_daily_metrics.sql`,
  `20261122163949_playback_analytics_node_snapshots_and_effective_media.sql`
  (`effective_media_file_id`). Index `idx_admin_playback_history_ended (ended_at DESC)` serves the order.
- Content ids: `content_id` columns are `text COLLATE "C"`
  ([`20260612130000_deterministic_content_id.sql`](https://github.com/Silo-Server/silo-server/blob/a12a0d609bc0908f49ae41b0b2cb502a98d132fb/migrations/sql/20260612130000_deterministic_content_id.sql),
  [`20261104070617_content_id_references_c_collation.sql`](https://github.com/Silo-Server/silo-server/blob/a12a0d609bc0908f49ae41b0b2cb502a98d132fb/migrations/sql/20261104070617_content_id_references_c_collation.sql)),
  which is what makes content_id keyset paging stable. Primary keys: `media_item_libraries (content_id, media_folder_id)`,
  `episode_libraries (episode_id, media_folder_id)`.

### 9.4 Evidence that ids and shapes match the API

The API handler
([`internal/apiv2/admin_catalog_items.go`](https://github.com/Silo-Server/silo-server/blob/a12a0d609bc0908f49ae41b0b2cb502a98d132fb/internal/apiv2/admin_catalog_items.go))
is a thin wrapper over
[`internal/catalog/admin_item_listing.go`](https://github.com/Silo-Server/silo-server/blob/a12a0d609bc0908f49ae41b0b2cb502a98d132fb/internal/catalog/admin_item_listing.go),
which is plain SQL; the adapter ports it and feeds the result to the same `mapCatalogItem`.

- Item id: `content_id` is the stored text key (for example `movie-tmdb-949`) and is returned
  verbatim as `content_id`; episodes use `episodes.content_id`; an episode's parent id is
  `episodes.series_id`, its parent title the series row's `title`.
- Library ids: `media_folders.id` printed as decimal text (`IDFromInt` is `fmt.Sprint`); an
  item carries every enabled library ordered by id, so "first library" is the lowest id.
- `added_at` is `min(first_seen_at)` over the item's enabled libraries (that library's value
  when a library filter is used), as in the API; rows without one are not listed.
- Page order and cursor: the API orders movies, series and episodes together by
  `content_id COLLATE "C"` after a cursor that holds the last content_id; the adapter keeps
  that order and uses its own cursor (`v=1&src=pg&l=<content_id>`). Silo's cursors are
  HMAC-signed, so a local cursor cannot continue on the API and an API cursor cannot
  continue locally. If the database fails part way through a local listing the call returns an
  error telling the caller to restart; the restart's first page then uses the API during the
  one-minute back-off. A non-local cursor always goes to the API.
- File facts: the first present, non-extra file in an enabled library, ordered by `media_files.id`;
  video codec and dynamic range from `video_tracks[0]` (port of
  `tonemap.DynamicRangeForVideoTrack`), audio codec from the audio track
  `mediatrack.SelectAudioTrack` picks with no language preference (decodable tracks first,
  then the `default` track, else the first; port, covers only that case), file columns fill what the
  tracks lack, `media_files.hdr` with no range gives `hdr_unknown`, `bitrate` is kbps,
  `file_size` is summed over every version. A multi-episode file belongs to its first episode.
- Genres and cast: `media_items.genres` for movies and series only; cast is `item_people`
  rows of kind 1 (actor) and 5 (guest star) in `kind, sort_order, id` order (`splitCastCrew`).
  The adapter always includes cast, as the API does when `item_metadata` is reported (true on
  every build that serves the listing).
- External ids: `imdb_id`, `tmdb_id`, `tvdb_id` columns cast to text.
- Users: `id` as decimal text, `role` folded to `admin` or `user` (`roleOf`), `enabled`,
  `last_active_at` from `user_last_activity` (what `loadUserLastActiveAt` reads).
- History: the SELECT is Silo's `adminPlaybackHistorySelectSQL` cut down to the stored
  columns, with the same joins, `ORDER BY ended_at DESC, session_id DESC` and row-value
  keyset `(ended_at, session_id) < ($, $)`; `since` is `started_at >= $`. Post-processing
  ported from `scanAdminPlaybackHistoryRow`: the selected audio track
  (`audio_track_index`, else default, else first) overrides source audio codec and channels,
  source bitrate above 10,000,000 is divided by 1000 and non-positive becomes absent, and a
  direct play carries no adaptation reasons while others keep the known reasons once each in
  vocabulary order (`NormalizeAdaptationReasons`). The row then goes through the same
  `historyEntry.play()` as the API path, so `Key` (`silo:<session_id>`) is identical and a
  fallback that repeats rows after a partial local import is deduplicated by the importer.

### 9.5 Differences and limits

- Recently added: with more than 2,000 items added in the window, the API's sample (first
  pages in content_id order) may miss the newest items; local returns the true newest.
- Library `ItemCount` exists only locally; with the API it stays nil.
- A key without `admin:monitor:read` still needs it for sessions; the database role replaces
  the scope only for the reads listed in 9.2.
- UNVERIFIED against a live database: every SQL statement (syntax, plans, index use at scale),
  pgx type handling of the casts used (`::text`, `::int`, `::bigint`, `to_json(...)::text`),
  the `end_reason`/`transcode_hw_accel` values on old rows, and behaviour on a Silo version
  other than the pinned commit. The schema probe refuses a database whose tables or columns
  differ, so an incompatible version falls back to the API instead of failing.

### 9.6 Tests

`internal/providers/silo/local_test.go` registers a small fake `database/sql` driver that answers
statements from canned rows. It exercises the real SQL builders, row scanning, mapping, cursor,
throttle, once-per-minute reopen, schema probe and API fallback, and asserts the local result
equals the API-path mapping of the same data (`mapCatalogItem`, `mediaItemOf`, `userOf`,
`historyEntry.play`). It does not run any SQL against PostgreSQL.

## 10. Incremental listing (changed since)

Adapter state: `SupportsChangedSince()` is **false** for the API path and **true**
only while the PostgreSQL local reader is configured.

API: `GET /api/v2/admin/catalog/items` has `library_id`, `type`, `added_after` and
`content_ids` only (section 3.6). `added_after` finds new items, not edited ones,
and there is no updated-since filter, so the API cannot answer "changed since".
When ChangedSince is set but the local reader is not in use (not configured, or
failing and backing off), the listing ignores it and returns everything, which is
a superset.

Local (PostgreSQL): verified in the schema at
[`001_schema.sql`](https://github.com/Silo-Server/silo-server/blob/a12a0d609bc0908f49ae41b0b2cb502a98d132fb/migrations/sql/001_schema.sql):
`media_items.updated_at`, `episodes.updated_at` and `media_files.updated_at` are
`timestamptz NOT NULL DEFAULT now()`. The main writers set it explicitly
(`internal/catalog/item_repo.go`, `episode_repo.go`: `updated_at = NOW()`); there is
no trigger. An item is returned when any of these is at or after the bound (a
`timestamptz` bound, UTC): the item's `updated_at`, its first library membership
time (`added_at`), or the `updated_at` of a present non-extra file (a new quality
or file change). Keyset paging on `content_id` and the cursor are unchanged; the
bound is bound as the next parameter after `$1`, `$2` and the library id. A
database without the three columns falls back to the API (full listing).

Not verified: that every code path that edits an item bumps `updated_at`
(updates of unrelated columns such as `match_ignored_at` do not, and they are not
listed fields); no run against a live Silo database.
