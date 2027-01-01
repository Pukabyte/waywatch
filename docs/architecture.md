# Architecture

Waywatch is a modular monolith: one Go process serving the API, the embedded
web UI and the background workers, backed by one SQLite database.

```text
cmd/waywatch            entry point, wiring, graceful shutdown, healthcheck and restore subcommands
cmd/waywatch-agent      the separate monitoring agent binary (see agent.md)
internal/config         env + flag configuration (see configuration.md)
internal/database       SQLite (pure Go driver, WAL), single writer + reader pool, migrations runner
migrations/             versioned, forward-only SQL migrations (embedded)
internal/security       AES-GCM secret box, Argon2id, TOTP, SSRF-safe HTTP client and dialer, URL validation
internal/auth           accounts, sessions, CSRF tokens, two-factor, roles, permissions, API tokens, audit
internal/servers        media server configurations, encrypted credentials, adapter construction
internal/providers      provider contract, normalized model, capabilities, registry, detection
  httpx/                shared HTTP + error classification for adapters
  jellyfin/ emby/ plex/ silo/ adapters (one package each)
  all/                  registers every adapter
internal/sessions       state machine (pure), persistence, per-server tracker workers, inventory sync
internal/analytics      statistics queries and time bucketing
internal/library        per-item library tracking: bounded incremental sync, additions and removals, library analytics (see library.md)
internal/rollups        pre-aggregated finished plays (hour, day, month) kept exact by triggers and a refresh worker
internal/events         in-process pub/sub (feeds SSE, notifications, rules, incidents, diagnostics)
internal/notify         notification engine: rules, channels, templates, delivery workers, TLS expiry check
internal/people         linked people across servers, labels and groups, link suggestions (see users.md)
internal/privacy        IP storage and masking settings, selective history deletion, forget user
internal/retention      retention policy registry, daily batched pruning job, storage stats, compaction
internal/backup         consistent backups (VACUUM INTO), verification, scheduled backups, offline restore
internal/reports        scheduled reports: definitions, scheduler, HTML/CSV/JSON rendering, delivery via notify
internal/imports        history import: streaming parsers, server pulls, staging, mapping, batched commit and rollback
internal/diagnostics    playback findings from recorded data, transcoder samples, bounded endpoint tests
internal/incidents      automatic and manual incidents, maintenance windows, daily uptime, public status page
internal/rules          automated rules: conditions, dry run, opt-in enforcement, activity log
internal/alertstate     persistent alert state (cooldowns, holds, episodes, escalations) of notify and rules
internal/integrations   monitoring of Sonarr, Radarr, download clients, Uptime Kuma and similar services
internal/metrics        the opt-in Prometheus endpoint (/metrics)
internal/promtext       Prometheus text exposition format writer and parser
internal/infra          monitoring agents and probes: enrollment, ingestion, rollups, per-location status
internal/agentproto     wire format and limits shared by the server and waywatch-agent
internal/dashboard      Overview layouts: widget catalog, validation, per-account storage (see dashboard.md)
internal/agent          waywatch-agent: config, client, collectors (collect/), probe runner (probe/)
internal/api            REST API, SSE, route table (also generates OpenAPI)
internal/web            embedded SvelteKit build with SPA fallback and hashed-script CSP
frontend/               SvelteKit 3 + Svelte 5 + Tailwind 4 + ECharts source
e2e/                    Playwright browser tests and the fake Jellyfin test fixture
```

## Data flow

1. A **tracker worker** per enabled server loads the stored configuration,
   decrypts the API key, builds the adapter and restores plays that were
   active at the last shutdown.
2. It fetches `Sessions()` — every 10 s while something plays, 30 s when idle,
   60 s when idle but a push channel is connected. Where the server pushes
   events, they replace most fetches while something plays: Emby and Jellyfin
   push whole lists; Plex and Silo events are applied to the adapter's copy of
   the list (`SessionCache`), which is then fetched every 60 s (Plex) or 30 s
   (Silo, which does not push positions) and when an event cannot be applied.
   Fetches caused by events keep a gap of 20 times the last fetch's duration
   (0.75 to 10 s). Failures back off exponentially
   with jitter (cap 2 min) and honour `Retry-After`. A global semaphore bounds
   concurrent outbound requests.
3. Each snapshot goes through the **state machine**, which returns changes.
   Changes are written in **one transaction per snapshot** and published to the
   event hub.
4. The API serves the latest snapshot from memory (no provider call per page
   view) and pushes updates over **Server-Sent Events**.
5. Every 6 hours (and on connect) the worker re-detects identity and
   capabilities and syncs users and libraries. Users and devices seen for the
   first time after a server's baseline sync are published as `user.new` and
   `device.new`.
6. The **notification engine**, the **rule engine**, **incidents** and
   **diagnostics** subscribe to the hub. Incidents open from server status
   changes (and from remote probe results reported by agents); diagnostics
   samples transcoder progress from session snapshots.
7. **Background jobs** run alongside: scheduled reports, integration
   checks, infrastructure rollups, play rollups for statistics (see
   [performance](performance.md)), the daily retention job and the daily
   backup. `cmd/waywatch/main.go` starts them and, on shutdown, stops the
   producers first so the notifier drains last.

## Notifications

`internal/notify` is driven by hub events and never blocks the hub:

- `play.started` and `play.stopped` (the stopped play carries its outcome)
- `server.status`
- `sessions` snapshots, used by the transcoding and bandwidth thresholds
- `user.new` and `device.new`
- `server.tls`, from its own certificate checker, which runs every 12 h

One event-loop goroutine owns all decision state:

1. Converts each hub event into a notification event and matches it against
   the cached rules. These are reloaded through an atomic pointer after every
   API change.
2. Applies the rule's server routing and conditions.
3. Applies deduplication, then the cooldown.
4. Applies each channel's quiet hours.
5. Writes a row to the delivery log for every decision.
6. Schedules escalations for `server_offline`.
7. Records every change of its alert state (cooldowns, holds, episodes,
   pending escalations, agent and check status) and writes them in one
   transaction per handled event (`internal/alertstate`), so a restart
   continues where it stopped.

Accepted deliveries go into a bounded queue, which caps the number of
deliveries queued or waiting for a retry.

- A fixed worker pool renders the sandboxed templates and sends with a
  per-attempt timeout.
- A heap-based scheduler holds retries, using capped exponential backoff with
  jitter and honouring `Retry-After`.
- Channel secrets are decrypted only at send time, and errors are redacted
  before they are logged.
- In-app deliveries are stored in `notifications_inapp` and published as the
  `notification` SSE event.
- Browser push deliveries go to the subscribed browsers of the accounts that
  may see the notification in the inbox. Each message is encrypted for its
  browser (RFC 8291) and signed with the instance's VAPID key (RFC 8292). It
  is sent with a client that only reaches public HTTPS addresses.

On shutdown the engine stops after the trackers, and deliveries still
pending are logged as dropped. Details: [notifications.md](notifications.md).

## Provider contract

`internal/providers/provider.go` defines `Provider` (identity, capabilities,
sessions) plus optional interfaces (`SessionController`, `UserLister`,
`UserManager`, `DeviceLister`, `LibraryLister`, `RecentlyAddedLister`,
`ImageFetcher`, `ScheduledTaskLister`, `EventStreamer`, `HistoryImporter`). A
feature appears in the UI only when the adapter implements the interface
**and** `DetectCapabilities` reports it available for that server instance.

Detection probes unauthenticated identity endpoints in priority order (Silo
first, because its Jellyfin-compatibility port imitates Jellyfin; Plex is
recognised by `GET /identity`).

## Security boundaries

- **Authorization** is checked per route from the route table
  (`internal/api/routes.go`); server scope is enforced in every query that
  returns server data.
- **CSRF:** cookie sessions must send `X-CSRF-Token`; Go's
  `http.CrossOriginProtection` also rejects cross-origin unsafe requests. Bearer
  tokens are exempt (not sent automatically by browsers).
- **Outbound requests** use `security.NewHTTPClient`: the destination IP is
  checked at dial time (no DNS-rebinding bypass), link-local/metadata addresses
  are always refused, redirects must stay on the same host and never downgrade
  from HTTPS. TLS verification is on unless an administrator disables it for a
  specific server. Artwork links of Silo servers use a separate client without
  credentials that reaches public addresses of three named hosts only; its
  redirects are refused when they leave the host.
- **Secrets:** API keys and notification channel secrets (webhook URLs, bot
  tokens, SMTP passwords) are AES-256-GCM encrypted at rest, never returned by
  the API and never logged. Artwork is proxied so browsers never see credentials.
- **CSP:** scripts are limited to same-origin files plus the SHA-256 hashes of
  the inline bootstrap scripts, computed when the binary starts.

## Database

SQLite in WAL mode via `modernc.org/sqlite` (no cgo, so every platform
cross-compiles). One writer connection (`_txlock=immediate`) and a read-only
pool (`query_only`). All timestamps are UTC Unix milliseconds. Every
media-derived row carries `server_id`; deleting a server cascades to its
history. Migrations are forward-only; a database with a newer schema than
the binary is refused ([upgrading.md](upgrading.md)).

Every table with a limited lifetime is described by a policy in the
`internal/retention` registry, which modules register from an `init`
function. The daily retention job is the only thing that prunes by age;
modules keep their own row caps (for example the newest 100 runs per report),
and the few kinds of data that need finer-grained pruning (raw and 5-minute
host metrics, unfinished imports) are pruned by their module and listed as
fixed policies. Retention and privacy controls: [privacy.md](privacy.md).
