# Jellyfin test fixtures

The fixtures listed in the table below are **SYNTHESIZED**. They were written by hand from the Jellyfin 12.4.0 OpenAPI schema and server source, not captured from a live server. All IDs, names, IPs, paths and tags in them are fake. See `docs/research/jellyfin-api.md` for the sources.

Files named `live_*.json` were **captured** from a Jellyfin 12.4.0 test server with a generated test library (see `docs/research/live-verification.md`). Host names, server IDs and addresses were replaced, and item and user IDs are those of the throwaway test server. They are used by `live_test.go`. `live_library_items.json` (`GET /Items` for the Movies library, 2026-12-18) has its file paths moved under `/media`.

Each DTO fixture was machine-checked against `jellyfin-openapi-stable.json` (12.4.0): property names, types, enum values, 32-hex "N" Guids and UTC date format.

| File | Endpoint | Schema |
|---|---|---|
| `system_info_public.json` | `GET /System/Info/Public` | `PublicSystemInfo` |
| `system_info.json` | `GET /System/Info` | `SystemInfo` |
| `sessions.json` | `GET /Sessions` | `SessionInfoDto[]`: one DirectPlay movie, one Transcode episode (4K HDR10 HEVC to 1080p H.264), and Waywatch's own idle API-key session (`UserId` all zeros) |
| `users.json` | `GET /Users` | `UserDto[]`: admin, normal user, disabled user |
| `activity_log_entries.json` | `GET /System/ActivityLog/Entries` | `ActivityLogEntryQueryResult` |
| `playback_reporting_query.json` | `POST /user_usage_stats/submit_custom_query` (plugin) | The plugin's ad-hoc dictionary. `colums` is misspelled in the real plugin, and all cells are strings. `DateCreated` is server-local time (the fixture assumes UTC-8, consistent with the activity-log fixture). |
| `library_items.json` | `GET /Items?parentId=…&fields=DateCreated,Genres,MediaSources,MediaStreams,People,ProviderIds` | `BaseItemDtoQueryResult`: a movie with two media sources (4K Dolby Vision HEVC and 1080p H.264), a series, and an episode without a reported size |

The fixtures follow the server's serializer conventions:

- Null properties are omitted.
- Guids are 32 lowercase hex characters with no dashes.
- `TranscodeReasons` is a string array ordered by flag bit value.
- `HardwareAccelerationType` is lowercase.

Real `NowPlayingItem` objects carry more `BaseItemDto` fields than shown here (for example `ImageBlurHashes`, `ExternalUrls`, `Taglines`, `Studios`, `Chapters`).
