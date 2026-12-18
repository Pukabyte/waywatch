# Troubleshooting

Each entry lists the symptom, the cause and the fix. Messages in *italics* or
code blocks are what Waywatch prints or shows.

- [Getting logs](#getting-logs)
- [Waywatch does not start](#waywatch-does-not-start)
- [Adding a media server](#adding-a-media-server)
- [A server goes offline or shows errors later](#a-server-goes-offline-or-shows-errors-later)
- [Signing in](#signing-in)
- [Live updates behind a proxy](#live-updates-behind-a-proxy)
- [Database and disk](#database-and-disk)
- [Monitoring agent](#monitoring-agent)
- [Status page and metrics](#status-page-and-metrics)
- [API errors](#api-errors)

## Getting logs

Waywatch logs to standard output.

| Install | Command |
|---|---|
| Docker Compose | `docker compose logs -f waywatch` |
| Docker | `docker logs -f waywatch` |
| systemd | `journalctl -u waywatch -f` |
| Terminal | the console it runs in |

For more detail, set `WAYWATCH_LOG_LEVEL=debug` (or `--log-level debug`) and
restart. Debug logs add a line for every API request with its method, path,
status and duration. `WAYWATCH_LOG_FORMAT=json` gives one JSON object per
line for log collectors.

Logs never contain API keys, passwords, tokens or notification secrets;
errors from notification channels are redacted before they are logged.
Still, check a log before posting it publicly: it contains server names,
host names and, at debug level, request paths.

Any API request that fails with *Internal server error.* logs the real cause
as `request failed` with the method, path and error.

The agent logs to standard error (or to `agent.log` next to its configuration
file when it runs as a Windows service); `--log-level debug` works the same
way.

## Waywatch does not start

**`create data dir: ... permission denied`, `open database: ...`,
`attempt to write a readonly database`, or `create secret key: open
/data/secret.key: permission denied`**
The data directory is not writable by the user Waywatch runs as. In Docker
that user is UID 65532:

```sh
sudo chown -R 65532:65532 ./data
```

For systemd, see [installation.md](installation.md#linux-binary-with-systemd).
On Windows, run it with `--data-dir` pointing at a folder the account can
write to.

**`database schema version N is newer than this Waywatch build supports (M);
upgrade Waywatch or restore a backup`**
The database was used by a newer Waywatch. Downgrades are not supported:
start the newer version again, or restore a backup made before the upgrade
([upgrading.md](upgrading.md#downgrading-is-not-supported)).

**`migration NNNN_name.sql: ...`**
A migration failed and was rolled back. The database is unchanged since the
previous migration. Check free disk space and the file permissions, then
start again. If it keeps failing, restore the backup made before the upgrade
and report the error.

**`WAYWATCH_SECRET_KEY must be 32 bytes, base64 encoded`**
The variable is set but is not the base64 encoding of 32 bytes. Use the exact
contents of a `secret.key` file, or generate one with
`openssl rand -base64 32` (only for a new installation; see
[the secret key](upgrading.md#the-secret-key)).

**`secret key file <path> is corrupt`**
`secret.key` was edited or truncated. Restore it from your copy. Deleting it
makes Waywatch generate a new key, after which all stored credentials must be
entered again.

**`listen tcp :8181: bind: address already in use`** (or *Only one usage of
each socket address* on Windows)
Another program, or another Waywatch, uses the port. Stop it or choose
another port with `WAYWATCH_LISTEN`.

**`poll interval must be at least 2s`, `unknown log level "..."`,
`unknown log format "..."`, `trusted proxy "...": ...`**
A configuration value is invalid; see [configuration.md](configuration.md).

**The container restarts or is marked unhealthy**
`docker inspect waywatch` shows the health check output. The check requests
`http://127.0.0.1:<port>/healthz` using `WAYWATCH_LISTEN`; if you moved the
port with `--listen` instead of the variable, the check looks at the wrong
port. `OOMKilled: true` means the memory limit is too low.

## Adding a media server

**Test connection** shows each step. The first failing step tells you what
to fix.

| Step | Message or hint | Fix |
|---|---|---|
| `url` | *URL must start with http:// or https://*, *URL must include a host*, *URL must not contain a username or password; use the API key field*, *URL must not contain a query string or fragment* | Enter the address you open the server's web interface with, e.g. `http://192.168.1.20:8096`. |
| `dns` | *Check the host name. Inside Docker, 'localhost' means the Waywatch container itself; use the host's LAN address or the media server's container name instead.* | The name does not resolve from where Waywatch runs. In Docker, `localhost` is the Waywatch container. |
| `dns` | *Waywatch does not connect to link-local or metadata addresses.* | The name resolves to a link-local address (`169.254.x.x`, `fe80::`), which is always refused. Use the server's real LAN address. |
| `tls_config` | *Paste the PEM-encoded certificate of the certificate authority that signed the server's certificate.* | The CA certificate field does not contain a valid PEM certificate (`-----BEGIN CERTIFICATE-----`). |
| `detect` | *Connection refused. Check the port and that the server is running.* | Nothing listens on that port, or a firewall rejects it. |
| `detect` | *The request timed out. The server may be overloaded, or a firewall may be dropping traffic.* | Check routing and firewalls between Waywatch and the server. |
| `detect` | *The host name could not be resolved.* | As for `dns`. |
| `detect` | *This port serves plain HTTP. Use http:// in the URL.* | You used `https://` on an HTTP port. |
| `detect` | *The certificate is signed by an unknown authority. Add your CA certificate to this server's settings.* | Self-signed or private CA: paste the CA certificate under **Advanced TLS options**. |
| `detect` | *The certificate does not match the host name in the URL.* | Use the host name the certificate was issued for, or a certificate that includes the address you use. |
| `detect` | *The server's certificate is invalid or expired.* | Renew the certificate. |
| `detect` | *The server redirected to another host or from HTTPS to HTTP. Use the final URL directly.* | Waywatch follows at most 3 redirects, only on the same host, never from HTTPS to HTTP. |
| `detect` | *The endpoint was not found. Check the URL, including any base path set on the server or reverse proxy.* | Add the base path if the server is published under one. For Emby, `http://host:8096` and `http://host:8096/emby` both work. |
| `detect` | *A reverse proxy or CDN could not reach the media server, or the server is starting up.* | A `502`, `503` or `504` from something in front of the server. |
| `detect` | *Waywatch's network policy does not allow this destination (link-local and metadata addresses are always refused).* | As for the link-local `dns` row. |
| `auth` | *No API key given.* or a 401/403, with *Create a key in Jellyfin: Dashboard > API Keys > +.*, *Create a key in Emby: Settings > Advanced > API Keys > New API Key.* or *Create a key in Silo's admin settings with the admin:monitor:read scope (add admin:sessions:control to stop streams and send messages).* | Create or copy the key again ([installation.md](installation.md#adding-media-servers)). The key must belong to an administrator. |
| `auth` (Silo) | *Silo rejected the API key. Use a key owned by an administrator account with the admin:monitor:read scope (or an unscoped admin key).* | As stated. |
| `auth` (Silo) | *The URL answered, but not with Silo's native API. Use Silo's main port (8090 in the default Compose file), not the Jellyfin-compatible port.* | Point Waywatch at Silo's native port. |
| `auth` (Plex) | *Plex rejected the token. Tokens copied from Plex Web can be temporary, and signing out connected devices revokes them; paste a current token of the server owner.* | Find a current token ([installation.md](installation.md#adding-a-plex-server)) and edit the server. |
| `auth` (Plex) | *The URL answered, but not like Plex Media Server. Use the server's address and port (32400 by default).* | Point Waywatch at Plex Media Server itself (port 32400 unless you changed it), not at app.plex.tv or a proxy path. |

**Waywatch detects Jellyfin, but the server is Silo**
You entered Silo's Jellyfin-compatible port. Use the native port (8090 in
Silo's default Compose file).

**Plex: sessions, stopping streams or history are unavailable with *Requires
the server owner's token*.** The token belongs to a shared user. Plex
documents these endpoints as admin-only; use a token of the account that owns
the server.

**Plex: *Stop* is missing.** Waywatch offers it only when the server reports
a Plex Pass subscription, because Plex answers *the server does not have the
feature enabled* otherwise. If the server shows *Plex Media Server is starting
up or migrating its database (maintenance mode)*, Waywatch retries on its
own.

**Plex: a `plex.direct` address does not resolve.** `*.plex.direct` names
point at your server's LAN address. Resolvers with DNS rebinding protection
(many routers, Pi-hole, pfSense, Unbound) refuse such answers. Allow
`plex.direct` in the resolver, or use `http://<lan-ip>:32400`. Do not skip TLS
verification: `plex.direct` certificates are publicly trusted and verify
normally.

**Self-signed certificates.** Prefer pasting the CA (or the self-signed
certificate itself) into **Trusted CA certificate (PEM)** over
**Skip TLS certificate verification**: skipping verification lets anyone on
the path read the API key.

**Features show as unavailable.** Waywatch shows a feature only when the
server and the key support it. Emby keys without administrator access cannot
list users, devices or scheduled tasks; Silo keys need extra scopes for
stream control and an unscoped admin key for libraries. Capabilities are
re-detected every 6 hours and when you choose **Refresh** on the server. See
[capability-matrix.md](capability-matrix.md).

The adapters are built from each project's published API and tested against
fixtures, not yet against live servers. If a server that should work is
refused, please report it with the debug log of the connection test.

## A server goes offline or shows errors later

**A server is shown offline; the log says `server unreachable`**
Waywatch could not poll it. The log line contains the same classification as
the connection test (timeout, refused, TLS, unauthorized and so on). After
repeated failures Waywatch backs off (up to 2 minutes between attempts) and
honours `Retry-After`; the server returns to *online* at the next successful
poll. An incident opens if it stays down for 2 minutes
([incidents.md](incidents.md)).

**`server N credential: decrypt failed: wrong secret key or corrupt data`**
`secret.key` (or `WAYWATCH_SECRET_KEY`) is not the key the credentials were
encrypted with, typically after a restore on a new machine or a lost data
directory. Put the original key back, or edit each server and enter its API
key again ([upgrading.md](upgrading.md#the-secret-key)). Notification
channels and integrations need their secrets re-entered the same way.

**The server rate-limits Waywatch**
*The server is rate limiting requests.* means it answered `429`. Raise
`WAYWATCH_POLL_INTERVAL`, or check for a proxy or security plug-in in front of
the media server.

**Plays are marked *estimated***
Waywatch could not observe part of a play (for example during an outage or a
Waywatch restart); see [metrics.md](metrics.md).

## Signing in

### Sign-in does not stick

You sign in and are sent straight back to the sign-in page. The session
cookie is marked `Secure` but the browser reached Waywatch over plain HTTP,
so the browser drops it. This happens when `WAYWATCH_BASE_URL` starts with
`https://` (or `WAYWATCH_SECURE_COOKIES=true`) and you open
`http://<host>:8181` directly. Open the HTTPS address, or for plain-HTTP use
on a LAN leave the base URL empty or set `WAYWATCH_SECURE_COOKIES=false`.

### Cross-origin request detected

Saving anything fails with a plain-text `403`:

```text
cross-origin request detected, and/or browser is out of date: Sec-Fetch-Site is missing, and Origin does not match Host
```

or `cross-origin request detected from Sec-Fetch-Site header`. Go's
cross-origin protection compares the browser's `Origin` with the `Host`
header Waywatch receives. A reverse proxy that rewrites `Host` (for example
nginx without `proxy_set_header Host $host`) causes this. Pass the original
`Host` header through, or set `WAYWATCH_BASE_URL` to the exact address in the
browser's address bar (scheme, host and port), which is then trusted.
Requests without `Origin` and `Sec-Fetch-Site` headers, such as `curl` with an
API token, are not affected.

### *Missing or invalid CSRF token. Reload the page and try again.*

The page was open across a sign-out, or a script sent a cookie-authenticated
request without the `X-CSRF-Token` header. Reload the page. Scripts should
use an API token instead ([api.md](api.md#authentication)).

### *Too many failed attempts. The account is locked for a few minutes.*

8 wrong passwords (or two-factor codes) lock the account for 15 minutes.
Wait and try again; the lock does not affect other accounts.

### *Too many attempts. Try again shortly.*

Sign-in, first-run setup and two-factor codes share a limit of 10 attempts a
minute per client address. Behind a reverse proxy without
`WAYWATCH_TRUSTED_PROXIES`, every visitor shares the proxy's address and
therefore one limit; configure trusted proxies
([reverse-proxy.md](reverse-proxy.md)).

### *Invalid code.* for two-factor sign-in

Codes are 6-digit TOTP codes with a 30-second period. Waywatch accepts the
previous, current and next code, so the clocks of the server and the phone
may differ by about 30 seconds at most. Check that both use network time
(`timedatectl` on Linux shows *System clock synchronized: yes*). Each code
works once. If the phone is lost, sign in with one of the ten single-use
recovery codes shown when two-factor was turned on, then turn two-factor off
and on again under **Settings → My account**.

### Locked out

If you can reach the machine that holds the data directory, give the account a
new password from the command line. Waywatch can be running or stopped.

```sh
waywatch recover-account <username> --data-dir /path/to/data
# in a container:
docker compose exec waywatch /usr/local/bin/waywatch recover-account <username>
```

The command prints a new random password once. It also clears any lockout,
re-enables the account and signs it out everywhere, and writes an
`account.recovered` entry to the audit log. Sign in and change the password
under **Settings → My account**.

If the phone with the authenticator is lost and no recovery codes are left,
add `--remove-2fa` to turn two-factor off for that account as well, then set
it up again after signing in.

Another account with `accounts.manage` (the *admin* role has it) can also
create a new administrator under **Settings → Accounts**.

Keep the recovery codes, and consider a second administrator account kept for
emergencies.

## Live updates behind a proxy

**The connection indicator keeps showing *Reconnecting*, or live pages update
only in bursts.** The event stream (`GET /api/v1/stream`) is being buffered
or cut off by a proxy. Turn buffering off for that path and allow idle
connections of at least a minute; examples for nginx, Caddy, Traefik,
HAProxy and Cloudflare Tunnel are in [reverse-proxy.md](reverse-proxy.md).

**The stream answers `403` *The live stream needs the activity.view or
notifications.view permission.***
The account's role has neither permission.

**Live views work but sessions never appear.** Check that the server is
online on **Servers** and that its key can see all sessions (see
[Adding a media server](#adding-a-media-server)).

## Database and disk

**`database is locked`**
Waywatch uses a single writer and waits up to 10 seconds for a lock. This
error usually means another program has the database open: an SQLite browser,
a backup tool copying it, or a second Waywatch pointed at the same data
directory. Close the other program. Never run two Waywatch processes on one
data directory, and put the data directory on a local disk, not a network
share (SQLite locking is unreliable over NFS and SMB).

**`database or disk is full`**
The disk holding the data directory is full. History stops being recorded
until space is freed. Free space, delete old backups from **Settings →
Backups**, or shorten retention periods ([privacy.md](privacy.md#retention)).
Backups and **Compact database** each need free space about the size of the
database.

**The database file does not shrink after deleting data.**
SQLite reuses freed space instead of returning it. Use **Settings → Privacy &
data retention → Compact database** once; afterwards each retention run
returns freed space ([privacy.md](privacy.md#disk-space)).

**`automatic backup failed` in the log**
Usually disk space or permissions on `<data-dir>/backups/`. The error follows
in the log line.

## Monitoring agent

| Message | Cause and fix |
|---|---|
| *server URL is required (--server or WAYWATCH_AGENT_SERVER)* | Pass the Waywatch address. |
| *server URL uses http://; the credential would be sent unencrypted. Use https://, or pass --allow-http on a trusted network* | The agent requires HTTPS by default. Put Waywatch behind HTTPS, or use `--allow-http` only on a trusted network. |
| *server URL must be a plain base URL such as https://waywatch.example.com* | Remove credentials, query or fragment from the URL. |
| *an enrollment token is required (--token-file, WAYWATCH_AGENT_TOKEN or --token)* | Enrollment needs a `wwe_` token from **Infrastructure → Agents**. |
| `enrollment failed: HTTP 401 from /api/v1/agent/enroll: The enrollment token is invalid, expired or already used.` | Tokens work once and expire (at most 7 days, chosen when creating them). Create a new one. |
| `HTTP 429` during enrollment | At most 10 enrollment attempts per minute per address. Wait a minute. |
| *this agent is not enrolled yet: run `waywatch-agent enroll` first* | The configuration file has no credential. Enroll, or check `--config` points at the same file used for enrollment. |
| *the server rejected this agent's credential (revoked or deleted); enroll it again with a new token*, exit code 3 | The agent was revoked or deleted in Waywatch. The service should not restart it (the systemd unit in [agent.md](agent.md) uses `RestartPreventExitStatus=3`). Enroll again with a new token. |
| `HTTP 403` *This agent is not enabled for that role.* | The agent ran a role (metrics or probe) that is not enabled for it on the server. Enable the role on the agent under **Infrastructure** (or `PATCH /api/v1/agents/{id}`), or limit `--roles`. |
| `x509: certificate signed by unknown authority` | Waywatch's certificate comes from a private CA: pass it with `--ca-file`. |
| Many `HTTP 429` responses | More than 120 requests a minute from one agent, or more than 30 failed authentications a minute from one address. |

`waywatch-agent check` shows which metrics the host can report without
contacting Waywatch. See [agent.md](agent.md).

## Status page and metrics

**`/status` or `/api/v1/public/status` answers *not found* (`404`, *There is
no public status page.*)** The status page is off. Turn it on under
**Settings → Status page** (permission `settings.manage`). It also answers
`404` if the incidents service is not running.

**`/status` answers `429`** More than 120 requests a minute from one address.
Behind a proxy without trusted proxies configured, all visitors share one
address.

**`/metrics`**

| Answer | Cause |
|---|---|
| `404` | The endpoint is disabled (default). Enable it under **Settings → Metrics**. |
| `401` with `WWW-Authenticate: Bearer realm="waywatch"` | No token sent (or a session waiting for two-factor). Send `Authorization: Bearer <token>`. |
| `403` | The token's account or scopes lack `metrics.view`. Create a scrape token under **Settings → Metrics**. |
| `429` | More than 120 scrapes a minute from one address. |

See [prometheus.md](prometheus.md).

## API errors

API errors are JSON: `{"error": {"code": "...", "message": "...", "hint":
"..."}}`; the codes are listed in [api.md](api.md#errors). Two common ones:

- `401 unauthenticated`: no or expired session/token, or an
  `Authorization` header that does not start with `Bearer `.
- `403 forbidden` with the missing permission in `hint`: the token's scopes,
  or the account's role, do not include it. A token can never do more than
  its account's current role.
