# Configuration reference

Waywatch is configured with environment variables and command-line flags.
There is no configuration file for the server; everything else (media
servers, notifications, retention, the status page and so on) is configured
in the web interface and stored in the database.

The source of truth is `internal/config/config.go` (server),
`internal/security/secretbox.go` (`WAYWATCH_SECRET_KEY`) and
`internal/agent/config.go` (agent).

## Server

Flags override environment variables. Flags take one or two dashes
(`-listen` and `--listen` are the same).

| Environment variable | Flag | Default | Description |
|---|---|---|---|
| `WAYWATCH_LISTEN` | `--listen` | `:8181` | HTTP listen address, e.g. `:8181`, `127.0.0.1:8181` or `[::1]:8181`. Waywatch serves plain HTTP; put a reverse proxy in front for HTTPS ([reverse-proxy.md](reverse-proxy.md)). |
| `WAYWATCH_DATA_DIR` | `--data-dir` | `/data` if that directory exists, otherwise `data` (relative to the working directory) | Holds `waywatch.db` (with its `-wal` and `-shm` files), `secret.key`, `backups/` and `imports/`. Created with mode `0750` if missing. |
| `WAYWATCH_BASE_URL` | `--base-url` | empty | The address users open Waywatch with, e.g. `https://waywatch.example.com`. An `https://` value turns on Secure cookies. It is added as a trusted origin for cross-origin request protection, and it is the server address shown with new agent enrollment tokens. |
| `WAYWATCH_TRUSTED_PROXIES` | `--trusted-proxies` | empty (no proxy trusted) | Comma-separated IP addresses or CIDRs of reverse proxies. Only requests whose direct peer is in this list have their `X-Forwarded-For` (client address) and `X-Forwarded-Proto` (HTTPS detection) headers used. A bare address means a single host (`/32` or `/128`). |
| `WAYWATCH_SECURE_COOKIES` | — | `true` when the base URL starts with `https://`, otherwise `false` | Forces the `Secure` attribute on the session cookie on (`true`) or off (`false`). Any value Go's `strconv.ParseBool` accepts (`1`, `true`, `0`, `false`, ...). Without it, the cookie is also marked Secure on requests that arrived over HTTPS through a trusted proxy. |
| `WAYWATCH_POLL_INTERVAL` | `--poll-interval` | `10s` | Base polling interval for media servers, as a Go duration (`10s`, `1m`). Must be at least `2s`. A server is polled at this interval while something plays (at 3× to 6×, at most one minute, while Plex or Silo push what changes), at 3× when idle, and at 6× when idle with a push connection open. |
| `WAYWATCH_MAX_CONCURRENT_POLLS` | `--max-concurrent-polls` | `8` | Maximum number of simultaneous outbound requests to media servers. Must be at least 1. |
| `WAYWATCH_LIBRARY_SYNC_INTERVAL` | `--library-sync-interval` | `6h` | Time between two library item syncs of each server, as a Go duration. `0` turns the scheduled sync off (a sync can still be started from the Libraries page). Otherwise at least `15m`. The sync shares the request limit above and uses one request at a time. Unset, it is 24h for servers that support quick syncs and 6h for the others; a value applies to every server. See [Library tracking](library.md). |
| `WAYWATCH_LIBRARY_INCREMENTAL_INTERVAL` | | `15m` | Time between quick library syncs, which read only the items a server added or changed since the last sync. A negative value turns them off, including the ones started by a library-change event. At least `1m` otherwise. See [Library tracking](library.md). |
| `WAYWATCH_LIBRARY_SYNC_WINDOW` | | empty (any time) | Daily span of local time (set the container's `TZ`), `HH:MM-HH:MM` (for example `02:00-06:00`, or `22:00-06:00` across midnight), in which scheduled complete library syncs may run. A sync still running when the window closes stops after its current page and continues when it opens again. Quick syncs, removal checks and syncs started from the Libraries page ignore it, but quick syncs and removal checks wait while a complete sync is unfinished, so choose a span long enough to finish one. |
| `WAYWATCH_LIBRARY_PAGE_DELAY` | | `500ms` | Least pause between two pages of a library sync. The pause grows to twice the time the last page took (at most 30s), so a slow server is given time to recover. |
| `WAYWATCH_LIBRARY_REMOVAL_INTERVAL` | | `1h` | Time between checks for removed items on Plex and Silo servers that are read through their own database. A negative value turns them off. At least `15m` otherwise. See [Removal checks](library.md#removal-checks). |
| `WAYWATCH_API_MONITOR_DIR` | | empty (off) | Folder shared with an external program that counts the API requests of one account. See [API request alerts](api-request-monitor.md). |
| `WAYWATCH_DB_CACHE_MB` | `--db-cache-mb` | `64` | Memory, in MB, that the database cache may use in total, from `16` to `1024`. It is shared by all database connections and fills only as pages are read. Raise it for large libraries when memory allows; lower it on a small machine. See [database cache](performance.md#database-cache). |
| `WAYWATCH_LOG_LEVEL` | `--log-level` | `info` | `debug`, `info`, `warn` (or `warning`) or `error`. `debug` also logs every HTTP request (method, path, status, duration). |
| `WAYWATCH_LOG_FORMAT` | `--log-format` | `text` | `text` or `json`. Logs go to standard output. |
| `WAYWATCH_SECRET_KEY` | — | read from (or generated into) `<data-dir>/secret.key` | Base64 encoding (standard alphabet) of a 32-byte key used to encrypt media server API keys and notification and integration secrets. When set, it is used instead of the file and no file is created. An invalid value stops start-up with `WAYWATCH_SECRET_KEY must be 32 bytes, base64 encoded`. See [Secret key](#secret-key). |
| `WAYWATCH_OIDC_ISSUER` | — | empty (off) | Turns on [single sign-on](single-sign-on.md): the issuer address of an OpenID Connect provider. Needs `WAYWATCH_BASE_URL` and the client ID. |
| `WAYWATCH_OIDC_CLIENT_ID`, `WAYWATCH_OIDC_CLIENT_SECRET` | — | empty | The client the provider made for Waywatch. The secret may stay empty for a public client. |
| `WAYWATCH_OIDC_NAME` | — | `single sign-on` | Name on the sign-in button: *Sign in with …*. |
| `WAYWATCH_OIDC_CREATE_ROLE` | — | empty (nobody) | Role of the account that is made when somebody without one signs in, e.g. `viewer`. |
| `WAYWATCH_BACKUP_PASSPHRASE` | — | empty | Encrypts every new backup with this passphrase (at least 16 characters). `waywatch restore` needs it to open them. See [encrypted backups](backup-and-migration.md#encrypted-backups). |
| `WAYWATCH_BACKUP_S3_URL` | — | empty | Copies every new backup to this folder in S3-compatible storage, e.g. `https://s3.eu-central-1.amazonaws.com/my-bucket/waywatch`. See [a copy in S3 storage](backup-and-migration.md#a-copy-in-s3-storage). |
| `WAYWATCH_BACKUP_S3_REGION` | — | `us-east-1` | Region of the storage, as its provider names it. |
| `WAYWATCH_BACKUP_S3_ACCESS_KEY`, `WAYWATCH_BACKUP_S3_SECRET_KEY` | — | empty | Credentials of the storage; required with `WAYWATCH_BACKUP_S3_URL`. |
| `WAYWATCH_DEV_FRONTEND_URL` | `--dev-frontend-url` | empty | Development only: proxy UI requests to a Vite dev server ([development.md](development.md)). |

Invalid values stop start-up with a message, for example
`waywatch: poll interval must be at least 2s`, `unknown log level "verbose"`
or `trusted proxy "10.0.0.0/33": invalid CIDR address: 10.0.0.0/33`.

`WAYWATCH_POLL_INTERVAL`, `WAYWATCH_MAX_CONCURRENT_POLLS`,
`WAYWATCH_DB_CACHE_MB` and `WAYWATCH_LIBRARY_SYNC_INTERVAL` are ignored when
set to an empty string. The other variables use an empty value as given.

### Files in the data directory

| Path | Contents |
|---|---|
| `waywatch.db`, `waywatch.db-wal`, `waywatch.db-shm` | The SQLite database in WAL mode. Copy it only while Waywatch is stopped, or use a backup instead. |
| `secret.key` | The encryption key, base64, written with mode `0600` on first start. Never stored in the database or in backups. |
| `backups/` | Automatic and manual backups (`waywatch-YYYYMMDD-HHMMSS-auto.db` / `-manual.db`, UTC time). |
| `imports/` | Uploaded history import files while an import is unfinished. |
| `waywatch.db.pre-restore-*` | The previous database, kept by `waywatch restore`. Delete it once you are happy with the restore. |

### Secret key

API keys of media servers, notification channel secrets and integration
credentials are encrypted with AES-256-GCM using this key. Keep a copy of it
apart from the database backups: a backup without the matching key restores
history, settings and accounts, but every stored credential has to be entered
again. See [upgrading.md](upgrading.md#the-secret-key).

To generate a key for `WAYWATCH_SECRET_KEY`:

```sh
openssl rand -base64 32
```

To keep using an existing installation's key, copy the contents of
`secret.key` into the variable.

## Media server local database

Each server can optionally be given the path to the media server's own SQLite
file, mounted read-only, so library, user and history reads skip the API. It is
set per server in the Servers page, not by an environment variable. See
[Local database](local-database.md).

## Geolocation database

Offline IP geolocation is off unless you set it up, and it is not an
environment variable: an administrator sets the absolute path of a local
MaxMind-format `.mmdb` file (GeoLite2 or DB-IP Lite) in Settings → Privacy →
Geolocation. The path is stored in the database. Waywatch never downloads or
updates the file and makes no network lookups. In a container, mount the file
read-only, for example `-v /srv/geo/dbip-city-lite.mmdb:/geo/city.mmdb:ro`, and
enter `/geo/city.mmdb`. Getting a free database and what it affects:
[privacy.md](privacy.md#geolocation-optional).

## Subcommands

| Command | Description |
|---|---|
| `waywatch [flags]` | Run the server. |
| `waywatch version` (or `--version`) | Print the version and exit. |
| `waywatch healthcheck` | Request `/healthz` on the local listen address and exit 0 when it answers 200, otherwise 1. Used by the container `HEALTHCHECK`. It reads only `WAYWATCH_LISTEN` (default `:8181`), not the `--listen` flag, and turns `:port` into `127.0.0.1:port`. |
| `waywatch restore <backup-file> [--data-dir DIR]` | Replace the database with a backup. Waywatch must be stopped. Flags come after the file name. See [upgrading.md](upgrading.md#restoring-a-backup). |
| `waywatch recover-account <username> [--remove-2fa] [--data-dir DIR]` | Give an account that cannot sign in a new random password, printed once. Clears the lockout, re-enables the account and signs it out everywhere; `--remove-2fa` also turns two-factor off. Works while Waywatch is running. See [troubleshooting.md](troubleshooting.md#locked-out). |

There is no command to create an account from the command line.


## Fixed behaviour

These are not configurable:

| What | Value |
|---|---|
| Automatic backups | Every 24 hours after start, keeping the newest 7 automatic backups. Manual backups are never deleted automatically. |
| Retention job | 15 minutes after start, then every 24 hours. Periods are set in the UI ([privacy.md](privacy.md#retention)). |
| Expired sign-in clean-up | Hourly |
| Sign-in lifetime | 30 days, or 7 days without use |
| Account lockout | 8 failed sign-ins lock the account for 15 minutes |
| Sign-in rate limit | 10 attempts per minute per client address (shared by sign-in, first-run setup and two-factor codes) |
| HTTP server | Request headers must arrive within 10 s and the request within 30 s; idle keep-alive connections close after 120 s; headers are limited to 64 KiB. There is no write timeout, because the event stream is long-lived. |
| Shutdown | On `SIGTERM` or `Ctrl+C`, Waywatch stops accepting requests, waits up to 15 s for them to finish, then stops its background workers. |

Most other settings (IP address storage, retention, metrics endpoint, status
page, notifications, reports, rules, integrations) are in **Settings** in the
web interface.

## Container image

The image `ghcr.io/taakoofficial/waywatch` sets `WAYWATCH_DATA_DIR=/data`
and `WAYWATCH_LISTEN=:8181`, declares the volume `/data`, exposes port 8181,
runs as UID and GID `65532`, and defines a health check
(`waywatch healthcheck` every 30 s, 5 s timeout, 10 s start period,
3 retries). Waywatch does not use the container's `TZ` for statistics or
reports (they use the time zone chosen in the UI or sent with the request);
it affects log timestamps. See
[installation.md](installation.md#docker-compose).

## Agent

The monitoring agent `waywatch-agent` is a separate binary with its own
options. Precedence, lowest first: the JSON configuration file, then
`WAYWATCH_AGENT_*` environment variables, then flags. An empty environment
variable counts as unset; an unparsable number or boolean in the environment
is ignored.

| Flag | Environment variable | JSON key | Default | Description |
|---|---|---|---|---|
| `--config` | `WAYWATCH_AGENT_CONFIG` | — | see below; `/config/agent.json` in the agent image | Configuration file. Holds the credential; written with mode `0600` (folder `0700`). |
| `--server` | `WAYWATCH_AGENT_SERVER` | `server` | — (required) | Waywatch base URL, e.g. `https://waywatch.example.com`. Must be `https://` unless `--allow-http` is set, and must not contain credentials, a query or a fragment. |
| `--token` | `WAYWATCH_AGENT_TOKEN` | — | — | Enrollment token (`wwe_…`). Prefer the environment variable or `--token-file`: arguments are visible to other users of the host. |
| `--token-file` | `WAYWATCH_AGENT_TOKEN_FILE` | — | — | File containing the enrollment token. Ignored when a token is already given by `--token` or `WAYWATCH_AGENT_TOKEN`. |
| `--ca-file` | `WAYWATCH_AGENT_CA_FILE` | `ca_file` | — | Additional trusted CA certificates (PEM) for the connection to Waywatch. |
| `--allow-http` | `WAYWATCH_AGENT_ALLOW_HTTP` | `allow_http` | `false` | Allow an `http://` server URL; the credential is then sent unencrypted. |
| `--roles` | `WAYWATCH_AGENT_ROLES` | `roles` | empty = the roles enabled on the server | Comma-separated `metrics` and/or `probe`. The agent runs the roles that are both listed here and enabled on the server. |
| `--proc-path` | `WAYWATCH_AGENT_PROC_PATH` | `proc_path` | `/proc` | procfs location (Linux), e.g. `/host/proc` in a container. |
| `--sys-path` | `WAYWATCH_AGENT_SYS_PATH` | `sys_path` | `/sys` | sysfs location (Linux), e.g. `/host/sys` in a container. |
| `--rootfs` | `WAYWATCH_AGENT_ROOTFS` | `rootfs` | empty | Host root file system mount for disk usage, e.g. `/host`. |
| `--nvidia-smi` | `WAYWATCH_AGENT_NVIDIA_SMI` | `nvidia_smi` | empty = look up on `PATH` | Path to `nvidia-smi`, or `off`. |
| `--probe-allow-loopback` | `WAYWATCH_AGENT_PROBE_ALLOW_LOOPBACK` | `probe_allow_loopback` | `false` | Let probe checks target loopback addresses. |
| `--probe-deny-private` | `WAYWATCH_AGENT_PROBE_DENY_PRIVATE` | `probe_deny_private` | `false` | Refuse probe checks to private (RFC 1918, ULA, CGNAT) addresses. |
| `--probe-max-mbps` | `WAYWATCH_AGENT_PROBE_MAX_MBPS` | `probe_max_mbps` | `100` | Bandwidth cap for throughput and range tests, Mbit/s. A value of 0 or below, or above 1000, means 100. |
| `--probe-max-mb` | `WAYWATCH_AGENT_PROBE_MAX_MB` | `probe_max_mb` | `100` | Byte cap per throughput test, MiB (maximum 100). |
| `--probe-max-seconds` | `WAYWATCH_AGENT_PROBE_MAX_SECONDS` | `probe_max_seconds` | `30` | Time cap per throughput test (maximum 30). |
| `--probe-concurrency` | `WAYWATCH_AGENT_PROBE_CONCURRENCY` | `probe_concurrency` | `4` | Probe checks running at once (at most 16). |
| `--probe-ca-file` | `WAYWATCH_AGENT_PROBE_CA_FILE` | `probe_ca_file` | — | Additional trusted CA certificates (PEM) for probe targets. |
| `--log-level` | `WAYWATCH_AGENT_LOG_LEVEL` | `log_level` | `info` | `debug`, `info`, `warn` (or `warning`) or `error`. Logs go to standard error, or to `agent.log` next to the configuration file when running as a Windows service. |

Enrollment also writes `agent_id` and `credential` to the file. Values given
by environment or flags when enrolling are saved into the file as well.

Default configuration file: `<user config dir>/waywatch-agent/agent.json`,
where the user config directory is Go's `os.UserConfigDir()`:
`$XDG_CONFIG_HOME` or `~/.config` on Linux, `%AppData%` on Windows and
`~/Library/Application Support` on macOS (`waywatch-agent.json` in the
working directory if none can be determined). For a service, pass `--config`
explicitly; [agent.md](agent.md) uses `/etc/waywatch-agent/agent.json` and
`C:\ProgramData\Waywatch\agent.json`.

Agent commands: `enroll`, `run`, `check` and `version`. Exit codes: `1`
error, `2` usage error, `3` the credential was revoked (do not restart). See
[agent.md](agent.md) for installation.
