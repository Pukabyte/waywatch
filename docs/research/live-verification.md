# Live verification of the Jellyfin and Emby adapters

**Date:** 2026-12-17.
**Result:** the Jellyfin and Emby adapters were run against real servers for
the first time. Four bugs were found and fixed. Silo and Plex were not tested.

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

- **Silo.** The Silo-Server/silo-server repository has no releases or tags.
  A server needs PostgreSQL with pgvector and Redis, and it ships only as
  container images. Docker was not available, so Silo is not verified.
- **Plex.** The Windows build is an installer that needs a plex.tv account to
  claim the server, so it was not installed. Plex is not verified.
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

## Repeating the run

1. Start a disposable server with an empty data directory.
2. Run `livecheck setup` (see [development.md](../development.md#checking-against-a-real-server))
   to configure it.
3. Point a test build of Waywatch at it.
4. Run `livecheck check` and `livecheck scenario`.

Do not run `setup` or `scenario` against a server people use: they create
accounts, libraries and playback.
