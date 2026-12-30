# Live verification of the server adapters

**Date:** 2026-12-17, with a second run on 2026-12-18.
**Result:** the Jellyfin and Emby adapters were run against real servers for
the first time. Four bugs were found and fixed. The second run covered
library tracking and account enable/disable, added Jellyfin 10.11.11, and
fixed three more bugs ([Second run](#second-run-2026-12-18)). An official Plex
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
- **Other versions and hosts.** Emby 4.8 or 4.9, and Linux, macOS or Docker
  hosts. Jellyfin 10.11.11 was covered by the second run for the read paths,
  library items, enable/disable and the event stream, but not for transcode
  details with full-length clips.
- **Activity logs, and scheduled tasks beyond listing them.** The pages that
  show schedules, errors and the activity log were built later, against
  fixtures only. (User enable and disable was verified in the
  [second run](#second-run-2026-12-18).)

## Second run (2026-12-18)

The second run checked the features that had only been tested against
fixtures: library tracking with the **New media added** notification, and
enabling and disabling accounts on the server. It also added Jellyfin
10.11.11, the oldest Jellyfin release Waywatch supports.

### Servers

| Component | Version | Source | Integrity |
|---|---|---|---|
| Jellyfin | 12.4.0 | `jellyfin_12.4-amd64.zip`, repo.jellyfin.org `files/server/windows/stable/v12.4/amd64` | MD5 `d390761b996d08b7bc24e5201c61b72b` matches the MD5 published on the repository page; SHA-256 `d62b5b30390213680fd1fae5484082ae27b2a778cfd40a473ad7b1e4147d75a6`, the same file as the first run |
| Jellyfin | 10.11.11 | `jellyfin_10.11.11-amd64.zip`, repo.jellyfin.org `files/server/windows/stable/v10.11.11/amd64` | MD5 `e4e95b8cf496001551b5c8daf50414d9` matches the published MD5; SHA-256 `3b5d3e904415ac6bd2c0ee9fe93235b4145d41c4c85ae782d244ac9767f77374` |
| Emby Server | 4.10.3.0 | `embyserver-win-x64-4.10.3.0.7z`, MediaBrowser/Emby.Releases | SHA-256 `ad7fc42629c9c1d6958f0d42f10ad827b2065b84214ca83b7e52c774e9c3af83`, matches the release digest |
| Waywatch | this branch | `go build ./cmd/waywatch`, API only (no UI build) | — |

The repository page publishes MD5 sums, not SHA-256. No plugins were
installed.

**Binding.** Both Jellyfin servers were configured before their first start
(`network.xml`: `LocalNetworkAddresses` `127.0.0.1`, auto-discovery and UPnP
off) and listened only on 127.0.0.1, with no UDP sockets. Emby was
configured the same way (`system.xml`: `LocalNetworkAddresses` `127.0.0.1`,
UPnP and remote access off) but still listened on `::` for HTTP and on UDP
7359 and 1900. On its first start Emby also asked for administrator rights
to run a script that adds Windows Firewall rules for its ports; that request
was cancelled and the server stopped. With `IsPortAuthorized` set to `true`
in `system.xml`, Emby starts without asking. Windows still created two
inbound **block** rules for `embyserver.exe` when Emby first listened.

### Test library

Generated with ffmpeg 9.1, about 2.9 MB in total:

- `movies/Test Pattern (2024)/Test Pattern (2024).mp4`: 8 s, H.264 640×360,
  AAC stereo.
- `movies/Ten Bit Sky (2023)/Ten Bit Sky (2023).mkv`: 8 s, HEVC Main 10
  640×360 with HDR10 signalling, AAC stereo and AC-3 5.1 tracks.
- `shows/Tiny Show/Season 01/Tiny Show S01E01.mkv` and `S01E02.mkv`: 5 s
  each, H.264 320×240, AAC.
- `music/Test Artist/Test Album/01 - Tone.mp3`: 8 s.

Later a movie (`Late Arrival (2025)`) and a third episode were added, and
the movie was removed again.

### How it was tested

- `livecheck setup` created the accounts, the API key and a movie, a music
  and (new) a TV library on each server.
- `livecheck check` now includes `library_items`. It lists every library
  through the adapter two items per page, so the cursor is used, and checks
  each item's id, title, added date, size, container, run time and codecs,
  and each episode's series and numbers.
- `livecheck manage` (new) disables and re-enables the `viewer` account
  through the adapter. Around each step it reads the user's policy with the
  API key and compares every field, and it signs in as the user. It first
  sets non-default policy values (blocked tags, a session limit, a remote
  bitrate limit, no downloads, no remote access, a lockout threshold) so
  that a reset would show. It also checks that an administrator is refused.
- A Waywatch binary ran on 127.0.0.1 with all three servers, a webhook
  channel to a local receiver and a **New media added** rule. Library syncs
  were started with `POST /api/v1/library/sync/{id}/run`. Accounts were
  disabled and enabled with `POST /api/v1/users/{id}/disable` and `/enable`,
  as the admin and as an `operator` account.

### What was verified

| Area | Jellyfin 12.4.0 | Jellyfin 10.11.11 | Emby 4.10.3.0 |
|---|---|---|---|
| Library items: movies, series and episodes, tracks | Yes | Yes | Yes |
| Size, container, codecs, resolution, HDR10, audio codecs, run time | Yes (after the container fix) | Yes (after the container fix) | Yes |
| Year | Yes | Yes | Not reported by Emby without online metadata |
| Paging with the cursor; totals | Yes (after the total fix) | Yes (after the total fix) | Yes |
| Baseline, then additions announced in one webhook message | Yes | Yes | Yes |
| Removal recorded after two complete syncs | Yes | Yes | Yes |
| Disable: sign-in refused, existing tokens refused | 403, 401 | 403, 401 | 403, 401 |
| Policy round trip: only `IsDisabled` changes | Yes (42 fields) | Yes (42 fields) | Yes (46 fields) |
| Enable: sign-in works again, policy identical | Yes | Yes | Yes |
| Administrator refused, nothing written | Yes | Yes | Yes |
| Users list shows the server's disabled state | Yes | Yes | Yes |
| Read paths (`check`), wrong key, server down | Yes | Yes | Yes |
| Event stream with an API key | Yes | Yes, including `Sessions` pushes during playback | Opens; idle Emby pushes nothing |

Through Waywatch, on every server:

- The first sync was the baseline (nothing announced). After the two files
  were added and each server rescanned, one sync recorded two additions and
  sent one `new_media` webhook per server, for example "2 new items on Emby
  4.10.3 … 1 movies, 1 episodes of 1 series".
- After the movie was deleted and each server rescanned, the first sync
  recorded nothing and the second recorded the removal.
- The Libraries overview showed the right counts, storage, containers,
  codecs and HDR10.
- `POST /api/v1/users/{id}/disable` without `confirm: true` answered 400, an
  `operator` account got 403, and an administrator got 409 with "Administrator
  accounts are never disabled from Waywatch." With confirmation the account
  was disabled on the server, shown as disabled in Waywatch and recorded as
  `media_user.disabled` in the audit log; enabling reversed it.
- Neither API key nor any password appeared in Waywatch's logs, and the logs
  had no warnings or errors.

Other findings:

- `GET /health` answered `200 Healthy` on both Jellyfin versions; Emby has no
  such endpoint (404).
- `Playing/Stop` and `Message` for an unknown session answered 404 on all
  three servers.
- Jellyfin rejects a partial policy (400, the provider ids are required).
  Emby accepts one and resets every field it leaves out. Waywatch always
  posts the full policy it read.
- Emby fills in `AuthenticationProviderId` at an account's first sign-in,
  so the field can change between two reads of a new account's policy.
- More Emby answers are recorded in
  [emby-api.md](emby-api.md): the bare
  `/Users` and `/Library/VirtualFolders` still work, `Limit=0` returns only
  the count, images are served without credentials, and activity-log types
  use dotted names such as `user.policyupdated`.
- `livecheck scenario` on Jellyfin 10.11.11 passed everything except two
  checks that expect the first run's 40-second 1080p and 4K clips; the
  8-second 640×360 clips used here are smaller by design. Sessions, pause,
  messages, stop, the event stream and device listing all passed.

### Bugs found and fixed

1. **Jellyfin library container list.** The library listing reported an
   MP4's container as `mov,mp4,m4a,3gp,3g2,mj2` (the item-level
   `Container`), so the Formats tab showed a demuxer list. The container now
   comes from the media source, which says `mp4`.
2. **Jellyfin library totals.** The adapter passed on `TotalRecordCount`
   from every page. Jellyfin 12.4 answers `enableTotalRecordCount=false`
   with the page's own item count, and 10.11 repeats the full count, so the
   sync's item total was wrong. The adapter now reports the total from the
   first page only, and the sync counts a repeated total once.
3. **Year shown twice.** Without online metadata Jellyfin names a movie
   after its folder, "Late Arrival (2025)", and still reports the year, so
   the notification and the report said "Late Arrival (2025) (2025)". The
   year is no longer added when the title already ends with it.

Each fix has a unit test. `internal/providers/{jellyfin,emby}/testdata/live_library_items.json`
are `/Items` answers captured from these servers, with paths moved under
`/media`.

### Not verified in this run

- Very large libraries and page timings.
- Emby 4.8 and 4.9; Jellyfin 10.11 transcode details with long clips.
- Disabling an account while it is streaming (only the revocation of its
  tokens was checked).
- The Libraries pages in the browser; only the API was used.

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
4. Run `livecheck check`, `livecheck scenario` and `livecheck manage`.

Do not run `setup`, `scenario` or `manage` against a server people use: they
create accounts, libraries and playback, and `manage` changes an account's
policy.

To keep Emby from asking for administrator rights on its first start, create
`config/system.xml` in its data directory beforehand with
`<IsPortAuthorized>true</IsPortAuthorized>` and the ports you want.

## Infrastructure alerts on a real Windows host

**Date:** 2026-12-18.
**Result:** every infrastructure alert this host can feed fired from real
readings. One bug was found and fixed: one NVIDIA GPU was reported twice.

### Setup

- **Host:** Windows 11 Pro (build 26300), GeForce RTX 2080 Ti with driver
  621.01 and its nvidia-smi, three fixed drives, six network adapters.
- **Waywatch and the agent:** built from this branch (`go build`, Go
  1.27.5). Waywatch listened on 127.0.0.1, with its data in a scratch folder.
- **Agent:** enrolled with a single-use token as a normal user, not a
  service, over `http://` with `--allow-http`. Its report interval was 10 s.
- **Load:** none was generated. Every alert was triggered by setting its
  threshold below the machine's normal readings. CPU was 19–53 %, memory
  45–47 %, the paging file 4.3 %, `C:` 61 % full, and the GPU at 53 °C with
  some NVENC use from another program.
- **Alerts:** an in-app channel received notification rules. Automated rules
  ran in dry-run mode, which logs matches without acting. Results were read
  from `/api/v1/notifications/deliveries` and `/api/v1/rules/log`.

### What the host reported

See [agent.md](../agent.md#checked-on-a-real-windows-host). Temperature
sensors, load average and containers were unavailable, each with its reason
on the agent page. The UI showed them as *not supported* and drew no empty
charts.

### Alerts

| Notification trigger / rule condition | Result |
|---|---|
| `high_cpu` / `host_cpu` | Fired |
| `high_memory` / `host_memory` | Fired; `.Used` and `.Total` were filled |
| `high_gpu` / `host_gpu` | Fired for utilization, encoder and engine. Before the fix below, it fired twice per measurement |
| `low_disk` / `disk_space` | Fired for `C:\` only, the one drive over the limit |
| `high_temperature` / `host_temperature` | Fired for the GPU (nvidia-smi). No sensor alert: the host has no ACPI thermal zones |
| `high_swap` / `host_swap` | Fired (paging file %) |
| `network_throughput` / `network_throughput` | Fired per adapter and direction |
| `network_errors` / `network_errors` | **Not triggered.** Every adapter reported 0 errors. Errors cannot be caused without admin rights or faulty hardware |
| `container_cpu`, `container_memory` | Never match on Windows, as documented. Their descriptions say *Not available on Windows* |
| `container_state` | Rejected as unavailable, with the reason |
| `agent_offline` / `agent_online` | The agent was stopped. Offline was notified 50 s after its last report (limit: 3 × 10 s + 15 s, checked about every 30 s). Online was notified on its first report back |
| `probe_failure` / `probe_recovered` / `probe_failures` | A TCP check to a closed loopback port (agent with `--probe-allow-loopback`) was notified as down. It recovered once a listener was started on that port |

### Hold, cooldown, hysteresis, escalation, routing

CPU wandered around 25 %, so it crossed a 25 % threshold on its own.

- **Hold:** a rule with `hold_minutes: 1` fired 62 s after the first report
  over its threshold.
- **Cooldown:**
  - With `cooldown_seconds: 0`, each new episode notified. An episode
    re-armed when a report came in under the threshold.
  - With `cooldown_seconds: 60`, an episode 21 s after the previous
    notification was logged as `suppressed` / `cooldown`.
- **Hysteresis:** `hysteresis: 20` on the 25 % rule notified once. CPU never
  fell below 5 %, so the rule never re-armed.
- **Escalation:** accepted only for `server_offline`. An infrastructure rule
  with an escalation is rejected with "escalation is only supported for
  server_offline".
- **Alerts clear:**
  - After the agent stopped, automated-rule episodes ended. They matched
    again once it reported.
  - Notification episodes that had already notified stayed notified over
    the outage. They did not notify again, as documented.
  - After a restart of Waywatch, only rules whose episodes had re-armed
    notified again.
- **Routing:** the agent was linked to a media server, a local test fixture
  that only gave the endpoints and the agent a server.
  - A rule limited to that server fired.
  - A maintenance window on that server suppressed a new alert, logged as
    `suppressed` / `maintenance`.

### Bugs found and fixed

1. **NVIDIA GPU reported twice on Windows.**
   - nvidia-smi reported the card as `0 NVIDIA GeForce RTX 2080 Ti`. The GPU
     Engine counters reported it again as
     `adapter 0x00000000_0x00013B2C phys 0`.
   - So `high_gpu` sent two alerts per measurement for one card, with
     different values: 25 % from nvidia-smi and 36.6 % as the counters'
     busiest engine.
   - Charts drew two lines for the same card.
   - Fix: the agent reads each adapter's PCI vendor from DXGI. For NVIDIA
     adapters, when nvidia-smi reported, it keeps only the per-engine values
     from the counters.
   - After the fix, the same rule fired once per measurement.
   - Tests: `TestDropNvidiaAdapterTotals` uses the labels seen live.
     `TestDXGIAdapterVendorsLive` checks the LUID spelling against the
     counters on a Windows machine.
2. **`network_throughput` notifications could read "0 Mbit/s".**
   - A notification rule accepted `min_mbps: 0.01`. Its message then read
     "0 Mbit/s received, at or above the 0.01 Mbit/s threshold", because the
     value is shown with one decimal.
   - The rule condition already required at least 0.1. The notification
     trigger now does too.
   - Rules saved before the change keep working.

### Not verified

- Interface errors (`network_errors`), sensor temperatures and containers
  on Windows, for the reasons above.
- The agent as a Windows service (LocalSystem). The DXGI lookup in a service
  session was not tried; if it fails, the agent keeps both labels as before.
- AMD and Intel GPUs on Windows, and hosts without nvidia-smi.
- Delivery to external channels. Only the in-app channel was used.

## CDN and origin comparison against public CDNs

**Date:** 2026-12-18.
**Result:** detection, edge location and the cache verdict were correct for
Cloudflare and CloudFront. Two Fastly mismatches were found and fixed.

### How it was run

- **Endpoints:** five, attached to one test media server, each pointing at
  a small public static file whose operator serves it for public fetching:

  | Endpoint | CDN | File |
  |---|---|---|
  | `cdn.jsdelivr.net/npm/normalize.css@8.0.1/normalize.css` | Cloudflare or Fastly (jsDelivr uses both) | 6 KB |
  | `cdnjs.cloudflare.com/ajax/libs/normalize/8.0.1/normalize.min.css` | Cloudflare | 2 KB |
  | `raw.githubusercontent.com/necolas/normalize.css/8.0.1/normalize.css` | Fastly; kind `origin` for the comparison | 6 KB |
  | `www.python.org/static/favicon.ico` | Fastly | 15 KB |
  | `docs.aws.amazon.com/favicon.ico` | CloudFront | 15 KB |
- **Limits:** 256 KiB, 5 s, 2 connections and 20 Mbit/s per endpoint.
- **Comparisons:** two runs of *Compare now*, a few minutes apart.
- **Traffic:** each run sent 5 requests per endpoint and downloaded about
  140 KB in total. Before that, `curl` sent two 64 KiB range requests to
  each file to read the raw headers.

### Headers seen and how Waywatch read them

| CDN | Headers (excerpt) | Detected | Edge | Cache verdict |
|---|---|---|---|---|
| Cloudflare (cdnjs) | `CF-Cache-Status: HIT`, `CF-Ray: …-DFW`, `Age` | Cloudflare | DFW | Served from cache |
| jsDelivr via Cloudflare | `cf-cache-status: HIT`, `x-cache: HIT, HIT`, `x-served-by: cache-fra-etou8220022-FRA, cache-dfw-kdfw8210023-DFW` | Cloudflare (`CF-Ray` wins) | DFW | Served from cache |
| jsDelivr via Fastly | `x-cache: HIT, MISS`, `x-served-by: cache-fra-etou8220022-FRA, cache-iah1720095-IAH` | Fastly | IAH | Served from cache (after fix 2) |
| Fastly (python.org) | `X-Cache: MISS, HIT, HIT`, `X-Cache-Hits: 0, 2341, 0`, four `X-Served-By` entries, `Via: 1.1 varnish` ×3 | Fastly | IAH | Served from cache (after fix 2); *Inconclusive* before |
| Fastly (raw.githubusercontent.com) | `X-Cache: HIT`, `X-Served-By: cache-iah1720098-IAH` | Fastly | IAH | Served from cache |
| CloudFront | `X-Cache: Hit from cloudfront`, `X-Amz-Cf-Pop: DFW59-P6`, `X-Amz-Cf-Id`, `Via: … (CloudFront)` | Amazon CloudFront | DFW59-P6 | Served from cache |

Range requests: python.org, raw.githubusercontent.com, docs.aws.amazon.com
and jsDelivr (via Fastly) answered `206`. cdnjs, and jsDelivr via
Cloudflare, answered `200` to a range request on these files. So
`range_unsupported` for cdnjs was a correct finding. The throughput
findings (`cdn_slower_than_origin`, `cdn_ttfb_higher_than_origin`) came from
files of a few kilobytes and reflect latency. [cdn.md](../cdn.md) now says
so.

### Bugs found and fixed

1. **Fastly edge location missed for newer node names.**
   - Newer Fastly nodes are named `cache-dfw-kdfw8210023-DFW`, with a hyphen
     inside the node part. The POP pattern only allowed
     `cache-iah1720089-IAH`.
   - When such a node was the last entry, no edge location was shown.
2. **Fastly cache lists were *Inconclusive*.**
   - Mixed lists such as `MISS, HIT, HIT` were unclassified.
   - Fastly documents that any entry other than `MISS` means the request was
     satisfied from cache. It lists `HIT, MISS` and `MISS, HIT` as properly
     cached objects.
   - Such lists are now a hit when the response carries Fastly's
     `X-Served-By` node names or `X-Fastly-Request-ID`. Mixed lists from other
     CDNs stay unclassified.

`TestLiveCDNHeaders` replays the recorded headers of all six rows.

### Not verified

- **Non-hit values live:** Cloudflare `MISS`, `EXPIRED`, `BYPASS` and
  `DYNAMIC`, and CloudFront `Miss from cloudfront` and `RefreshHit`. These
  popular files were always cached, and the check did not bust caches.
- **Other CDNs:** Akamai, Azure Front Door and Bunny CDN.
- **Degradation:** the evaluation, the `cdn_degraded` and `cdn_recovered`
  notifications, and scheduled comparisons. They need a CDN that does worse
  than its origin over several comparisons.
- **Measurement location:** everything was measured from one host in one
  region.
