# Architecture

Waywatch is a modular monolith: one Go process serving the API, the embedded
web UI and the background workers, backed by one SQLite database.

```text
cmd/waywatch            entry point, wiring, graceful shutdown, container healthcheck
internal/config         env + flag configuration
internal/database       SQLite (pure Go driver, WAL), single writer + reader pool, migrations runner
migrations/             versioned SQL migrations (embedded)
internal/security       AES-GCM secret box, Argon2id, SSRF-safe HTTP client, URL validation
internal/auth           accounts, sessions, CSRF tokens, roles, permissions, API tokens, audit
internal/providers      provider contract, normalized model, capabilities, registry, detection
  httpx/                shared HTTP + error classification for adapters
  jellyfin/ emby/ silo/ adapters (one package each)
  all/                  registers every adapter
internal/sessions       state machine (pure), persistence, per-server tracker workers, inventory sync
internal/analytics      statistics queries and time bucketing
internal/events         in-process pub/sub (feeds SSE and notifications)
internal/notify         notification engine: rules, channels, templates, delivery workers, TLS expiry check
internal/privacy        IP storage and masking settings, selective history deletion, forget user
internal/retention      retention policy registry, daily batched pruning job, storage stats, compaction
internal/reports        scheduled reports: definitions, scheduler, HTML/CSV/JSON rendering, delivery via notify
internal/imports        history import: streaming parsers, server pulls, staging, mapping, batched commit and rollback
internal/api            REST API, SSE, route table (also generates OpenAPI)
internal/infra          monitoring agents and probes: enrollment, ingestion, rollups, per-location status
internal/agentproto     wire format and limits shared by the server and waywatch-agent
internal/agent          waywatch-agent: config, client, collectors (collect/), probe runner (probe/)
cmd/waywatch-agent      the separate monitoring agent binary (see agent.md)
internal/web            embedded SvelteKit build with SPA fallback and hashed-script CSP
frontend/               SvelteKit 3 + Svelte 5 + Tailwind 4 + ECharts source
```

## Data flow

1. A **tracker worker** per enabled server loads the stored configuration,
   decrypts the API key, builds the adapter and restores plays that were
   active at the last shutdown.
2. It polls `Sessions()` — every 10 s while something plays, 30 s when idle,
   60 s when idle but a push channel is connected. Push events (where the
   server has them) trigger an immediate poll. Failures back off exponentially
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
6. The **notification engine** subscribes to the hub (see below).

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
first, because its Jellyfin-compatibility port imitates Jellyfin).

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
  specific server.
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
history. Retention and privacy controls: [privacy.md](privacy.md).
