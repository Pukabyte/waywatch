# Metric definitions

Every number Waywatch shows is defined here. Values are labelled as
**measured**, **estimated** or **unavailable**; Waywatch never fills gaps with
invented values.

## How history is recorded

Waywatch observes each server's session list (by polling, plus push events where
the server offers them) and feeds each observation to a state machine
(`internal/sessions/machine.go`). A *play* is one session playing one item.

| Situation | Handling |
|---|---|
| New session with media | Play starts at the observation time |
| Item changes in the same session (autoplay) | Old play ends, new play starts |
| Session disappears | Play ends at the **last time it was seen** (not the time the absence was noticed) |
| Session id changes, same user + device + item | Same play continues (reconnects, server restarts) |
| Same observation delivered twice | No double counting (position delta is zero) |
| Waywatch restarts | Active plays are restored; the gap marks them *estimated* |
| Server unreachable | Plays are kept for 5 minutes (`OfflineGrace`); after that they end as *interrupted* at their last-seen time |
| Position frozen while "playing" for 30 minutes | Play ends as *stale*; it is not recreated until the position moves |

## Watched time

Watched time is **content time that advanced at a plausible rate** between two
observations.

- If the position moved forward by at most `2 × elapsed + 15 s`, the movement
  counts (the factor 2 allows 2× playback speed; the 15 s absorbs clients that
  report progress coarsely).
- A larger forward jump is a **seek**: the skipped content is not counted.
- A backward jump is a seek; nothing is counted for that interval.
- Paused time is never counted.

Consequence: around a seek, up to one polling interval of genuinely watched
content may go uncounted. Waywatch prefers a small undercount to counting
skipped content.

### Timestamped position reports

Some servers (Silo) timestamp each position report and may return the same
report on several polls. Waywatch never extrapolates a position between reports
(Jellyfin and Emby do so themselves; see [Suspected stalls](#suspected-stalls)).
A poll that repeats the previous report (same timestamp, same state) carries no
new position information, so nothing is counted for it and it cannot trigger a
suspected stall. The next fresh report is measured against the time of the last
accounted report. Paused time is still accounted on repeated reports, because it
does not depend on position. If a play stops between reports, content watched
since the last report is not counted. A playing session whose report has not
changed for the stale period (30 minutes) ends as stale.

## Paused time

Wall-clock time between two observations where the play was paused at either
end, minus any watched time in that interval.

## Completion and outcome

`completion_pct` = last position ÷ media duration (unknown when the duration is
unknown, for example live TV).

| Outcome | Rule |
|---|---|
| `completed` | completion ≥ 90 % (Jellyfin and Emby mark items played at 90 % by default; Tautulli uses 85 %) |
| `interrupted` | below threshold and ended because the server became unreachable |
| `estimated` | below threshold and the observation had a gap (Waywatch restart, outage over 90 s) or the play went stale |
| `unknown` | media duration unknown |
| `abandoned` | below threshold, fully observed |

Plays shorter than 30 seconds that did not complete are discarded as noise
(Tautulli uses 120 seconds).

## Suspected stalls

If the server reports a session as *playing* but its position does not advance
for two consecutive observations, Waywatch records a `stall_suspected` event.
This is **not** confirmed buffering: server-side state alone cannot prove what
the client experienced.

Jellyfin (checked on 12.4.0) and Emby (checked on 4.10.3.0) advance a playing
session's position themselves between client progress reports. So a client
that freezes, or stops reporting, can keep looking as if it is playing, and
no stall is suspected. A suspected stall appears only when the server's own
position stops moving. See
[research/live-verification.md](research/live-verification.md).

## Bandwidth

`est_bytes` = delivered bitrate × watched time ÷ 8, where the delivered bitrate
is the transcode output bitrate when transcoding, otherwise the source bitrate.
It is always an **estimate**: it ignores client buffering, retransmissions,
container overhead and paused buffering. The monitoring agent
([agent.md](agent.md)) measures host network throughput, not per-stream bandwidth.

## Statistics

| Metric | Definition |
|---|---|
| Plays | Ended plays that **started** within the range |
| Unique users | Distinct media server accounts among those plays (accounts on different servers count separately unless linked) |
| Direct play / direct stream / transcode | Play method as last reported by the server for the play |
| Peak concurrency | Maximum number of plays active at the same instant within each bucket; back-to-back plays are not concurrent |
| Uptime | Share of Waywatch's own polls that succeeded. Measures reachability **from Waywatch**, not from viewers |

Time buckets (hour, day, week starting Monday, month) use the time zone sent by
the browser (`tz`, an IANA name).
