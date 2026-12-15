# Competitive analysis: media-server monitoring tools

Researched 2026-12-14 for Waywatch (Go + SvelteKit; monitors Emby, Jellyfin, Silo).

**Method.** Facts come from the projects' own repos (shallow clones at the commits listed below), their official docs, and the GitHub API (license, release, and archive metadata). Anything not checked against a primary source is marked **(unverified)**. We copied no code. Line references point at the commits listed.

| Source | Commit / date read |
|---|---|
| Tautulli/Tautulli | `65eff2d` (2026-12-12) |
| CyferShepard/Jellystat (v1) | `87998e0` (2026-12-11) |
| JellyStat/Jellystat (v2 home repo) | default branch, 2026-12-12 |
| mregni/EmbyStat | `be61778` on `develop` (2023-10-10) |
| connorgallopo/Tracearr | `9b8d951` (2026-12-14) |
| connorgallopo/tracearr-docs (source of docs.tracearr.com) | `7182281` (2026-12-14) |
| JellyGlance/Server | `0278abe` (2026-12-11) |
| louislam/uptime-kuma | `master`, read 2026-12-14 |

---

## 1. Summary matrix

| Tool | License (SPDX) | Stack | Footprint | Servers | Last release | Status |
|---|---|---|---|---|---|---|
| Tautulli | GPL-3.0 | Python (CherryPy), SQLite | 1 process or container, embedded SQLite | Plex only | v2.19.2, 2026-12-08 | Active |
| Jellystat v1 | MIT | Node.js/Express + React (Vite), PostgreSQL | 2 containers (app + Postgres) | Jellyfin (Emby via `IS_EMBY_API`) | 1.1.12, 2026-09-08 | **Archived**; replaced by v2 |
| Jellystat v2 | GPL-3.0 | .NET 10 API + Next.js UI, PostgreSQL | 2 containers (app + Postgres 18) or a Windows service | Jellyfin, Emby, multiple servers | No release in the home repo; images published from JellyStat-API-Core **(release dates unverified)** | Active, new (repo created 2026-11-03) |
| EmbyStat | MIT | C# / ASP.NET Core + React, SQLite (EF Core) | 1 container | Emby, Jellyfin | 0.2.0-beta.30, 2022-05-16 | "Sleep mode" (README) |
| Tracearr | AGPL-3.0 | TypeScript: Node 26 + Fastify 5, React 19, TimescaleDB, Redis/BullMQ | 3 containers (app + TimescaleDB + Redis) or 1 "supervised" container bundling all 3 | Plex, Jellyfin, Emby, tofa, **Silo** | v3.3.1, 2026-12-14 | Very active |
| JellyGlance | MIT | Node.js/Express 5 + knex/pg + React (Vite), PostgreSQL | 2 containers (app + Postgres 18) | Jellyfin, Emby | v1.4.3, 2026-11-24 (v1.4.4-beta.2, 2026-12-14) | Active |
| Uptime Kuma | MIT | Node.js (Express, Socket.IO) + Vue 3; SQLite or MariaDB | 1 container | n/a (generic uptime) | 2.5.13, 2026-12-01 | Active |
| Grafana / Prometheus | AGPL-3.0 / Apache-2.0 | Go | 2+ containers plus exporters | n/a (generic) | v13.4.0 / v3.17.0 (Dec 2026) | Active |

Sources: GitHub API repo metadata (`gh repo view`), the READMEs cited below, and the Tracearr README "Stack" table.

---

## 2. Per-tool detail

### 2.1 Tautulli

- **Repo:** https://github.com/Tautulli/Tautulli (GPL-3.0, Python, about 6.6k stars).
- **Supported servers:** Plex Media Server only (README: "Monitor current Plex Media Server activity"). Jellyfin/Emby requests are closed, for example issue #1999 "Support for Jellyfin" and #1597.
- **Footprint:** one Python process with SQLite. The schema is created in `plexpy/__init__.py` `dbcheck()` ([L620-L760](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/__init__.py#L620-L760)). No external DB or containers are required.
- **Features (from source):**
  - Real-time activity through the Plex websocket, with a polling fallback (`activity_handler.py`, `activity_pinger.py`).
  - History with grouping; stats and graphs.
  - Per-user and per-library `keep_history` / `do_notify` flags.
  - Newsletters.
  - Library metadata export (`export_metadata`: CSV/JSON/XML/M3U).
  - A full HTTP API (`/api/v2`).
  - 28 notification agents (27 plus macOS Notification Center on macOS) and 22 notification triggers (see §4.6).
  - Concurrent-stream and new-device alerts.
  - Buffer warnings.
  - Intro, credits, and commercial marker triggers.
- **Strengths:** a mature, precise session model: pause accounting, resume grouping, credits-marker-aware "watched", and a stale-session watchdog. It is the most complete notification system in the space, ships as a single binary-like process with no DB server, and has a well-documented API.
- **Weaknesses / user complaints (GitHub issues):**
  - Single Plex server only. #113 "Support for Multiple Plex Servers / Instances" is the top-reacted issue; #1871 is still open.
  - SQLite scale and performance: #1556 "PostgreSQL support for longer term historical data" (open), #1962 "Increase performance by reducing complexity of joins" (open), #720 "PlexPy has become extremely slow over time".
  - No OIDC (#1990, open).
  - Analytics on by default without disclosure (#2781, closed 2026).
  - Downloads are not tracked as activity (#1451, open).
  - Anti account-sharing requested since 2016 (#617).
- **Maintenance:** v2.19.2 on 2026-12-08; pushed 2026-12-14. Active.

### 2.2 Jellystat (v1, archived) and Jellystat v2

- **v1 repo:** https://github.com/CyferShepard/Jellystat. MIT, JavaScript. **Archived.** Last release 1.1.12 on 2026-09-08. The README says: "V2 Has been released … a ground-up rewrite … A new .NET 10 backend, a new Next.js interface". It points to https://github.com/JellyStat/Jellystat.
- **v2 home repo:** https://github.com/JellyStat/Jellystat. GPL-3.0. Docs, issues, and compose only. Code lives in `JellyStat/JellyStat-API-Core` (C#, GPL-3.0) and `JellyStat/Jellystat-UI` (TypeScript, GPL-3.0).
- **Footprint:**
  - v1: app container plus PostgreSQL (required env `POSTGRES_USER/PASSWORD/IP/PORT`, `JWT_SECRET`, `TZ`).
  - v2: `ghcr.io/jellystat/jellystat-api-core` plus `postgres:18`, or a Windows service installer. Both versions **require PostgreSQL**. v1 issue #85 "Add SQLite as an alternative" was closed without being added.
- **Supported servers:**
  - v1: Jellyfin, plus Emby through `IS_EMBY_API=true`. Single server; README lists "Multi-Server support" under "Required Development".
  - v2: "track several Jellyfin and Emby servers from one Jellystat instance".
- **Features:**
  - v1 README: session monitoring, library/user statistics, watch history, user overview, backup/restore, library auto-sync, Playback Reporting plugin integration, MaxMind GeoLite geolocation, webhooks (migration `098_create_webhooks_table.js`).
  - v2 README adds: multiple servers, sign-in with Jellyfin/Emby accounts, custom reports (PDF/PNG, scheduled via webhook), webhooks, history import from v1 backups or the Playback Reporting plugin, and a Gridify-based query API.
- **Session model (v1, source):**
  - `NEW_WATCH_EVENT_THRESHOLD_HOURS` defaults to 1, clamped to 1-12 (`backend/tasks/ActivityMonitor.js` L16-L19). A finished play is merged into an existing row for the same user + item + episode within that window, but only when the earlier row's progress is ≤ 80% and the combined duration still fits inside the runtime (L295-L350).
  - `MINIMUM_SECONDS_TO_INCLUDE_PLAYBACK` defaults to 1 s (L12-L14).
  - Paused time is excluded by adding elapsed time only on play→pause transitions (L37-L50) and at stop when not paused (L100-L118).
  - v2 adds `COMPLETION_THRESHOLD_PERCENTAGE`, default 90 (v2 README).
- **Strengths:** a Jellyfin-native UI, a backup file that is easy to consume (JSONL), a large existing user base, and plugin-history import.
- **Weaknesses / complaints (v1 issues):**
  - Emby support was a long-standing request (#133, 46 comments).
  - Polling load and thread starvation on Jellyfin: #328 "Thread pool starvation when running jellystat and jellyfin", #298 "Use WebSockets instead of querying every second", #369 "Constant Memory Allocation".
  - Play-count accuracy:
    - #448: "If 1 person watches a movie over say 4 sessions the play count will show its been watched 4 times".
    - #56: "Movie watched once separated into pieces".
    - #343: "Jellyfin counts duplicate plays when resuming a movie".
    - #385: "Hundreds/Thousands of 1 second plays".
    - #183: "Item Activity sometimes gets flooded with the same entry".
    - #417: "Incorrect Total Playback after Initial Setup".
  - Migration pain: #327, migrating the Postgres DB to another server. The v2 rewrite also needs a new DB, and only watch history carries over (v2 README "Migrating from v1").
  - Playback Reporting import problems (#236 "Import playback plugin data doesn't do anything").
- **Maintenance:** v1 archived. v2 is under active development (UI and API repos pushed 2026-12-14). Ecosystem churn is a real risk for users.

### 2.3 EmbyStat

- **Repo:** https://github.com/mregni/EmbyStat. MIT, C#.
- **Status:** the README opens with "Project is in sleep mode!!!" and cites being "blocked with the Emby media sync". Last release 0.2.0-beta.30 (2022-05-16). Last commit on `develop` 2023-10-10.
- **Stack/footprint:** ASP.NET Core with an EF Core SQLite DB (`EmbyStat.Hosts.Cmd/Startup.cs` L129 `UseSqlite`) and a React client. One container (Docker image `uping/embystat`) or native Windows/Debian/Ubuntu/Fedora packages (README "Installation").
- **Servers:** Emby and Jellyfin (`EmbyStat.Clients.Emby`, `EmbyStat.Clients.Jellyfin`).
- **Features:** library statistics for movies and shows (codecs, genres, people, missing episodes), users, devices. The DbContext (`EmbyStat.Core/DataStore/EsDbContext.cs` L16-L34) has `Movies, Shows, Episodes, People, Genres, MediaServerUsers, Devices, MediaServerUserViews, Statistics, Jobs`. Watch data is only `MediaServerUserView {UserId, MediaType, MediaId, PlayCount, LastPlayedDate}`, which is the server's own play-count state, **not** a session log.
- **Weaknesses:** abandoned; sync failures (#1471, #1897, #1155); no live activity or notifications. A Prometheus exporter was requested (#1202, open).

### 2.4 Tracearr

- **Repo:** https://github.com/connorgallopo/Tracearr. AGPL-3.0, TypeScript, about 2.8k stars. Docs: https://docs.tracearr.com (source: https://github.com/connorgallopo/tracearr-docs).
- **Supported servers:** "Plex, Jellyfin, Emby, tofa, and Silo" (README). **Tracearr already supports Silo**, which makes it Waywatch's most direct competitor.
  - Jellyfin and Emby get push updates only through the separate Tracearr SSE plugin; without it they fall back to polling.
  - Silo and tofa push session changes over their own sockets (README "SSE for instant sessions").
- **Stack/footprint (README "Stack"):**
  - Node.js 26, Fastify 5, React 19/Vite 8/Tailwind 4/shadcn.
  - **TimescaleDB** for session history, **Redis + BullMQ** for jobs, Socket.IO.
  - MapLibre with a bundled PMTiles basemap (about 550 MB build artifact).
  - Deployment is 3 containers, or one `supervised` image that runs app + TimescaleDB + Redis under supervisord. Proxmox LXC and Kubernetes are also documented.
  - Large restores are advised to have "at least **4GB** of memory" (docs `configuration/backup`).
- **Features (README + docs):**
  - Multi-server dashboard with per-server CPU/RAM.
  - Session history with geolocation (MaxMind GeoLite2 locally; optional Plex GeoIP service, docs FAQ).
  - Stream/transcode analytics.
  - Cross-server identities (one person, many accounts).
  - Cross-server media catalog with duplicate detection, storage "ROI", and a "Dead Weight" list.
  - Live TV and music.
  - Self-hosted stream map.
  - **Automations**: 18 triggers, conditions, and actions (notify, adjust trust, message client, stop stream), plus 22-23 ready-made templates.
  - Trust scores.
  - Destinations: Discord, webhook, ntfy, Gotify, Apprise, Pushover, SMTP, mobile push.
  - Newsletters.
  - Public REST API v1/v2 with Scalar docs.
  - Imports from Tautulli, Jellystat, Playback Reporting, tofa, and Silo.
  - Backup/restore via `pg_dump`.
  - Member sign-in (Plex/Jellyfin/Emby/tofa/Silo accounts, including Silo device codes).
  - An Expo mobile app (separate repo).
- **Session model (source, `apps/server/src/jobs/poller/sessionLifecycle.ts` L690-L830):**
  - A new session for the same user + device + ratingKey while an earlier one is still active counts as a **quality change**. The old session is stopped and the new one is chained by `referenceId`.
  - Otherwise, a session for the same user + ratingKey (+ same profile) whose previous session stopped **within 1 day**, was **not watched**, and had progress ≤ the new progress is chained as a **resume**.
  - Streams are held about 30 s before being recorded, "which keeps phantoms out of your history" (docs automations "Sessions" triggers).
  - Watched thresholds default to 85% (docs import page).
- **Strengths:** the broadest server coverage (including Silo), polished multi-server and identity features, an automations engine, aggressive release cadence, and strong docs.
- **Weaknesses / complaints:**
  - **Heavy footprint.** It needs TimescaleDB + Redis (a superuser DB role for restore) plus a 550 MB basemap. Related issues: #214 "Possible memory leak?" (31 comments), #709 "invalid byte sequence for encoding UTF8: 0x00", #1440 "After Update i lost many history", #244 "Backfill Library Snapshots failing", #191 "Tautulli Re-Import".
  - **Dead or phantom sessions.** #546 "Dead streams are staying as active on the dash far too long."
  - **Sharing-detection false positives:**
    - #80 "Bypass Simultaneous Location for Unknown City".
    - #516 "Travel Violation issue with the same IP".
    - #558 "Plex server reporting tailscale IP and not being identified as local network".
    - #82 "Exception to Impossible Travel rule?"
    - #187 "Add User Exclusions for Rules".
  - Licensing: **AGPL-3.0** may deter some integrators.
  - Contribution policy: PRs need a maintainer-vouched issue first, and "Submissions from autonomous agents are closed" (README "Contributing").
- **Maintenance:** v3.3.1 released 2026-12-14; nightly builds.

### 2.5 JellyGlance

- **Repo:** https://github.com/JellyGlance/Server. MIT, JavaScript. Created 2026-07-17, about 145 stars. Docs at https://docs.jellyglance.com, demo at https://demo.jellyglance.com.
- **Origin:** "Created by Nerdy-Technician, inspired by Jellystat" (README "License and credits"). The stack is similar: Express 5, knex, pg-promise, Socket.IO.
- **Footprint:** one app container plus `postgres:18-alpine` (README compose). PostgreSQL is **required**.
- **Servers:** Jellyfin and Emby.
- **Features (README):**
  - Live sessions (codec, bitrate, progress).
  - Drag-and-drop home dashboard with kiosk mode and alert rules.
  - Stats and recaps with shareable cards.
  - Activity history and libraries.
  - Jellyseerr/Overseerr requests.
  - \*arr calendar and download-client queues.
  - User dashboards and Wizarr invites.
  - Notifications: webhooks, Discord, Gotify, and email newsletters.
  - Local accounts, Jellyfin Quick Connect, OIDC SSO, roles, and an admin audit trail.
  - Backups.
  - History import from the Playback Reporting plugin (Emby), Jellystat, and Tautulli.
  - Companion apps: Android (Kotlin) and OpenDeck/Stream Deck widgets.
- **Strengths:** a "homelab hub" breadth (requests, downloads, \*arr), OIDC, and a quick release cadence.
- **Weaknesses:** young project; the visible issue tracker is dominated by automated dependency CVE reports (Trivy/osv-scanner issues #439-#476), and we found no user-reported bug corpus **(unverified whether user issues are routed to Discord instead)**. No Silo support, no account-sharing detection. It inherits Jellystat-style Postgres operations.
- **Maintenance:** v1.4.3 on 2026-11-24; betas through 2026-12-14.

### 2.6 Uptime Kuma (adjacent: the "operator diagnostics" pattern)

- **Repo:** https://github.com/louislam/uptime-kuma. MIT, Node.js + Vue 3.
- **Footprint:** a single container (`louislam/uptime-kuma:2`). The DB is SQLite by default (`server/database.js` → `kuma.db`), with MariaDB, embedded or external, as an option (`EmbeddedMariaDB`, `dbConfig.type`). The README warns that NFS is not supported.
- **Features:** HTTP(s), TCP, keyword, JSON-query, websocket, ping, DNS, push, Docker, and game-server monitors at 20-second intervals; 90+ notification services; status pages; certificate info; 2FA.
- **Relevance:** the bar for "one container, zero-config, great notifications". It knows nothing about media sessions. Users commonly pair it with Tautulli or Jellystat **(unverified, anecdotal)**.
- **Maintenance:** 2.5.13 on 2026-12-01.

### 2.7 Grafana + Prometheus (pattern, not a product)

- Grafana is AGPL-3.0 (v13.4.0, 2026-12-08). Prometheus is Apache-2.0 (v3.17.0, 2026-12-11).
- Pattern: exporters scrape media servers (for example `j2ghz/prometheus_jfplaybackreporting_exporter`, last pushed 2020) and Grafana dashboards visualize the metrics. EmbyStat users requested this (#1202).
- **Strengths:** arbitrary dashboards, long retention, alerting rules.
- **Weaknesses for this domain:** metrics are aggregates, not per-play history; there is no session state machine, no "watched" semantics, no user/item join, and a multi-container footprint. **Opportunity:** Waywatch can expose a `/metrics` endpoint so Grafana users get both worlds without Waywatch depending on them.

---

## 3. Gaps Waywatch can fill

1. **Lightweight single binary with an embedded DB.** Every Jellyfin/Emby/Silo competitor requires PostgreSQL (Jellystat v1/v2, JellyGlance) or TimescaleDB + Redis (Tracearr). Tautulli shows a single process with SQLite works, but it is Plex-only. A Go binary with embedded SQLite (optional Postgres) and a small container directly addresses Jellystat #85, Tautulli #1556/#1962 (SQLite performance needs careful indexing), and Tracearr's footprint and memory complaints (#214).
2. **First-class Silo plus Emby plus Jellyfin without a server plugin.** Tracearr needs its SSE plugin for push on Jellyfin/Emby and otherwise polls. Jellystat users hit polling load on Jellyfin (#298, #328, #369). Use the server's own session push channel where one exists, with adaptive polling as a fallback:
   - Jellyfin's websocket: Jellystat v1 uses it via `JF_USE_WEBSOCKETS`, and its README says the setting has "No effect on Emby".
   - Silo's socket: Tracearr README.
   - Emby's push options are **unverified**.
3. **Correct play accounting.** Jellystat's most frequent complaints are play counts and duration: split plays, duplicate resumes, 1-second plays, and inflated totals. Implement an explicit, documented session state machine. Tautulli-grade rules are a proven baseline (see §4): pause counter, minimum-play filter, resume grouping, near-end snap, and credits-aware watched. Make every threshold visible and configurable.
4. **Diagnostics as a product pillar.** None of the media-specific tools offer real diagnostics:
   - transcode-reason breakdowns (Emby records `TranscodeReasons`; Jellyfin exposes `TranscodingInfo.TranscodeReasons`);
   - buffer and bandwidth health (Tautulli has buffer warnings only for Plex);
   - server reachability history;
   - "why did this transcode" explanations.

   Combine this with Uptime-Kuma-style server health and status history.
5. **Honest import of everything, with provenance.** Import Tautulli, Jellystat (`.json` and `.jsonl`), both Playback Reporting plugins (including the timezone trap), and Silo's native history. Tag each row with its source and keep "unknown" fields null instead of fabricating them (Tracearr's docs show how lossy each source is; see `import-formats.md`).
6. **Sharing detection with fewer false positives.** Tracearr's distance, speed, and IP rules generate local-network, VPN, CGNAT, and unknown-city complaints (#80, #516, #558). Waywatch can add allow-lists per user, household IP grouping (Tautulli already groups IPv6 by /64, `NOTIFY_CONCURRENT_IPV6_CIDR`), ASN-aware tolerance, and "explain this alert" evidence.
7. **Permissive licensing and an open contribution model.** Tracearr is AGPL-3.0 and restricts contributions. JellyGlance and Jellystat v1 are MIT, but Jellystat v2 moved to GPL-3.0. An MIT or Apache-2.0 Waywatch is attractive to integrators.
8. **Stability and continuity.** EmbyStat is dormant, Jellystat v1 is archived, and v2 requires a new DB. A migration-safe schema plus a stable public API and export formats (CSV/JSON of history) is a differentiator in itself. Tautulli itself has no history export besides the raw DB and the paged API.
9. **A `/metrics` (Prometheus) endpoint and an outbound webhook schema.** These cover the Grafana pattern (§2.7) and EmbyStat #1202 cheaply.

---

## 4. Tautulli's session/history model (for the Waywatch state machine)

All references are to Tautulli `65eff2d`.

### 4.1 Live state and the temp `sessions` table

- Each active stream is a row in `sessions`, keyed by Plex `session_key`. When a stream stops it is copied into `session_history*` and deleted (`activity_handler.on_stop`, [L159-L195](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/activity_handler.py#L159-L195)).
- Transitions are driven by Plex websocket `state` values: `playing`, `paused`, `buffering`, `stopped`, `error` (`process()`, [L300-L389](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/activity_handler.py#L300-L389)).
- Plex flips between `paused` and `buffering`. A `paused` event while `last_paused` is already set counts as "still paused" and does not re-notify.
- **Stale-session watchdog:** every event reschedules `force_stop_stream` for **5 minutes** later (L151-L155, L313-L317). A session with no events for 5 minutes is force-stopped and written to history. If the history write fails, it retries every 30 s.
- **Item change without a stop event:** if the `ratingKey` or guid changes on the same session key, Tautulli force-stops the old item, keeping its last `view_offset`, and starts a new session. The comment calls out clients that do not send stop events.
- **Near-end snap:** on stop, if `duration - view_offset <= 10000 ms`, `view_offset` is set to `duration` (L168-L172).

### 4.2 Paused time (`paused_counter`)

- `paused_counter` is in **seconds**. `last_paused` holds the Unix timestamp when the current pause began (NULL while playing).
- `set_session_last_paused()` ([activity_processor.py L637-L649](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/activity_processor.py#L637-L649)) does this in one SQL statement: if `last_paused` is not NULL, `paused_counter += now - last_paused`; then `last_paused` = new value.
  - `on_pause` sets it to now.
  - `on_resume` and `on_stop` set it to NULL, which accumulates the open pause.
  - While still paused, Plex keeps sending events. Tautulli re-applies `on_pause(still_paused=True)` about every 60 s, which folds the elapsed pause into the counter and restarts the interval.
- **Play duration** = `stopped - started - paused_counter`, both in Unix seconds:
  - in `write_session_history` ([L227](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/activity_processor.py#L227));
  - in history queries as `SUM(stopped - started) - SUM(paused_counter)` over the group ([datafactory.py L289-L294](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/datafactory.py#L289-L294)).

### 4.3 What gets logged

From `write_session_history`, [L175-L250](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/activity_processor.py#L175-L250):

- Only `media_type in ('movie', 'episode', 'track')` with a numeric `rating_key` is written. Live TV is flagged with `live=1`.
- **Minimum play:** `LOGGING_IGNORE_INTERVAL` defaults to **120 s** ([config.py L155](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/config.py#L155)). Movies and episodes whose real play time is under this are not logged. The UI describes it as "The interval (in seconds) an item must be in a playing state before logging it. 0 to disable."
- **Track skip rule:** a track with play time < 15 s and duration ≥ 30 s is treated as skipped and not logged.
- Per-user and per-library `keep_history = 0` suppresses logging.

### 4.4 When is a play "watched"?

- Thresholds ([config.py](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/config.py)):
  - `MOVIE_WATCHED_PERCENT` = **85** (L157)
  - `TV_WATCHED_PERCENT` = **85** (L199)
  - `MUSIC_WATCHED_PERCENT` = **85** (L158)
  - Clips use the TV value.
- `WATCHED_MARKER` defaults to **3** (L204). The UI options ([settings.html L197-L200](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/data/interfaces/default/settings.html#L197-L200)) are:
  - 0 = "At selected threshold percentage"
  - 1 = "At final credits marker position"
  - 2 = "At first credits marker position"
  - 3 = "Earliest between threshold percent and first credits marker"
- `helpers.check_watched(media_type, view_offset, duration, credits_first, credits_final)` ([helpers.py L1734-L1760](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/helpers.py#L1734-L1760)) computes `threshold = pct/100 * duration` and returns False if the threshold is 0. Then:
  - marker=1 with a final-credits marker → `view_offset >= credits_final`;
  - marker=2 with a first-credits marker → `view_offset >= credits_first`;
  - marker=3 with a first-credits marker → `view_offset >= min(threshold, credits_first)`;
  - otherwise → `view_offset >= threshold`.

  Note the test uses **position (`view_offset`)**, not accumulated play time.
- The `on_watched` notification fires once per session when `check_watched` first passes while not buffering (`activity_handler.check_watched`, L459-L471). It also fires from a scheduled marker callback when the credits marker is reached.
- History display (`watched_status` in `get_history`) is 1 if watched or live. Otherwise it is 0.75 / 0.5 / 0.25 / 0 by `percent_complete` against quarter-steps of the threshold (base = threshold/4) ([datafactory.py L528-L556](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/datafactory.py#L528-L556)).

### 4.5 Grouping and merging (resumed plays)

- Every `session_history` row is a separate segment. Grouping is a pointer: `reference_id` = id of the first row of the group. A row that starts a group has `reference_id = id`.
- `group_history(last_id, session)` runs after each history write ([activity_processor.py L485-L571](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/activity_processor.py#L485-L571)).
  - **Non-live:** fetch the last **two** rows for the same `user_id` and the same `rating_key`. The new row joins the previous row's group when **all** of these hold:
    1. the previous play was **not watched** (judged by `check_watched` on the previous row's `view_offset`, duration, and credits markers);
    2. `prev.view_offset <= new.view_offset` (the new play continued forward);
    3. the guids do not differ when both are known.

    There is **no time window** for non-live items. A resume weeks later still groups as long as the previous segment was unwatched and the offset increased.
  - **Live TV:** the new row joins the user's previous history row (any item) if that row's guid equals the new guid and the new row started within **24 h** of the previous row's stop.
- `GROUP_HISTORY_TABLES` defaults to **1** ([config.py L113](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/config.py#L113)). The UI calls it "Group play history for the same item and user as a single entry when progress is less than the watched percent." With grouping on, queries `GROUP BY reference_id` and report:
  - `MIN(started)` as `started`, `MAX(started)` as `date`, `MAX(stopped)`;
  - summed play and paused time;
  - `MAX(view_offset/duration)` as `percent_complete`;
  - `COUNT(*)` as `group_count`, plus `group_ids`.
- A `regroup_history()` maintenance routine re-runs grouping over the whole table after a DB backup (L732+).
- **"Continued session"** is a separate concept, used only for notifications. The `sessions_continued` table keeps the last stop time per (user_id, machine_id, media_type). A new stream starting within `NOTIFY_CONTINUED_SESSION_THRESHOLD` = **15 s** of that stop counts as not an "initial stream", for example episode autoplay (`is_initial_stream`, L723-L730). It exposes the `initial_stream` notification parameter.

### 4.6 Notification agents and triggers

**Agents** (`notifiers.py` `available_notification_agents`, [L104-L275](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/notifiers.py#L104-L275)):

- Apps and services: Tautulli Remote App, Boxcar, Browser, Discord, Email, Facebook, Gotify, GroupMe, Growl, IFTTT, Join, Kodi, LunaSea, Microsoft Teams, MQTT, ntfy.
- Plex clients: Plex Home Theater, Plex Android / iOS App.
- More services: Prowl, Pushbullet, Pushover, Script, Slack, Telegram, Twitter, Webhook, Zapier.
- macOS Notification Center (on macOS).

**Triggers** (`available_notification_actions`, [L280-L455](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/notifiers.py#L280-L455)):

| Trigger name | Event |
|---|---|
| `on_play` | Playback Start |
| `on_stop` | Playback Stop |
| `on_pause` | Playback Pause |
| `on_resume` | Playback Resume |
| `on_error` | Playback Error |
| `on_change` | Transcode Decision Change |
| `on_intro` | Intro Marker |
| `on_commercial` | Commercial Marker |
| `on_credits` | Credits Marker |
| `on_watched` | Watched |
| `on_buffer` | Buffer Warning |
| `on_concurrent` | User Concurrent Streams |
| `on_newdevice` | User New Device |
| `on_created` | Recently Added |
| `on_intdown` / `on_intup` | Plex Server Down / Back Up |
| `on_extdown` / `on_extup` | Remote Access Down / Back Up |
| `on_pmsupdate` | Plex Update Available |
| `on_plexpyupdate` | Tautulli Update Available |
| `on_plexpydbcorrupt` | Tautulli Database Corruption |
| `on_tokenexpired` | Plex Token Expired |

**Trigger gating** (`notification_handler.py` [L155-L196](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/notification_handler.py#L155-L196)):

- `on_concurrent` fires when the user's active sessions ≥ `NOTIFY_CONCURRENT_THRESHOLD` (default **2**). Optionally it counts distinct IPs (`NOTIFY_CONCURRENT_BY_IP`, default 0), with IPv6 collapsed to `/64` (`NOTIFY_CONCURRENT_IPV6_CIDR`).
- `on_newdevice` fires when `machine_id` is not among the user's known devices (`NOTIFY_NEW_DEVICE_INITIAL_ONLY` = 1).
- For movies and episodes, `on_stop` fires only when progress < watched percent, unless `NOTIFY_CONSECUTIVE` = 1 (default **1**, "Allow Playback Stop Notifications Exceeding Watched Percent"). `on_resume` fires only below 99% unless `NOTIFY_CONSECUTIVE` is set.
- `on_buffer` fires after `BUFFER_THRESHOLD` = **10** buffer events, then at most every `BUFFER_WAIT` = **900 s** (config L81-L82).
- Remote-access down waits `NOTIFY_REMOTE_ACCESS_THRESHOLD` = 60 s.
- Per-notifier custom conditions and per-user and per-library `do_notify` flags also apply **(conditions engine not examined in detail)**.

### 4.7 Implications for Waywatch's state machine

- **States:** `pending` → `playing` ⇄ `paused` (⇄ `buffering`) → `stopped`, with a watchdog for missed stops (Tautulli: 5 min). A short confirmation hold (Tracearr: about 30 s) or a minimum-play filter (Tautulli: 120 s for video, 15 s for tracks) keeps phantom plays out.
- Store **segments** and a **group pointer** (`reference_id`) separately, so regrouping is reversible.
- Use Tautulli's resume rule (same user + item, previous segment unwatched, offset non-decreasing). Consider adding Tracearr's 24 h window to avoid merging re-watches weeks apart. Also chain quality and transcode changes (Tracearr: same user + device + item while the old one is still active).
- Track `paused_seconds` with a `last_paused_at` accumulator, and apply the near-end snap (10 s).
- Watched uses **position**, not play time, with credits-marker support where the server exposes chapters or markers (Jellyfin/Emby media segments: **unverified per server**).

---

## 5. Tracearr account-sharing detection: approach and caveats

Sources: docs `configuration/automations/page.mdx` (https://docs.tracearr.com/configuration/automations) and Tracearr issues.

- **Approach:** rules ("automations") combine triggers, conditions, and actions. The relevant condition fields are:
  - **Concurrent Streams**, with options "Exclude same device" (default on) and "Unique IPs" (default off; counts distinct IPs to tolerate one household);
  - **Active Session Distance** (km between simultaneous sessions);
  - **Travel Speed** (km/h between consecutive sessions: "impossible travel");
  - **Unique IPs in Window** and **Unique Devices in Window** (N in the last H hours: "device velocity");
  - **Country** (geo restriction), **IP in Range** (CIDR), **Is Local Network**;
  - **Inactive Days**;
  - **Account Age** and **Trust Score**.
- **Ready-made sharing policies:** too many streams, impossible travel, two places at once, many IPs in a window, blocked countries, inactive account. Before 1.4.13 these were fixed "Classic Rules": Impossible Travel, Simultaneous Locations, Device Velocity, Concurrent Streams, Geo Restriction, Account Inactivity.
- **Actions:**
  - record a **violation** (with severity) or an alert;
  - notify;
  - adjust, set, or reset the **trust score** (every account starts at 100; an identity's score is the minimum of its accounts);
  - terminate the stream;
  - message the client.

  Dismissing a violation reverses its trust adjustment.
- **Geolocation:** MaxMind GeoLite2 runs locally by default. "Enhanced GeoIP" optionally sends IPs to `plex.tv/api/v2/geoip` (docs FAQ).
- **Caveats (docs and issues):**
  - The docs warn that "Country detection uses IP geolocation, which may not be accurate for users on VPNs or certain mobile networks."
  - Local-network sessions are excluded from Distance, Speed, and Country. The docs' sharing example adds "Is Local Network is No" to avoid flagging at-home multi-device use. A server reporting a Tailscale IP was not classified as local (#558).
  - City-level unknowns and coarse geolocation cause false "simultaneous location" hits (#80 "Bypass Simultaneous Location for Unknown City"). Travel violations were also reported for the same IP (#516).
  - Users asked for per-user exceptions (#82, #187).
  - Mobile CGNAT, VPN exits, and travel make speed and distance heuristics noisy **(general; not quantified by Tracearr)**.
  - The ~30 s confirmation hold means "A stream starts" automations lag. The "A stream is first seen" trigger is faster but also fires for phantom streams.
