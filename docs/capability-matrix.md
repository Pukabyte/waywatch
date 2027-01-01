# Capability matrix

Waywatch detects what each connected server supports when the server is added
and when it is refreshed. Server detection is then filtered by what Waywatch
itself can use (`providers.Effective`). Anything that is not available is shown
as unavailable with a reason. The **Servers** page shows the live result for
each server, and that result outranks this document.

This table summarizes what the adapters in `internal/providers/{jellyfin,emby,plex,silo}`
report.

> [!note] Verification
> The Jellyfin and Emby adapters were verified against **Jellyfin 12.4.0** and
> **Emby 4.10.3.0** on Windows with a local test library. The run covered
> sessions, transcodes, commands, events and the Playback Reporting import.
> A second run on 2026-12-18 added **Jellyfin 10.11.11** and covered library
> items, the new-media notification and user enable/disable on all three.
> See [research/live-verification.md](research/live-verification.md) for what
> was and was not covered. Other versions and setups (Emby 4.8 and 4.9,
> hardware transcoding, reverse proxies, remote clients) are untested.
>
> The **Plex** and **Silo** adapters have been in daily use on live servers
> since 0.1.0-beta.7, and several fixes came from that (see `CHANGELOG.md`),
> but nobody has checked the table below row by row on them. They are built from the published API documentation (and, for
> Silo, its source code; see `docs/research/`) and tested against synthesized
> fixtures. On 2026-12-18 an unclaimed **Plex Media Server 1.43.6.11212** was
> run: detection from `/identity` and the handling of a refused token were
> verified, but an unclaimed server answers 401 to every other endpoint, and
> claiming it needs a plex.tv account, so no Plex entry in the table
> below has a recorded check. Silo has no release or official build
> that runs without Docker, so the Silo column has none either.

Legend: **Yes** = native support, used by Waywatch. **Plugin** = needs a server
plugin. **Scope** = depends on the API key's scope or admin rights (detected).
**Version** = depends on the server version (detected). **No** = not offered by
the server API. **Not yet** = the server offers it, but no Waywatch feature uses it yet.

| Capability | Jellyfin (10.11+) | Emby (4.8.0.80+) | Plex (PMS 1.43.6+ reference) | Silo (`/api/v2`) |
|---|---|---|---|---|
| Live sessions | Yes | Yes | Scope: owner's token | Scope: `admin:monitor:read` |
| Realtime events | Version: 10.11+ (WebSocket) | Yes (WebSocket with an API key; polling until the first session push) | Yes (WebSocket wakes the poller; message format community-documented; off when the server disables its event stream) | Scope; lifecycle events only, positions are still polled |
| Transcode details | Yes | Yes (HDR type and CPU need 4.8.0.80+) | Yes (per-stream decisions; no transcode reasons) | Yes (no dynamic range on live sessions) |
| Hardware acceleration info | Yes (configured accelerator) | Yes | Yes (engine names from community-documented fields) | Version: when the build reports it |
| Transcode speed | Yes (encoder fps ÷ source fps) | Yes (measured from transcoder progress) | Yes (reported by Plex; community-documented field) | No |
| Client IP / local vs remote | Yes | Yes | Yes (Plex's lan/wan location) | Yes |
| Stop playback | Yes (the client is asked to stop) | Yes | Scope: owner's token; unavailable when the server reports no Plex Pass | Scope: `admin:sessions:control` |
| Send message | Yes (clients with DisplayMessage) | Yes (clients with DisplayMessage) | No | Scope: `admin:sessions:control` |
| Users | Yes | Scope: admin key | No (users are recorded from sessions) | Scope: `admin:monitor:read` |
| Libraries and item counts | Yes | Yes | Yes | Libraries need an unscoped admin key; no counts |
| Artwork | Yes | Yes | Yes (artwork stored on the server) | Posters. Backdrops and title logos: unscoped admin key or the `catalog:read` scope, from Silo itself, TMDB, MediUX or TheTVDB, but not straight from other object storage |
| Client buffering state | No | No | No (Plex's `buffering` player state is treated as playing) | No |
| User enable/disable | Yes (not administrators; [users.md](users.md#enabling-and-disabling-accounts-on-the-server)) | Scope: admin key (not administrators) | No (managed on plex.tv) | No: no documented endpoint |
| Server device registry | Yes | Scope: admin key | Only from its own database ([local-database.md](local-database.md)); no documented endpoint | Scope: `admin:monitor:read` (no app name; unverified live) |
| Recently added | Yes (scheduled reports) | Yes (scheduled reports) | Yes (scheduled reports) | Scope (probed; scheduled reports) |
| Library items ([library.md](library.md)) | Yes (`/Items` per library) | Yes (`/Items` per library) | Yes (section listings; HDR and external ids only when Plex includes them, unverified) | Scope: `admin:monitor:read` (catalog listing; no run time or width) |
| Scheduled tasks | Yes | Yes | Yes (Butler tasks and running activities; Plex reports no last run; unverified live) | Scope: admin key (probed; unverified live) |
| History import | Plugin (Playback Reporting; [imports.md](imports.md)) | Plugin (Playback Reporting; [imports.md](imports.md)) | Yes (views only; full history from Tautulli; [imports.md](imports.md)) | Scope (`/admin/playback-history`; [imports.md](imports.md)) |
| Server activity log | Yes | Yes | No | Scope: unscoped admin key (the audit log; probed; unverified live) |

## Notes

- **Stalls.** No supported server reports client buffering. Waywatch records
  only a *suspected* stall, when a session reported as playing stops advancing.
  See [metrics.md](metrics.md#suspected-stalls).
- **Stop playback on Jellyfin** asks the client app to stop. Jellyfin has no
  server-side way to end a stream, so an unresponsive client keeps playing.
- **Local vs remote** depends on the client IP that the media server sees.
  Behind a reverse proxy, the media server must be configured to trust that
  proxy (Jellyfin: known proxies), or every client appears to come from the
  proxy's address.
- **Silo positions** are reported at Silo's own progress cadence and are never
  extrapolated. See [metrics.md](metrics.md#timestamped-position-reports).
- **Plex tokens.** Waywatch needs the server owner's `X-Plex-Token`. A shared
  user's token is refused for sessions, terminating sessions and the full
  history (Plex documents these endpoints as admin-only), and the affected
  features are shown as unavailable. See
  [installation.md](installation.md#adding-a-plex-server).
- **Plex fields from community clients.** Plex's API reference does not
  describe the `TranscodeSession` element on live sessions or the WebSocket
  message format. Waywatch reads them as documented by community client
  libraries and labels the resulting values in
  [research/plex-api.md](research/plex-api.md).
- **Scheduled tasks, devices and activity log.** All are read from the media server
  when somebody opens the server's page, and Waywatch stores nothing of them.
  They are read-only: Waywatch does not start or stop tasks. On Silo the
  activity log is the audit log, and only the names of changed fields are
  shown, never their values.
- **Devices page.** The Devices page lists the client devices Waywatch has seen
  in playback. The server's own list, which also has devices that never played
  anything, is on the server's page under **Devices** (at most the 5,000 used
  last).
