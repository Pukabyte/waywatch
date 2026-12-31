# Installation

Waywatch is one program with the web interface built in, plus one data
directory. It is distributed as a container image:

- [Docker Compose](#docker-compose) (recommended)
- [Without Compose](#without-compose)
- [From source](#from-source), for development

Then follow [First run](#first-run) and [Adding media servers](#adding-media-servers).
To make it reachable over HTTPS, see [reverse-proxy.md](reverse-proxy.md).
Every option is listed in [configuration.md](configuration.md).

> [!NOTE]
> Waywatch is in beta. The Jellyfin and Emby adapters have been checked against
> one version of each server on a local test library; the Plex and Silo adapters
> only against fixtures built from their published APIs.

## Requirements

- Docker (or another OCI container runtime) on Linux amd64 or arm64. Docker
  Desktop on Windows and macOS runs the same Linux image.
- Network access from Waywatch to each media server.
- Disk space for the database. Backups are full copies of the database, and
  the 7 newest automatic backups are kept, so allow roughly eight times the
  database size plus room for manual backups.

Waywatch needs no other services: no external database, cache or cloud
account, and it never needs the Docker socket.

Images are published for tagged releases; see the
[releases page](https://github.com/TaakoOfficial/waywatch/releases) for the
changes in each. Beta versions are not tagged `latest`, so the examples below
pin the version (`0.1.0-beta.44`); replace it with the version you want.

## Docker Compose

The repository's `compose.yml`:

```yaml
services:
  waywatch:
    image: ghcr.io/taakoofficial/waywatch:0.1.0-beta.44
    build: .
    container_name: waywatch
    restart: unless-stopped
    ports:
      - "8181:8181"
    volumes:
      - ./data:/data        # database, encryption key, backups — back this up
    environment:
      TZ: America/Chicago
      # WAYWATCH_BASE_URL: https://waywatch.example.com   # enables Secure cookies
      # WAYWATCH_TRUSTED_PROXIES: 172.16.0.0/12           # when behind a reverse proxy
      # WAYWATCH_DB_CACHE_MB: 64                          # database cache; raise the memory limit with it
    read_only: true
    security_opt:
      - no-new-privileges:true
    cap_drop: [ALL]
    deploy:
      resources:
        limits:
          memory: 256M
```

Start it:

```sh
mkdir -p waywatch/data && cd waywatch
curl -O https://raw.githubusercontent.com/TaakoOfficial/waywatch/main/compose.yml
sudo chown -R 65532:65532 data     # the container runs as UID 65532
docker compose up -d
docker compose logs -f waywatch
```

Open `http://<host>:8181` and continue with [First run](#first-run).

The `build: .` line only matters when you run `docker compose build` from a
clone of the repository; with the downloaded file, Compose pulls the image.

### Volume and permissions

Everything Waywatch keeps is in `/data`: the database, `secret.key`, backups
and unfinished import uploads. Nothing else in the container needs to be
writable, which is why the file system is mounted read-only.

The image runs as UID and GID **65532** (the distroless `nonroot` user). A
bind-mounted directory created by the host is usually owned by your user or
root, and Waywatch then cannot create its database:

```sh
sudo chown -R 65532:65532 ./data
sudo chmod 0750 ./data
```

Until then Waywatch stops at start with *cannot write to the data directory*;
`docker compose logs waywatch` shows it with the command to run.

A named volume (`- waywatch-data:/data` plus a top-level
`volumes: { waywatch-data: {} }`) gets the right owner automatically, because
the image's `/data` is already owned by 65532.

On first start Waywatch creates `secret.key` (mode `0600`). Back it up
separately from the database; see
[upgrading.md](upgrading.md#the-secret-key). For restoring and moving to a
new host, see [Backup, restore and migration](backup-and-migration.md).

### Health check

The image's health check runs `waywatch healthcheck` every 30 seconds (5 s
timeout, 10 s start period, 3 retries), which requests `/healthz` on
`127.0.0.1` and the port in `WAYWATCH_LISTEN`. `docker ps` shows the result.
If you change the port, change `WAYWATCH_LISTEN` (and the `ports:` mapping)
rather than passing `--listen`, which the health check does not read.

`/healthz` answers `200 ok` when the database responds and `503` otherwise.
It needs no sign-in, so a reverse proxy or external monitor can use it too.

### Resource limits

The example limits memory to 256 MB, which is plenty for a home server with
a few media servers. Memory grows mainly with the number of concurrent
streams, connected agents and the size of history exports and imports; if
the container is killed for running out of memory (`docker inspect` shows
`OOMKilled: true`), raise the limit. The database cache takes up to 64 MB of
it; `WAYWATCH_DB_CACHE_MB` changes that ([configuration.md](configuration.md)).
If you raise it, raise the limit by as much. Bound outbound requests with
`WAYWATCH_MAX_CONCURRENT_POLLS` if many servers are monitored.

### Image size

Both images are a single static binary on `gcr.io/distroless/static-debian12`.
Their sizes are measured by CI, not estimated here:

- the `image` job of every CI run (and the release dry run) prints the
  **compressed size per platform** (what `docker pull` downloads) in its log
  and job summary, computed by `scripts/imagesize` from the built image;
- the `agent-smoke` job prints the **uncompressed size** of the linux/amd64
  server and agent images (`docker image inspect -f '{{.Size}}'`).

To check a pulled image yourself: `docker image ls ghcr.io/taakoofficial/waywatch`
shows the uncompressed size, and
`docker buildx imagetools inspect --raw ghcr.io/taakoofficial/waywatch:0.1.0-beta.44`
lists the compressed layer sizes per platform.

### Time zone

`TZ` sets the time zone of log timestamps. Statistics and reports use the
time zone chosen in the web interface, not the container's.

### Without Compose

```sh
docker run -d --name waywatch --restart unless-stopped \
  -p 8181:8181 -v "$PWD/data:/data" \
  --read-only --security-opt no-new-privileges:true --cap-drop ALL \
  --memory 256m \
  ghcr.io/taakoofficial/waywatch:0.1.0-beta.44
```

To skip preparing a folder, use a named volume instead: `-v waywatch-data:/data`.
Docker creates it with the right owner, and it stays when the container is
removed or replaced. `docker volume inspect waywatch-data` shows where it is.

Stopping the container (`docker stop`) sends `SIGTERM`; Waywatch finishes
open requests (up to 15 s), stops its background workers and exits. Plays
that were in progress are picked up again at the next start. Docker's default stop timeout of 10 s is usually enough; use
`docker stop -t 30` on a slow disk.

## From source

Requirements: Go 1.27+, Node.js 24+ and pnpm 10+.

```sh
git clone https://github.com/TaakoOfficial/waywatch && cd waywatch
make frontend   # builds the UI into internal/web/dist
make build      # builds bin/waywatch and bin/waywatch-agent (static, no cgo)
./bin/waywatch --data-dir ./data
```

`make docker` builds the container image for the current platform as
`waywatch:<version>`. Builds from source are meant for development and are
not supported as an installation method. See [development.md](development.md).

## First run

1. Open `http://<host>:8181`. While no account exists, every page leads to
   the setup wizard.
2. **Administrator.** Create the first account (2 to 64 characters: letters,
   digits and `. _ - @`; password at least 10 characters). This account is
   separate from your media server accounts and has every permission. Setup
   can only be completed once: when an account exists, the setup endpoint
   answers *Setup has already been completed. Sign in instead.*
3. **Media servers.** Add your first server (next section), or skip and add
   it later under **Servers**.
4. **Privacy.** Choose whether client IP addresses are stored in full, as a
   network only, or not at all, and how they are shown to accounts without
   IP permission ([privacy.md](privacy.md)).
5. **Finish.**

Afterwards, consider:

- turning on two-factor sign-in for the administrator (**Settings → My
  account**);
- creating less privileged accounts for other people (**Settings →
  Accounts**; roles *operator* and *viewer*, or your own, optionally limited to some
  servers);
- making a first manual backup (**Settings → Backups**) and copying
  `secret.key` somewhere safe;
- [notifications](notifications.md), [retention](privacy.md#retention) and,
  if you use them, the [monitoring agent](agent.md) and
  [integrations](integrations.md).

## Adding media servers

**Servers → Add server** (needs the `servers.manage` permission) asks for:

| Field | Notes |
|---|---|
| Platform | *Auto-detect* (default), Emby, Jellyfin, Plex or Silo. Detection reads the server's public system information. |
| Server address | The address you open the server's web interface with, starting with `http://` or `https://`, e.g. `http://192.168.1.20:8096`. No user name, password, query string or fragment. |
| API key | Stored encrypted and never shown again. For Plex the field is labelled *Plex token (X-Plex-Token)*. |
| Display name | Optional; defaults to the server's own name. |
| Maximum streams, maximum video transcodes | Optional: what the server can carry at once, shown by the *Stream slots* widget ([dashboard.md](dashboard.md#stream-slots)). Waywatch does not stop or block streams because of them. |
| Trusted CA certificate (PEM) | Under *Advanced TLS options*, for a certificate from your own certificate authority. |
| Skip TLS certificate verification | Under *Advanced TLS options*. Not recommended; prefer the CA certificate. |

**Test connection** runs the same checks as saving: the URL, name
resolution, TLS settings, platform detection, the API key and the server's
capabilities, with a hint for any step that fails (see
[troubleshooting.md](troubleshooting.md#adding-a-media-server)). A server is
only saved when the test passes.

The steps below are how to create a key on each platform. They come from each
project's documentation; they have not yet been checked against live servers.

### Jellyfin

1. Open the Jellyfin web interface as an administrator.
2. **Dashboard → API Keys → +**.
3. Name it `Waywatch`, save, and paste the key into Waywatch.

Jellyfin treats API keys as administrators, which Waywatch needs to see every
session and transcoding details. Live updates over a WebSocket need Jellyfin
10.11 or later; older versions are polled. See
[research/jellyfin-api.md](research/jellyfin-api.md).

### Emby

1. Open Emby Server's settings (the gear icon) as an administrator.
2. Find the API keys page and create a new key named `Waywatch`, then paste
   it into Waywatch.

Waywatch's form says **Advanced → API Keys → New API Key**, while the Emby
documentation summarised in [research/emby-api.md](research/emby-api.md)
describes **Advanced → Security → Add**; the label depends on the Emby
version and has not been confirmed on a live server. You may enter the
address with or without the `/emby` suffix. If the key cannot list users,
Waywatch marks user, device and scheduled-task features unavailable with
*The API key does not have administrator access on this Emby server.*

### Adding a Plex server

Waywatch connects to Plex Media Server directly with the server owner's
`X-Plex-Token`. It never asks for your Plex password and does not sign in to
plex.tv for you.

1. Sign in to Plex Web with the account that **owns** the server.
2. Open any library item and choose **⋯ → Get Info → View XML**.
3. In the address of the page that opens, copy the value after
   `X-Plex-Token=` and paste it into Waywatch's *Plex token* field.
4. For the server address, use the server's own address and port, for
   example `http://192.168.1.20:32400`, or its `https://….plex.direct:32400`
   address.

Notes:

- **Owner token.** Plex's API reference documents live sessions, stopping a
  stream and other users' watch history as admin-only. With a shared user's
  token those features are shown as unavailable with *Requires the server
  owner's token*.
- **Token lifetime.** Plex's support article on finding a token says a token
  found this way "is valid temporarily". If Waywatch later reports that Plex
  rejected the token, find a new one and edit the server. Changing the Plex
  account password with *Sign out connected devices* also revokes tokens.
- **Stopping streams** is offered only when the server reports a Plex Pass
  subscription. Plex documents that terminating a session fails when the
  server does not have the feature enabled; that this always means Plex
  Pass is unverified.
- **HTTPS.** `*.plex.direct` addresses carry a publicly trusted certificate
  and are verified like any other; do not skip verification for them. These
  names resolve to your server's LAN address, so a resolver with DNS
  rebinding protection (some routers, Pi-hole, pfSense) may refuse them; use
  `http://<lan-ip>:32400` or allow `plex.direct` in the resolver.
- **Unclaimed servers.** A Plex Media Server that has not been claimed with a
  Plex account answers only Waywatch's detection request. Every other request
  fails with *unauthorized*, whatever token is entered (seen on PMS
  1.43.6.11212). Claim the server in Plex Web first.
- **Users** are recorded as they appear in playback, because Plex's API
  reference has no account list. Plays from before Waywatch was added can be
  imported from Tautulli ([imports.md](imports.md#tautulli)).

See [research/plex-api.md](research/plex-api.md) for the endpoints Waywatch
uses and what is unverified.

### Silo

1. Open Silo's admin settings as an administrator and create an API key.
2. Grant the `admin:monitor:read` scope (required). Add
   `admin:sessions:control` if Waywatch should be able to stop streams and
   send messages. Keep this scoped key for monitoring and push updates.
3. Paste the key into Waywatch.

Use Silo's **native** address (port 8090 in Silo's default Compose file), not
its Jellyfin-compatible listener (port 8096 by default): on that port Silo
imitates Jellyfin and would be detected as Jellyfin with a reduced view. See
[research/silo-api.md](research/silo-api.md).

### Which features work

Each server's features are detected when it is added and every 6 hours.
Anything a server or key does not support is shown as unavailable rather than
guessed; see [capability-matrix.md](capability-matrix.md).

## Private networks and the outbound request guard

Waywatch checks every outbound connection against a destination policy at
the moment it connects (after name resolution, so a DNS name that later
changes to another address cannot get around it):

- **Always refused:** link-local addresses (`169.254.0.0/16`, `fe80::/10`,
  which includes cloud metadata services such as `169.254.169.254`),
  multicast and unspecified addresses (`0.0.0.0`, `::`).
- **Media servers, notification channels, integrations and TLS expiry
  checks:** private (`10/8`, `172.16/12`, `192.168/16`, `fc00::/7`), CGNAT
  (`100.64/10`) and loopback addresses are allowed, because an administrator
  configured these destinations.
- **Diagnostics endpoint tests:** private and loopback targets are only
  allowed when the endpoint was saved by an account that also holds
  `servers.manage`.
- **Remote probes** (run by `waywatch-agent`): private targets are allowed
  unless the agent runs with `--probe-deny-private`; loopback only with
  `--probe-allow-loopback`.

Redirects must stay on the same host, are limited to 3, and may not go from
HTTPS to HTTP. Waywatch ignores `HTTP_PROXY`/`HTTPS_PROXY` for these
connections.

In Docker, `localhost` and `127.0.0.1` mean the Waywatch container itself,
not the host. Use the host's LAN address, or put Waywatch on the same Docker
network as the media server and use the media server's service or container
name (for example `http://jellyfin:8096`).

### Optional Silo administrator credential

Silo requires `admin:monitor:read` explicitly for its monitoring event socket,
while its libraries, scheduled tasks and activity log endpoints require an
unscoped administrator key. Backdrops and title logos need that key too, or the
`catalog:read` scope on the monitoring key. To use both, choose Silo in the server form, keep
the scoped monitoring key in **API key**, and optionally enter a separate
unscoped administrator key in **Administrator API key**. This second key has
full administrator authority; Waywatch confines its use to GET requests for
`/api/v2/libraries`, `/api/v2/admin/tasks`, `/api/v2/admin/logs/audit`, and for
artwork `/api/v2/profiles`, `/api/v2/catalog/items/{id}` and
`/api/v2/images/capabilities`, including capability probes. Item details are read
as the primary profile of the key's own account. It is encrypted with the existing server credential and never
returned by the server API or shown again in the form. See the authorization
contracts in [Silo API research](research/silo-api.md).

When editing, **Leave as it is** keeps a saved key, **Add or replace the key**
needs a new value, and **Remove the key** deletes it. Connection tests use the same
selection. Existing single-key configurations continue to work unchanged.

For API clients, server create/update and connection-test requests accept
`admin_api_key`. Omit it or send null to preserve/reuse the stored secondary key;
send an empty string to remove it (or test without it). Rotating `api_key` leaves
the secondary key unchanged. Nonempty secondary keys are accepted only for Silo.
