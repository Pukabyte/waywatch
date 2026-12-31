# REST API

Everything the web interface does goes through the same REST API under
`/api/v1`, so anything you can do in the UI you can script.

- [OpenAPI document](#openapi-document) and the [API reference](#api-reference-in-the-web-interface)
- [Authentication](#authentication)
- [Permissions](#permissions), [choosing scopes](#choosing-scopes), [curl examples](#examples) and [error examples](#error-examples)
- [Requests](#requests)
- [Lists, paging and filters](#lists-paging-and-filters)
- [Errors](#errors)
- [Rate limits](#rate-limits)
- [Live events (SSE)](#live-events-sse)
- [Endpoints without sign-in](#endpoints-without-sign-in)
- [Versioning](#versioning)

## OpenAPI document

`GET /api/v1/openapi.json` returns an OpenAPI 3.1 description of every
endpoint, generated from the same route table that serves them, so it is
always complete for the running version. It needs a signed-in session or any
valid API token.

Each operation lists:

- its tag, summary and who may call it: `x-access` is `public`, `account`
  (any signed-in account), `permissions` (all of `x-permissions`),
  `any-permission` (one of `x-permissions-any`) or `agent` (the monitoring
  agent's own credential). `x-global: true` marks operations refused to
  accounts limited to specific servers. The description repeats this in words;
- path parameters with their type, and query parameters;
- the request body schema and the response schemas per status code, with
  shared types under `components.schemas` (named after their Go package and
  type, for example `servers.Server`).

Parameter types and schemas are derived from the handlers' source code by
`internal/api/openapigen` (`go generate ./internal/api` writes
`internal/api/openapi_gen.json`; a test fails when it is out of date, and
another checks that every route appears with its permissions). What cannot be
derived is left out rather than guessed: the meaning and allowed values of a
parameter are in the operation summary and the feature pages ([privacy](privacy.md#api),
[incidents](incidents.md#api), [imports](imports.md#api), [agent](agent.md#api)),
and a few bodies read without a Go type (the dashboard layout, history import
uploads) are listed without a schema.

### API reference in the web interface

**Settings → About → API reference** (`/api-docs`) shows the same document in
the interface: endpoints grouped by tag with their permissions, parameters
and schemas. By default it lists only what your account can use (your
permissions and server scope); a switch shows the rest, marked as not
available. It is built into Waywatch, loads nothing from other sites and works
under the normal Content Security Policy.

- **Try it** sends `GET` requests with your browser session.
- Other methods are disabled until you turn on **Allow requests that change
  data**, and each one then asks for confirmation. They are sent with your
  session cookie and the `X-CSRF-Token` header, exactly like the interface
  itself, so they can change or delete data.
- Credentials are never put into a URL: values that look like a Waywatch
  token, and parameters named like secrets, are refused.
- Responses are shown with secrets hidden (tokens, passwords, keys and
  anything that looks like a Waywatch credential). Create API tokens under
  Settings → API tokens, where the token is shown once.
- Agent endpoints are listed but cannot be tried: they need an agent
  credential.

To use the document with another tool, download it:

```sh
curl -H "Authorization: Bearer $WAYWATCH_TOKEN" https://waywatch.example.com/api/v1/openapi.json
```

## Authentication

### API tokens

Scripts, scrapers and other programs should use an API token:

```sh
curl -H "Authorization: Bearer wwt_..." https://waywatch.example.com/api/v1/history?limit=10
```

- Create tokens under **Settings → API tokens**, or with
  `POST /api/v1/auth/tokens` from a signed-in browser session:
  `{"name": "backup script", "scopes": ["settings.manage"], "ttl_days": 90}`.
  The response contains the token once (`wwt_` followed by 43 characters);
  Waywatch stores only a hash.
- **Scopes** are permissions (see [Permissions](#permissions)). At least one
  is required, `*` is not allowed, and you can only grant permissions your
  own role has.
- **Effective permissions** are re-evaluated on every request: the token's
  scopes that the owning account's *current* role still grants, limited to
  the account's servers. A token can never do more than its account, and a
  disabled account's tokens stop working.
- **Expiry:** `ttl_days` from 1 to 3650, or `0` for no expiry. The UI offers
  30 days, 90 days, 1 year and never.
- `GET /api/v1/auth/tokens` lists your tokens with `last_used_at` (updated at
  most once a minute); `DELETE /api/v1/auth/tokens/{id}` revokes one.
- Tokens skip two-factor sign-in, so treat them like passwords.
- A token cannot create other tokens, change the password, change two-factor
  settings or create agent enrollment tokens.

The `Authorization` header must start with `Bearer `. A request with any
other `Authorization` header is rejected; it does not fall back to the
cookie.

Agent credentials (`wwa_`) and enrollment tokens (`wwe_`) are only valid on
the agent endpoints and never as API tokens.

### Browser sessions and CSRF

The web interface signs in with `POST /api/v1/auth/login`
(`{"username", "password"}`), which sets the `waywatch_session` cookie
(`HttpOnly`, `SameSite=Lax`, `Secure` over HTTPS) and returns the account and
a `csrf_token`. If two-factor sign-in is on, `account.mfa_pending` is `true`
and every other endpoint answers `401 mfa_required` until
`POST /api/v1/auth/totp/verify` (`{"code": "123456"}`) succeeds. Sessions last
30 days, or 7 days without use. `POST /api/v1/auth/logout` ends the session.
[Single sign-on](single-sign-on.md) sets the same cookie.

Requests authenticated by the cookie that use a method other than `GET`,
`HEAD` or `OPTIONS` must send the session's token in an `X-CSRF-Token`
header; otherwise they get `403 csrf`. The token is in the `csrf_token` field
of the sign-in, two-factor and `GET /api/v1/auth/me` responses. Requests with
a bearer token do not need it, because browsers never send those
automatically.

Independently, Go's cross-origin protection rejects state-changing requests
whose `Origin` or `Sec-Fetch-Site` headers show they come from another site
(plain-text `403`). `WAYWATCH_BASE_URL` is trusted as an origin. Programs
that send neither header, such as `curl`, are not affected.

## Permissions

| Permission | Description |
|---|---|
| `activity.view` | View live activity |
| `history.view` | View playback history |
| `history.delete` | Delete playback history |
| `history.import` | Import and roll back historical plays |
| `users.view` | View media server users |
| `users.view_ip` | View IP addresses and locations |
| `users.manage` | Link users, manage labels and server accounts |
| `libraries.view` | View libraries |
| `stats.view` | View statistics |
| `servers.view` | View servers and their status |
| `servers.manage` | Add, edit and remove media servers |
| `diagnostics.run` | Run diagnostics |
| `incidents.view` | View incidents, uptime and maintenance windows |
| `incidents.manage` | Create and update incidents and maintenance windows |
| `streams.terminate` | Stop streams |
| `streams.message` | Send messages to viewers |
| `notifications.view` | View notification settings |
| `notifications.manage` | Manage notifications |
| `reports.view` | View scheduled reports, previews, run history and downloads |
| `reports.manage` | Create, change, delete and send scheduled reports |
| `infrastructure.manage` | Manage infrastructure agents and probes |
| `settings.manage` | Manage application settings and backups |
| `accounts.manage` | Manage Waywatch accounts and roles |
| `audit.view` | View the audit log |
| `metrics.view` | Scrape the Prometheus metrics endpoint |
| `integrations.view` | View external integrations and their status |
| `integrations.manage` | Add, edit and remove external integrations |
| `rules.view` | View automated rules and their activity log |
| `rules.manage` | Create, change and test automated rules (enforcing rules also needs `streams.message` / `streams.terminate`) |

`GET /api/v1/auth/permissions` returns this list with descriptions. Built-in
roles: **admin** (everything), **operator** (viewing, IP addresses,
diagnostics, stream control and incident management, plus read access to
notifications, reports, integrations, metrics and rules) and **viewer**
(read-only, without IP addresses). `GET /api/v1/roles` shows the exact permissions of each.

**Custom roles** are any other set of these permissions. Create them under
**Settings → Accounts → Roles** or with `POST /api/v1/roles`
(`{"name", "description", "permissions"}`), replace them with
`PUT /api/v1/roles/{id}` and delete them with `DELETE /api/v1/roles/{id}`. A
changed role applies to its accounts at once (open live streams within a
minute). Built-in roles cannot be changed, and a role that accounts still use
cannot be deleted.

`PATCH /api/v1/accounts/{id}` gives an account another `role_id`,
`server_scope` (`null` for every server) or `disabled` state. Somebody with
`accounts.manage` can only give out, change or take away permissions they have
themselves, and nobody can change their own account this way. An API token only
counts with its own scopes here: it needs `accounts.manage` and every
permission of the role it assigns, and cannot create administrators.

Accounts can be limited to some servers. Lists and statistics then only
include those servers, single items from other servers answer `404`, and
settings that cover every server (metrics, status page, infrastructure,
integrations, notification settings, reports and rules changes) answer
`403`. Changing linked people, labels and groups also needs an account that
is not limited to specific servers ([users.md](users.md#who-can-do-what)).

Without `users.view_ip`, IP addresses are hidden or reduced to their network,
depending on the privacy settings ([privacy.md](privacy.md#ip-addresses)).

### Choosing scopes

A token's scopes are the permissions it may use, so give it only what the
job needs. A request that needs several permissions needs all of them: the
`403` names only the first one missing in its `hint`.

| Job | Scopes |
|---|---|
| Prometheus scraper | `metrics.view` |
| Home Assistant sensors ([home-assistant.md](home-assistant.md)) | `activity.view`, `servers.view`, `history.view` |
| Read live sessions | `activity.view` |
| Read history, or export it | `history.view` |
| Statistics and charts | `stats.view` |
| Library items and watch analytics | `libraries.view` (`stats.view` as well for the play-based lists) |
| Request manager view ([integrations.md](integrations.md#requests-and-whether-they-were-watched)) | `integrations.view`, `libraries.view`, `history.view` |

### Examples

The examples use `$WAYWATCH_TOKEN` for a token and
`https://waywatch.example.com` for your address. Responses are shortened.

Create a token from a signed-in browser session (tokens cannot create
tokens; a browser session also needs the `X-CSRF-Token` header, see
[Browser sessions and CSRF](#browser-sessions-and-csrf)). The easiest way is
**Settings → API tokens**.

```sh
curl -X POST https://waywatch.example.com/api/v1/auth/tokens \
  -H "Cookie: waywatch_session=..." -H "X-CSRF-Token: ..." -H "Content-Type: application/json" \
  -d '{"name": "dashboard", "scopes": ["activity.view", "servers.view"], "ttl_days": 90}'
# 201 {"token": "wwt_...", "note": "Copy this token now. It will not be shown again."}
```

Who is watching right now (needs `activity.view`; one entry per server you can see):

```sh
curl -H "Authorization: Bearer $WAYWATCH_TOKEN" https://waywatch.example.com/api/v1/sessions
# {"servers": [{"server_id": 1, "server_name": "Home", "status": "online", "sessions": [...]}], "generated_at": "..."}
```

The last 20 transcodes from one server in a time range (needs `history.view`;
times are Unix milliseconds):

```sh
curl -G -H "Authorization: Bearer $WAYWATCH_TOKEN" https://waywatch.example.com/api/v1/history \
  --data-urlencode server_id=1 --data-urlencode method=transcode --data-urlencode limit=20 \
  --data-urlencode from=1764547200000
# {"total": 84, "limit": 20, "offset": 0, "items": [...]}
```

Export the whole history as CSV (the same filters apply):

```sh
curl -H "Authorization: Bearer $WAYWATCH_TOKEN" "https://waywatch.example.com/api/v1/history/export?format=csv" -o history.csv
```

Totals for the last 30 days, and the most played movies (needs `stats.view`;
`from` and `to` default to the last 30 days):

```sh
curl -H "Authorization: Bearer $WAYWATCH_TOKEN" https://waywatch.example.com/api/v1/stats/summary
# {"plays": 412, "watched_ms": ..., "unique_users": 7, "transcode": 31, "from": ..., "to": ...}
curl -H "Authorization: Bearer $WAYWATCH_TOKEN" "https://waywatch.example.com/api/v1/stats/top?kind=movie"
```

Items nobody has watched in 90 days (needs `libraries.view` and `stats.view`):

```sh
curl -H "Authorization: Bearer $WAYWATCH_TOKEN" "https://waywatch.example.com/api/v1/library/watch?kind=never&min_age_days=90&limit=25"
# {"kind": "never", "items": [...], "total": 130, "size_bytes": ..., "history_start": ...}
```

Failed notification deliveries, paged with `before` (needs `notifications.view`):

```sh
curl -H "Authorization: Bearer $WAYWATCH_TOKEN" "https://waywatch.example.com/api/v1/notifications/deliveries?status=failed&limit=100"
curl -H "Authorization: Bearer $WAYWATCH_TOKEN" "https://waywatch.example.com/api/v1/notifications/deliveries?status=failed&limit=100&before=5120"
```

Requests that were never watched, and the flat summary Home Assistant reads:

```sh
curl -H "Authorization: Bearer $WAYWATCH_TOKEN" "https://waywatch.example.com/api/v1/requests?filter=unwatched&unwatched_days=30"
curl -H "Authorization: Bearer $WAYWATCH_TOKEN" https://waywatch.example.com/api/v1/ha/summary
```

Scripts should check the HTTP status first and read `error.code` for the
reason; see [Errors](#errors).

### Error examples

```sh
curl -i https://waywatch.example.com/api/v1/servers
# 401 {"error": {"code": "unauthenticated", "message": "Sign in to continue."}}

curl -H "Authorization: Bearer $TOKEN_WITH_ONLY_STATS" https://waywatch.example.com/api/v1/servers
# 403 {"error": {"code": "forbidden", "message": "You do not have permission to do this.", "hint": "servers.view"}}

curl -H "Authorization: Bearer $WAYWATCH_TOKEN" "https://waywatch.example.com/api/v1/requests?filter=nope"
# 400 {"error": {"code": "bad_request", "message": "filter must be all, unwatched, watched or waiting"}}

curl -H "Authorization: Bearer $WAYWATCH_TOKEN" https://waywatch.example.com/api/v1/nothing
# 404 {"error": {"code": "not_found", "message": "No such API endpoint."}}
```

## Requests

- Request bodies are JSON. If a `Content-Type` is sent it must be
  `application/json` (`415 unsupported_media_type` otherwise). Bodies are
  limited to 1 MiB (larger ones fail as invalid JSON), and unknown fields are
  rejected with `400`. History import uploads and import mappings have their
  own limits ([imports.md](imports.md#api)).
- Timestamps are Unix milliseconds (UTC) in requests and responses, except
  the CSV history export, which uses RFC 3339.
- Destructive operations usually need a confirmation parameter, for example
  `DELETE /api/v1/servers/{id}?confirm=<server name>` or `?confirm=true`;
  without it they answer `400`.
- Responses carry `Cache-Control: no-store`.

## Lists, paging and filters

There are two paging styles, depending on the endpoint:

- **Offset paging** (`limit`, `offset`) with a `total` in the response, for
  history and users. Example:

  ```text
  GET /api/v1/history?server_id=1&from=1764547200000&to=1767225600000&method=transcode&limit=50&offset=100
  → {"total": 812, "limit": 50, "offset": 100, "items": [...]}
  ```

  History filters: `server_id`, `user_id`, `person_id` (every account linked
  to a person), `label_id` (accounts with a label or group), `from` / `to` (start time, Unix
  ms), `provider`, `method`, `type`, `outcome`, `q` (text search, at most 100
  characters), `include_active=1`; `sort=started_asc`, `watched_desc` or `watched_asc`
  (default newest first). `limit` is 1–500 (default 50).
  `GET /api/v1/history/export?format=csv|json` takes the same filters.

- **Keyset paging** (`before`, `limit`) for logs and timelines that grow at
  the top: results are newest first, and the next page is requested with
  `before=<id of the last item>`. Examples:

  ```text
  GET /api/v1/audit?limit=100&before=5120             → {"entries": [...]}
  GET /api/v1/incidents?status=resolved&before=88     → {"incidents": [...]}
  GET /api/v1/notifications/deliveries?status=failed  → {"deliveries": [...]}
  GET /api/v1/rules/log?rule_id=3&before=900          → {"entries": [...]}
  ```

Each list names its own array (`items`, `entries`, `incidents`, ...). Limits
outside the allowed range are clamped and unparsable numbers fall back to the
default rather than failing. Statistics endpoints take `from`, `to` (default
the last 30 days, at most 5 years), `server_id` and `tz` (an IANA time zone
such as `Europe/Berlin`).

There is no general `sort`/`order` parameter; where an endpoint supports
sorting, it is listed in its summary in the OpenAPI document.

## Errors

Errors are JSON with an HTTP status:

```json
{"error": {"code": "forbidden", "message": "You do not have permission to do this.", "hint": "settings.manage"}}
```

`hint` is optional. For permission errors it names the missing permission.

| Code | Status | Meaning |
|---|---|---|
| `bad_request` | 400 | Invalid input; `message` says what |
| `unauthenticated` | 401 | No valid session or token |
| `mfa_required` | 401 | Sign-in waits for a two-factor code |
| `invalid_credentials` | 401 | Wrong user name or password |
| `invalid_code` | 401 | Wrong two-factor or recovery code |
| `forbidden` | 403 | Missing permission or outside the account's servers |
| `csrf` | 403 | Missing or wrong `X-CSRF-Token` on a cookie request |
| `not_found` | 404 | No such item, or an unknown `/api/` path |
| `busy`, `conflict`, `unsupported`, `setup_done` | 409 | The operation cannot run now, or is not supported by that server |
| `confirmation_required` | 409 | A retention change would delete data; the body also has `changes` |
| `preview_changed` | 409 | A history deletion no longer matches its preview; the body also has `preview` |
| `too_large` | 413 | Upload or agent report over its limit |
| `unsupported_media_type` | 415 | Body is not JSON |
| `connection_failed` | 422 | Adding a server failed its connection test; the body also has `test` |
| `locked` | 423 | Account locked after failed sign-ins |
| `rate_limited` | 429 | See [Rate limits](#rate-limits) |
| `internal` | 500 | Unexpected error; details are in the server log |
| `provider_error`, `provider_<kind>` | 502 | The media server failed the request |
| `unavailable` | 503 | The feature is not running |

Exceptions: `/healthz`, `/metrics` and cross-origin rejections answer in
plain text.

## Rate limits

There is no general request limit. These endpoints are limited per window of
one minute:

| What | Limit |
|---|---|
| Sign-in, first-run setup and two-factor codes (shared) | 10 per client address |
| `GET /api/v1/public/status` | 120 per client address |
| `GET /metrics` | 120 per client address |
| Notification channel test | 6 per channel |
| Integration test and check | 30 per account |
| Report "send now" | 3 per report |
| Rule test | 20 per account |
| Agent enrollment | 10 per client address |
| Agent requests | 120 per agent |
| Failed agent authentication | 30 per client address |

Each diagnostics endpoint test can run at most once every 30 seconds, and
each endpoint group can be compared manually at most once a minute (that
`429` carries `Retry-After`). A
limited request gets `429 rate_limited` with a `Retry-After` header in
seconds (the diagnostics cooldown answers `429` without one). No
`X-RateLimit-*` headers are sent. The client address is taken from
`X-Forwarded-For` only for [trusted proxies](reverse-proxy.md).

## Live events (SSE)

`GET /api/v1/stream` is a Server-Sent Events stream. It needs
`activity.view` or `notifications.view` and works with a session or an API
token:

```sh
curl -N -H "Authorization: Bearer $WAYWATCH_TOKEN" https://waywatch.example.com/api/v1/stream
```

- The stream starts with `retry: 3000`, then one `sessions` event per server
  you can see, carrying that server's current snapshot.
- Later events have the form
  `event: <topic>` / `data: {"server_id": 1, "at": <ms>, "data": {...}}`.
- A comment line `: keepalive` is sent every 25 seconds.
- Events have no `id`, and `Last-Event-ID` is not used: after reconnecting
  you receive fresh `sessions` snapshots, not the events you missed. Use the
  REST endpoints to catch up on history.
- Every minute the server re-checks the session or token and closes the
  stream if it was revoked or lost both permissions; other permission
  changes apply at the next connection.

| Topic | Sent when | Needs |
|---|---|---|
| `sessions` | A server's live session snapshot changes | `activity.view` |
| `play.started`, `play.stopped`, `play.paused`, `play.resumed` | A play changes state | `activity.view` |
| `server.status`, `server.changed`, `server.tls` | A server goes online or offline, is edited, or its certificate is checked | `activity.view` |
| `user.new`, `device.new` | A user or device is seen for the first time | `activity.view` |
| `incident` | An incident opens, changes or resolves | `activity.view` |
| `availability.observation`, `agent.status`, `probe.result`, `probe.status` | Infrastructure events ([agent.md](agent.md#events)) | `activity.view` |
| `integration.status` | An integration's state changes | `activity.view` |
| `notification` | A new in-app notification | `notifications.view` |

Events that belong to a server are only sent to accounts that may see that
server. Events without a server (`incident`, `integration.status`, some
infrastructure events) go to every account with the permission. IP addresses
in session snapshots are hidden or masked for accounts without
`users.view_ip`.

Behind a reverse proxy, the stream must not be buffered; see
[reverse-proxy.md](reverse-proxy.md).

## Endpoints without sign-in

| Endpoint | Purpose |
|---|---|
| `GET /healthz` | `200 ok` or `503 database unavailable` (plain text), for health checks |
| `GET /api/v1/health` | `{"status": "ok" \| "degraded", "version": "..."}` |
| `GET /api/v1/setup/status` | Whether first-run setup is needed, and the version |
| `POST /api/v1/setup/admin` | Create the first administrator; only while no account exists |
| `POST /api/v1/auth/login`, `/logout`, `/totp/verify` | Sign-in |
| `GET /api/v1/public/status` | The public status page, only when enabled ([incidents.md](incidents.md#public-status-page)) |
| `GET /metrics` | Prometheus metrics, only when enabled; normally needs a token with `metrics.view` ([prometheus.md](prometheus.md)) |
| `/api/v1/agent/*` | Agent enrollment and reports; authenticated with agent credentials, not sessions or API tokens ([agent.md](agent.md)) |

## Versioning

The API is versioned by its path prefix, `/api/v1`. Waywatch is pre-release
and follows [Semantic Versioning](https://semver.org/); while the version is
below 1.0, endpoints and fields may still change between releases, and the
changelog lists such changes. The OpenAPI document of your running version is
always the authoritative description. The JSON history export carries its own
format identifier (`waywatch.history.v1`).
