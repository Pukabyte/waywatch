# Per-item library listing: sources for the adapters

Researched 2026-12-16 for `providers.LibraryItemLister` (see
[library.md](../library.md)). Every endpoint, parameter and field below was
read from the published API description named in each section. No live
server was queried. Anything that a published description does not settle
is marked **UNVERIFIED**.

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
    and `MediaStreams`. An item with several versions has several media
    sources; Waywatch adds their sizes and takes format details from the
    first.
  - `BaseItemPerson.Type` is a `PersonKind`; only `Actor` entries are kept
    (at most 20).
  - Dynamic range comes from the default video stream's `VideoRangeType`,
    as for live sessions (§5.6).
- **Paging:** offset paging over a changing library can skip or repeat
  items (§9.4). Waywatch de-duplicates by id and only marks an item removed
  after it was missing from two complete passes in a row.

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
  `ItemId` (or `Id`). Using it as `ParentId` is **UNVERIFIED** (emby-api.md
  §9).
- **Items:** `GET /emby/Items` with `ParentId`, `Recursive=true`,
  `IncludeItemTypes`, `Fields=DateCreated,Genres,MediaSources,MediaStreams,People,ProviderIds`,
  `SortBy=DateCreated,SortName`, `SortOrder=Ascending`, `StartIndex`, `Limit`,
  `EnableImages=false`, `EnableUserData=false`.
  - The spec has no `EnableTotalRecordCount` and no `ExcludeLocationTypes`
    parameter, so virtual items are dropped after reading
    (`LocationType` = `Virtual`).
  - The documented `Fields` list does not name `MediaSources`
    (**UNVERIFIED** that it is honoured); `BaseItemDto` also has top-level
    `Size`, `Bitrate` and `Container`, which are used when no media source
    is returned.
- **Response:** `QueryResult_BaseItemDto` `{Items, TotalRecordCount}`.
  `MediaSourceInfo` has `Size`, `Bitrate`, `Container`; `BaseItemPerson.Type`
  is a `PersonType` (`Actor`, …); `ProviderIds` is a string map.

**UNVERIFIED:** whether an API key (without a user id) may call `/Items`
across all libraries (the same question as for recently added), and
whether sizes are filled in for every item.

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

Not implemented here. [library.md](../library.md#implementing-the-interface)
describes what an adapter must provide.
