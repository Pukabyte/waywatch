# Security audit

An independent review of the whole codebase before the first release. This
page records what was examined, how, what was found and what was done about
it, so later reviews can start from here.

## Scope

- **Server** (`cmd/waywatch`, `internal/...`): every route in the API route
  table and its handler, authentication, sessions, API tokens, two-factor
  sign-in, CSRF and cross-origin protection, server scoping, the event
  stream, `/metrics`, the public status page, setup, backups, imports,
  exports, reports, notifications, rules, diagnostics, incidents,
  integrations and the infrastructure agent protocol.
- **Outbound requests**: media server adapters, notification drivers
  (including SMTP), integrations, diagnostic endpoint tests, import pulls,
  the TLS certificate checker and the agent's probes.
- **Agent** (`cmd/waywatch-agent`, `internal/agent`): server URL and
  credential handling, probe limits.
- **Web UI** (`frontend/`): HTML injection, URL handling, the Content
  Security Policy, browser storage and the service worker.
- **Supply chain and deployment**: Go and npm dependencies, Docker images,
  GitHub workflows.

## Method

1. Walked the route table (`internal/api/routes.go` and every `*Routes()`
   slice it appends) and read each handler for permission checks, server
   scoping on list, detail and write paths, identifier lookups that could
   reach another server's data, confirmation of destructive actions and
   audit logging.
2. Followed each security-relevant input to its sink: SQL (searched for
   every query built by concatenation), templates, CSV writers, file paths,
   JSON decoders and response readers (size limits), outbound dials.
3. Searched logs, error paths and API response types for secrets; checked
   token generation, hashing and comparisons.
4. Read the frontend for `{@html}`, DOM sinks, links built from data,
   redirect handling, storage and the service worker.
5. Ran `govulncheck ./...` and `pnpm audit` in `frontend/` and `e2e/`
   (no known vulnerabilities on 2026-12-15) and reviewed the Dockerfiles
   and workflows.
6. Wrote a regression test for every fix, and tests that walk the route
   table so new routes are checked without new test code (below).

## Route coverage tests

`internal/api/routes_guard_test.go` enumerates the route table:

- Every route must be listed in `publicRoutes`, listed in
  `anyAccountRoutes` with a reason, or declare permissions. A new route
  that does none of these fails `TestRouteTableIsClassified`.
- Every non-public route answers 401 to anonymous requests and to agent
  credentials, enrollment tokens, unknown API tokens and unknown cookies.
- For each permission a route declares, a token holding every other
  permission gets 403 naming that permission.
- Every unsafe non-public route refuses a valid session cookie without, or
  with a wrong, `X-CSRF-Token`; logout and two-factor verification check the
  token themselves.
- Every unsafe route refuses a cross-site request (`Sec-Fetch-Site:
  cross-site`) even with a valid session and CSRF token.
- A session waiting for its second factor gets 401 `mfa_required`
  everywhere.
- Routes needing `accounts.manage`, `audit.view` or `settings.manage`
  refuse a scoped administrator.
- Agent routes refuse user sessions and API tokens; user routes refuse agent
  credentials.

## Findings

Severity reflects impact in Waywatch's threat model: a self-hosted service
whose accounts may be restricted to some media servers, with an optional
public status page and metrics endpoint.

| # | Severity | Location | Finding | Status |
|---|----------|----------|---------|--------|
| 1 | High | `internal/api/servers_handlers.go` (`testServer`) | The connection test accepted `server_id` to reuse a stored API key and sent it to the URL in the request, without checking the caller's server scope. A manager restricted to one server could send another server's key to a host it controls. | Fixed: the key is only reused for servers the caller can access. `TestServerTestCannotBorrowAnOutOfScopeKey` |
| 2 | High | `internal/api/server.go` (`authed`), account, audit, backup, privacy, retention and status page routes | Server scope was not applied to routes that act on every server. A scoped administrator could create an unscoped administrator (escaping the scope), download a backup of the whole database (all servers' history, password hashes, encrypted secrets), read the full audit log and change retention or privacy settings for every server. | Fixed: routes requiring `accounts.manage`, `audit.view` or `settings.manage` refuse scoped accounts (`internal/api/guard.go`); the UI hides them. `TestScopedAccountsCannotUseGlobalRoutes`, `TestBackupsNeedAnUnscopedAccount` |
| 3 | Medium | `internal/api/metrics_handler.go` | `/metrics` accepted a session or token of a scoped account holding `metrics.view` (the built-in operator role has it) and returned metrics for every server. | Fixed: scoped accounts get 403. `TestMetricsRefuseScopedAccounts` |
| 4 | Medium | `internal/api/sessions_handlers.go` (`streamTopicAllowed`) | The event stream forwarded every hub topic except notifications to any `activity.view` holder: incidents, agent status, probe results and status, integration status and availability observations. Most carry no server id, so they also crossed server scopes. | Fixed: activity topics are an allowlist; anything else is never forwarded. `TestStreamTopicPermissions` |
| 5 | Medium | `internal/api/imports_handlers.go` | A scoped account with `history.import` could list every import and read, analyze, cancel or delete imports of other accounts, including pulls from servers outside its scope. | Fixed: scoped accounts only see imports they created whose source, mapped and written servers are all in scope. `TestImportsAreHiddenFromOtherScopedAccounts` |
| 6 | Medium | `internal/security/netguard.go` (`DestPolicy.Check`) | IPv4 addresses embedded in IPv6 translation forms were not checked. On an IPv6-only network with NAT64, `64:ff9b::a9fe:a9fe` reaches `169.254.169.254`, bypassing the rule that metadata and link-local addresses are always refused; 6to4 and IPv4-compatible forms likewise. `0.0.0.0/8` (other than `0.0.0.0`) and `255.255.255.255` were not refused. | Fixed: embedded IPv4 is checked for NAT64, 6to4 and IPv4-compatible addresses; the local-use NAT64 prefix and site-local addresses count as private; `0.0.0.0/8` and broadcast are always refused. `TestDestPolicyEmbeddedIPv4`, `FuzzDestPolicy` |
| 7 | Low | `internal/auth/auth.go`, `internal/auth/totp.go` | The failed sign-in counter was read before the password check and written afterwards, so concurrent wrong passwords overwrote each other and an attacker got more than eight guesses per lockout. | Fixed: password and code failures increment and lock in one statement. `TestConcurrentFailuresLockTheAccount` |
| 8 | Low | `internal/api/infra_handlers.go` | Probe checks tied to a media server were listed and readable (with results) by scoped accounts outside that server's scope. | Fixed: such checks are hidden. `TestProbeReadsRespectServerScope` |
| 9 | Low | `internal/api/history_handlers.go` (`exportHistory`) | The CSV export guarded names and titles against spreadsheet formulas but not item type, decisions, codecs, resolutions, outcome, end reason, source or IP address. These come from the media server or from imported files. | Fixed: every text column is guarded (the importer already undoes the guard on every column). `TestHistoryCSVGuardsEveryTextColumn` |
| 10 | Low | `internal/api/server.go` (`rateLimiter`) | Per-client limits (sign-in, two-factor, setup, metrics, public status) were keyed by full address, so an IPv6 client could rotate addresses within its /64. | Fixed: IPv6 clients are grouped by /64. `TestLimiterKeyGroupsIPv6Networks` |
| 11 | Low | `frontend/src/lib/session.svelte.ts` (`safeNext`) | The post-login redirect check used string prefixes; `/<tab>/host` passes and browsers strip the tab, giving `//host`. SvelteKit's `goto` refuses external URLs, so this was not exploitable as an open redirect, but the check was wrong. | Fixed: the target is parsed against a fixed origin (`frontend/src/lib/redirect.ts`). `redirect.test.ts` |
| 12 | Info | `internal/api/infra_handlers.go` (`agentEnroll`) | Agent enrollment, which creates a new credential, was logged but not written to the audit log. | Fixed: recorded as `infra.agent_enrolled`. |
| 13 | Info | parsers without fuzz targets | The Prometheus text parser (fed by external services), probe check validation (run by agents on what the server sends), notification template rendering and server URL validation had no fuzz targets. | Added `FuzzParse`, `FuzzNormalizeCheck`, `FuzzTemplateSandbox`, `FuzzValidateServerURL`, `FuzzDestPolicy`; each ran clean for at least 20 s. |

## Reviewed and found sound

- **SQL**: every query is parameterized. Concatenated fragments are fixed
  clauses, `?` placeholder lists or column names from code; the Playback
  Reporting query sent to the media server only embeds integers and a
  formatted timestamp.
- **Sessions and tokens**: 256-bit random session and API tokens, stored as
  SHA-256; CSRF tokens compared in constant time; cookies `HttpOnly`,
  `SameSite=Lax`, `Secure` over HTTPS or when configured. API tokens are the
  intersection of their scopes and the account's current role, cannot mint
  tokens, change passwords or two-factor settings, or create enrollment
  tokens.
- **Passwords**: Argon2id with bounded concurrency; unknown usernames burn
  the same time; parameters in stored hashes are range-checked.
- **Two-factor**: codes are replay-protected per time step, failures count
  toward the account lockout, the MFA-pending session holds no permissions.
- **Setup**: the first administrator is created in a transaction that fails
  once any account exists.
- **Agent protocol**: credentials (`wwa_`), enrollment tokens (`wwe_`) and
  user tokens (`wwt_`) are distinguished by prefix and looked up by hash;
  enrollment consumes the token with a conditional update in the same
  transaction (tested under concurrency); bodies are size-limited and
  per-IP failure and per-agent request limits apply.
- **Outbound requests**: every client dials through the destination policy
  at connect time, redirects stay on the same host and never downgrade from
  HTTPS, bodies are size-limited, TLS verification is on unless an
  administrator disables it per server or integration. Diagnostic endpoint
  tests reach private or loopback addresses only when saved by an account
  with `servers.manage`. SMTP never sends a password over plain text except
  to localhost.
- **Secrets**: media server keys, channel and integration secrets are
  AES-256-GCM encrypted, never returned and never logged; provider errors
  redact keys; the one place a key is in a URL (Emby's WebSocket) is
  redacted.
- **Templates**: notification templates run in a sandboxed `text/template`
  (no `define`, `range` only over sessions, output cap, timeout); reports
  use `html/template`, are previewed in a `sandbox=""` iframe and are
  downloaded with a `sandbox` CSP.
- **Files**: backup names match a strict pattern; import uploads are
  streamed to `<id>.upload` with a size cap; no archive or compression
  handling exists.
- **Frontend**: no `{@html}` or DOM HTML sinks; links are built from route
  helpers; the CSP allows scripts only from the origin plus hashed inline
  bootstrap scripts; `localStorage` holds appearance preferences and the
  selected server only; the service worker never caches `/api/`.
- **Public surfaces**: the status document is opt-in, cached, rate-limited
  and built from public incidents and display names only; `/metrics` is
  disabled by default and has no user, item, device or address labels.
- **Dependencies**: `govulncheck` and `pnpm audit` report nothing. CI runs
  `govulncheck`, `pnpm audit` for the frontend, and gitleaks.
- **Containers**: distroless, non-root (65532), compose runs read-only with
  all capabilities dropped and `no-new-privileges`; the agent image needs no
  privileges.
- **Workflows**: triggered by `push` and `pull_request` (no
  `pull_request_target` or `workflow_run`), top-level `contents: read`,
  write permissions only on the release jobs that need them, no untrusted
  event fields interpolated into `run:` steps.

## Accepted risks

- **Managers can point a server or integration at a new URL with its stored
  secret.** Updating a server's URL keeps its key, and a connection or
  integration test can reuse a stored secret against a new URL. Anyone with
  `servers.manage` or `integrations.manage` (for that server) can already
  change the URL, so this grants nothing new. Both are administrator
  permissions.
- **Notification, integration and media server destinations may be private
  or loopback addresses.** Self-hosted services live on the LAN. These are
  configured only by `notifications.manage`, `integrations.manage` and
  `servers.manage`, which are not in the operator or viewer roles; link-local
  and metadata addresses stay blocked. Failure messages include a short,
  redacted excerpt of the response, which helps setup but is a small read
  oracle for those administrators.
- **Account lockout can be triggered by anyone who knows a username**
  (8 failures lock for 15 minutes). This is the usual trade-off against
  online guessing; the per-client limit slows it down.
- **A scoped account sees incidents that touch any of its servers**,
  including the other servers' ids in that incident. Incidents spanning
  servers are rare and only ids and titles are shared.
- **`accounts.manage` is limited to the holder's own permissions.** Since
  custom roles exist, an account manager cannot create, promote, change or
  disable an account, or change a role, with more permissions than they have.
  It still requires an unscoped account.
- **The session token is not rotated when the second factor is verified.**
  The cookie is `HttpOnly` and set only by the server, so fixing a victim's
  session would need a separate cookie-injection flaw.
- **`/api/v1/health` and `/api/v1/setup/status` disclose the version.** The
  UI needs it before sign-in and it helps operators; it is not secret.
- **Workflow actions are pinned to major versions, not commit hashes, and
  gitleaks is downloaded without checksum verification.** Both come from
  GitHub over HTTPS; pinning hashes is a maintenance choice for the
  maintainers.

## Residual risks

- Teredo (`2001::/32`) addresses are not unpacked; reaching a private IPv4
  host through a Teredo relay is not practical, but they are not refused.
- `text/template` execution cannot be cancelled: a template that hits the
  one-second timeout keeps its goroutine until it finishes. The sandbox
  bounds range depth, output and source size, so this is bounded work.
- Media server data (titles, names, client strings) is untrusted and shown
  in the UI, notifications and reports. It is escaped by Svelte,
  `html/template` and the per-channel escapers; new output paths must keep
  doing so.
- Rules, notification triggers and channels are being extended in parallel
  with this audit; new triggers or channels should be checked against the
  same server-scope rules (`requireGlobal`, `ruleVisible`) and added to the
  stream allowlist only deliberately.
