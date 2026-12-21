# Streaming diagnostics

The **Diagnostics** page (permission `diagnostics.run`) has two parts:

- **Playback**: analyses the plays, play events and server polls Waywatch
  already records. It explains why playback was converted, slow or
  interrupted. Reading it also needs `history.view`, because it shows play
  history.
- **Endpoint tests**: bounded network tests of the addresses viewers use to
  reach a server, run from the Waywatch host.

Nothing here guesses. Every finding lists its evidence. If the data cannot
support a conclusion, Waywatch reports no finding rather than a weak one.

## Confidence classes

| Class | Meaning | Examples |
|---|---|---|
| **Confirmed** | Either the media server reported the fact directly, or Waywatch observed it directly. | A transcode reason code such as `ContainerBitrateExceedsLimit`; a failed Waywatch poll during the play |
| **Likely** | Several independent signals agree, but none proves it on its own. | Transcoder below 1× speed in at least 2 samples **and** either a stall at the same time or at least half the samples slow; Silo's `buffering` adaptation reason |
| **Suspected** | A single indirect signal. Worth checking, but not proof. | A session reported as playing whose position stopped advancing; one slow transcoder sample |

The rules behind these classes:

- **Server state never proves client buffering.** None of the supported
  servers reports a client's buffer. A session that the server shows as
  "playing" while its position does not move is a *suspected* stall, and is
  never confirmed. Even when several plays on one device stall, the
  aggregate finding stays *suspected*.
- **No blame without evidence.** A finding names the client, the network or
  the server only when the evidence names that cause. For example, a
  `VideoCodecNotSupported` reason says the client cannot play the codec. A
  device whose plays stall more often than other devices on the same server
  is reported as a pattern on that device. It is not called a fault of that
  device.
- **Reachability is measured from the Waywatch host**, and is labelled that
  way everywhere. A server can be reachable from Waywatch and unreachable
  for viewers, and the other way round.

## Per-play findings

Open a play from the *Plays with findings* table, or go to
`/diagnostics?play=<id>`. You get the play's findings, the transcoder
samples, and a timeline. The timeline lines up the play's events
(start, pause, seek, stalls, method changes, end) with:

- Waywatch's polls of the server, as changes between reachable and
  unreachable;
- incidents and maintenance windows that overlap the play;
- the time the transcoder was below real time.

| Code | Class | When |
|---|---|---|
| `bitrate_limited` | Confirmed | The server reports a bitrate reason (Jellyfin/Emby `ContainerBitrateExceedsLimit`, `VideoBitrateNotSupported`, …; Silo `bandwidth_limit`, `server_bitrate_limit`) |
| `client_unsupported_format` | Confirmed | Codec, container, profile, level, resolution or audio-channel reasons |
| `direct_play_failed` | Confirmed | The server reports that direct play errored |
| `subtitle_burn_in` | Confirmed | A subtitle reason, or the burn-in flag |
| `adapted_for_buffering` | Likely | Silo adapted the stream because of buffering |
| `transcode_slow` | Likely / Suspected | Transcoder speed below 0.9× while playing (see below) |
| `stall_suspected` | Suspected | Position did not advance while the server reported playing |
| `server_unreachable` | Confirmed | Waywatch's polls failed during the play |
| `incident_overlap` | Confirmed | An incident overlapped the play |
| `method_changed` | Confirmed | The play switched between direct play, direct stream and transcode |
| `incomplete_observation` | Confirmed | The play was estimated, interrupted or has gaps in observation |

**Transcoder speed.** While a converted play is running, Waywatch samples the
transcoder state from live session snapshots. Only Jellyfin, Emby and Plex
report it (on Plex the speed and progress fields are documented by community
clients rather than Plex's API reference). Each sample records:

- the speed;
- the lead over playback (progress × duration − position);
- CPU;
- hardware acceleration.

A transcoder that stays at least **60 s ahead** of playback is reported as
*throttling* (info, likely), not as a bottleneck. Throttling transcoders
report low speeds on purpose. A play needs at least two slow samples before
the slowness is treated as a problem.

## Patterns across plays

The overview analyses every play that started in the chosen range: up to
**90 days**, and at most **20,000 plays** (the newest ones). It reports
groups that meet a threshold:

| Code | Class | Threshold |
|---|---|---|
| `repeated_stalls_device` | Suspected | At least 3 plays on one device with suspected stalls, and at least 25 % of that device's plays; compared with other devices on the same server |
| `client_unsupported_formats` | Confirmed | At least 3 plays on one client converted for format reasons |
| `bitrate_limited_plays` | Confirmed | At least 3 bitrate-limited plays |
| `subtitle_burn_in_plays` | Confirmed | At least 2 plays with burned-in subtitles |
| `direct_play_failures` | Confirmed | At least 2 plays on one client where direct play failed |
| `slow_transcodes` | Likely (2 or more plays) / Suspected | Converted plays with repeated below-real-time samples and no comfortable lead |
| `server_unreachable_window` | Confirmed | Failed Waywatch polls in the range, with incidents and interrupted plays |

`GET /api/v1/diagnostics/overview?from=&to=&server_id=` returns the summary,
findings, up to 200 flagged plays and per-server reachability.
`GET /api/v1/diagnostics/plays/{id}` returns one play's diagnosis. Accounts
restricted to some servers see only those servers' plays.

## Transcode insights

The **Transcode insights** tab answers "why are we transcoding, and what
could we change?" for a range (up to 90 days) and one server or all of them.
`GET /api/v1/diagnostics/transcode-insights?from=&to=&server_id=` returns it
(permissions `diagnostics.run` and `history.view`; restricted accounts see
only their servers).

It shows:

- the **transcode share** per UTC day, the transcode hours, and the top
  **reasons in words** (translated from the provider's reason codes);
- a ranked list of **causes**. A cause groups transcodes by client, kind of
  conversion (video, audio, burned-in subtitles, bitrate limit, container),
  the reasons in words, and the source codec or container. Each shows plays,
  hours, distinct users and an estimated share of transcoder load;
- a **recommendation** per cause, only when the cause has at least 3 plays
  and the data points to something specific (for example HD audio such as
  TrueHD or DTS, image subtitles such as PGS, HEVC or HDR video, a bitrate
  cap, an unsupported container). Advice is phrased as "likely" and lists its
  counts. A cause whose plays all carry server-reported reasons is
  *confirmed* (the server named the cause; the advice is still a suggestion).
  Otherwise it is *likely*;
- a **what if**: the transcode hours that would likely have been avoided if
  the top cause were fixed. Only plays whose reasons all belong to that
  cause count, because a play with a second reason would still be converted.
  It assumes the plays would then direct play or direct stream.

Limits you should know about:

- **Plex gives decisions, not reasons.** For Plex plays the cause is inferred
  from which streams were converted and from the source format, so those
  recommendations are always *likely*, and the page says how many plays had
  no reasons.
- **Load share is an estimate**, not measured CPU or GPU use. Waywatch weighs
  watched time: a video transcode counts 1 at 1080p (scaled by source pixels,
  between 0.25 and 4), an audio-only conversion counts 0.1. Hardware
  acceleration is not considered.
- Only plays with `play_method = transcode` are counted. Jellyfin and Emby
  report an audio-only re-encode as a direct stream, so it is not included.
- At most the newest 50,000 transcodes in the range are analysed (the page
  says when it truncates). Finished plays only; live sessions are excluded.

Performance: the per-day totals are one grouped read of the covering index
`plays_ended_stats`, and the transcode plays are read through the partial
index `plays_ended_method (play_method, started_at)`, so cost follows the
number of transcodes, not of all plays. Both are checked by an
`EXPLAIN QUERY PLAN` test. The rollup tables are not used because they hold
no reasons or formats. `go test ./internal/diagnostics -bench Insights` on
100,000 synthetic plays: about 3 ms for 7 days, 10 ms for 30 days and 37 ms
for 90 days (2,253 transcodes), on a desktop CPU.

## Endpoint tests

Endpoints are configured per server: a label, a kind (public address, CDN,
origin, reverse proxy, other), a URL and an optional **test file path** on the
same host. A single endpoint test runs only when someone presses *Run test*;
only [endpoint groups](cdn.md) can be scheduled, and that is off by default.
Waywatch never picks or downloads media on its own. The
throughput test fetches only the test path you configure. Host a static
file for it, for example a 16 MB file of random bytes.

A run measures, in order:

1. **DNS**: resolution time and addresses.
2. **TCP connect**: through the same SSRF-safe dialer as media server
   connections (`internal/security/netguard.go`).
3. **TLS**: version, cipher, ALPN, verification result and the certificate
   (subject, issuer, expiry). **Verification is never disabled.** If
   verification fails, the run stops and no HTTP request is sent. A second,
   read-only handshake then reads the certificate so you can see what is
   wrong. That certificate is clearly marked as *read without
   verification*. A server's custom CA certificate (from the server
   settings) is trusted for its endpoints.
4. **HTTP**: status, protocol, time to first byte, and whether a redirect
   was returned (redirects are not followed). A short allowlist of response
   headers is recorded; cookies and authentication headers never are.
   The **CDN** provider and edge location are inferred only from headers
   that name them: Cloudflare (`cf-ray`), CloudFront, Fastly, Akamai, Azure
   Front Door and Bunny.
5. **Range requests**: whether the test file answers `Range: bytes=0-0`
   with `206`. Without range support, players cannot seek.
6. **Repeat request**: two identical 64 KiB requests. Their cache headers
   are classified (hit, revalidated, miss, not cacheable) and compared into a
   verdict. Caching is only reported when a documented cache header (or a
   positive `Age`) says so; a faster second response alone is not. See
   [cdn.md](cdn.md#cache-headers).
7. **Throughput**: one connection, then several in parallel. The two
   transfers share the byte budget (half each), and each gets half the time
   limit. The parallel transfer uses separate connections. If the file is
   smaller than the budget, the parallel test reads the same bytes again,
   and the result says so.

### Limits

Every test is bounded. Limits are checked when an endpoint is saved, and
enforced while the test runs.

| Limit | Default | Allowed range |
|---|---|---|
| Bytes downloaded by the throughput test | 16 MiB | 256 KiB – 128 MiB |
| Throughput time limit | 15 s | 2 – 60 s |
| Parallel connections | 4 | 2 – 8 |
| Bandwidth (shared token bucket) | 100 Mbit/s | 1 – 1000 Mbit/s |

Other bounds:

- The whole run is cancelled after the time limit plus 40 s.
- Probes read at most 64 KiB.
- At most **2 tests run at once** across Waywatch.
- One endpoint cannot run twice at the same time.
- After a test, the same endpoint can run again only after **30 s**. The API
  answers `429` with `Retry-After` until then, and `409` while another test
  is running.
- A server can have at most **20 endpoints**.

### Private addresses

Endpoint URLs go through the destination policy at dial time.
Link-local and cloud metadata addresses are always blocked. Private and
loopback addresses are allowed only if the endpoint was saved by an account
that also holds `servers.manage` (the same trust needed to add a media server
at such an address). An account with only `diagnostics.run` can test public
addresses. If it saves an endpoint, private access is switched off for that
endpoint. Blocked connections are reported as *Blocked by the destination
policy*.

### Results

Every result is labelled **observed from the Waywatch host**. It is not
what viewers experience: their network, location and path to the server
differ.

Each result also counts the requests it sent and how many failed (transport
error or HTTP 4xx/5xx).

To test a server's CDN, origin and proxy addresses side by side, keep the
history and be alerted when the CDN path degrades, put them in an
**endpoint group**: see [CDN and origin comparisons](cdn.md).

The newest **50 results per endpoint** are kept. The result list shows when
each test ran, whether it passed, and the single-connection throughput.
Creating, editing, deleting and running endpoints is written to the audit
log.

## Retention

| Table | Kept by default | Notes |
|---|---|---|
| `diag_play_samples` | 180 days after the play was last sampled | One row per sampled play. Deleted with its play. |
| `diag_endpoint_results` | 90 days, and at most the newest 50 per endpoint | Deleted with the endpoint. The 50-result cap applies after every run. |
| `diag_endpoints` | Until deleted | At most 20 per server. Deleted with the server. |
| `diag_comparisons` | 90 days, and at most the newest 500 per group | Endpoint group comparisons, with their per-endpoint points. Deleted with the group. See [cdn.md](cdn.md#history-and-trends). |

The three periods are retention policies (**Transcoder samples**,
**Endpoint test results** and **Endpoint comparisons**): change them under Settings → Privacy & data
retention. The daily retention job prunes them; see
[privacy.md](privacy.md#retention).

## API

| Method | Path | Permission |
|---|---|---|
| GET | `/api/v1/diagnostics/overview` | `diagnostics.run` + `history.view` |
| GET | `/api/v1/diagnostics/plays/{id}` | `diagnostics.run` + `history.view` |
| GET | `/api/v1/diagnostics/limits` | `diagnostics.run` |
| GET, POST | `/api/v1/diagnostics/endpoints` | `diagnostics.run` |
| PATCH | `/api/v1/diagnostics/endpoints/{id}` | `diagnostics.run` |
| DELETE | `/api/v1/diagnostics/endpoints/{id}?confirm=true` | `diagnostics.run` |
| POST | `/api/v1/diagnostics/endpoints/{id}/run` | `diagnostics.run` |
| GET | `/api/v1/diagnostics/endpoints/{id}/results` | `diagnostics.run` |

Endpoint group and comparison routes are listed in [cdn.md](cdn.md#api).
