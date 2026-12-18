# Per-item library listing: sources for the adapters

Researched 2026-12-16 for `providers.LibraryItemLister` (see
[library.md](../library.md)). Every endpoint, parameter and field below was
read from the published API description named in each section. No live
server was queried. Anything that a published description does not settle
is marked **UNVERIFIED**.

> [!note] Checked live on 2026-12-18
> The Jellyfin and Emby listings were run against Jellyfin 12.4.0, Jellyfin
> 10.11.11 and Emby 4.10.3.0 with a small generated library (movies, an
> episodic show and a music track); see
> [live-verification.md](live-verification.md#second-run-2026-12-18). Two
> Jellyfin details found there are described below. Silo and Plex are still
> unverified.

The adapters list each library page by page and map every item to
`providers.LibraryItem`: id, type, title, series or album, season and
episode numbers, year, the server's "added" date, run time, container,
video codec, width and height, dynamic range, audio codecs, bitrate, file
size, genres, actors and IMDb/TMDb/TVDb ids. Nothing is written to the
servers.

## Jellyfin

Sources: the OpenAPI specs at <https://api.jellyfin.org/openapi/>,
`jellyfin-openapi-stable.json` (`info.version` 12.4.0) and
`jellyfin-openapi-10.10.7.json`. Both contain every parameter and field
used here. Background: [jellyfin-api.md](jellyfin-api.md) §9.2 and §9.4.

- **Libraries:** `GET /Library/VirtualFolders` gives `ItemId` and
  `CollectionType` per library. The adapter picks the item types to list
  from `CollectionType`: `movies` → `Movie`; `tvshows` → `Series,Episode`;
  `music` → `Audio`; `musicvideos` → `MusicVideo`; `homevideos` → `Video`;
  `books` → `AudioBook,Book`; mixed or empty → all of them. Box sets,
  playlists and live TV are not listed (their items belong to other
  libraries or are not files).
- **Items:** `GET /Items` (ItemsController `GetItems`) with
  - `parentId` = the library `ItemId`, `recursive=true`, `includeItemTypes`;
  - `fields=DateCreated,Genres,MediaSources,MediaStreams,People,ProviderIds`
    (`ItemFields`; `DateCreated` is only returned when requested, and `Path`
    is deliberately not requested);
  - `excludeLocationTypes=Virtual` (missing episodes are metadata only);
  - `sortBy=DateCreated,SortName`, `sortOrder=Ascending`;
  - `startIndex`, `limit` (at most 200 per page);
  - `enableTotalRecordCount` only on the first page; `enableImages=false`
    and `enableUserData=false` to keep responses small.
- **Response:** `BaseItemDtoQueryResult` `{Items, TotalRecordCount, StartIndex}`.
  Fields read from `BaseItemDto`: `Id`, `Name`, `Type` (`BaseItemKind`),
  `SeriesId`, `SeriesName`, `AlbumId`, `Album`, `ParentIndexNumber`,
  `IndexNumber`, `ProductionYear`, `RunTimeTicks`, `Container`,
  `DateCreated`, `MediaStreams`, `MediaSources`, `Genres`, `People`,
  `ProviderIds`, `LocationType`.
  - `MediaSourceInfo` has `Size` (int64), `Bitrate` (int32), `Container`
    and `MediaStreams`. The container is taken from the first media source:
    for an MP4, Jellyfin 12.4 and 10.11 report the item's own `Container`
    as ffprobe's list `mov,mp4,m4a,3gp,3g2,mj2` and the source's as `mp4`. An item with several versions has several media
    sources; Waywatch adds their sizes and takes format details from the
    first.
  - `BaseItemPerson.Type` is a `PersonKind`; only `Actor` entries are kept
    (at most 20).
  - Dynamic range comes from the default video stream's `VideoRangeType`,
    as for live sessions (§5.6).
- **Paging:** offset paging over a changing library can skip or repeat
  items (§9.4). Waywatch de-duplicates by id and only marks an item removed
  after it was missing from two complete passes in a row.

**Totals.** `TotalRecordCount` is read from the first page only. With
`enableTotalRecordCount=false`, Jellyfin 12.4.0 still sends it, set to the
number of items on that page; 10.11.11 sends the full count on every page.

**UNVERIFIED:** how long a page of 200 items with media sources takes on a
very large library, and whether `TotalRecordCount` stays exact while the
library changes.

## Emby

Sources: the OpenAPI description in the official SDK repository,
MediaBrowser/Emby.SDK, `Resources/OpenApi/openapi_v3.json`
(`info.version` 4.10.2.0), and the REST reference at
<https://dev.emby.media/reference/RestAPI/ItemsService/getItems.html>.
Background: [emby-api.md](emby-api.md) §9.

- **Libraries:** `GET /emby/Library/VirtualFolders/Query`; the library id is
  `ItemId` (or `Id`). It works as `ParentId` (Emby 4.10.3.0).
- **Items:** `GET /emby/Items` with `ParentId`, `Recursive=true`,
  `IncludeItemTypes`, `Fields=DateCreated,Genres,MediaSources,MediaStreams,People,ProviderIds`,
  `SortBy=DateCreated,SortName`, `SortOrder=Ascending`, `StartIndex`, `Limit`,
  `EnableImages=false`, `EnableUserData=false`.
  - The spec has no `EnableTotalRecordCount` and no `ExcludeLocationTypes`
    parameter, so virtual items are dropped after reading
    (`LocationType` = `Virtual`).
  - The documented `Fields` list does not name `MediaSources`, but Emby
    4.10.3.0 honoured it. `BaseItemDto` also has top-level `Size`, `Bitrate`
    and `Container`, which are used when no media source is returned; 4.10.3
    filled in both.
- **Response:** `QueryResult_BaseItemDto` `{Items, TotalRecordCount}`.
  `MediaSourceInfo` has `Size`, `Bitrate`, `Container`; `BaseItemPerson.Type`
  is a `PersonType` (`Actor`, …); `ProviderIds` is a string map.

An API key without a user id may call `/Items` (Emby 4.10.3.0), and every
file in the test library had a size. **UNVERIFIED:** sizes for items whose
files Emby has not probed (for example a library scanned without media
analysis), and Emby 4.8 or 4.9.

## Silo

Source: the Silo server repository (Silo-Server/silo-server) at commit
`8e36c6bc`, `contracts/api/v2/openapi.json`, operation
`listAdminCatalogItems`. The repository is AGPL licensed; it was read, and
nothing was copied. Background: [silo-api.md](silo-api.md) §3.5 and §3.6.

- **Items:** `GET /api/v2/admin/catalog/items`, in the
  `admin:monitor:read` scope. Query parameters used: `limit` (at most 200),
  `cursor`, `library_id` (optional; Waywatch lists every library at once
  when the key cannot list libraries) and `include_people`.
  - `include_people` is only sent when `GET /api/v2/admin/catalog/capabilities`
    reports `item_metadata`.
  - Paging is cursor based: `{has_more, next_cursor}`.
- **Rows (`AdminCatalogItem`):** `content_id`, `type` (movie, series,
  episode), `title`, `year`, `added_at`, `library_ids`, `series_id`,
  `series_title`, `season_number`, `episode_number`, `genres` (absent for
  episodes), `cast` (`CastCredit` `name`, `character`, `order`), `imdb_id`,
  `tmdb_id`, `tvdb_id` and `versions`.
- **Versions (`AdminCatalogItemVersion`):** `container`, `codec_video`,
  `codec_audio`, `resolution` (for example `2160p`), `dynamic_range`
  (`sdr`, `hdr10`, `hdr10_plus`, `hlg`, `dolby_vision`, `hdr_unknown`),
  `bitrate_kbps`, `file_size`. Waywatch adds the sizes of all versions and
  takes format details from the first.
- Silo reports no run time and no video width; those stay unknown.

**UNVERIFIED:** the order of rows across pages while items are added
(Waywatch relies only on the cursor), and whether `file_size` is always
present.

## Plex

Source: the Plex Media Server API reference at
<https://developer.plex.tv/pms/> (OpenAPI 3.1, API version 1.2.5, PMS
1.43.6 and later); see also [plex-api.md](plex-api.md).

- **Section type:** `GET /library/sections/all`, `Directory{key, type}`.
  The library id is the section `key`. A key that is no longer listed is
  reported as not found.
- **Listing:** `GET /library/sections/{sectionId}/all` with the media query
  `type=<n>`: movie sections `1`; show sections `2` (shows, as series) and
  then `4` (episodes); music sections `10` (tracks). Photo and other
  sections have nothing to track. Rows of other types (seasons, podcasts)
  are skipped.
- **Paging:** `X-Plex-Container-Start` and `X-Plex-Container-Size`, sent as
  query arguments (the reference allows every `X-Plex-*` header as a query
  argument). The reference says a response may be shorter than requested,
  so Waywatch continues until `totalSize` is reached, or, without a
  `totalSize`, until a short page. Page size: the caller's hint, at most 200.
  The cursor is `v1:<types>:<phase>:<offset>` (for example `v1:2,4:1:400`).
  The first page's `Total` is the listed type's `totalSize` plus a
  size-0 count of each later type.
- **`excludeFields=file`** (reference, *Response Customization*) asks Plex
  to leave out `Part.file`, the file path on the server. The reference calls
  these arguments requests, not guarantees; the adapter never reads the
  field either way.
- **Fields:** `ratingKey` (the same id live sessions report), `type`,
  `subtype`, `title`, `year`, `addedAt` (epoch seconds), `duration` (ms),
  `grandparentRatingKey`/`grandparentTitle` (an episode's series),
  `parentRatingKey`/`parentTitle` (a track's album), `parentIndex` and
  `index` (season and episode numbers); first `Media`: `container`,
  `videoCodec`, `audioCodec`, `width`, `height`, `bitrate` (kbps, multiplied
  by 1000); `Part.size` (bytes) summed over every version; `Stream`
  (`streamType` 1 video, 2 audio) for distinct audio codecs and the video
  `colorTrc`; `Genre[].tag`; `Role[].tag` (first 20); `Guid[].id` of the form
  `imdb://tt…`, `tmdb://…`, `tvdb://…` (the form is documented in the
  reference's metadata provider section; other schemes such as `plex://`
  are ignored).
- **Dynamic range** follows the session mapping: `colorTrc` `smpte2084` →
  HDR10, `arib-std-b67` → HLG, BT.709/BT.601-family values → SDR. Dolby
  Vision and HDR10+ cannot be told apart from HDR10 with the documented
  fields, so a Dolby Vision file with a PQ base layer reads as HDR10.

**UNVERIFIED:** whether section listings include `Stream` and `Guid`
elements (the reference's section listing example has `Media`, `Part`,
`Genre` and `Role` but no streams or `Guid`; without them HDR and external
ids stay unknown, and the adapter does not send undocumented arguments to
ask for them); the default order of a section listing while items are
added (the caller tolerates skipped or repeated items); every response
shape against a live server.
