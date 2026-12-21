# Scheduled reports

A report is a summary of what happened on your media servers over a calendar
period: plays, watch time, top titles and users, playback quality, estimated
bandwidth, server availability and recently added media. Waywatch can send a
report on a daily, weekly or monthly schedule through your notification
channels. You can also preview it or download it as HTML, CSV or JSON at any
time.

Reports are managed on the **Reports** page or through the API under
`/api/v1/reports`. The OpenAPI document at `/api/v1/openapi.json` lists every
endpoint.

## Sections

Each report picks one or more sections. A section only covers data Waywatch
actually has: its own play history, its server polls, and, for recently added
media, what the server returns when the report is built.

| Section | Source | Notes |
|---|---|---|
| Activity summary | Play history | Plays, watch time, active users, completed share, transcoded share and peak concurrent streams, compared with the period before. |
| Plays and watch time trend | Play history | Per hour for a one-day period, otherwise per day. |
| Most-watched movies | Play history | Top *N* movies by plays. |
| Most-watched shows | Play history | Top *N* series by episode plays. |
| Top users | Play history | Top *N* media server users by plays. |
| Top clients and devices | Play history | Top *N* client apps and devices by plays. |
| Playback quality | Play history | Direct play, direct stream and transcode shares; transcode reasons; delivered resolution. |
| Estimated bandwidth | Play history | Per server. An **estimate**: the bitrate each server reports multiplied by watch time. It is not a network measurement. |
| Server availability | Waywatch's server polls | Share of polls that reached each server, plus average and maximum latency. This measures reachability from Waywatch, not from viewers. |
| Recently added | Library tracking, or the media server when the report is built | Movies and episodes added during the period. See [Recently added](#recently-added). |

*N* is the report's `top_n`: 3 to 25, 10 by default.

### Recently added

For a server that has completed a [library sync](library.md), this section
lists the tracked items added during the period: their date is the one the
server reports, or, for items without one, when a sync first saw them (items
found by the first sync, the baseline, never count). These lists are
complete up to 5 000 additions per server and period, and do not need the
Recently added capability.

For other servers, the section asks the server for its newest items when the
report is built:

| Server | Endpoint |
|---|---|
| Jellyfin | `GET /Items` sorted by `DateCreated` |
| Emby | `GET /Items` sorted by `DateCreated` |
| Plex | `GET /library/all?type=…&sort=addedAt:desc&limit=…`, once each for movies, episodes and tracks |
| Silo | `GET /api/v2/admin/catalog/items` |

- Without library tracking, the section needs the server's **Recently added** capability (see
  [capability-matrix.md](capability-matrix.md)). Servers without it, servers
  that are disabled and servers that return an error are listed in the report
  with the reason. They never fail the whole report.
- Only the newest 200 items per server are read. If all 200 fall inside the
  period, the report says the list may be incomplete.
- The JSON data marks each server's list with `tracked` (from library
  tracking) and `partial`.
- Each list shows at most 25 movies and 25 shows. Episodes are grouped by
  series.

> [!warning] Unverified
> The adapters are tested against fixtures built from the published API
> documentation. They have not been tested against live servers. On Emby,
> whether `/Items` without a `UserId` works with every API key is unverified.
> If it does not, the server's error is shown in the report.

### "What's new" newsletter

A report with only the **Recently added** section, sent weekly, is a
newsletter. **New newsletter** on the Reports page starts one: weekly on
Friday at 17:00, previous week, the title "What's new on the server" and
posters on. Pick the channels and save; change the day, time, time zone,
servers and period like any other report.

- **Recipients.** An email channel's `to` list is the recipient list (up to
  20 addresses, see [notifications.md](notifications.md)). Create one email
  channel per audience and choose it here. Discord and the other channels
  work too, each in the form described under [Delivery](#delivery).
- **Preview and test.** **Preview** shows the newsletter for the period it
  would cover now, and **Send now** sends it to the report's channels at
  once, so you can check the result in your own inbox first.
- **Posters.** With **Show posters** (`branding.show_posters`), the section
  asks each media server for a small thumbnail (120 px wide) of up to 12
  listed movies and series, in listing order, and shows it beside the title.
  Email carries them as inline `cid:` images; previews and downloads embed
  them as `data:` URIs. A series uses the series poster when Waywatch knows
  the series (library tracking, or the server's own series reference);
  otherwise the item's own image is used. Only JPEG, PNG and GIF images up
  to 32 KiB are used, and 180 KiB in total, because email clients cope badly
  with anything else. Items without artwork, servers that cannot serve
  images and failed fetches are skipped; they never fail the report.
  Discord, Slack and the other chat channels do not get posters.
- Newly added items come from [library tracking](library.md) when the server
  has completed a sync, so the first sync never produces a flood of old items.

> [!warning] Unverified
> Poster fetching uses each adapter's existing image endpoint and is tested
> with fakes. It has not been checked against live Emby, Jellyfin, Plex or
> Silo servers, and how mail clients display the inline images is untested.

## Servers and permissions

- `server_ids: null` covers every server, including servers added later. A
  list restricts the report to those servers.
- A preview or download built by an account restricted to specific servers
  only includes those servers, whatever the report's own list says.
- Accounts restricted to specific servers only see reports whose server list
  is entirely within their scope. They cannot create, change, delete or send
  reports, because reports go to shared notification channels.

| Permission | Allows |
|---|---|
| `reports.view` | List reports, preview, view run history, download. Granted to the built-in *operator* and *viewer* roles. |
| `reports.manage` | Create, change, delete and send reports, and list the channels a report can use (names and kinds only). Admins have it through `*`. Grant it to other roles as needed. |

## Schedule and period

A schedule has a frequency, a time (`HH:MM`, 24-hour) and an IANA time zone:

| Frequency | Extra setting | Default period |
|---|---|---|
| `daily` | â€” | `previous_day` |
| `weekly` | `weekday`: 1 (Monday) to 7 (Sunday) | `previous_week` (Monday to Sunday) |
| `monthly` | `day_of_month`: 1 to 28 | `previous_month` |

- The period (`range`) can differ from the frequency. For example, a daily
  report can cover the previous week. Periods are whole calendar days in the
  schedule's time zone and end before the scheduled run time.
- Daylight saving time is handled in the schedule's zone. A time that does not
  exist on a given day (for example 02:30 when clocks go forward) runs at the
  same offset after the change (03:30). Days and weeks that contain a change
  are one hour shorter or longer.
- `day_of_month` stops at 28 so that every month has the day.
- The scheduler checks for due reports every 30 seconds. At most two reports
  build at the same time.
- **Missed runs.** If Waywatch was not running at the scheduled time, it sends
  the report when it starts again, for the period that was originally
  scheduled, as long as it is less than 12 hours late. Later than that, the run
  is recorded as `skipped` and the next run is scheduled from the current time.
  A long outage records one skipped run; it never sends a burst of reports.
- If a run of the same report is still in progress when the next one is due,
  the new run is recorded as `skipped`.
- A report with the schedule turned off (`enabled: false`) can still be
  previewed, downloaded and sent manually. A scheduled report needs at least
  one channel.

## Delivery

Reports are sent through the notification channels configured under
**Notifications**. Each channel kind gets the form it can display:

| Channel | Receives |
|---|---|
| Email | The full HTML report, plus a plain-text alternative. The logo is attached inline (`cid:`), because many mail clients block `data:` images. |
| Discord | An embed: the period and servers, then one field per headline figure (plays, top movie and so on). Mentions are disabled. |
| Slack, Teams, Telegram, Gotify, ntfy | The same summary as text, escaped for the service. |
| Generic webhook | The standard notification payload with trigger `scheduled_report`. `data.report` holds the same data as the JSON download. |
| In-app | For a single-server report, the summary. For a report that covers several servers, only a pointer to the Reports page, because in-app notifications that are not tied to one server are visible to every account with `notifications.view`. |

- Each delivery is written to the notification delivery log with trigger
  `scheduled_report`.
- **Quiet hours do not apply** to reports. A report is sent at the time you
  chose.
- Scheduled runs make up to 3 attempts per channel, with the same backoff and
  `Retry-After` handling as other notifications (see
  [notifications.md](notifications.md)). **Send now** makes one attempt per
  channel and returns the result at once. It is limited to 3 sends per report
  per minute.
- A run is `sent` when every channel accepted the report, `partial` when some
  did, and `failed` when none did or the report could not be built.
- Disabled channels are skipped and logged as `suppressed`.

### Branding

- **Title.** Defaults to the report name.
- **Footer.** Optional, up to 500 characters.
- **Logo.** The Waywatch logo can be turned off.

The HTML is built with Go's `html/template`, so every value is escaped. It uses
inline styles and table layout so that email clients display it. It contains
no scripts and no remote resources: the logo is inline and nothing is loaded
from the network.

## Preview and downloads

- **Preview** builds the report from current data for the period it would
  cover if it ran now. Nothing is sent. The Reports page shows the HTML in a
  sandboxed frame (no scripts, no same-origin access) next to the chat
  summary.
- **Download** is available as HTML, CSV or JSON, for the current period or for
  any run in the history (`run_id`). A download for a past run rebuilds that
  run's period from the data Waywatch has now. It can differ from what was sent
  if history was deleted or imported since.
- HTML downloads carry a `Content-Security-Policy: sandbox` header, so opening
  the URL directly cannot run anything either.
- File names look like `waywatch-weekly-summary-2026-12-07.csv`, where the date
  is the start of the period.

### CSV format

The CSV is in long format, one value per row, so every section fits one file:

```
section,rank,label,metric,value
report,,Weekly summary,period_from,2026-12-07T00:00:00-06:00
summary,,,plays,412
top_movies,1,Arrival,plays,9
top_movies,1,Arrival,watched_seconds,52310
```

- Durations are in seconds.
- Cells that start with `=`, `+`, `-`, `@`, a tab or a carriage return are
  prefixed with `'`, so spreadsheet apps do not run them as formulas.

## Run history and retention

Every run records its trigger (`schedule` or `manual`), status, error,
duration, period, time zone, who sent it and the result per channel.

| Data | Limit |
|---|---|
| Reports | 50 |
| Channels per report | 20 |
| Servers per report | 100 |
| Runs | The latest 100 per report (applied after every run), and none older than the **Report run history** retention period (180 days by default; Settings â†’ Privacy & data retention, pruned by the daily retention job). Deleting a report deletes its runs. |

Runs that were still `running` when Waywatch stopped are marked `failed` when it
starts again.

## API

| Method | Path | Permission |
|---|---|---|
| `GET` | `/api/v1/reports/sections` | `reports.view` |
| `GET` | `/api/v1/reports/channels` | `reports.manage` |
| `GET` | `/api/v1/reports` | `reports.view` |
| `POST` | `/api/v1/reports` | `reports.manage` |
| `POST` | `/api/v1/reports/preview` | `reports.view` |
| `GET` | `/api/v1/reports/{id}` | `reports.view` |
| `PATCH` | `/api/v1/reports/{id}` | `reports.manage` |
| `DELETE` | `/api/v1/reports/{id}` | `reports.manage` |
| `POST` | `/api/v1/reports/{id}/send` | `reports.manage` |
| `GET` | `/api/v1/reports/{id}/runs?before=&limit=` | `reports.view` |
| `GET` | `/api/v1/reports/{id}/download?format=html\|csv\|json&run_id=` | `reports.view` |

A report definition, as sent to `POST` and `PATCH` (`PATCH` replaces the whole
definition):

```json
{
  "name": "Weekly summary",
  "enabled": true,
  "sections": ["summary", "trend", "top_movies", "top_shows", "top_users"],
  "server_ids": null,
  "schedule": { "frequency": "weekly", "time": "08:00", "weekday": 1, "timezone": "Europe/Berlin" },
  "range": "",
  "top_n": 10,
  "branding": { "title": "", "footer": "", "show_logo": true },
  "channel_ids": [3]
}
```

An empty `range` uses the frequency's default. Section IDs are `summary`,
`trend`, `top_movies`, `top_shows`, `top_users`, `top_clients`,
`playback_quality`, `bandwidth`, `availability` and `recently_added`.

Creating, changing, deleting and sending a report are recorded in the audit
log (`report.created`, `report.updated`, `report.deleted`, `report.sent`).

## What is not included and why

- **Infrastructure incidents and host performance** (CPU, disk, transcoder
  load). Waywatch does not collect these, so no section could be filled with
  real data.
- **Custom templates.** The layout is fixed; branding covers the title, footer
  and logo. A template language for a whole HTML report would be hard to keep
  email-safe and escaped.
- **Arbitrary email recipients.** Reports go to notification channels. To mail
  a report to other people, add an email channel for them.
- **PDF.** Not offered. Print the HTML download to PDF from a browser if
  needed.
- **Stored report files.** Waywatch keeps run metadata, not the rendered
  report. Downloads for past runs are rebuilt from current data.
