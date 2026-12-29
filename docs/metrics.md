# Metric definitions

Every number Waywatch shows is defined here. Values are labelled as
**measured**, **estimated** or **unavailable**; Waywatch never fills gaps with
invented values.

Related figures are available to monitoring tools: the Prometheus metrics
are listed in [prometheus.md](prometheus.md) (with an example
[Grafana dashboard](grafana-dashboard.json)), and Home Assistant can read a
small summary ([home-assistant.md](home-assistant.md)).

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

## Short attempts

A finished play that was watched for less than the **minimum watch time** and
did not complete is a *short attempt*. The minimum is 30 seconds by default
(Tautulli ignores plays under 120 seconds) and is set under **Settings →
Privacy & data retention → What counts as a play**; 0 counts everything.

Short attempts are stored, but are not plays: statistics, reports, top lists,
user totals and history leave them out. They stay visible in **History →
Show: Short attempts**, on the user's page as a number, and in the user's IP
addresses, and the [*Unusually many plays*](rules.md#unusually-many-plays)
rule counts them.

- Watched time decides, not how long the session was open. Without a known
  duration (live TV) the position may not move, so the time the play lasted,
  without pauses, counts instead.
- The same minimum applies to imported plays. An imported play with neither a
  watched time nor a stop time counts, because it cannot be judged.
- Changing the minimum sorts all stored plays again in the background, so it
  can be undone. Versions before this one deleted live plays under 30 seconds;
  those cannot come back.
- They take space like plays. **Data retention → Short play attempts** removes
  them earlier than the rest of the history.

## Suspected stalls

If the server reports a session as *playing* but its position does not advance
for at least 20 seconds and two consecutive observations, Waywatch records a
`stall_suspected` event. Frequent polls or event-triggered refreshes do not
shorten that grace period. Progress, pause/resume, or an observation gap resets
the detector. A continuous frozen period produces one event; the live warning
uses the same elapsed-time condition.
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
| Unique users | Distinct media server accounts among those plays. Accounts linked to one person still count separately here; combined totals for a linked person are shown, labelled as combined, on the user page and the People page ([users.md](users.md)) |
| Direct play / direct stream / transcode | Play method as last reported by the server for the play |
| Peak concurrency | Maximum number of plays active at the same instant within each bucket; back-to-back plays are not concurrent |
| Uptime | Share of Waywatch's own polls that succeeded. Measures reachability **from Waywatch**, not from viewers |

Time buckets (hour, day, week starting Monday, month) use the time zone sent by
the browser (`tz`, an IANA name).

## Library

Library figures come from [library item tracking](library.md). They cover
only servers that can list library items and have completed at least one
library sync; the Libraries page names every server whose data is missing or
incomplete, and why.

| Metric | Definition |
|---|---|
| Tracked item | A movie, episode, music track, audiobook or video a library sync listed. Series are stored too, but are not counted as items. |
| Present | Listed by the latest complete sync, or not yet missing from two complete syncs in a row |
| Removed | Missing from two complete syncs in a row. The time is when the second of those syncs finished. |
| Added (date) | The date the server reports the item was added. Items without one use the time a sync first saw them. |
| Addition (change) | An item id a sync found that was not tracked before, after the server's first complete sync. The first complete sync is the baseline: it records the library as it is and no additions. |
| Items | Present tracked items, series excluded |
| Storage | Sum of the file sizes the servers report for present items. Items without a reported size are left out and counted separately. An item with several versions counts the size of all of them. |
| Growth | For each month, the tracked items added (server date) before the end of the month and not removed by then. Items removed before tracking began are unknown, so past months can be lower than they really were. The Libraries tab also shows the item counts recorded every 6 hours. |
| Resolution | From the main video stream: 4K (width ≥ 3800 or height ≥ 2000), 1080p (≥ 1900 or ≥ 1000), 720p (≥ 1260 or ≥ 700), 576p, 480p, SD. The same classes as for playback. |
| Most watched | Present items with the most plays in the range. For series, the plays of their episodes. |
| Least watched | Present items with at least one play in the range, fewest first |
| Cold content | Present items added at least *N* days ago whose last finished play, in the whole history, is older than *N* days or does not exist. Reclaimable storage sums only items with a reported size and counts the others separately. |
| Completion | Per play, the furthest position over the run time (at most 100%); averaged over plays with a known run time |
| Never watched | Present items with no play in Waywatch's whole history (imports included) that were added at least *N* days ago (default 30). "Never" means "not since the oldest play Waywatch has", which the page shows. A series is never watched when none of its episodes was played. |
| Popular genres / actors | Plays in the range of tracked items, counted once for each genre (or actor) of the played item. An episode without its own genres or cast uses its series'. |
| Transcoding frequency | Plays in the range of tracked items, and how many of them had the play method `transcode`, per item and per stored format |
| Recommendation | An item with at least 3 plays in the range of which at least half were transcoded. The reason is the transcode-reason category the server reported most often for those plays. Recommendations are advice only; Waywatch never changes media. |
| Duplicate candidate | Two or more present items on one server: movies with the same IMDb, TMDb or TVDb id, movies with the same title (case-insensitive) and year, or episodes with the same series, season and episode number |
| Coverage | For play-derived figures: plays in the range, and how many belong to a tracked item. Plays of live TV, of items removed before tracking began and of servers that cannot list items are not counted. |

"Plays" means ended plays that started within the range, as everywhere else.

### Emby delivered stream details while paused

Emby may report `PlayMethod=Transcode` but omit `TranscodingInfo`, especially
while paused. The source format alone does not establish the delivered format.
Waywatch retains previously reported output details only for the same paused
playback and labels them **last reported** (`output_last_reported` in live
session responses). It does not reuse transcoder speed, progress or CPU values.

Retained details are bounded, discarded when the playback context changes, and
kept in memory only. If Waywatch never observed the delivered details, or they
have expired, they remain unknown and the session explains why. A restart cannot
recover details Emby has not reported again.
