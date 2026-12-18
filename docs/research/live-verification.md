# Live verification of the server adapters

**Date:** 2026-12-17, extended 2026-12-18.
**Result:** the Jellyfin and Emby adapters were run against real servers for
the first time. Four bugs were found and fixed. On 2026-12-18 an official Plex
Media Server build and Tautulli were run as well, but an unclaimed Plex server
refuses every API call that monitoring needs, so only detection and error
handling could be checked. Silo has no build that could run here. See
[Plex, Tautulli and Silo](#plex-tautulli-and-silo-2026-12-18).

Everything below was run on one Windows 11 PC with a small, locally generated
test library. The servers, clips and Waywatch data were deleted afterwards. To
repeat the run, see [Repeating the run](#repeating-the-run).

## Servers and versions

| Component | Version | Source | Integrity |
|---|---|---|---|
| Jellyfin | 12.4.0 | `jellyfin_12.4-amd64.zip` (portable build), repo.jellyfin.org `files/server/windows/stable/v12.4/amd64` | SHA-256 `d62b5b30390213680fd1fae5484082ae27b2a778cfd40a473ad7b1e4147d75a6`, matches the published checksum |
| jellyfin-ffmpeg | 8.1.3-Jellyfin | bundled with Jellyfin | — |
| Emby Server | 4.10.3.0 | `embyserver-win-x64-4.10.3.0.7z`, the MediaBrowser/Emby.Releases GitHub release linked from emby.media | SHA-256 `ad7fc42629c9c1d6958f0d42f10ad827b2065b84214ca83b7e52c774e9c3af83`, matches the release digest |
| Playback Reporting (Jellyfin) | 19.0.0.0 | the official repository (repo.jellyfin.org manifest), installed with `POST /Packages/Installed/{name}` | — |
| Playback Reporting (Emby) | 2.1.0.7 | Emby's plugin catalog, installed with `POST /Packages/Installed/{name}`; free, minimum server 4.8.0.80 | — |
| Waywatch | this branch | `go build ./cmd/waywatch` | — |

Both servers ran as portable builds from a scratch folder, with data
directories inside that folder. Jellyfin listened on 127.0.0.1 only. Emby
4.10.3 always binds to every interface (`http://+:<port>/`, UDP 7359, and SSDP
on 1900). It has no setting that limits it to loopback, so remote access was
switched off in its configuration instead. All clients were on the same
machine.

### Test library

Three clips were generated with the bundled jellyfin-ffmpeg (33 MB in total):

- **Test Pattern (2024).mp4:** 40 s, H.264 1080p24, AAC stereo.
- **Ten Bit Sky (2023).mkv:** 40 s, HEVC Main 10 2160p with HDR10 signalling
  and mastering metadata. It has two audio tracks (AAC stereo English and
  AC-3 5.1 German) and an English SRT subtitle.
- **01 - Tone.mp3:** 40 s, in a music library under artist and album folders.

## How it was tested

[`scripts/livecheck`](../../scripts/livecheck) does the work. Its usage is in
[development.md](../development.md#checking-against-a-real-server). It has
three steps:

1. **`setup`** prepares a fresh server through its own HTTP API:
   - startup wizard and the admin account;
   - a non-admin viewer and an API key;
   - a movie and a music library, and a scan;
   - optionally Playback Reporting from the official catalog.

   The Jellyfin endpoints come from its OpenAPI document. Emby's `/Startup/*`
   endpoints are not in its OpenAPI document, so they were taken from Emby's
   own web client (`wizard/wizarduserpage.js` and `wizardfinishpage.js`).
2. **`check`** calls each read path of the adapter with the API key:
   - identity and capabilities;
   - users, devices and libraries with counts;
   - recently added, artwork and scheduled tasks;
   - sessions, the event stream and the history import.

   It also tests a wrong key and an unreachable server.
3. **`scenario`** signs in as the viewer with its own device ID and reports
   playback the way a client app does (start, progress, pause, stop). It
   plays three items:
   - the 1080p clip as direct play;
   - the HDR clip as a forced HLS transcode (H.264-only profile, 1.5 Mbit/s
     limit, AC-3 track);
   - the MP3.

   For each item it compares what the adapter reports with what was played.
   It also sends a message and a stop command and checks that the player's
   WebSocket receives them.

Separately, a Waywatch binary ran on 127.0.0.1 with its data in the scratch
folder. Both servers were added through `POST /api/v1/servers`. While the
scenario ran, `/api/v1/sessions` and `/api/v1/history` were read and checked.

## What was verified

Final runs: `check` and `scenario` passed every assertion on both servers
(29 of 29 in each scenario).

| Area | Jellyfin 12.4.0 | Emby 4.10.3.0 |
|---|---|---|
| Detection and identity | `/System/Info/Public` (has `ProductName`) | `/emby/System/Info/Public`, served without credentials; no `ProductName` |
| API-key access | Every call used here | Every call used here, including the admin-only `/Users/Query` and `/Devices` |
| Users, devices | Yes | Yes. `ReportedDeviceId` equals the session `DeviceId` |
| Libraries and item counts | Yes | Yes; the library `ItemId` works as `ParentId` |
| Recently added, artwork | Yes | Yes. `/Items` without a user ID works with an API key |
| Sessions: user, client, device, version, IP, local or remote | Yes | Yes |
| Direct play: method and source codecs, resolution, HDR, frame rate, channels | Yes | Yes. Streams come from `NowPlayingItem.MediaStreams`; 4.10.3 sent no `PlayState.MediaSource` |
| Transcode: decisions, reasons, output codecs, resolution, bitrate | Yes | Yes (after the audio-channel fix below) |
| Transcode speed and progress | Yes (encoder fps ÷ source fps) | Yes (after the speed fix below). CPU from `CurrentCpuUsage` |
| Pause, resume, position | Yes | Yes |
| Send message | Delivered as `GeneralCommand` `DisplayMessage` | Same; parameters as query strings |
| Stop playback | Delivered as `Playstate` `Stop` | Same |
| Session gone after stop | Yes | Yes |
| Event stream | `/socket` with `SessionsStart` | `/embywebsocket` with a dashboard API key and `SessionsStart` |
| History import (Playback Reporting) | Yes | Yes, including pause time, client address and transcode reasons |
| Wrong key | `unauthorized` | `unauthorized` |
| Server down | `unreachable` | `unreachable` |

These results come from the running Waywatch binary:

- **Live sessions.** The Sessions API showed each play with the right user,
  client, device, item, method, source and output streams, and transcode
  reasons. Pause and resume showed within one poll. Both servers showed
  `realtime: true` while sessions were active.
- **History.** Plays longer than 30 seconds were written to history with
  watched and paused time. Examples:
  - Jellyfin direct play: 39.0 s watched, 5.0 s paused, completed.
  - Emby direct play: 38.0 s watched, 5.0 s paused, completed.

  Transcoded rows kept the method, decisions, reasons, and source and output
  resolution and codec (Jellyfin 4K HEVC to 720p H.264; Emby 4K HEVC to SD
  H.264). Plays under 30 seconds were dropped as noise, as documented in
  [metrics.md](../metrics.md#completion-and-outcome).
- **Session actions.** `POST /api/v1/sessions/{server}/{session}/message`
  and `/stop` (with `confirm: true`) succeeded. An unknown session ID
  returned the server's 404 as a `provider_error`.
- **Connection test.**
  - `POST /api/v1/servers/test` with a wrong key failed at the `auth` step,
    with a hint for each server.
  - Against a closed port, it failed with "Connection refused".
  - Without a provider set, it detected Emby on its own.
- **Server down.** After each server was stopped, Waywatch marked it offline
  within about 10 seconds. It said "Connection refused. Check the port and
  that the server is running."
- **Secrets.** Neither API key nor password appeared in Waywatch's logs or in
  the harness output.

## Bugs found and fixed

1. **Playback Reporting "database is locked"** (Jellyfin 12.4, plugin
   19.0.0.0).

   A history import that ran right after a play stopped failed with SQLite's
   "database is locked", which aborted the whole import. Locked or busy
   answers are now retried with backoff. A lock that never clears is reported
   as a server error, and the plugin's message is included without its stack
   trace.
2. **Jellyfin container list.**

   For an MP4, Jellyfin 12.4 reports `NowPlayingItem.Container` as ffprobe's
   demuxer list `mov,mp4,m4a,3gp,3g2,mj2`. The adapter now reports the entry
   that matches the file extension.
3. **Emby output audio channels.**

   `TranscodingInfo.AudioChannels` was 6 while Emby's ffmpeg downmixed the
   AC-3 5.1 track to stereo AAC (`-ac 2`). The field is not the output channel
   count, so the output count is now set only when audio is copied.
4. **Emby transcode speed missing in Waywatch.**

   Each Emby WebSocket push is mapped by the adapter and then wakes the
   tracker's poll a few milliseconds later. The poll's observation came under
   a second after the push's sample, so it never had a speed. The adapter now
   repeats the last computed speed for such observations. Waywatch then
   showed about 8.5× for the test transcode.

All four fixes have unit tests built on fixtures captured from these servers.
The fixtures are `internal/providers/{jellyfin,emby}/testdata/live_*.json`,
with host names, server IDs and addresses scrubbed.

## Behaviour worth knowing

- **Servers move the position themselves.** While a session is playing,
  Jellyfin 12.4 and Emby 4.10.3 advance its `PositionTicks` even when the
  client sends no progress reports. Six seconds without reports moved the
  position by about 6 seconds. Waywatch still never extrapolates. A client
  that stops reporting may still look like it is playing, so it is not
  flagged as a suspected stall (see [metrics.md](../metrics.md#suspected-stalls)).
- **Jellyfin `LastPlaybackCheckIn`** was not updated on every progress
  report, so it is not used as a position timestamp.
- **Session lists.** After a stop, Jellyfin keeps the session without a
  `NowPlayingItem`. Emby lists the API key's own sessions and a web client
  session. None of these are shown as plays.
- **Jellyfin `OperatingSystem`** is empty in `/System/Info` on 12.4. Emby's
  `OperatingSystemDisplayName` was `Win32NT`. Both are shown as reported.
- **Emby IDs.** Item and library IDs are short numeric strings, such as
  `"9"`. `MediaSourceId` looks like `mediasource_9`.
- **Emby `/Devices`** returned `TotalRecordCount: 0` alongside a full `Items`
  list. The adapter reads `Items` only.
- **Transcode reasons differ for the same request.**
  - Jellyfin: `VideoCodecNotSupported`, `AudioCodecNotSupported` and
    `ContainerBitrateExceedsLimit`.
  - Emby: `ContainerBitrateExceedsLimit` and `DirectPlayError`.
- **Emby output size.** Emby reported 720×405 while its ffmpeg scaled to
  720×404.
- **Emby HDR tagging.** Emby tagged the 8-bit H.264 output with BT.2020 and
  PQ colour metadata, and its pipeline had no tone-mapping step.
- **Emby `TranscodingInfo` units.** `Bitrate` is bits per second (1 500 000
  for a 1.5 Mbit/s limit). `CompletionPercentage` is on a 0–100 scale.
  `Framerate` followed the encoder's frame rate (123–185 fps while
  transcoding at several times real time).
- **Emby with no playback.** An idle Emby pushes nothing over the WebSocket.
  So Waywatch reports realtime only once a session exists, and polls until
  then.
- **Playback Reporting quirks.**
  - The Jellyfin plugin wrote no rows for the short plays of the first runs.
    Rows appeared once each play was held for about 30 seconds.
  - The Emby plugin's `PlayDuration` and `PauseDuration` are coarse. One play
    had both at 12 seconds, so Waywatch computed 0 seconds watched.
  - Times are in the server's local time zone, as already handled.

## Not verified

- **Silo** and most of **Plex**: see
  [Plex, Tautulli and Silo](#plex-tautulli-and-silo-2026-12-18).
- **Real client apps.** All playback came from the harness acting as a
  client. No app showed a message or obeyed a stop command. Only delivery to
  the client's WebSocket was checked.
- **Other setups.**
  - Hardware transcoding.
  - HTTPS, custom CAs and reverse proxies.
  - Remote (non-loopback) clients and IPv6 addresses.
  - Several concurrent sessions.
  - Direct stream (remux).
  - Episodes, series and live TV.
  - Long sessions.
- **Other versions and hosts.** Jellyfin 10.11 and Emby 4.8 or 4.9, and
  Linux, macOS or Docker hosts.
- **Unused or unimplemented features.** User enable and disable, activity
  logs, and scheduled tasks beyond listing them.

## Plex, Tautulli and Silo (2026-12-18)

The aim was to run the Plex and Silo adapters, and the Tautulli importer,
against real servers on the same Windows 11 PC, with these limits: official
builds only, no administrator rights, no plex.tv or other vendor account, and
servers on 127.0.0.1 where they allow it.

### Versions and downloads

| Component | Version | Source | Integrity |
|---|---|---|---|
| Plex Media Server | 1.43.6.11212-fa660d0cd (API version 1.2.5) | `PlexMediaServer-1.43.6.11212-fa660d0cd-x86_64.exe`, the Windows 64-bit entry of Plex's download catalog (`plex.tv/api/downloads/5.json`), served from downloads.plex.tv | SHA-1 `302c7f700b5bc597f50d8fd7d967e25dd2628bb5`, matches the catalog's checksum; SHA-256 `538d00b8cbffe734ce99c3c4423dbfeeca8498599bb853edd1ce10d7a143c762`; Authenticode signature valid, signer Plex, Inc. |
| innoextract | 1.9 | `innoextract-1.9-windows.zip`, the dscharrer/innoextract GitHub release | SHA-256 `6989342c9b026a00a72a38f23b62a8e6a22cc5de69805cf47d68ac2fec993065`; good OpenPGP signature from the author's key `ADE9 6537 03D4 ADE0 E997 7581 2855 5A66 D7E1 DEC9` |
| Tautulli | 2.19.2 | the `v2.19.2` source archive of the Tautulli/Tautulli GitHub release, run with Python 3.11.9 | SHA-256 `68088f1ea912c4c4b05cf3ef9ad5ecdc22934b8ca8d341bda0d0e132fc1cdb59` (GitHub publishes no digest for source archives) |
| Silo | none | no release exists (see below) | — |

### Plex Media Server

**Running it without installing.** The Windows download is an Inno Setup
6.1.0 installer whose manifest asks for no elevation (`asInvoker`). Its files
were unpacked with innoextract instead of running the installer, and
`Plex Media Server.exe` was started from that folder as a normal user:

- Preferences live under `HKCU\Software\Plex, Inc.\Plex Media Server`, which
  a normal user can write. `LocalAppDataPath` there moved the data folder into
  the scratch folder. `PLEX_MEDIA_SERVER_DISABLE_AUTOUPDATES=1` turned off
  updates.
- The HTTP port is fixed at **32400**, on every interface. 1.43.6 has no
  preference for the port or the listen address (only the remote-access
  mapping, `ManualPortMappingPort`, is configurable). The helper listeners
  were on loopback (32401, and 32600 for the tuner service). All test clients
  were on the same machine.
- On first start the server opened Plex's sign-in page
  (`/myplex/launch` redirects to app.plex.tv) and registered itself with
  plex.tv as an unclaimed device. Nobody signed in.
- Windows added two inbound **Block** firewall rules for the program, as it
  does when an unelevated program listens on a network interface. Removing
  them needs administrator rights.

**What an unclaimed server answers.** `GET /identity` answered without a
token:

```json
{"MediaContainer":{"size":0,"apiVersion":"1.2.5","claimed":false,"machineIdentifier":"…","version":"1.43.6.11212-fa660d0cd"}}
```

Every other endpoint the adapter uses (`/`, `/status/sessions`,
`/library/sections/all`, `/status/sessions/history/all`) answered
**401 Unauthorized**, with or without an `X-Plex-Token`, from 127.0.0.1. The
body was a short HTML page (`Content-Type: text/html`) although
`Accept: application/json` was sent. Adding 127.0.0.1 to *List of IP
addresses and networks that are allowed without auth* (`allowedNetworks`, as
`127.0.0.1/255.255.255.255` and as `127.0.0.1/32`) changed nothing: the
setting is read (it appears in `Preferences.json`) but did not let an
unclaimed server answer. The only way to get a token the server accepts is to
sign in to a plex.tv account and claim the server, which was out of scope. So
the Plex run stopped there.

**What Waywatch did against it.** A Waywatch build of this branch on
127.0.0.1:19101 ran `POST /api/v1/servers/test`:

| Request | Result |
|---|---|
| URL only | Detected *Plex Media Server 1.43.6.11212-fa660d0cd* from `/identity`; the `auth` step failed with "No API key given" and the Plex token hint |
| URL and a made-up token, no provider | Detected Plex; `auth` failed with `GET /: unauthorized (HTTP 401)` and the token hint |
| URL, provider `plex` and a made-up token | `auth` failed the same way |
| A closed port | "Connection refused. Check the port and that the server is running." |

Plex's own log showed the token only as `Token ()` and the made-up token
appeared neither in Plex's log nor in Waywatch's. Before `/identity`, the
detection also asked `/api/v2/system/info`, `/System/Info/Public` and
`/emby/System/Info/Public`; Plex answered those without breaking detection.

The `/identity` answer and the 401 page are kept as test fixtures
(`internal/providers/plex/testdata/identity.live_unclaimed.json` and
`root_401.live.html`, machine identifier replaced) and replayed by
`TestLiveUnclaimedServer`.

**Plex: verified.**

- `/identity` is public on 1.43.6, and its `machineIdentifier` and `version`
  are what the adapter reads. The response also has `apiVersion` (`1.2.5`).
- A token Plex does not accept is reported as `unauthorized`, with the HTML
  401 body handled.

**Plex: still UNVERIFIED**, because no plex.tv account could be used:

- every authenticated endpoint: server info, live sessions (and with them
  play method, `TranscodeSession`, HDR detection and location), stop
  playback, libraries and counts, library items, recently added, artwork,
  watch history, and the WebSocket notifications;
- that a shared user's token gets 403 on the admin endpoints;
- whether terminating a session needs Plex Pass.

### Tautulli

Tautulli 2.19.2 ran from its source release on 127.0.0.1:19102, with its
data folder in the scratch folder. Its config file set the API key and turned
off the browser launch and update checks. Things to know before running it
this way:

- On Windows it adds itself to the user's start-up programs
  (`HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, value `Tautulli`)
  on every start (`launch_startup` defaults to 1). The value was removed
  straight away.
- It sends an analytics event on start.

Tautulli needs a Plex server it can read, and it got the same 401s as above,
so it recorded no plays. The documented command from [imports.md](../imports.md#tautulli),
`get_history` with `grouping=0&include_activity=0&include_archived=1`, sent
with the `X-Api-Key` header, answered:

```json
{"response": {"result": "success", "message": null, "data": {"recordsFiltered": 0, "recordsTotal": 0, "data": [], "draw": 1, "filter_duration": "0", "total_duration": "0"}}}
```

A wrong key answered `{"response": {"result": "error", "message": "Invalid apikey", "data": {}}}`,
exactly the shape the importer's tests already refuse.

Uploading the empty answer to Waywatch (`POST /api/v1/imports/upload?kind=tautulli`,
then `analyze`) finished as *ready* with 0 rows and the note "No plays could
be read from this source." The file is kept as
`internal/imports/testdata/tautulli_history_empty.live.json`
(`TestTautulliLiveEmptyHistory`).

**Tautulli: verified:** the `X-Api-Key` header on 2.19.2, the response
envelope, and the error answer for a wrong key. **UNVERIFIED:** history rows
(their field names and value types) from a real Tautulli, because no Plex
playback could be recorded.

### Silo

Checked on 2026-12-18 (repository HEAD `cdb2cc73`, 2026-12-18 17:51 UTC):
Silo-Server/silo-server still has **no releases and no tags**. The README
installs it only with Docker Compose (the "omnibus" image bundles Silo,
PostgreSQL with pgvector and Redis; the separate-container layout needs the
same services). Container images are published only as `build-N`, `latest`
and commit tags, which the project says are not release versions.

So there is no official build that runs on Windows without Docker:

- Docker is not used on this machine for this work.
- A native run would need PostgreSQL with pgvector and Redis. Redis
  publishes no Windows build, and pgvector publishes no Windows binaries
  (it is compiled from source).
- Building Silo from source would not be an official build.

**Silo: nothing verified.** Every Silo feature remains as built from the
source and OpenAPI contract described in [silo-api.md](silo-api.md).

### Cleanup

All processes were stopped by PID: the Plex server and its tuner service,
Tautulli and Waywatch. The registry key `HKCU\Software\Plex, Inc.` (created
by this run) and Tautulli's start-up value were deleted, and the scratch
folder with downloads, data and clips was removed. The two firewall rules
Windows created for the unpacked `plex media server.exe` could not be removed
without administrator rights; they block a program that no longer exists.

### Repeating the Plex run with a claimed server

With a disposable plex.tv account, a claimed test server could be checked:

1. Unpack the installer as above, or install it normally.
2. Claim the server, create a movie, a TV and a music library, and take the
   owner's token as described in
   [installation.md](../installation.md#adding-a-plex-server).
3. Add the server to Waywatch and play the clips from a Plex client app.

`scripts/livecheck` does not support Plex yet.

## Repeating the run

1. Start a disposable server with an empty data directory.
2. Run `livecheck setup` (see [development.md](../development.md#checking-against-a-real-server))
   to configure it.
3. Point a test build of Waywatch at it.
4. Run `livecheck check` and `livecheck scenario`.

Do not run `setup` or `scenario` against a server people use: they create
accounts, libraries and playback.
