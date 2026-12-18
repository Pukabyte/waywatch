# Installation

Waywatch is one program with the web interface built in, plus one data
directory. Pick one way to run it:

- [Docker Compose](#docker-compose) (recommended)
- [Linux binary with systemd](#linux-binary-with-systemd)
- [Windows](#windows)
- [macOS](#macos)
- [From source](#from-source)

Then follow [First run](#first-run) and [Adding media servers](#adding-media-servers).
To make it reachable over HTTPS, see [reverse-proxy.md](reverse-proxy.md).
Every option is listed in [configuration.md](configuration.md).

> [!NOTE]
> Waywatch is in beta. The Jellyfin and Emby adapters have been checked against
> one version of each server on a local test library; the Plex and Silo adapters
> only against fixtures built from their published APIs.

## Requirements

- A 64-bit Linux (amd64 or arm64), Windows (amd64) or macOS (amd64 or arm64)
  host, or Docker on Linux amd64/arm64.
- Network access from Waywatch to each media server.
- Disk space for the database. Backups are full copies of the database, and
  the 7 newest automatic backups are kept, so allow roughly eight times the
  database size plus room for manual backups.

Waywatch needs no other services: no external database, cache or cloud
account, and it never needs the Docker socket.

Release binaries and images are published for tagged releases on the
[releases page](https://github.com/TaakoOfficial/waywatch/releases). Beta
versions are not tagged `latest`, so the examples below pin the version
(`0.1.0-beta.1`); replace it with the version you want.

## Docker Compose

The repository's `compose.yml`:

```yaml
services:
  waywatch:
    image: ghcr.io/taakoofficial/waywatch:0.1.0-beta.1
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

A named volume (`- waywatch-data:/data` plus a top-level
`volumes: { waywatch-data: {} }`) gets the right owner automatically, because
the image's `/data` is already owned by 65532.

On first start Waywatch creates `secret.key` (mode `0600`). Back it up
separately from the database; see
[upgrading.md](upgrading.md#the-secret-key).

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
`OOMKilled: true`), raise the limit. Waywatch has no memory or CPU settings of
its own. Bound outbound requests with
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
`docker buildx imagetools inspect --raw ghcr.io/taakoofficial/waywatch:0.1.0-beta.1`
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
  ghcr.io/taakoofficial/waywatch:0.1.0-beta.1
```

Stopping the container (`docker stop`) sends `SIGTERM`; Waywatch finishes
open requests (up to 15 s), stops its background workers and exits. Plays
that were in progress are picked up again at the next start. Docker's default stop timeout of 10 s is usually enough; use
`docker stop -t 30` on a slow disk.

## Linux binary with systemd

Download `waywatch-<version>-linux-amd64` (or `-arm64`) and `SHA256SUMS` from
the release page, check the checksum, and install:

```sh
sha256sum --ignore-missing -c SHA256SUMS
sudo install -m 0755 waywatch-*-linux-amd64 /usr/local/bin/waywatch
waywatch version
```

Create `/etc/systemd/system/waywatch.service`:

```ini
[Unit]
Description=Waywatch media server monitoring
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/bin/waywatch --data-dir /var/lib/waywatch
# Environment=WAYWATCH_LISTEN=127.0.0.1:8181
# Environment=WAYWATCH_BASE_URL=https://waywatch.example.com
# Environment=WAYWATCH_TRUSTED_PROXIES=127.0.0.1
Restart=on-failure
RestartSec=5
TimeoutStopSec=30

# A throwaway user; /var/lib/waywatch is created and owned for it.
DynamicUser=yes
StateDirectory=waywatch
StateDirectoryMode=0750
UMask=0077

# Hardening. Waywatch only needs its state directory and outbound network.
NoNewPrivileges=yes
CapabilityBoundingSet=
AmbientCapabilities=
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectHostname=yes
ProtectClock=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectProc=invisible
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
SystemCallArchitectures=native
SystemCallFilter=@system-service
SystemCallErrorNumber=EPERM

[Install]
WantedBy=multi-user.target
```

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now waywatch
journalctl -u waywatch -f
```

Notes:

- Pass `--data-dir` explicitly. Without it, Waywatch uses `/data` if that
  directory exists on the host, otherwise `data` in the working directory.
- `DynamicUser=yes` allocates a user at start-up and keeps
  `/var/lib/waywatch` owned by it across restarts (systemd stores it under
  `/var/lib/private/waywatch`). If you prefer a fixed account, create one
  (`sudo useradd --system --home /var/lib/waywatch --shell /usr/sbin/nologin waywatch`),
  remove `DynamicUser=yes` and add `User=waywatch` and `Group=waywatch`.
- If a directive is unknown to an older systemd, it logs a warning and
  ignores it. `systemd-analyze security waywatch` shows the resulting
  exposure.
- To run `waywatch restore` for this service, stop it first and run the
  command as root with the same data directory, then give the files back to
  the service (with `DynamicUser`, the next start fixes ownership of
  `StateDirectory` automatically).
- To listen on port 80 or 443 directly you would need
  `CAP_NET_BIND_SERVICE`; put a reverse proxy in front instead.

## Windows

Download `waywatch-<version>-windows-amd64.exe` and run it from a terminal:

```powershell
New-Item -ItemType Directory -Force C:\ProgramData\Waywatch | Out-Null
.\waywatch-<version>-windows-amd64.exe --data-dir C:\ProgramData\Waywatch
```

Always pass `--data-dir` with an absolute path: the default is `data` in the
current directory, which for a scheduled task or service is usually
`C:\Windows\System32`.

The server has no built-in Windows service mode (the agent does). To start it
with Windows, use Task Scheduler, for example from an elevated prompt:

```powershell
schtasks /Create /TN "Waywatch" /SC ONSTART /RU SYSTEM /RL HIGHEST `
  /TR "\"C:\Program Files\Waywatch\waywatch.exe\" --data-dir C:\ProgramData\Waywatch"
```

Restrict the data folder, which holds `secret.key`, to SYSTEM and
Administrators:

```powershell
icacls C:\ProgramData\Waywatch /inheritance:r /grant:r "SYSTEM:(OI)(CI)F" "Administrators:(OI)(CI)F"
```

Allow inbound TCP 8181 in Windows Defender Firewall if other devices should
reach it. Logs go to the console; under Task Scheduler they are not kept, so
redirect them if you need them (for example wrap the command in
`cmd /c "... >> C:\ProgramData\Waywatch\waywatch.log 2>&1"`).

The Windows build has not been tested as a long-running scheduled task.

## macOS

Download `waywatch-<version>-darwin-arm64` (Apple silicon) or
`-darwin-amd64` (Intel). The binaries are not signed or notarized, so macOS
may refuse to open a downloaded file; remove the quarantine attribute first:

```sh
sudo install -m 0755 waywatch-*-darwin-arm64 /usr/local/bin/waywatch
sudo xattr -d com.apple.quarantine /usr/local/bin/waywatch 2>/dev/null || true
mkdir -p ~/Library/Application\ Support/Waywatch
waywatch --data-dir ~/Library/Application\ Support/Waywatch
```

To start it at login, create `~/Library/LaunchAgents/com.example.waywatch.plist`
(replace `YOU` with your user name):

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>com.example.waywatch</string>
  <key>ProgramArguments</key>
  <array>
    <string>/usr/local/bin/waywatch</string>
    <string>--data-dir</string>
    <string>/Users/YOU/Library/Application Support/Waywatch</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardOutPath</key><string>/Users/YOU/Library/Logs/waywatch.log</string>
  <key>StandardErrorPath</key><string>/Users/YOU/Library/Logs/waywatch.log</string>
</dict>
</plist>
```

```sh
launchctl load ~/Library/LaunchAgents/com.example.waywatch.plist
```

The macOS build has not been tested under launchd.

## From source

Requirements: Go 1.27+, Node.js 24+ and pnpm 10+.

```sh
git clone https://github.com/TaakoOfficial/waywatch && cd waywatch
make frontend   # builds the UI into internal/web/dist
make build      # builds bin/waywatch and bin/waywatch-agent (static, no cgo)
./bin/waywatch --data-dir ./data
```

`make docker` builds the container image for the current platform as
`waywatch:<version>`. See [development.md](development.md).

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
  Accounts**; roles *operator* and *viewer*, optionally limited to some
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
- **Users** are recorded as they appear in playback, because Plex's API
  reference has no account list. Plays from before Waywatch was added can be
  imported from Tautulli ([imports.md](imports.md#tautulli)).

See [research/plex-api.md](research/plex-api.md) for the endpoints Waywatch
uses and what is unverified.

### Silo

1. Open Silo's admin settings as an administrator and create an API key.
2. Grant the `admin:monitor:read` scope (required). Add
   `admin:sessions:control` if Waywatch should be able to stop streams and
   send messages. Library information needs an unscoped admin key.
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
