# Library tracking

Waywatch can keep a record of every item in your media libraries: what is
there, how big it is, which formats it uses, when it was added and when it
disappeared. It uses that record for:

- library analytics on the **Libraries** page and in the API;
- the **New media added** notification ([notifications.md](notifications.md));
- the **Recently added** section of scheduled reports ([reports.md](reports.md)).

Waywatch only reads. It never changes, converts, moves or deletes anything on
a media server, and none of its suggestions are applied automatically.

> [!note] Verification
> The Jellyfin and Emby listings were verified on 2026-12-18 against
> **Jellyfin 12.4.0**, **Jellyfin 10.11.11** and **Emby 4.10.3.0** with a
> small generated library: movies, an episodic show and a music track. A
> running Waywatch recorded the baseline, announced two added items per
> server through **New media added** and recorded a removed movie after two
> syncs. See
> [research/live-verification.md](research/live-verification.md#second-run-2026-12-18).
> Page timings on very large libraries are unverified. The **Plex** and
> **Silo** listings have not been run against live servers; they are built
> from the published API descriptions
> ([research/library-items.md](research/library-items.md)) and tested
> against fixtures.

## Which servers

A server needs the **Library items** capability (see the
[capability matrix](capability-matrix.md)):

| Server | How items are listed | Notes |
|---|---|---|
| Jellyfin | `GET /Items` per library, 200 items per page at most | Box sets, playlists and live TV are not listed |
| Emby | Optional read-only `library.db` inventory; otherwise `GET /emby/Items` per library | Works with an API key (4.10.3.0). Emby reports no year for a movie it has no metadata for |
| Silo | `GET /api/v2/admin/catalog/items` with a cursor | Needs `admin:monitor:read`. No run time or video width. Without an unscoped key, every library is read as one listing. |
| Plex | `GET /library/sections/{id}/all` per library, paged with `X-Plex-Container-Start`/`Size` | Movies; shows then episodes; tracks. Photo libraries are not listed. HDR only when Plex includes the video stream in the listing; IMDb/TMDb/TVDb ids only when it includes `Guid` (unverified). |

A server without the capability is listed on the Libraries page with the
reason, and every analytics view says its data is missing.

## The sync

A background job reads each server's libraries page by page:

- **Schedule.** The complete sync runs every 24 hours on a server whose
  adapter can list only changed items (quick syncs, below) and every 6 hours
  on the others. `WAYWATCH_LIBRARY_SYNC_INTERVAL` overrides both (see
  [configuration.md](configuration.md); `0` turns the schedule off). A server that has never completed a sync is
  synced soon after start-up. Anyone with `servers.manage` can start a sync
  from the Libraries page (`POST /api/v1/library/sync/{id}/run`).
- **Quiet hours.** `WAYWATCH_LIBRARY_SYNC_WINDOW` (for example
  `02:00-06:00`) limits scheduled complete syncs to a daily span of local
  time. A sync that is running when the span ends continues when it starts
  again. Until that sync is finished, quick syncs and removal checks wait, so
  choose a span long enough for one complete sync. Syncs started from the
  Libraries page run at any time.
- **Load.** One server at a time, 200 items per page, and one of the shared
  provider request slots (`WAYWATCH_MAX_CONCURRENT_POLLS`) per page. The pause
  between pages is twice the time the last page took, at least 0.5 s
  (`WAYWATCH_LIBRARY_PAGE_DELAY`) and at most 30 s. A page that takes over
  4 seconds halves the next one, down to 25 items; pages under 1 second grow
  it back. Emby and Silo can keep the page size they started a listing with. Live polling is never starved:
  the sync never holds more than one slot. A server yields after 10 committed
  pages so other due servers can progress, then resumes from its saved cursor.
  Each page has a 60 s timeout.
- **Memory.** Each page is written to the database in one transaction and
  then dropped. Memory use does not depend on the library size; a 100 000
  item library is 500 pages. Removals are found with SQL, not in memory.
- **Resuming.** The position in each library is saved with every page. After
  an error or a restart, the sync continues where it stopped, after 15
  minutes for errors. The error is shown on the Libraries page and clears
  once a later page is successfully committed.
- **Per server.** The sync can be turned off for one server on the Libraries
  page (`PATCH /api/v1/library/sync/{id}`). A sync in progress stops at the
  next page; tracked items are kept.
- **Changes.** An item whose metadata did not change is only marked as seen.
  Changed items are rewritten.

### Quick syncs

Once a server has a baseline, a quick (incremental) sync asks the server only
for the items added or changed since the last sync, with a 5 minute overlap.
It runs every 15 minutes (`WAYWATCH_LIBRARY_INCREMENTAL_INTERVAL`, negative
turns it off) and also 30 seconds after the last library-change event the
server pushes, so many events cause one sync. New items are recorded and
announced like those of a complete sync, changed items are updated, and
removed items are restored. Its position is saved per page and resumes after
an error or restart; an error is only retried later and never marks the
complete sync as failed. The Libraries page shows the last quick sync.

A quick sync cannot see deletions, because a deleted item is simply absent
from the answer. It never changes removal counters, so it cannot cause a false
removal. Removals are found by the complete sync and by removal checks.
A manual sync always runs a complete sync.

### Removal checks

For Plex and Silo servers with [local database access](local-database.md),
Waywatch asks the server's database once an hour which of the tracked items
still exist (`WAYWATCH_LIBRARY_REMOVAL_INTERVAL`, negative turns it off). It
looks up ids only, 500 at a time, so it is far lighter than a complete sync.

- An item is marked removed when two checks in a row do not find it, so usually
  one to two hours after it was deleted. Plex keeps deleted items until its
  trash is emptied, but marks them, and Waywatch counts them as deleted.
- If more than 100 items and more than 5% of the library are missing at once,
  the check is ignored: a drive or library is probably offline. The complete
  sync then decides.
- There is no fallback to the API. If the database cannot be read, nothing is
  marked and the check runs again later.

Emby, Jellyfin and servers without local database access rely on the complete
sync.

### Baseline, additions and removals

- The **first complete sync** of a server is its baseline. Everything it
  finds is the library as it already was: nothing is recorded as added and
  nothing is announced.
- Later syncs record an **addition** for every item id not tracked before.
- An item is **removed** once it was missing from **two complete syncs in a
  row**, or from two [removal checks](#removal-checks) in a row. One miss is not enough, because offset paging over a library that
  changes during a sync can skip an item.
- An item that comes back after it was removed is recorded as **restored**
  and is not announced as new.
- A sync that finds additions publishes one digest. The **New media added**
  notification sends one message per digest and server, listing the first
  25 additions. A large import is one message, not hundreds.

## Analytics

The **Libraries** page has these tabs; every one respects the server filter
and the account's server scope. The exact definitions are in
[metrics.md](metrics.md#library).

| Tab | Shows | Needs |
|---|---|---|
| Libraries | Libraries and counts reported by each server, and the sync state of each server | `libraries.view` |
| Overview | Items, series, storage and run time; items by type; growth per month; resolution, video codec, dynamic range, container and audio codec distributions; storage per library; recently added | `libraries.view` |
| Watching | Most, least and never watched items (or series) with average completion; popular genres and actors by plays | `libraries.view` and `stats.view` |
| Cold content | Items not watched in 30 to 365 days with the storage they would free, a per-library table (items, plays, watch time, average completion, most watched item, never watched, cold items), and a CSV export of every cold item | `libraries.view` and `stats.view` |
| Formats | Transcoding frequency per resolution, codec, dynamic range and container, the most transcoded items, and format recommendations | `libraries.view` and `stats.view` |
| Items | Search and browse present or removed items | `libraries.view` |
| Changes | Additions, removals and restorations | `libraries.view` |
| Duplicates | Duplicate candidates within each server | `libraries.view` |

Every table sorts by its column headers. The item list sorts by title, size,
run time, or date added or removed on the server, so the order covers the
whole library. Items without a known size or run time come last.

The status, overview and storage figures come from totals that are kept as
items change (`library_totals` and `library_months`), so they do not get
slower as the library grows; see
[performance.md](performance.md#large-libraries).

### Incomplete data

Data is marked as incomplete, never guessed:

- A notice lists every server in view that cannot list items, has the sync
  turned off, has not finished its first sync, or has items without a
  reported file size.
- Storage totals count only items with a reported size and say how many have
  none.
- Play-derived views report how many plays in the period belong to tracked
  items. Plays of live TV, of items removed before tracking began, and of
  servers without the capability are not counted.
- "Never watched" means "no play since the oldest play Waywatch has", and the
  page shows that date. Plays from before Waywatch was installed are unknown
  unless you [import history](imports.md).
- Growth before tracking began is a lower bound: Waywatch cannot know about
  items that were removed before it started tracking.

### Cold content

The **Cold content** tab answers "what is taking space that nobody watches?".
An item is *cold* when it is present, was added at least *N* days ago
(30, 90, 180 or 365; the server's added date, or the time a sync first saw
it) and has no finished play in the last *N* days. The whole play history is
used, so an item that was watched once long ago is cold, and one that was
never played is cold and also counted as never watched. Series rows are not
listed; their episodes are.

- **Reclaimable storage** is the sum of the reported file sizes of the cold
  items. Items whose server reports no size are not in the sum; the page says
  how many there are. Storage is never estimated. Nothing is removed.
- **Matching plays to items.** A play counts for an item when its server and
  item id equal the tracked item's. Plays that cannot be matched (live TV,
  items removed before tracking began, servers that cannot list items, plays
  with no item id) are counted and reported: the page says how many of all
  recorded plays could not be attributed to any tracked item. If your
  history contains many of them, the cold list may include items that were in
  fact played under another id.
- **Completion** is, per play, the furthest position reached divided by the
  run time (at most 100%), averaged over the plays that report a run time.
  It is empty when no play has one.
- **Per library**: items and storage, plays, watch time and average
  completion in the chosen period, items watched in it, the most watched item
  (most plays, then most watch time), never watched items, and cold items
  with their reclaimable storage.
- **CSV.** `GET /api/v1/library/cold/export` lists every cold item (not only
  the first page shown) with server, library, title, added date, size
  (empty when not reported), plays, last play and completion. Text cells are
  guarded against spreadsheet formulas. Exports are recorded in the audit log.

### Format recommendations

An item gets a recommendation when it had at least 3 plays in the period
and at least half of them were transcoded. The recommendation names the
transcode-reason category the server reported most often: video codec,
dynamic range, resolution, bitrate, audio codec, container or subtitles. It
then says what usually allows direct play, for example an H.264 version, an
AAC or AC3 audio track, or a remux into another container. These are
suggestions: Waywatch never changes media, and the right choice depends on
your clients.

### Duplicate candidates

Within one server, Waywatch lists:

- movies that share an IMDb, TMDb or TVDb id;
- movies with the same title and year;
- episodes with the same series, season and episode number.

Versions that a server already groups into one item (for example, two files
of one Jellyfin movie) are one item, not duplicates; their sizes are added
together. Candidates include intentional copies such as different cuts.
Nothing is merged or deleted.

## API

All routes are under `/api/v1/library` and are listed in the OpenAPI
document. Reads are limited to the caller's servers.

| Route | Permission |
|---|---|
| `GET /status`, `/overview`, `/items`, `/changes`, `/duplicates` | `libraries.view` |
| `GET /watch`, `/cold`, `/cold/export`, `/stats`, `/popular`, `/transcoding`, `/recommendations` | `libraries.view` and `stats.view` |
| `PATCH /sync/{id}`, `POST /sync/{id}/run` | `servers.manage`, and the server must be in the caller's scope |

`/cold` and `/cold/export` take `days`, `type`, `library_id` and `server_id`; `/stats` takes `days` and the range. Play-derived routes take `from` and `to` (Unix ms), as the statistics routes
do. `/items`, `/watch` and `/cold` take `sort`, a column with `_asc` or `_desc`. Turning a sync on or off and starting one are recorded in the audit log.

## Storage and retention

Tracked items are stored in `library_items`. Genre and actor names are stored
once each in `library_names`, and `library_item_names` says which item has
which (after an upgrade some may still be in the older `library_item_tags`;
see [performance.md](performance.md#library-database-size)). Changes are in
`library_item_events`, and the sync state in `library_sync` and
`library_sync_libraries`. Nothing about viewers is stored here; file paths are
never requested or stored.

Two retention policies apply (Settings → Privacy & data retention):

| Policy | Default | Removes |
|---|---|---|
| Library additions and removals | Forever | Change entries older than the period |
| Removed library items | 365 days | Items removed from their server longer ago than the period. Present items are never pruned. A pruned item that comes back is announced as new again. |

## Implementing the interface

An adapter supports library tracking by implementing
`providers.LibraryItemLister` (`internal/providers/provider.go`) and reporting
the `library_items` capability. `providers.Effective` downgrades the
capability when the adapter does not implement the interface.

```go
LibraryItems(ctx context.Context, req providers.LibraryItemsRequest) (providers.LibraryItemsPage, error)
```

- `req.LibraryID` is a library id from `LibraryLister.Libraries`, or empty
  when the server cannot list libraries. Return `providers.Unsupported` for
  an empty id if the server cannot list everything at once, and
  `providers.ErrNotFound` for a library that no longer exists.
- `req.Cursor` is empty on the first page; return `Next` to continue and an
  empty `Next` on the last page. The cursor is stored between syncs, so keep
  it short, opaque and validated when it comes back. `req.Limit` is a hint.
  Silo continuation wrappers retain the effective API page size because the
  server binds its cursor to the query limit. Changes in requested page size
  therefore do not invalidate a persisted checkpoint. Legacy wrappers retain
  their current limit first, then retry once at the historical 100-item size
  only after HTTP 400; unrelated API failures are not retried or hidden.
- Return playable items (movies, episodes, tracks, audiobooks, videos) and
  the series their episodes belong to, in a stable order. Leave out virtual
  or missing items, box sets and playlists.
- `Total` is optional (the total for the whole listing, on any page).
- Fill in only what the server reports. Leave a field empty, zero or nil when
  it is unknown; never estimate sizes, codecs or dates.
  - `SizeBytes`: the sum of all versions.
  - `Width` and `Height`: the main video stream.
  - `HDR`: one of `SDR`, `HDR10`, `HDR10+`, `HLG`, `DOVI` when known.
  - `Actors`: at most 20.
  - `ParentID` / `ParentTitle`: the series of an episode or the album of a
    track; `ParentID` must equal the series item's `ID`.
- Item ids must match the ids the adapter reports for the same items in
  live sessions (`MediaItem.ID`), so plays and tracked items match.
- Do not request or return file system paths.
- Document every endpoint and field in `docs/research/` and test the mapping
  against fixtures.

The sync job, analytics, notification and reports need no change for a new
adapter.
