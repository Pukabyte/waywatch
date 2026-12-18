# Import formats: source-verified schemas

Researched 2026-12-14 for the Waywatch importers. Every schema below was read from the owning project's source at the commit listed. Example rows are **fake** and sanitized. Anything not confirmed in source is marked **(unverified)** or **(inferred)**. We copied no code.

| Source | Repo @ commit |
|---|---|
| Tautulli | https://github.com/Tautulli/Tautulli @ `65eff2d281abcb12ed0d4fbe5b9381046e0a46f7` |
| Jellystat v1 | https://github.com/CyferShepard/Jellystat @ `87998e080e822457b4f0db51b0c0203f6d9983e8` (archived) |
| Jellyfin Playback Reporting | https://github.com/jellyfin/jellyfin-plugin-playbackreporting @ `814e507d06bf2f8186fabc182401333ae24d5394` (v19, 2026-09-08) |
| Emby Playback Reporting | https://github.com/faush01/playback_reporting @ `30d39f9934051ccd7a0536eb7db3acf3434f125b` (2025-06-04) |
| EmbyStat | https://github.com/mregni/EmbyStat @ `be617783dafaaa27d3a1b3524fbbc9fc9470795f` (`develop`) |
| Tracearr (+ docs) | https://github.com/connorgallopo/Tracearr @ `9b8d951`; https://github.com/connorgallopo/tracearr-docs @ `7182281` |

## Verification status at a glance

| Format | Status |
|---|---|
| Tautulli SQLite DB (`tautulli.db`) | **Verified** (schema from `dbcheck()`) |
| Tautulli API `get_history` (JSON/XML) | **Verified** (docstring + query code) |
| Tautulli CSV/JSON *history* export | **Does not exist.** `export_metadata` exports library metadata, not history |
| Jellystat v1 backup `.jsonl` (1.1.12+) and legacy `.json` | **Verified** (writer + both readers) |
| Jellystat v1 PostgreSQL `jf_playback_activity` | **Verified** (migrations + model) |
| Jellystat v2 own backup format | **Unverified** (not examined; v2 imports v1 backups) |
| Jellyfin Playback Reporting SQLite + TSV backup | **Verified** |
| Emby Playback Reporting SQLite + TSV backup | **Verified against the public source.** Whether Emby's catalog build matches it is **unverified** |
| EmbyStat export | **None exists** |
| Tracearr documented export/interchange format | **None.** Only `pg_dump` backups plus a paged JSON public API |
| Silo native playback history API | **Secondary-source only** (Tracearr's client types); not verified against Silo docs |

---

## a) Tautulli

### a.1 Database file and relationships

- SQLite file, default `tautulli.db` (`database.FILENAME`) **(name not re-checked)**. The API command `download_database` returns a consistent copy (`plexpy/webserve.py` L5217+). Admin only.
- Tables are created in `plexpy/__init__.py` `dbcheck()`, [L620-L760](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/__init__.py#L620-L760). Columns added by later upgrades are already in these `CREATE` statements for new installs. Older DBs get them through `ALTER TABLE` in the same function, so **importers must tolerate missing columns**.
- **Join key:** `session_history.id` = `session_history_metadata.id` = `session_history_media_info.id` (1:1). For example `JOIN session_history_metadata ON session_history.id == session_history_metadata.id` in `activity_processor.group_history`, and `JOIN %s ON %s.id = session_history.id` in `datafactory.py`.
- `session_history.user_id` → `users.user_id` (Plex account id, **not** `users.id`).

### a.2 Units

| Field(s) | Unit | Evidence |
|---|---|---|
| `started`, `stopped` | Unix epoch **seconds**, UTC | `helpers.timestamp()` = `int(time.time())` (helpers.py L206-L207) |
| `paused_counter` | **seconds** | accumulated `now - last_paused` (activity_processor.py L637-L649) |
| `view_offset`, `duration` | **milliseconds** (Plex units) | `duration - view_offset <= 10000` "within the last 10 seconds" (activity_handler.py L169-L170); marker offsets compared in ms |
| `added_at`, `updated_at`, `last_viewed_at` (metadata) | Unix epoch seconds as returned by Plex **(inferred from Plex API conventions)** | — |
| `bitrate`, `*_bitrate`, `bandwidth` | kbps **(inferred; Plex reports kbps)** | — |

Play duration of a row = `stopped - started - paused_counter` seconds (activity_processor.py L227; datafactory.py L292-L293).

### a.3 `session_history`

One row per playback segment. Source: [__init__.py L681-L689](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/__init__.py#L681-L689).

| Column | Type | Meaning |
|---|---|---|
| `id` | INTEGER PK AUTOINCREMENT | Segment id |
| `reference_id` | INTEGER | Id of the first segment in this play's group (= `id` when ungrouped). See competitors.md §4.5 |
| `started` | INTEGER | Start, epoch s |
| `stopped` | INTEGER | Stop, epoch s |
| `rating_key` | INTEGER | Plex item id at play time (changes if the item is re-added or re-matched) |
| `user_id` | INTEGER | Plex account id |
| `user` | TEXT | Username at play time |
| `ip_address` | TEXT | Client IP |
| `paused_counter` | INTEGER DEFAULT 0 | Total paused seconds |
| `player` | TEXT | Player/device name |
| `product`, `product_version` | TEXT | Client app and version (for example "Plex for Windows") |
| `platform`, `platform_version` | TEXT | OS/platform |
| `profile` | TEXT | Client profile **(meaning unverified)** |
| `machine_id` | TEXT | Client device id |
| `bandwidth` | INTEGER | Session bandwidth |
| `location` | TEXT | `lan` / `wan` (get_history example shows `"wan"`) |
| `quality_profile` | TEXT | Quality profile name |
| `secure`, `relayed` | INTEGER | 0/1: TLS, Plex relay |
| `parent_rating_key`, `grandparent_rating_key` | INTEGER | Season/album and show/artist ids |
| `media_type` | TEXT | `movie`, `episode`, `track` (only these are logged; write_session_history L219) |
| `section_id` | INTEGER | Library section |
| `live` | INTEGER DEFAULT 0 | 1 = Live TV |
| `transcode_decision` | TEXT | `direct play`, `copy`, `transcode` (get_history param doc) |
| `view_offset` | INTEGER DEFAULT 0 | Position at stop, ms (snapped to `duration` if within 10 s of the end) |

### a.4 `session_history_metadata`

Source: [L719-L731](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/__init__.py#L719-L731).

| Column | Type | Meaning |
|---|---|---|
| `id` | INTEGER PK | = `session_history.id` |
| `rating_key`, `parent_rating_key`, `grandparent_rating_key` | INTEGER | Plex ids |
| `title`, `parent_title`, `grandparent_title`, `original_title`, `full_title` | TEXT | Episode, season and show titles; `full_title` like "Show - Episode" |
| `media_index`, `parent_media_index` | INTEGER | Episode number, season number (track and disc for music) |
| `thumb`, `parent_thumb`, `grandparent_thumb`, `art` | TEXT | Plex image paths |
| `media_type` | TEXT | As above |
| `year` | INTEGER | — |
| `originally_available_at` | TEXT | `YYYY-MM-DD` |
| `added_at`, `updated_at`, `last_viewed_at` | INTEGER | Epoch s (see units) |
| `content_rating`, `summary`, `tagline`, `rating` | TEXT | — |
| `duration` | INTEGER DEFAULT 0 | Item runtime, ms |
| `guid` | TEXT | Plex guid, for example `plex://episode/...` or legacy `com.plexapp.agents.thetvdb://121361/6/1?lang=en` |
| `directors`, `writers`, `actors`, `genres`, `labels` | TEXT | Serialized lists **(format: separator-joined string, unverified)** |
| `studio` | TEXT | — |
| `live` | INTEGER DEFAULT 0 | — |
| `channel_call_sign`, `channel_id`, `channel_identifier`, `channel_title`, `channel_thumb`, `channel_vcn` | TEXT | Live TV channel |
| `marker_credits_first`, `marker_credits_final` | INTEGER DEFAULT NULL | Credits marker start offsets, ms (used by watched logic) |

### a.5 `session_history_media_info`

Source: [L693-L716](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/__init__.py#L693-L716). The column names are self-describing. They come in two families: **source** media (`video_*`, `audio_*`, `subtitle_*`, `container`, `bitrate`) and the delivered **stream** (`stream_*`).

- **Identity and decisions:**
  - `id` INTEGER PK, `rating_key` INTEGER
  - `video_decision`, `audio_decision`, `transcode_decision` TEXT
  - `duration` INTEGER DEFAULT 0
- **Source media:**
  - `container` TEXT; `bitrate`, `width`, `height` INTEGER
  - `video_bitrate`, `video_bit_depth` INTEGER
  - `video_codec`, `video_codec_level` TEXT; `video_width`, `video_height` INTEGER
  - `video_resolution`, `video_framerate`, `video_scan_type`, `video_full_resolution`, `video_dynamic_range`, `aspect_ratio` TEXT
  - `audio_bitrate` INTEGER; `audio_codec` TEXT; `audio_channels` INTEGER; `audio_language`, `audio_language_code` TEXT
  - `subtitles` INTEGER; `subtitle_codec` TEXT; `subtitle_forced` (no declared type); `subtitle_language` TEXT
- **Transcode:**
  - `transcode_protocol`, `transcode_container`, `transcode_video_codec`, `transcode_audio_codec` TEXT
  - `transcode_audio_channels`, `transcode_width`, `transcode_height` INTEGER
  - `transcode_hw_requested`, `transcode_hw_full_pipeline` INTEGER
  - `transcode_hw_decode`, `transcode_hw_decode_title` TEXT; `transcode_hw_decoding` INTEGER
  - `transcode_hw_encode`, `transcode_hw_encode_title` TEXT; `transcode_hw_encoding` INTEGER
- **Delivered stream:**
  - `stream_container`, `stream_container_decision` TEXT; `stream_bitrate` INTEGER
  - `stream_video_decision` TEXT; `stream_video_bitrate` INTEGER; `stream_video_codec`, `stream_video_codec_level` TEXT
  - `stream_video_bit_depth`, `stream_video_height`, `stream_video_width` INTEGER
  - `stream_video_resolution`, `stream_video_framerate`, `stream_video_scan_type`, `stream_video_full_resolution`, `stream_video_dynamic_range` TEXT
  - `stream_audio_decision`, `stream_audio_codec` TEXT; `stream_audio_bitrate`, `stream_audio_channels` INTEGER; `stream_audio_language`, `stream_audio_language_code` TEXT
  - `stream_subtitle_decision`, `stream_subtitle_codec`, `stream_subtitle_container` TEXT; `stream_subtitle_forced` INTEGER; `stream_subtitle_language` TEXT
- **Versions:**
  - `synced_version` INTEGER; `synced_version_profile` TEXT
  - `optimized_version` INTEGER; `optimized_version_profile`, `optimized_version_title` TEXT

### a.6 `users`

Source: [L734-L744](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/__init__.py#L734-L744).

| Column | Type | Meaning |
|---|---|---|
| `id` | INTEGER PK AUTOINCREMENT | Local row id |
| `user_id` | INTEGER UNIQUE | Plex account id (the join key) |
| `username` | TEXT NOT NULL | — |
| `friendly_name` | TEXT | Admin-set display name |
| `thumb`, `custom_avatar_url` | TEXT | Avatar |
| `title` | TEXT | — |
| `email` | TEXT | **PII: do not import by default** |
| `is_active`, `is_admin`, `is_home_user`, `is_allow_sync`, `is_restricted` | INTEGER | Flags |
| `do_notify`, `keep_history` | INTEGER DEFAULT 1 | Per-user notify and history switches |
| `deleted_user`, `is_archived` | INTEGER DEFAULT 0 | — |
| `allow_guest` | INTEGER DEFAULT 0 | Tautulli guest login |
| `user_token`, `server_token` | TEXT | **Secrets: never import** |
| `shared_libraries`, `filter_all`, `filter_movies`, `filter_tv`, `filter_music`, `filter_photos` | TEXT | Sharing settings |

### a.7 Example rows (fake)

```text
session_history:
id=1124 reference_id=1123 started=1767312000 stopped=1767314700 rating_key=4348 user_id=1001
user="alice" ip_address="203.0.113.7" paused_counter=300 player="Living Room TV"
product="Plex for Android (TV)" product_version="10.1.0" platform="Android" platform_version="14"
profile="Android" machine_id="abc123def456" bandwidth=8000 location="wan" quality_profile="Original"
secure=1 relayed=0 parent_rating_key=544 grandparent_rating_key=351 media_type="episode"
section_id=2 live=0 transcode_decision="direct play" view_offset=2400000

session_history_metadata:
id=1124 rating_key=4348 parent_rating_key=544 grandparent_rating_key=351 title="Pilot"
grandparent_title="Example Show" full_title="Example Show - Pilot" media_index=1 parent_media_index=1
media_type="episode" year=2025 duration=2820000 guid="plex://episode/0000000000000000000000aa"
marker_credits_first=2700000 marker_credits_final=2790000 live=0

users:
id=3 user_id=1001 username="alice" friendly_name="Alice" is_active=1 is_admin=0 keep_history=1 do_notify=1
```

### a.8 API `get_history` (paged JSON; no file export)

- **Endpoint:** `GET /api/v2?apikey=<key>&cmd=get_history&...`
- **Envelope:** `{"response": {"result": "success"|"error", "message": ..., "data": {...}}}` (api2.py L586).
- **Format:** `out_type=xml` returns XML instead (api2.py L124, L627). JSONP is available via `callback`.
- **Docstring:** [webserve.py L1979-L2070](https://github.com/Tautulli/Tautulli/blob/65eff2d281abcb12ed0d4fbe5b9381046e0a46f7/plexpy/webserve.py#L1979-L2070).

| Param | Type / values |
|---|---|
| `grouping` | 0/1. Groups by `reference_id` (default follows `GROUP_HISTORY_TABLES`, which defaults to 1) |
| `include_activity` | 0/1. Includes in-progress sessions |
| `include_archived` | 0/1 |
| `user` | Comma-separated usernames (ignored if `user_id` is given) |
| `user_id` | Comma-separated ids |
| `rating_key`, `parent_rating_key`, `grandparent_rating_key`, `section_id` | int |
| `start_date` | `YYYY-MM-DD`, exact day |
| `before`, `after` | `YYYY-MM-DD`, inclusive |
| `media_type` | `movie`, `episode`, `track`, `live`, `collection`, `playlist` |
| `transcode_decision` | `direct play`, `copy`, `transcode` |
| `guid` | Plex guid |
| `order_column` | `date`, `friendly_name`, `ip_address`, `platform`, `product`, `player`, `full_title`, `started`, `paused_counter`, `stopped`, `duration` |
| `order_dir` | `asc` / `desc` |
| `start` | Offset (default 0) |
| `length` | Page size (default 25) |
| `search` | Free text |

Response `data` fields: `draw`, `recordsTotal`, `recordsFiltered`, `total_duration`, `filter_duration` (human strings such as "42 days 5 hrs 18 mins"), and `data[]`. Each `data[]` row has:

- **Time:**
  - `date` = `MAX(started)` of the group
  - `started` = `MIN(started)`
  - `stopped` = `MAX(stopped)`
  - `play_duration` = Σ(stopped − started) − Σpaused, in seconds
  - `duration` (same value, kept for backward compatibility)
  - `paused_counter`
- **Progress:**
  - `percent_complete` (0-100 int, max over the group; 100 for live)
  - `watched_status` (0, 0.25, 0.5, 0.75, 1)
- **Grouping:** `reference_id`, `row_id`, `group_count`, `group_ids` (comma-separated segment ids)
- **Item:** `rating_key`, `parent_rating_key`, `grandparent_rating_key`, `full_title`, `title`, `parent_title`, `grandparent_title`, `original_title`, `year`, `media_index`, `parent_media_index`, `media_type`, `guid`, `thumb`, `originally_available_at`, `live`
- **User:** `user`, `user_id`, `friendly_name`
- **Client:** `ip_address`, `location`, `machine_id`, `platform`, `product`, `player`, `secure`, `relayed`
- **Stream:** `transcode_decision`
- **Live state:** `session_key`, `state` (non-null only for live activity)
- **Archive flags:** `user_is_archived`, `library_is_archived`

Importer notes:

- Use `grouping=0` to get raw segments. Rebuild groups from `reference_id` rather than trusting grouped aggregates.
- `percent_complete` is per group when grouped.
- Codec and bitrate are **not** in `get_history`; Tracearr fetches them per row as a separate slow pass (`get_stream_data`, **unverified command name**). The direct DB import has them all.
- Plays whose `rating_key` changed (re-added items) need guid-based relinking. The Tracearr docs describe exactly this ("Link Imported Plex History", docs `getting-started/import`).

**Waywatch's importer** (`internal/imports/tautulli.go`, [imports.md](../imports.md#tautulli)) reads this `get_history` JSON response, saved to a file, row by row. It does not rebuild groups: it asks for `grouping=0` in the documented request and reports grouped rows it finds. The `tautulli.db` import is not implemented. The current API reference is at https://docs.tautulli.com/api-reference#get_history (the `X-Api-Key` header is accepted from Tautulli 2.18.0).

**Export features that are *not* history:** `export_metadata` (webserve.py L7498+) exports library, collection, or playlist *metadata* as `csv`, `json`, `xml`, or `m3u`. The web history page has no export button (grep of `history.html`). **Conclusion:** for history, read the SQLite DB (`download_database` or file copy) or page through `get_history`.

---

## b) Jellystat (v1)

### b.1 Backup file formats

Writer: `backend/classes/backup.js` [L108-L135](https://github.com/CyferShepard/Jellystat/blob/87998e080e822457b4f0db51b0c0203f6d9983e8/backend/classes/backup.js#L108-L135). Readers: `backend/routes/backup.js` `restore()` L125-L205 (legacy JSON) and `restoreJsonl()` L209-L272.

**JSONL** (current; file name `backup_YYYY-MM-DD HH-mm-ss.jsonl`, written to `backend/backup-data/`). One JSON object per line:

```text
{"type":"table","table":"<table_name>"}
{"type":"row","table":"<table_name>","data":{<column>:<value>, ...}}
... (rows of that table) ...
{"type":"table","table":"<next_table>"}
```

- `data` is the full `SELECT * FROM <table>` row, so it **includes columns the restore ignores**, for example `imported`.
- The restorer rejects a `row` whose `table` differs from the last `table` header.

**Legacy JSON** (releases before 1.1.12; the Tracearr docs say "Jellystat 1.1.12 writes a `.jsonl` file and earlier releases write `.json`"). It is a single JSON array whose elements are one-key objects mapping a table name to an array of rows:

```json
[ {"jf_libraries": [ {...}, ... ]}, {"jf_playback_activity": [ {...}, ... ]}, ... ]
```

The reader takes `Object.keys(table)[0]` and `Object.values(table)[0]` per element (routes/backup.js L155-L157).

**Tables** (`backend/global/backup_tables.js`): `jf_libraries`, `jf_library_items`, `jf_library_seasons`, `jf_library_episodes`, `jf_users`, `jf_playback_activity`, `jf_playback_reporting_plugin_data`, `jf_item_info`. Users can exclude tables (`settings.ExcludedTables`), so **any table may be missing**.

**Value encoding (inferred from node-postgres defaults; no custom type parsers found in the repo):**

- `timestamptz` → ISO-8601 UTC string (`"2026-01-02T20:15:42.000Z"`).
- `bigint` → **string** (`"2712"`).
- `json` → nested object.

Accept both string and number for numeric fields.

### b.2 `jf_playback_activity`

Sources:

- `migrations/007_jf_playback_activity_table.js`: base columns.
- `038_...add_stream_data_columns.js`: `MediaStreams`, `TranscodingInfo`, `PlayState`, `OriginalContainer`, `RemoteEndPoint`.
- `043_...add_serverid_column.js`: `ServerId`, `imported`.
- `070_...add_unique_constraint.js`: unique `Id`.
- `models/jf_playback_activity.js`: mapping.

| Column | PG type | Meaning |
|---|---|---|
| `Id` | text PK | Activity id. Live-captured rows use a random UUID (`ActivityId`, `models/jf_activity_watchdog.js` L32). Rows imported from Playback Reporting use the plugin's `rowid` as text |
| `IsPaused` | boolean | Paused at flush time |
| `UserId` | text | Jellyfin/Emby user id |
| `UserName` | text | — |
| `Client` | text | Client app (for example "Jellyfin Web") |
| `DeviceName`, `DeviceId` | text | — |
| `ApplicationVersion` | text | Client version |
| `NowPlayingItemId` | text | **Series id for episodes**, item id otherwise (mapping L32). Exception: plugin-imported rows store the episode's own item id here |
| `NowPlayingItemName` | text | Item or episode name |
| `SeasonId`, `SeriesName`, `EpisodeId` | text | Episode context (`EpisodeId` is null for movies) |
| `PlaybackDuration` | bigint | **Seconds actually played** (pauses excluded; ActivityMonitor.js L37-L50, L100-L118) |
| `ActivityDateInserted` | timestamp (knex default → timestamptz **(inferred)**) | For live rows, the **time of the last flush or stop** (set to "now" at stop/merge, L114, L345), not the start. Plugin-imported rows carry the plugin `DateCreated` (start + ~20 s) |
| `PlayMethod` | text | `DirectPlay`, `DirectStream`, `Transcode` (from `PlayState.PlayMethod`) |
| `MediaStreams` | json | Jellyfin `MediaStreams` array |
| `TranscodingInfo` | json | Jellyfin `TranscodingInfo` (includes `TranscodeReasons`) |
| `PlayState` | json | Jellyfin `PlayState` (`PositionTicks`, `IsPaused`, `PlayMethod`, ...) |
| `OriginalContainer` | text | — |
| `RemoteEndPoint` | text | Client IP |
| `ServerId` | text | Media server id (used by Jellystat v2 to match the server on restore) |
| `imported` | boolean | true = came from Playback Reporting import |

Semantics to replicate or undo:

- Start time is not stored. Derive it as `ActivityDateInserted - PlaybackDuration` **(inferred; inaccurate if paused)**.
- There is no end position except inside `PlayState.PositionTicks` (ticks = 100 ns) on rows that have it. The Tracearr docs: "Jellystat records how long a play ran, not where it stopped."
- Rows are **pre-merged**. Plays of the same user, item, and episode within `NEW_WATCH_EVENT_THRESHOLD_HOURS` (default 1 h) are summed into one row when progress ≤ 80% and the sum fits the runtime (ActivityMonitor.js L295-L350).
- `RunTimeTicks` lives in `jf_library_items` / `jf_library_episodes`.

### b.3 Supporting tables

| Table | Columns | Notes |
|---|---|---|
| `jf_playback_reporting_plugin_data` | `rowid` bigint PK, `DateCreated` timestamptz, `UserId`, `ItemId`, `ItemType`, `ItemName`, `PlaybackMethod`, `ClientName`, `DeviceName` text, `PlayDuration` bigint | Migration 028: a raw copy of the plugin table |
| `jf_users` | `Id`, `Name`, `PrimaryImageTag`, `LastLoginDate` (tz), `LastActivityDate` (tz), `IsAdministrator` | — |
| `jf_library_items` | `Id`, `Name`, `ServerId`, `PremiereDate`, `DateCreated`, `EndDate`, `CommunityRating`, `RunTimeTicks`, `ProductionYear`, `IsFolder`, `Type`, `Status`, image tags, `ParentId`, `PrimaryImageHash`, `archived`, `Genres` | — |
| `jf_library_episodes` | `Id`, `EpisodeId`, `Name`, `ServerId`, `PremiereDate`, `DateCreated`, `OfficialRating`, `CommunityRating`, `RunTimeTicks`, `ProductionYear`, `IndexNumber`, `ParentIndexNumber`, `Type`, parent image fields, `SeriesId`, `SeasonId`, `SeasonName`, `SeriesName`, `PrimaryImageHash`, `archived` | `Id` = episode id + season id concatenated; `EpisodeId` = real item id (model L28-L29) |
| `jf_library_seasons`, `jf_libraries`, `jf_item_info` (`Id`, `Path`, `Name`, `Size`, `Bitrate`, `MediaStreams`, `Type`) | — | Metadata only |

Jellystat also exposes these through PostgreSQL directly (`jfstat` DB by default). The same columns apply. A view `jf_playback_activity_with_metadata` exists (migration 079).

### b.4 Example (fake, JSONL)

```text
{"type":"table","table":"jf_playback_activity"}
{"type":"row","table":"jf_playback_activity","data":{"Id":"0b7c1e9e-2f6a-4c55-9d3e-1a2b3c4d5e6f","IsPaused":false,"UserId":"5d1e0c2b9a8f4e7d8c6b5a4f3e2d1c0b","UserName":"alice","Client":"Jellyfin Web","DeviceName":"Firefox","DeviceId":"TW96aWxsYS8xMjM0","ApplicationVersion":"10.11.0","NowPlayingItemId":"a1b2c3d4e5f60718293a4b5c6d7e8f90","NowPlayingItemName":"Pilot","EpisodeId":"0f1e2d3c4b5a69788796a5b4c3d2e1f0","SeasonId":"1234567890abcdef1234567890abcdef","SeriesName":"Example Show","PlaybackDuration":"2412","PlayMethod":"DirectPlay","ActivityDateInserted":"2026-01-02T21:00:12.000Z","MediaStreams":null,"TranscodingInfo":null,"PlayState":{"PositionTicks":24120000000,"IsPaused":false,"PlayMethod":"DirectPlay"},"OriginalContainer":"mkv","RemoteEndPoint":"198.51.100.23","ServerId":"f00dfeedf00dfeedf00dfeedf00dfeed","imported":false}}
```

### b.5 Jellystat v2

- v2 restores **v1** backups (`.jsonl` or `.json`) and imports only watch history. It matches by `ServerId` and skips rows without one ("Migrating from v1", https://github.com/JellyStat/Jellystat#migrating-from-v1).
- v2's own backup format is **unverified**. It lives in `JellyStat/JellyStat-API-Core` and was not examined.

---

## c) Playback Reporting plugins

### c.1 Jellyfin plugin (`jellyfin-plugin-playbackreporting`)

- **DB:** SQLite `<Jellyfin DataPath>/playback_reporting.db` (`Data/ActivityRepository.cs` L35).
- **Table** (L87-L96). On startup, if the schema differs from `required_schema` (L70) the table is **dropped and recreated**.

```sql
PlaybackActivity (
  DateCreated DATETIME NOT NULL, UserId TEXT, ItemId TEXT, ItemType TEXT, ItemName TEXT,
  PlaybackMethod TEXT, ClientName TEXT, DeviceName TEXT, PlayDuration INT )
-- implicit SQLite rowid; plus table UserList (UserId TEXT) = ignored users
```

| Column | Meaning (source) |
|---|---|
| `DateCreated` | Text `yyyy-MM-dd HH:mm:ss.FFFFFFF` in the **server's local time, no offset**: `DateTime.Now` with Kind=Local selects the "Non-UTC default" format (`SqliteExtensions.cs` L29-L86). The time is taken **~20 s after playback start** (`StartPlaybackTimer` waits `Task.Delay(20000)`, `EventMonitorEntryPoint.cs` L181-L184). Plays that ended before then are not recorded |
| `UserId` | User GUID, 32 hex chars, no dashes (`ToString("N")`) |
| `ItemId` | Item GUID, `N` format |
| `ItemType` | `e.MediaInfo.Type` (for example `Movie`, `Episode`, `Audio`) |
| `ItemName` | Episodes are `"<Series> - sNNeNN - <Episode>"`; audio includes artist (`GetItemName`, L299+) |
| `PlaybackMethod` | `DirectPlay`, `DirectStream`, `Transcode`, or `na`. A transcode appends `" (v:<codec or direct> a:<codec or direct>)"` (L210-L230) |
| `ClientName`, `DeviceName` | From the playback event |
| `PlayDuration` | **Seconds actually playing**: sums START/UNPAUSE → PAUSE/STOP intervals (`PlaybackTracker.CalculateDuration`, L85-L136). Updated every ~20 s and at stop |

- **No pause duration, no IP, no codec or bitrate** in the Jellyfin plugin. The Tracearr docs agree.
- **Uniqueness:** the effective natural key is `(DateCreated, UserId, ItemId)`. Both the updater (`update ... where DateCreated = @DateCreated and UserId = @UserId and ItemId = @ItemId`) and the TSV import de-dup (L266) use it.
- **TSV backup/export** (`ExportRawData`, L313-L333):
  - `SELECT * FROM PlaybackActivity ORDER BY DateCreated`.
  - Each row's values are joined with `\t` and lines end with the platform newline. **No header row; rowid not included**.
  - 9 columns in table order.
  - Files are named `PlaybackReportingBackup-yyyyMMdd-HHmmss.tsv` (`BackupManager.cs` L64).
  - Import (`ImportRawData`, L234-L310) **skips lines that do not have exactly 9 fields**.
  - **Caveat:** values are not escaped, so a tab or newline inside `ItemName` or `DeviceName` corrupts the line.
- **HTTP API** (`Api/PlaybackReportingActivityController.cs`, route prefix `user_usage_stats`, requires elevation):
  - `GET save_backup`
  - `GET load_backup?backupFilePath=`
  - `POST submit_custom_query` with body `{"CustomQueryString":"SELECT ...","ReplaceUserId":false}`. It returns `{"colums":[...],"results":[[...]],"message":""}`; note the misspelled `colums` key. This is how Jellystat and Tracearr read the table remotely.
  - Report endpoints: `PlayActivity`, `HourlyReport`, `{breakdownType}/BreakdownReport`, `DurationHistogramReport`, `GetTvShowsReport`, `MoviesReport`.
- **Retention:** a "Trim Db" task deletes rows older than the Max Data Age setting (Tracearr docs; `TaskCleanDb.cs` exists, **setting default unverified**).
- **Known issue:** on Jellyfin 10.11.9+, an old plugin build returns HTTP 500 on the custom-query check, and reinstalling fixes it (Tracearr docs import page / FAQ).

Example TSV line (fake; `→` = tab):

```text
2026-01-02 20:15:42.1234567→5d1e0c2b9a8f4e7d8c6b5a4f3e2d1c0b→0f1e2d3c4b5a69788796a5b4c3d2e1f0→Episode→Example Show - s01e01 - Pilot→Transcode (v:h264 a:direct)→Jellyfin Web→Firefox→2412
```

### c.2 Emby plugin (`faush01/playback_reporting`)

- Source state: the public source was last committed 2025-06-04 and has no GitHub releases. Emby distributes the plugin through its own catalog. **That the catalog build equals this source is unverified.**
- **Table** (`Data/ActivityRepository.cs` L206-L219):

```sql
PlaybackActivity (
  DateCreated DATETIME NOT NULL, UserId TEXT, ItemId TEXT, ItemType TEXT, ItemName TEXT,
  PlaybackMethod TEXT, ClientName TEXT, DeviceName TEXT, PlayDuration INT,
  PauseDuration INT, RemoteAddress TEXT, TranscodeReasons TEXT )
```

| Column | Meaning (source) |
|---|---|
| `DateCreated` | Same `yyyy-MM-dd HH:mm:ss.FFFFFFF` local-time text; `DateTime.Now` when the tracker first sees the session (`EventMonitorEntryPoint.cs` L263) |
| `UserId`, `ItemId` | Emby ids as strings (`session.UserId`, `NowPlayingItem.Id`) |
| `ItemType` | `NowPlayingItem.Type` |
| `ItemName` | `"<Series> - sNNeNN - <Episode>"` for episodes |
| `PlaybackMethod` | Same convention as Jellyfin, including the `" (v:.. a:..)"` suffix (L280-L306) |
| `PlayDuration` | Seconds of **wall-clock time since first seen, including pauses**: `now - Date` (L169-L170, L193-L194). **This differs from Jellyfin** |
| `PauseDuration` | Seconds paused, accumulated across pause intervals (L156-L167, L197-L202) |
| `RemoteAddress` | `session.RemoteEndPoint` (client IP) |
| `TranscodeReasons` | Space-joined, sorted `TranscodingInfo.TranscodeReasons` names (L248-L259) |

- **Active play time** = `PlayDuration - PauseDuration` **(inferred from the two definitions above)**.
- The tracker key is `deviceId|userId|itemId|playMethod` (L233). A play-method change mid-play therefore starts a new row.
- **TSV backup/export:** `ExportRawData` (L552-L575) writes `SELECT *`, so **12 columns** per line: tab-separated, no header, file `PlaybackReportingBackup-yyyyMMdd-HHmmss.tsv` (`BackupManager.cs` L61).
- **TSV import:** `ImportRawData` (L470-L550) needs **≥ 10** fields. It reads fields 0-9 plus an optional field 10 (`RemoteAddress`) and **ignores `TranscodeReasons`**.
- **Bug in source:** in the import loop, a duplicate row hits `break`, which exits the whole read loop. Importing a TSV that overlaps existing data stops at the first duplicate (L512-L518). Waywatch should not rely on the plugin's own re-import behaviour.
- **HTTP API** (`Api/UserActivityAPI.cs`, admin only; Emby paths are under `/emby/`):
  - `POST /user_usage_stats/submit_custom_query` with `{CustomQueryString, ReplaceUserId}`. It returns the same `colums` / `results` / `message` keys.
  - `GET /user_usage_stats/load_backup?backupfile=`
  - `POST /user_usage_stats/import_backup` (raw TSV body).

Example TSV line (fake):

```text
2026-01-02 20:15:22.5→9f8e7d6c5b4a39281706f5e4d3c2b1a0→123456→Movie→Example Movie→Transcode (v:hevc a:direct)→Emby Theater→Office PC→6120→420→198.51.100.42→ContainerNotSupported VideoCodecNotSupported
```

### c.3 Importer rules common to both plugins

- **Timezone:** timestamps are **server-local without an offset**. The importer must ask the user for the media server host's timezone. Tracearr exposes a "Server Timezone" option and warns that every session shifts otherwise.
- **Accuracy:** `DateCreated` is ~start (Emby) or start + 20 s (Jellyfin). There is no stop time or end position. Derive stop as `DateCreated + PlayDuration` (+ `PauseDuration` on Emby) **(inferred)**. "Watched" can only be estimated from play time ÷ runtime.
- **Episode linkage:** only the episode `ItemId` plus the formatted name. Series and season must come from the live server API, and they are lost if the item has since been deleted.

---

## d) EmbyStat

- **No export of any kind.** We found no export, CSV, or backup code in controllers or the React client (grep of `EmbyStat.Controllers`, `EmbyStat.Web/ClientApp/src`).
- The DB is an EF Core SQLite file (`EmbyStat.Hosts.Cmd/Startup.cs` L129). EmbyStat does not log play sessions at all: the only watch data is `MediaServerUserView {UserId, MediaType, MediaId, PlayCount, LastPlayedDate}` (`EmbyStat.Common/Models/Entities/MediaServerUserView.cs`), a mirror of the server's own play state.
- **Recommendation:** do not build an EmbyStat importer. Read play state directly from Emby or Jellyfin instead.

---

## e) Tracearr

- **No documented export or interchange format exists.**
  - Backups are "`pg_dump` custom-format dumps packaged as zip files with metadata" and restore only into Tracearr itself; they need TimescaleDB superuser for `timescaledb_pre_restore()` (docs: https://docs.tracearr.com/configuration/backup).
  - The only portable, documented exports are **automation share codes**, which are not history.
- **Closest usable source:** the key-authenticated public REST API `GET /api/v1/public/history` (paged), documented at https://docs.tracearr.com/api and on each instance at `/api-docs`.
  - Query params (from `apps/server/src/routes/public.ts` L630-L640): `page`, `pageSize`, `serverId`, `state` (`playing`, `paused`, `stopped`), `mediaType` (`movie`, `episode`, `track`, `live`, `photo`, `trailer`, `unknown`), `startDate`, `endDate`, `timezone`.
  - Rows are **grouped plays** (by `reference_id`). Fields include:
    - ids and server: `id`, `serverId`, `serverName`, `state`
    - item: `mediaType`, `mediaTitle`, `showTitle`, `seasonNumber`, `episodeNumber`, `year`, `artistName`, `albumName`, `trackNumber`, `discNumber`
    - time and progress: `durationMs`, `progressMs`, `totalDurationMs`, `startedAt`/`stoppedAt` (ISO-8601), `watched`, `segmentCount`
    - client: `device`, `player`, `product`, `platform`
    - stream: `isTranscode`, `videoDecision`, `audioDecision`, `bitrate`, `source*` and `stream*` codec fields, `transcodeInfo`, `subtitleInfo`
    - user: `user {id, username, thumbUrl, avatarUrl}`, `profile`
  - This is a live API, not a versioned export format. Treat it as **unstable/unverified for long-term import**. v2 of the public API also has a `history` route (`routes/publicV2/history.ts`, not examined).

---

## f) Bonus: Silo native playback history (secondary source)

Waywatch targets Silo, so this is noted here. Tracearr imports Silo history from Silo's own API, not from a file. The shape below comes from **Tracearr's client types** (`apps/server/src/services/mediaServer/silo/types.ts` L190-L222; `client.ts` L336-L346). It is **not verified against Silo's own documentation**.

- **Endpoint:** `GET /api/v2/admin/playback-history?limit=&ended_after=<ISO>&cursor=`
  - Bearer API key.
  - Response: `{ items: [...], page: { has_more, next_cursor } }`.
  - Only finished plays (docs import page: "Silo's history lists only finished plays").
- **Row fields:**
  - ids: `session_id`, `user_id`, `username`, `profile_id`, `profile_name`
  - item: `media_item_id`, `media_file_id`, `media_title`, `media_type`, `series_title`, `season_number`, `episode_number`
  - time: `started_at`, `ended_at`
  - position and duration: `end_position_seconds` ("where the play ended, not how long it was watched"), `duration_seconds`, `played_seconds` (null when unmeasured), `paused_seconds`
  - client: `client_ip`, `device_id`, `device_platform`, `client_name`
  - decisions: `video_decision`, `audio_decision`
- A third-party Silo plugin README (https://github.com/Brady3035/silo-plugin-playback-reporting) names the same endpoint. It says client and local/remote data are recorded "for plays since late October 2026".

---

## Importer design checklist (derived)

1. Store per-row **provenance** (`source`, `source_row_id`, `imported_at`) and an idempotency key:

   | Source | Idempotency key |
   |---|---|
   | Tautulli | `session_history.id` |
   | Jellystat | `Id` |
   | Plugins | `(DateCreated, UserId, ItemId)` + server |
   | Silo | `session_id` |

2. Normalize to Waywatch segments: `started_at`, `stopped_at`, `played_seconds`, `paused_seconds`, `end_position_ms` (nullable), `runtime_ms` (nullable). Keep nulls when a source does not record a field. Never synthesize positions.
3. Convert units per source:

   | Source | Units |
   |---|---|
   | Tautulli | s / ms |
   | Jellystat | s, ISO UTC |
   | Plugins | local text time + user-supplied TZ |
   | Emby plugin | `PlayDuration` includes pauses |

4. Re-derive grouping and watched with Waywatch's own rules after import, but keep the source's `reference_id` for audit.
5. Strip secrets and PII on import (Tautulli `user_token`, `server_token`, `email`).
