# Capability matrix

Waywatch detects what each connected server supports when the server is added
and when it is refreshed. Server detection is then filtered by what Waywatch
itself can use (`providers.Effective`). Anything that is not available is shown
as unavailable with a reason. The **Servers** page shows the live result for
each server, and that result outranks this document.

This table summarizes what the adapters in `internal/providers/{jellyfin,emby,silo}`
report.

> [!note] Verification
> The Jellyfin and Emby adapters were verified against **Jellyfin 12.4.0** and
> **Emby 4.10.3.0** on Windows with a local test library. The run covered
> sessions, transcodes, commands, events and the Playback Reporting import.
> See [research/live-verification.md](research/live-verification.md) for what
> was and was not covered. Other versions and setups (hardware transcoding,
> reverse proxies, remote clients) are untested.
>
> The **Silo** adapter has not been tested against a live server. It is built
> from the published API documentation and source code (see `docs/research/`)
> and tested against synthesized fixtures.

Legend: **Yes** = native support, used by Waywatch. **Plugin** = needs a server
plugin. **Scope** = depends on the API key's scope or admin rights (detected).
**Version** = depends on the server version (detected). **No** = not offered by
the server API. **Not yet** = the server offers it, but no Waywatch feature uses it yet.

| Capability | Jellyfin (10.11+) | Emby (4.8.0.80+) | Silo (`/api/v2`) |
|---|---|---|---|
| Live sessions | Yes | Yes | Scope: `admin:monitor:read` |
| Realtime events | Version: 10.11+ (WebSocket) | Yes (WebSocket with an API key; polling until the first session push) | Scope; lifecycle events only, positions are still polled |
| Transcode details | Yes | Yes (HDR type and CPU need 4.8.0.80+) | Yes (no dynamic range on live sessions) |
| Hardware acceleration info | Yes (configured accelerator) | Yes | Version: when the build reports it |
| Transcode speed | Yes (encoder fps ÷ source fps) | Yes (measured from transcoder progress) | No |
| Client IP / local vs remote | Yes | Yes | Yes |
| Stop playback | Yes (the client is asked to stop) | Yes | Scope: `admin:sessions:control` |
| Send message | Yes (clients with DisplayMessage) | Yes (clients with DisplayMessage) | Scope: `admin:sessions:control` |
| Users | Yes | Scope: admin key | Scope: `admin:monitor:read` |
| Libraries and item counts | Yes | Yes | Libraries need an unscoped admin key; no counts |
| Artwork | Yes | Yes | No (signed, expiring URLs only) |
| Client buffering state | No | No | No |
| User enable/disable | Not yet | Not yet | No verified endpoint |
| Server device registry | Not yet | Not yet | Not yet |
| Recently added | Yes (scheduled reports) | Yes (scheduled reports) | Scope (probed; scheduled reports) |
| Scheduled tasks | Not yet | Not yet | Not yet |
| History import | Plugin (Playback Reporting; [imports.md](imports.md)) | Plugin (Playback Reporting; [imports.md](imports.md)) | Scope (`/admin/playback-history`; [imports.md](imports.md)) |
| Server activity log | Not yet | Not yet | Not yet |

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
- **Devices page.** The Devices page lists the client devices Waywatch has seen
  in playback. It does not read the server's own device registry.
