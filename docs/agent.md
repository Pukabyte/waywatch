# Monitoring agent and probes

`waywatch-agent` is a small, separate program that runs on your hosts and
reports to Waywatch. It has two roles:

- **Host metrics**: CPU, memory, swap, disks, disk I/O, network, temperatures,
  GPUs, running transcodes and containers of the machine it runs on.
- **Probes**: checks you configure in Waywatch (HTTP, DNS, TCP, latency, TLS
  certificate, HTTP range, throughput), run from the agent's location. Agents in
  several locations show whether a problem is regional.

Waywatch works fully without any agent. Agents only add the Infrastructure page,
the infrastructure notification triggers ([notifications.md](notifications.md))
and the infrastructure conditions of automated rules ([rules.md](rules.md)).

## How it works

- The agent connects **out** to Waywatch over HTTPS. Waywatch never connects to
  the agent, so no port has to be opened on the host.
- TLS certificates are verified. Use `--ca-file` for a private CA; there is no
  option to turn verification off. `http://` is refused unless you pass
  `--allow-http` (the credential would travel unencrypted; only for a local test).
- The agent is a static Go binary (no cgo) of about 8 MB. It has no web
  interface and stores only its configuration file.

## Enrolling an agent

1. In Waywatch open **Infrastructure → Agents → Add agent** (requires the
   `infrastructure.manage` permission and a signed-in session; API tokens cannot
   create enrollment tokens).
2. Choose a name, a location label (for example `Home` or `Frankfurt`), the
   roles and how long the token stays valid (15 minutes to 7 days).
3. Waywatch shows the enrollment token **once**, with install commands for
   Docker (Linux hosts) and Windows. The token works **once**.
4. The agent exchanges the token for its own long-lived credential and saves it
   in its configuration file (mode 0600). Waywatch stores only a SHA-256 hash of
   the credential.

Set the public base URL (`WAYWATCH_BASE_URL`) if agents reach Waywatch at a
different address than your browser; the install commands use it.

The agent is distributed as a container image for Linux hosts and as a native
program for Windows and macOS hosts, where a container runs inside a VM and
cannot see the host.

### Docker (Linux)

```sh
docker run -d --name waywatch-agent --restart unless-stopped \
  --pid host --network host \
  -v /:/host:ro,rslave \
  -v waywatch-agent:/config \
  -e WAYWATCH_AGENT_SERVER=https://waywatch.example.com \
  -e WAYWATCH_AGENT_TOKEN=wwe_… \
  ghcr.io/taakoofficial/waywatch-agent:0.1.0-beta.45 \
  run --proc-path /host/proc --sys-path /host/sys --rootfs /host
```

- The image runs as an unprivileged user (65532) on a distroless base. It never
  needs `--privileged`, added capabilities or the Docker socket. **Do not mount
  `/var/run/docker.sock`**: the agent does not use it, and the socket grants
  root on the host.
- The host's root file system is mounted **read-only**. `--pid host` and
  `--network host` let the agent see host processes (ffmpeg count) and host
  network interfaces instead of the container's own.
- On first start the agent enrolls with `WAYWATCH_AGENT_TOKEN` and saves the
  credential in the `/config` volume; the token is not needed afterwards.
- Limits in a container: the process runs as a different user than the media
  server, so per-process GPU engine use (DRM fdinfo) is not readable; NVIDIA
  metrics need the NVIDIA Container Toolkit (`--gpus all`), which provides
  `nvidia-smi`. Container metrics need cgroup v2 at `/host/sys/fs/cgroup`.
  Containers are labelled by short id: names would need the Docker API.
  Waywatch publishes no native Linux agent, so on Linux you get the overall
  NVIDIA (`nvidia-smi`) and AMD (sysfs) GPU metrics, but no GPU engine use;
  Intel Quick Sync and AMD video engine use are therefore not shown.
- For a probe-only agent, none of the mounts or `--pid host` are needed:
  `docker run -d -v waywatch-agent:/config -e WAYWATCH_AGENT_SERVER=… -e WAYWATCH_AGENT_TOKEN=… ghcr.io/taakoofficial/waywatch-agent:0.1.0-beta.45`.

- To try it against a Waywatch without TLS (a local test only), add
  `-e WAYWATCH_AGENT_ALLOW_HTTP=true`; the agent refuses `http://` otherwise.

Build the image yourself with `make docker-agent` (`Dockerfile.agent`).

CI runs this command on Linux (job `agent-smoke`, `scripts/agent-smoke.sh`;
the token comes from `--env-file`, and `WAYWATCH_AGENT_ALLOW_HTTP` is set
because the test server has no TLS): it enrolls the agent container through an
enrollment token, waits until host CPU, memory, disk, network, uptime and
container metrics and a TCP probe result reach Waywatch, and restarts the
container to check that the saved credential is reused. See
[development.md](development.md#agent-container-smoke-test).

### Windows

PowerShell as Administrator, in the folder with
`waywatch-agent-<version>-windows-amd64.exe`:

```powershell
$bin = 'C:\Program Files\Waywatch'; $cfg = 'C:\ProgramData\Waywatch'
New-Item -ItemType Directory -Force $bin, $cfg | Out-Null
# Only SYSTEM and Administrators may read the credential
icacls $cfg /inheritance:r /grant:r "*S-1-5-18:(OI)(CI)F" "*S-1-5-32-544:(OI)(CI)F" | Out-Null
Copy-Item (Get-Item .\waywatch-agent*.exe | Select-Object -First 1) "$bin\waywatch-agent.exe"
$env:WAYWATCH_AGENT_TOKEN = 'wwe_…'
& "$bin\waywatch-agent.exe" enroll --server 'https://waywatch.example.com' --config "$cfg\agent.json"
Remove-Item Env:WAYWATCH_AGENT_TOKEN
New-Service -Name WaywatchAgent -DisplayName 'Waywatch Agent' -StartupType Automatic `
  -BinaryPathName "`"$bin\waywatch-agent.exe`" run --config `"$cfg\agent.json`""
Start-Service WaywatchAgent
```

The service runs as LocalSystem and logs to `agent.log` next to the
configuration file. Remove it with `Stop-Service WaywatchAgent; sc.exe delete WaywatchAgent`.

### macOS

Download `waywatch-agent-<version>-darwin-arm64` (Apple silicon) or
`-darwin-amd64` (Intel) from the release page
([check that it is genuine](verify-downloads.md)). The program is not signed with
an Apple certificate or notarized, so remove the download quarantine first:

```sh
xattr -d com.apple.quarantine waywatch-agent-*-darwin-*   # only if the browser set it
sudo mkdir -p /usr/local/bin
sudo install -m 0755 -o root -g wheel waywatch-agent-*-darwin-* /usr/local/bin/waywatch-agent
# Only root may read the credential
sudo mkdir -p -m 0700 /usr/local/etc/waywatch-agent
printf '%s' 'wwe_…' | sudo /usr/local/bin/waywatch-agent enroll \
  --server https://waywatch.example.com \
  --config /usr/local/etc/waywatch-agent/agent.json --token-file /dev/stdin
```

`enroll` writes the server URL and the agent's credential to `agent.json`
(mode 0600, owned by root); the token is read from standard input, so it does
not appear in the process list or the shell history of other users. To try the
agent in the foreground first:
`sudo /usr/local/bin/waywatch-agent run --config /usr/local/etc/waywatch-agent/agent.json`
(stop it with Ctrl-C). Which metrics macOS provides is listed in
[Host metrics by platform](#host-metrics-by-platform).

#### Running it as a launchd daemon

To start the agent at boot and restart it when it stops, install it as a
**LaunchDaemon**: a job in the system domain, started by launchd before anyone
logs in and run as root. Save this property list as
`/Library/LaunchDaemons/io.github.taakoofficial.waywatch-agent.plist`:

<!-- launchd-plist: scripts/macos-launchd-smoke.sh installs exactly this block -->
```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>io.github.taakoofficial.waywatch-agent</string>
  <key>ProgramArguments</key>
  <array>
    <string>/usr/local/bin/waywatch-agent</string>
    <string>run</string>
    <string>--config</string>
    <string>/usr/local/etc/waywatch-agent/agent.json</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>StandardOutPath</key>
  <string>/Library/Logs/waywatch-agent.log</string>
  <key>StandardErrorPath</key>
  <string>/Library/Logs/waywatch-agent.log</string>
</dict>
</plist>
```

Then load it:

```sh
sudo chown root:wheel /Library/LaunchDaemons/io.github.taakoofficial.waywatch-agent.plist
sudo chmod 0644 /Library/LaunchDaemons/io.github.taakoofficial.waywatch-agent.plist
plutil -lint /Library/LaunchDaemons/io.github.taakoofficial.waywatch-agent.plist
sudo launchctl bootstrap system /Library/LaunchDaemons/io.github.taakoofficial.waywatch-agent.plist
sudo launchctl print system/io.github.taakoofficial.waywatch-agent | grep -E 'state|pid'
```

- **Files**: the program in `/usr/local/bin/waywatch-agent` (root, 0755), its
  configuration with the credential in
  `/usr/local/etc/waywatch-agent/agent.json` (directory 0700, file 0600, both
  root), the job definition in `/Library/LaunchDaemons/` (root:wheel, not
  writable by group or others: launchd requires system jobs to be owned by root
  and not group- or world-writable). The token is not in the property list; it
  was used once by `enroll`.
- **Why these keys**: `Label` and `ProgramArguments` are the required keys.
  The agent stays in the foreground and does not fork, which is what launchd
  expects of a daemon. `RunAtLoad` starts it when the job is loaded (at boot,
  or by `bootstrap`), and `KeepAlive` set to true restarts it whenever it exits
  or is killed. launchd spawns a job at most once every 10 seconds (the
  default `ThrottleInterval`). No `UserName` is set, so the agent runs as root:
  it only reads `sysctl` and `getfsstat` values, which do not need root, but
  root can count every process when it looks for running transcodes and is
  the only user that can read the credential file.
- **Logs**: the agent logs to standard error, which launchd appends to
  `/Library/Logs/waywatch-agent.log`. Credentials and tokens are never
  logged. At the default `info` level the agent logs its start and stop, role
  changes and failed requests, not every report; launchd does not rotate the
  file. Add `--log-level debug` to `ProgramArguments` only while
  troubleshooting.
- **Restart, stop and remove**:

  ```sh
  # Restart (for example after replacing the program)
  sudo launchctl kickstart -k system/io.github.taakoofficial.waywatch-agent
  # Stop and unload (stays stopped until the next boot or bootstrap)
  sudo launchctl bootout system/io.github.taakoofficial.waywatch-agent
  # Remove completely
  sudo rm /Library/LaunchDaemons/io.github.taakoofficial.waywatch-agent.plist \
    /usr/local/bin/waywatch-agent /Library/Logs/waywatch-agent.log
  sudo rm -r /usr/local/etc/waywatch-agent
  ```

  `bootout` stops the job with SIGTERM; the agent stops cleanly (exit code 0)
  and launchd does not start it again until the next boot or `bootstrap`. The
  older `launchctl load` and `unload` with the property list path still work;
  `launchctl(1)` recommends `bootstrap` and `bootout` instead.
- **Revoked agents**: launchd has no setting to leave a job stopped after a
  particular exit code, so a revoked agent (exit code 3) is started again every
  10 seconds and stops at once each time. After revoking an agent in Waywatch,
  `bootout` its job on the host. To move a host to a new credential, `bootout`,
  run `enroll` again with a new token, and `bootstrap`.
- **Upgrading**: replace `/usr/local/bin/waywatch-agent` with the `install`
  command above, then `kickstart -k`. The configuration and credential are
  kept.

CI installs the agent built from source with exactly this property list on a
GitHub-hosted macOS runner (workflow `macos-launchd`,
`scripts/macos-launchd-smoke.sh`): it checks that metrics reach Waywatch, that
launchd restarts the agent after it is killed with SIGKILL and the restarted
agent reports again with the saved credential, and that `bootout` stops it for
good. See [development.md](development.md#macos-launchd-test).

References: Apple, [Creating Launch Daemons and
Agents](https://developer.apple.com/library/archive/documentation/MacOSX/Conceptual/BPSystemStartup/Chapters/CreatingLaunchdJobs.html)
(Daemons and Services Programming Guide: location of daemon property lists,
required keys, ownership and permissions, no daemonizing), and the
`launchd.plist(5)` and `launchctl(1)` manual pages shipped with macOS (`man
launchd.plist`, `man launchctl`: `KeepAlive`, `RunAtLoad`, `ThrottleInterval`,
`StandardErrorPath`, `bootstrap`, `bootout`, `kickstart`, `print`).

### Checking a host first

`waywatch-agent check` prints what the agent can measure on this host and one
sample, without contacting any server. Use it to see which capabilities a
platform or container setup supports.

## Configuration

Settings are read from the configuration file, then `WAYWATCH_AGENT_*`
environment variables, then flags (later wins). `waywatch-agent run --help`
lists them all.

| Flag | Environment | Meaning |
|---|---|---|
| `--config` | `WAYWATCH_AGENT_CONFIG` | Configuration file (default: the user config directory, `waywatch-agent/agent.json`) |
| `--server` | `WAYWATCH_AGENT_SERVER` | Waywatch base URL |
| `--token`, `--token-file` | `WAYWATCH_AGENT_TOKEN`, `WAYWATCH_AGENT_TOKEN_FILE` | Enrollment token (used once). Prefer the file or variable: arguments are visible to other users |
| `--ca-file` | `WAYWATCH_AGENT_CA_FILE` | Extra trusted CA certificates (PEM) for the server |
| `--allow-http` | `WAYWATCH_AGENT_ALLOW_HTTP` | Allow an `http://` server URL |
| `--roles` | `WAYWATCH_AGENT_ROLES` | Restrict the roles this host runs (`metrics`, `probe`). The agent runs roles enabled both here and in Waywatch |
| `--proc-path`, `--sys-path`, `--rootfs` | `WAYWATCH_AGENT_PROC_PATH`, `…_SYS_PATH`, `…_ROOTFS` | Host `/proc`, `/sys` and root when running in a container |
| `--nvidia-smi` | `WAYWATCH_AGENT_NVIDIA_SMI` | Path to `nvidia-smi`, or `off` |
| `--probe-allow-loopback` | `WAYWATCH_AGENT_PROBE_ALLOW_LOOPBACK` | Let checks target loopback addresses (off by default) |
| `--probe-deny-private` | `WAYWATCH_AGENT_PROBE_DENY_PRIVATE` | Refuse checks to private addresses (RFC 1918, ULA, CGNAT) |
| `--probe-max-mbps`, `--probe-max-mb`, `--probe-max-seconds` | `WAYWATCH_AGENT_PROBE_MAX_MBPS`, `…_MAX_MB`, `…_MAX_SECONDS` | Lower this agent's caps for range and throughput tests |
| `--probe-concurrency` | `WAYWATCH_AGENT_PROBE_CONCURRENCY` | Checks running at once (default 4) |
| `--probe-ca-file` | `WAYWATCH_AGENT_PROBE_CA_FILE` | Extra trusted CA certificates for probe targets |
| `--log-level` | `WAYWATCH_AGENT_LOG_LEVEL` | `debug`, `info`, `warn`, `error` |

The report interval (10–300 s, default 30), name, location and roles are set in
Waywatch and picked up with the next report.

An agent can also be **linked to a media server** (the server the host runs:
Infrastructure → agent → Edit → Media server). Alerts about a linked agent
follow that server's notification rules and maintenance windows. Agents that
are not linked only match rules that cover every server; see
[Routing infrastructure alerts](notifications.md#routing-infrastructure-alerts).

Exit codes: `0` stopped, `1` error, `2` usage, `3` credential revoked (do not
restart).

## Security model

- **Enrollment tokens** (`wwe_…`) are random, single-use and expire (the
  dialog offers 15 minutes to 7 days; the API accepts 5 minutes to 7 days and
  defaults to 1 hour). Unused tokens are listed on the Agents tab and can be deleted.
- **Agent credentials** (`wwa_…`) are per agent. Waywatch stores only a hash.
  A credential can only report that agent's own metrics, fetch its own probe
  assignments and post results for checks assigned to it. It is not a user API
  token: the user API accepts only `wwt_…` tokens, and agent endpoints accept
  only agent credentials. Sessions and CSRF tokens play no part.
- **Revoke** (agent page) invalidates the credential immediately; the agent
  stops with exit code 3. History is kept until the agent is deleted.
- **Limits** on the agent endpoints: request bodies are capped (8 KiB enroll,
  512 KiB report, 256 KiB probe results), at most 60 samples per report and 600
  values per sample, enrollment is rate-limited per IP, requests per agent are
  rate-limited, and repeated bad credentials from one IP are blocked for a while.
  Only metrics from the published catalog are stored; others are dropped.
- Credentials and tokens are never logged by the agent or the server.
- Administrative changes (enrollment, edit, revoke, delete, checks) are written
  to the audit log.

## Host metrics by platform

A metric a platform cannot measure is **not reported**: it is absent, never
zero. Each agent reports its capability list with the reason for every gap; the
agent page shows it.

| Metric | Linux | Windows | macOS |
|---|---|---|---|
| CPU busy, I/O wait | `/proc/stat` (I/O wait Linux only) | PDH `Processor(_Total)\% Processor Time` | No: needs Mach host statistics (cgo) |
| Load average | `/proc/loadavg` | No: Windows has no load average | `sysctl vm.loadavg` |
| Memory | `/proc/meminfo` (used = total − available) | `GlobalMemoryStatusEx` | Total only (`hw.memsize`); used needs Mach VM statistics (cgo) |
| Swap | `/proc/meminfo` | Paging file use in % (PDH); sizes not reported | No |
| Disk usage | `statfs` on real file systems of `/proc/1/mounts` (df semantics) | `GetDiskFreeSpaceEx`, fixed drives | `getfsstat` |
| Disk I/O (throughput, latency, busy %) | `/proc/diskstats`, whole disks | PDH PhysicalDisk | No: needs IOKit (cgo) |
| Network (rates, errors) | `/proc/net/dev`; veth and bridges skipped | PDH Network Interface | No |
| Uptime | `/proc/uptime` | `GetTickCount64` | `kern.boottime` |
| Temperatures | hwmon and thermal zones in `/sys` | ACPI thermal zones (PDH), when the firmware exposes them; often not the CPU package sensor | No: needs IOKit (cgo) |
| NVIDIA GPU (util, encoder, decoder, memory, temperature) | `nvidia-smi -q -x` | `nvidia-smi -q -x` | No (no current NVIDIA driver) |
| AMD GPU (util, VRAM, temperature) | amdgpu sysfs (`gpu_busy_percent`, `mem_info_vram_*`, hwmon) | GPU Engine counters | No |
| Intel GPU overall busy | No: only from perf events (`intel_gpu_top`), which need `CAP_PERFMON` | GPU Engine counters | No |
| GPU per-engine busy (render, video, enhance) | DRM fdinfo (`drm-engine-*`) of processes the agent may inspect; i915 needs Linux 5.19+, amdgpu and xe 6.x | PDH GPU Engine, any vendor (WDDM 2.x, Windows 10 1709+) | No |
| Transcodes | Processes named `ffmpeg` (`/proc/*/comm`); flagged when `/proc` uses `hidepid` | Processes named `ffmpeg.exe` | Processes named `ffmpeg` |
| Containers (CPU, memory) | cgroup v2 (`cpu.stat`, `memory.current`) for Docker, Podman, containerd and CRI-O scopes; cgroup v1 unsupported | No: Docker Desktop runs containers in a VM | No |

Notes:

- **NVIDIA**: the agent runs `nvidia-smi -q -x` (XML) once per sample with a
  10-second timeout and reads `utilization/gpu_util`, `encoder_util`,
  `decoder_util`, `fb_memory_usage/total` and `used`, and
  `temperature/gpu_temp`. Values reported as `N/A` are left out. NVML via cgo is
  deliberately not used.
- **Intel Quick Sync**: video engine use of the media server's transcodes shows
  under GPU engines (DRM fdinfo) when the agent runs as root or as the media
  server's user. Overall Intel GPU busy time needs `intel_gpu_top`; run it
  separately if you need it.
- **VA-API** is a library interface, not a metrics source; there is nothing to
  read from it. Intel and AMD video engine use is covered by DRM fdinfo.
- **Rates** (CPU %, disk and network throughput) need two readings, so the first
  report after start has none.
- **NVIDIA on Windows**: nvidia-smi and the GPU Engine counters both see an
  NVIDIA card. To report it once, the agent asks DXGI for each adapter's PCI
  vendor (`CreateDXGIFactory1`, `IDXGIAdapter::GetDesc`). For NVIDIA adapters
  it then keeps only the per-engine busy time from the counters. Utilization,
  encoder, decoder and memory come from nvidia-smi, labelled
  `<index> <product name>`. If DXGI cannot be read, or nvidia-smi reports
  nothing, the counters' values are kept, labelled `adapter <LUID> phys <n>`.

### Checked on a real Windows host

On 2026-12-18 the agent ran on a Windows 11 Pro PC (build 26300) with a
GeForce RTX 2080 Ti, nvidia-smi present, three fixed drives and six network
adapters. It ran as a normal user, not as a service.

- **Reported:** CPU, memory, swap (paging file %), disk usage per drive, disk
  I/O per physical disk, network rates and error counts per adapter, uptime,
  `ffmpeg.exe` count, and the NVIDIA GPU from nvidia-smi: utilization,
  encoder, decoder, memory and temperature. Per-engine busy time came from the
  GPU Engine counters for the NVIDIA card and for Microsoft's Basic Render
  Driver adapter.
- **Unavailable**, with the reason on the agent page:
  - Temperature sensors: the firmware exposes no ACPI thermal zones. Only the
    GPU temperature from nvidia-smi was reported.
  - Load average: Windows has none.
  - Containers: not supported on Windows.
  - VA-API: Linux only.

Results of the alert checks on this host are in
[research/live-verification.md](research/live-verification.md#infrastructure-alerts-on-a-real-windows-host).

## Probes

Checks are configured on **Infrastructure → Probes** and run on every agent
with the probe role, or on chosen agents. Each result is stored with the
agent's location.

| Kind | Target | What it measures | Minimum interval |
|---|---|---|---|
| HTTP health | URL | Status code (default 200–399, or a list), optional text in the first 64 KiB, time to first byte. Up to 3 redirects | 30 s |
| DNS | host name | Resolves A, AAAA or both, optionally through a given resolver IP; optional expected address | 30 s |
| TCP connect | host:port | Connect time | 30 s |
| Latency | host:port | 1–10 sequential TCP connects 200 ms apart: average, min, max, jitter, failures. TCP instead of ICMP, so no privileges are needed | 30 s |
| TLS certificate | host[:port] (443) | Handshake, chain verification against the system roots (plus `--probe-ca-file`), days until expiry; fails below a minimum (default 14 days) | 30 s |
| HTTP range | URL | Requests the first bytes (64 KiB by default in the form, 1 MiB when the API request leaves the size out, max 8 MiB) with `Range`; requires `206 Partial Content` and a valid `Content-Range`. Players need this to seek | 60 s |
| Throughput | URL | Downloads with hard caps and reports Mbit/s and which cap stopped it | 15 min |

Latencies are measured with Go's monotonic clock. On Windows it advances in
system timer steps (often 0.5 ms), so sub-millisecond results, such as checks
against the same host, can read as 0 ms.

**Throughput limits** (enforced by the agent, not only the server): at most
100 MiB and 30 seconds per test (defaults 25 MiB and 15 s), bandwidth paced to
at most 1 Gbit/s (default 100 Mbit/s), one range or throughput test at a time
per agent, no more often than every 15 minutes. Agents can lower all caps with
`--probe-max-*`. Use URLs you are allowed to download from repeatedly, such as a
static file on your own server.

**Destination policy**: link-local (including cloud metadata addresses),
multicast and unspecified addresses are always refused; loopback only with
`--probe-allow-loopback`; private addresses are allowed (home servers are
usually private) unless `--probe-deny-private` is set. The check is made on the
resolved address at connect time, so DNS cannot redirect a check around it.
The agent re-validates every assignment it receives and refuses anything outside
the limits above.

**Status per location**: a result is fresh for three intervals (at least one
interval plus 60 s). A location is OK, down or partial (its agents disagree).
A check is:

- **OK** when every reporting location is OK,
- **Down** when every reporting location fails,
- **Partial** when some locations fail and others succeed (a regional problem;
  the server itself is not marked offline),
- **No data** when no fresh result exists.

**Route diagnostics** (traceroute, mtr) are **not supported**: tracing a route
needs raw ICMP sockets (root or `CAP_NET_RAW`) on most systems, and the agent
runs unprivileged. Use the latency check from several locations, or run `mtr`
or `tracert` on the probe host.

## Events

The server publishes these topics on its internal event hub. Incidents use
`probe.result` to open regional incidents for HTTP, TCP, DNS and latency checks
linked to a media server ([incidents.md](incidents.md)). The notification
engine uses all four topics for the infrastructure triggers
([notifications.md](notifications.md)), and the rules engine keeps the latest
sample per agent and status per check from `agent.metrics`, `agent.status` and
`probe.status` ([rules.md](rules.md)). The event's server id is the linked
media server, or 0.

Infrastructure topics are internal: none of them is sent to the browser's
live stream (`/api/v1/stream`). The state found at startup is not published.

| Topic | When | Payload |
|---|---|---|
| `agent.status` | An agent goes online, offline, or is revoked | `agent_id`, `name`, `location`, `server_id`, `status`, `previous`, `last_seen_at` |
| `agent.metrics` | An agent report stored at least one value (internal only) | `agent_id`, `name`, `location`, `server_id`, `interval_seconds`, `ts`, `values` (the newest sample; metrics the host does not report are absent) |
| `probe.result` | Every stored probe result | `check_id`, `check_name`, `kind`, `target`, `server_id`, `agent_id`, `agent_name`, `location`, `ts`, `ok`, `latency_ms`, `error`; the event's server id is set when the check belongs to a media server |
| `probe.status` | A check's overall status changes | `check_id`, `check_name`, `kind`, `target`, `server_id`, `status`, `previous`, `failing_locations`, `ok_locations` |

## Data retention

| Data | Kept | Adjustable |
|---|---|---|
| Raw samples | 24 hours | No; pruned hourly by the server |
| 5-minute averages (with min and max) | 8 days | No; pruned hourly by the server |
| Hourly averages (with min and max) | 90 days | 8 to 90 days |
| Probe results | 7 days | Any period, or forever |
| Used or expired enrollment tokens | 7 days after expiry | Any period, or forever |

All five appear under Settings → Privacy & data retention (group
*Infrastructure*). The adjustable ones are pruned by the daily retention job;
see [privacy.md](privacy.md#retention). Charts pick the finest resolution
that covers the selected range. Deleting an
agent deletes its metrics and results.

## API

All under `/api/v1`, see `/api/v1/openapi.json`:

- Administration (`infrastructure.manage`): `GET /agents`,
  `GET /agents/metrics-catalog`, `GET|POST /agents/enrollments`,
  `DELETE /agents/enrollments/{id}`, `GET|PATCH /agents/{id}`,
  `POST /agents/{id}/revoke` (body `{"confirm": true}`),
  `DELETE /agents/{id}?confirm=<name>`, `GET /agents/{id}/metrics?metric=&from=&to=`,
  `GET /probes/kinds`, `GET|POST /probes`, `GET|PATCH|DELETE /probes/{id}`,
  `GET /probes/{id}/results`.
- Agent endpoints (agent credential as `Authorization: Bearer`, except enroll):
  `POST /agent/enroll`, `POST /agent/report`, `GET /agent/probes`,
  `POST /agent/probe-results`.
