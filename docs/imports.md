# Importing history

Waywatch records plays from the moment a server is added. To see plays from
before that, import them from a source that kept them. Open **History →
Import…** (or **Import past history** at the end of setup). Importing needs the
`history.import` permission, which only the built-in admin role has.

Nothing reaches your history until you confirm the import. Every imported play
is marked as imported, keeps a record of where it came from, and can be removed
again together with the rest of its import.

## Sources

| Source | How | What it recorded | Verified against |
| --- | --- | --- | --- |
| Playback Reporting plugin on **Jellyfin** | Read from the server (plugin API) or upload a `PlaybackReportingBackup-*.tsv` | Start time (local time), user id, item id, name and type, client, device, play method, played seconds | Plugin source code and synthesized fixtures |
| Playback Reporting plugin on **Emby** | Same | As Jellyfin, plus paused seconds, client address and transcode reasons | Plugin source code and synthesized fixtures |
| **Silo** playback history | Read from the server (`/api/v2/admin/playback-history`) | Full play records: start, stop, measured play time, pauses, stream details, end reason | Silo source and OpenAPI contract, synthesized fixtures |
| **Jellystat** v1 backup | Upload `backup_*.jsonl` (1.1.12+) or the older single `.json` | User, item, client, device, method, played seconds, the time of the last update, and when present position, stream and transcode details and client address | Jellystat's backup writer and restore code, synthesized files |
| **Plex** watch history | Read from the server (`/status/sessions/history/all`, owner's token) | Only which account watched which item, and when; no play time, method or client | Plex's API reference, synthesized fixtures |
| **Tautulli** history (Plex) | Upload the JSON response of Tautulli's `get_history` API command | Start and stop, play time, pauses, completion, method, item, client, player, device, client address | Tautulli's API reference, synthesized files; the response envelope (no rows) from Tautulli 2.19.2 |
| **Waywatch** export | Upload the JSON or CSV from History → Export | Everything in the export except resolutions (labels only); the CSV also lacks item ids | Round-trip tests against Waywatch's own exporter |
| **Other CSV** | Upload any delimited file with a header and map its columns | Only the columns you map | Synthesized files |

> [!warning] Unverified
> None of these sources has been tested against a live server or a real user's
> file yet. The readers follow the formats as written in each project's source
> code (see `docs/research/import-formats.md` for the exact commits); the test
> fixtures are synthesized from those formats and are labelled as such.

### Not supported

| Source | Why |
| --- | --- |
| Tautulli database backups | Only the `get_history` API response is read ([Tautulli](#tautulli)). Its plays refer to Plex users and items, so they can only go to a Plex server. |
| EmbyStat | Has no export or backup format and does not record individual plays. |
| Tracearr | Has no documented export format; its backups are PostgreSQL dumps only Tracearr can restore. |
| Jellystat v2 backups | The format is undocumented. Jellystat v1 backups are supported. |

## Reading from a server

The **Media server** source reads history through the server's stored
connection, the same way live monitoring does. Waywatch checks first that the
server can provide history:

- **Jellyfin and Emby** need the Playback Reporting plugin. If it is not
  installed or not active, the import stops with that message. The plugin's API
  requires an administrator API key. Waywatch reads the plugin's
  `PlaybackActivity` table with the plugin's own read-only query endpoint
  (`/user_usage_stats/submit_custom_query`), 2,000 rows at a time.
- **Silo** needs an API key with access to playback history; otherwise the
  capability shows as unavailable on the Servers page.
- **Plex** needs the server owner's token. Plex's history records only that
  an account watched an item and when, so each entry is imported as a
  completed play starting at that time (marked approximate), with no watched
  time, stop time, play method or client. For full records, import from
  [Tautulli](#tautulli) instead.

You can limit the read to plays since a date.

## Automatic imports

Emby, Plex and Silo can automatically import recently finished history. Turn it
on for each server under **History → Import → Automatic imports**, which also
shows when it ran last and why it failed. Emby's Playback Reporting stores local
times, so its row asks for the time zone of the server. Each
run reads the previous seven days, uses source keys and probable-duplicate
checks to avoid adding a play twice, and only links users with an exact server
account-id match. A newly seen server account is added with its source id;
name-only matches are never automatic. Active sessions are deferred until a
later run. Plex treats its `viewedAt` event as a completed watch because Plex
does not report a stop time there. That time is near the end of the play, so an
entry is skipped when Waywatch already recorded the same user playing that item
at that time.

The seven-day overlap bounds recurring source reads. It is not an archive
backfill: use a manual server import with no **since** date for all retained
history, or import a Tautulli `get_history` export for detailed Plex sessions.
After more than seven days offline, or for a play that started outside the
window and finished later, run another manual import to fill the gap.

Schedules are off by default and run every 15 minutes unless you choose another
interval. The API accepts 300–86,400 seconds, for example:

```http
PATCH /api/v1/imports/schedules/1
Content-Type: application/json

{"enabled":true,"interval_seconds":900,"time_zone":"America/Los_Angeles"}
```

This API requires the same `history.import` permission and server access as
manual imports. Scheduled imports never include client IP addresses. They use
the server's saved connection, including its read-only local database when the
provider supports it; Plex watch history uses the owner's API token.

## Time zones

Playback Reporting stores local times of the media server host without a time
zone, so the wizard asks for the host's zone (it suggests your browser's). The
same applies to CSV files whose times are local. Jellystat, Silo, Plex,
Tautulli and Waywatch exports carry UTC times.

## Tautulli

Tautulli keeps a full play history for Plex. Waywatch imports the response of
Tautulli's documented `get_history` API command
([API reference](https://docs.tautulli.com/api-reference#get_history)), saved
to a file. Save it with grouping off and archived users included, for example:

```sh
curl -H "X-Api-Key: <your Tautulli API key>" \
  "http://tautulli:8181/api/v2?cmd=get_history&grouping=0&include_activity=0&include_archived=1&length=1000000" \
  -o tautulli-history.json
```

The `X-Api-Key` header needs Tautulli 2.18.0 or later; older versions take
`&apikey=<key>` in the address instead. Keep the file private: it contains
your users' viewing history and IP addresses. Waywatch accepts the whole
response, the inner `data` object, or just the array of rows.

- **Target server.** A Tautulli file does not name the Plex server, so it is
  shown as one source server, *Tautulli*, and can only be mapped to a Plex
  server. When exactly one Plex server is monitored it is suggested.
- **Users.** Tautulli's `user_id` is the Plex account id, so accounts that
  Waywatch has already seen in Plex sessions are offered as *same account id*.
  The server owner can appear with a different id in Plex sessions; in that
  case only a *same name* candidate is offered, which you link yourself.
  Nothing is linked automatically.
- **What is imported:** start and stop times (UTC), play time
  (`play_duration`, or `duration` in older versions), paused time,
  completion, watched status, play method (direct play, direct stream =
  Tautulli's `copy`, transcode), item and series, client, player, device id,
  and the client address if you choose to import addresses.
- **Grouped rows.** With grouping on, Tautulli merges consecutive plays of
  one item into one row; the review lists how many rows were grouped.
- **In-progress rows** (a non-empty `state`) are skipped and counted.
- Tautulli database backups (`tautulli.db`) and `export_metadata` files are
  not read.

## How the import works

1. **Choose a source** and upload the file (up to 1 GiB) or pick the server.
2. **Analyze.** Waywatch reads the source as a stream, checks every row and
   stores the valid rows in a staging table. Rows that cannot be used (bad
   dates, missing ids, wrong column counts) are skipped and listed with the
   reason; the first 200 are kept. A row that appears twice in the source is
   counted once. Dates before 2000 or more than a day in the future are
   rejected.
3. **Review.** The preview shows the counts, the date range, approximations,
   a sample of parsed plays, and asks two things:
   - **Where the plays go.** Each source server is mapped to a monitored server
     or skipped. Waywatch suggests a server with the same server id, the server
     the history was read from, or (for Waywatch exports) the same name and
     platform. Suggestions are preselected but must be saved.
   - **Whose plays they are.** Each source user can be linked to an existing
     user of the target server, added as a new user of that server (when the
     source has the server's own user id), imported without a linked user, or
     skipped. Waywatch lists candidates: *same account id* or *same name only*.
     **Nothing is linked automatically**, not even on a matching name; a
     button links all same-id matches at once when you choose it. Users you do
     not decide follow the default you pick (import unlinked, or skip); with no
     default, every user must be decided.
4. **Check duplicates.** Saving the mapping counts:
   - rows **already imported** (the same source row, matched by its source
     key): always skipped;
   - **probable duplicates**: an existing play on the same server, of the same
     item (or title, when the source has no item id), by the same user, that
     started within the duplicate window (5 minutes by default, 0-120). These
     are typically plays Waywatch recorded live. They are skipped unless you
     turn that off. Plays from the same import are never counted.
     Plex's own history has the time an item was marked watched, so its rows
     also match a play that was going on at that time.
5. **Import.** Plays are written in batches of 500 in the background. Progress
   is shown; you can leave the page.

### All or nothing

Each import has an id, and every play it writes carries that id. If the commit
is cancelled, fails, or Waywatch stops in the middle, every play the import
added is removed and the import returns to the review step. A committed import
can be **rolled back** from the list of imports (with confirmation): this
deletes exactly the plays it created and nothing else. Media users the import
added stay, because live plays may have been recorded for them since; remove
them from the media server if they are not needed.

Only one import job (analysis, commit or rollback) runs at a time.

## What imported plays look like

- History shows an **Imported** badge; the play details show the import, the
  original ids and which values the source never recorded.
- Values a source did not record stay **unknown**, never defaulted: no stop
  time, no pauses, no stream details, no data volume estimate. The play method
  is *unknown* when the source did not say.
- Approximations are recorded per play and shown in the details:
  - Playback Reporting's start time is when the plugin first saw the play
    (on Jellyfin about 20 seconds after it started). Emby's stop time is derived
    from the start and the wall-clock duration.
  - Jellystat stores the time of the last update; the start is derived by
    subtracting the played time, so it is early if the play was paused.
  - A CSV without a watched-time column gets it from stop minus start minus
    pauses, marked as approximate.
- Completion and outcome are computed with the same rules as live plays
  ([metrics.md](metrics.md)) when the media length is known; otherwise the
  outcome is *unknown*.
- The play's end reason is `imported`, and `plays.source` is
  `import:<source>` (for example `import:jellystat`).

## Privacy

Client IP addresses are **not** imported unless you tick *Import client IP
addresses* in the review. When you do, the IP storage setting under Settings →
Privacy (keep, truncate, or drop) applies to them as to live plays, and IP
retention later clears them like any other. Accounts without `users.view_ip`
do not see addresses in the preview sample.

Data retention applies to imported plays like to live ones: if Settings →
Privacy & data retention keeps plays for a limited time, imported plays older
than that are pruned at the next daily run. Check the retention period before
importing old history.

## Storage and limits

| What | Bound |
| --- | --- |
| Uploaded files | `data/imports/<id>.upload`, at most 1 GiB each; deleted on commit, discard or expiry |
| Staging rows (`import_rows`) | Only for unfinished imports; cleared on commit, discard or expiry |
| Unfinished imports | At most 10 at once; discarded automatically after 24 hours without a commit (checked hourly; listed as a fixed policy under Settings → Privacy & data retention) |
| Import records (`imports`) | One row per import, kept as an audit trail until you remove it from the list (only possible when nothing of it is in history) |
| Row errors kept | 200 per import |
| One JSONL or TSV line | 16 MiB |
| Jellystat item lookup | 500,000 items (used only to add types and runtimes) |

The parsers read files as a stream; memory use does not grow with the file.

## API

All under `/api/v1`, `history.import` permission unless noted. Uploads take the
file as the raw request body. Destructive calls need `{"confirm": true}` and are
written to the audit log (`import.uploaded`, `import.pulled`,
`import.committed`, `import.cancelled`, `import.rolled_back`,
`import.deleted`).

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/imports/schedules` | Automatic schedules, last success and last error |
| PATCH | `/imports/schedules/{server}` | Enable or update an Emby, Plex or Silo schedule (`enabled`, `interval_seconds`, `time_zone`) |
| GET | `/imports/sources` | Supported and unsupported sources, servers that can provide history, CSV fields |
| GET | `/imports` | Imports, newest first |
| POST | `/imports/upload?kind=&name=` | Upload a file |
| POST | `/imports/pull` | Read from a server (`server_id`, `time_zone`, `since`) |
| GET | `/imports/{id}` | Status, progress, summary, first row errors |
| GET | `/imports/{id}/columns?delimiter=` | Header and first rows of a CSV |
| POST | `/imports/{id}/analyze` | Parse with `time_zone` and `csv` options |
| GET | `/imports/{id}/preview` | Servers, users with candidates, sample, what is undecided |
| POST | `/imports/{id}/mapping` | Save the mapping and duplicate settings |
| GET | `/imports/{id}/duplicates` | Duplicate counts for the saved mapping |
| POST | `/imports/{id}/commit` | Import (`confirm`) |
| POST | `/imports/{id}/cancel` | Cancel analysis or commit |
| POST | `/imports/{id}/rollback` | Remove every play of a committed import (`confirm`) |
| DELETE | `/imports/{id}` | Discard an uncommitted or rolled back import |
| GET | `/imports/targets/{server}/users?q=` | Media users of a server, for manual linking |
| GET | `/history/{id}/provenance` | Where a play came from (`history.view`) |

## Generic CSV columns

Map any of: start time (required), stop time, watched time, paused time, media
length, stop position, user id, user name, title or item id (one required),
series, season, episode, year, media type, client, device, play method, client
address, server, and a row id. Times can be local (`YYYY-MM-DD HH:MM[:SS]`),
ISO 8601 with a zone, or Unix seconds or milliseconds; durations are seconds,
milliseconds or minutes, or `H:MM:SS`. Map a row id if the file has one: it
makes re-importing the same file skip rows already imported. Without one, a row
is identified by its start time, user, item and server.
