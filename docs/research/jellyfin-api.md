# Jellyfin server API: reference for the Waywatch provider adapter

Researched 2026-12-14 for Waywatch's Jellyfin provider (live sessions, history, users, libraries, diagnostics).

**Method.** Every endpoint, field and enum value below was checked against at least one primary source:

- The **OpenAPI specs** published at <https://api.jellyfin.org/openapi/>. "Stable spec" means `jellyfin-openapi-stable.json` (`info.version` = `12.4.0`). Older specs were diffed from `https://api.jellyfin.org/openapi/stable/jellyfin-openapi-<ver>.json` for 10.9.11, 10.10.7, 10.11.11 and 12.0.
- The **server source** at tag `v12.4` (commit `83d0d0e`, 2026-10-26). Paths such as `Jellyfin.Api/Controllers/SessionController.cs` are relative to <https://github.com/jellyfin/jellyfin/blob/v12.4/>. Files at older tags were read from `raw.githubusercontent.com/jellyfin/jellyfin/<tag>/...`.
- The **GitHub releases API** for jellyfin/jellyfin, including the v12.0 release notes.
- **jellyfin-plugin-playbackreporting** at commit `814e507` (2026-09-07, plugin version 19), plus the official plugin manifest at <https://repo.jellyfin.org/files/plugin/manifest.json>.

Anything I could not confirm against a source is marked **UNVERIFIED**. Anything I worked out by reading code but did not run against a live server is marked **(inferred from source)**. No live Jellyfin server was queried for this research. A later run against Jellyfin 12.4.0 is recorded in [live-verification.md](live-verification.md). It found that the `Container` of an MP4 is ffprobe's comma-separated demuxer list, and that the Playback Reporting plugin can answer "database is locked" right after a play stops. A second run on 2026-12-18 covered library listing and account enable/disable on 12.4.0 and 10.11.11 (section 14).

---

## 0. TL;DR for the adapter author

1. **Authenticate with a dashboard API key** sent as `Authorization: MediaBrowser Token="<key>"`. That header works on every version from 10.10 to 12.4. `X-Emby-Token`, `X-MediaBrowser-Token`, `X-Emby-Authorization`, the `Emby` scheme and `?api_key=` are **disabled by default since 12.0**. `?ApiKey=` still works everywhere.
2. **API keys are treated as administrators.** They pass every `RequiresElevation` endpoint, see every user's sessions, receive `HardwareAccelerationType`, and can control any session.
3. **Live sessions:** poll `GET /Sessions?activeWithinSeconds=N` and/or open a WebSocket. Send `{"MessageType":"SessionsStart","Data":"0,1500"}` and you get pushed `Sessions` messages. **The server does not send a snapshot when you subscribe**, so fetch `GET /Sessions` first. **There are no `PlaybackStart` or `PlaybackStopped` WebSocket messages**: derive start and stop by diffing `NowPlayingItem` across `Sessions` pushes.
4. **The WebSocket needs keepalives.** Send `{"MessageType":"KeepAlive"}` roughly every 30 s. The server drops sockets that have been silent for 60 s.
5. **An API-key WebSocket does not receive user-targeted events** (`LibraryChanged`, `UserDataChanged`, `ScheduledTaskEnded`, `UserUpdated`). It does receive the subscription feeds (`Sessions`, `ScheduledTasksInfo`, `ActivityLogEntry`) and server-wide messages.
6. **History import:** the core Activity Log holds only start/stop events. It has no duration, play method or client, and is kept for 30 days by default. The **Playback Reporting plugin** has richer rows (`PlayDuration`, `PlaybackMethod`, `ClientName`) via `POST /user_usage_stats/submit_custom_query`, which needs admin rights and runs arbitrary SQL. Its `DateCreated` is **server-local time without an offset**.
7. **Version targets:** the current stable release is **12.4** (2026-10-26). Recommended minimum: **10.11.0**. 10.10.7 works only with polling (details in §1).

---

## 1. Versions

| Release | Published (GitHub API) | Notes |
|---|---|---|
| v12.4 | 2026-10-26 | Current stable. The spec reports `12.4.0`. |
| v12.3 / 12.2 / 12.1 | 2026-10-23 / 10-05 / 09-15 | Bugfix releases |
| v12.0 | 2026-09-08 | Major release: new version scheme, .NET 10, auth and route breaking changes |
| v10.11.11 | 2026-06-06 | Last 10.11.x release |
| v10.11.0 | 2025-10-20 | |
| v10.10.7 | 2025-04-05 | |

- **The version scheme changed.** The 12.0 release notes list "Switch to new version scheme [PR #16758]", so 10.11 was followed directly by 12.0. The server reports `Version` as `ApplicationVersion.ToString(3)`, for example `"12.4.0"` or `"10.11.11"` (`Emby.Server.Implementations/ApplicationHost.cs:170`; `SharedVersion.cs` = `12.4.0`). Parse it as a semver-like triple and do not assume a leading `10.`.
- **Upgrade path.** The 12.0 notes say: "Direct upgrades from 10.10.7 and 10.11.x to 12.0 are supported … Users running releases older than 10.10.7 are strongly encouraged to upgrade to 10.10.7 before migrating."

**Recommended minimum: 10.11.0. Primary target: 12.x.** Reasons:

- 10.10.0 introduced `SessionInfoDto` and the lowercase `HardwareAccelerationType` enum. 10.9.x returned `SessionInfo` and a `HardwareEncodingType` enum with values such as `"AMF"` and `"NVENC"`, per the spec diff.
- **On 10.10.x an API key cannot subscribe to WebSocket session pushes** (inferred from source). In `v10.10.7/Jellyfin.Api/WebSocketListeners/SessionInfoWebSocketListener.cs`, `Start()` evaluates `AuthorizationInfo.User.HasPermission(...)` before it checks `IsApiKey`. With an API key `User` is null, so that throws. `WebSocketConnection` catches the exception and logs "Failed to process WebSocket message", and the subscription never starts. `ActivityLogWebSocketListener` has the same pattern. This was fixed by v10.11.0.
- If you support 10.10.7 at all, use REST polling only.
- 10.11 added `/System/Info/Storage` (absent from the 10.10.7 spec) and more `VideoRangeType` values (`DOVIWithEL`, `DOVIWithHDR10Plus`, `DOVIWithELHDR10Plus`, `DOVIInvalid`).

Version-sensitive behavior the adapter must handle:

| Area | 10.10.x | 10.11.x | 12.x |
|---|---|---|---|
| Legacy auth (`X-Emby-Token`, `api_key`, `X-Emby-Authorization`, `Emby` scheme) | always on | `EnableLegacyAuthorization`, default **true** | default **false**; a migration turns it off on existing installs |
| `/emby/*`, `/mediabrowser/*` route prefixes | present | present | **removed** |
| WS `SessionsStart` with an API key | breaks (null user) | works | works |
| WS `SessionsStart` with a non-admin user | rejected | allowed; filtered to the user's own sessions | same as 10.11 |
| `GET /System/ActivityLog/Entries` params | `startIndex, limit, minDate, hasUserId` | same as 10.10 | adds `maxDate, name, overview, shortOverview, type, itemId, username, severity, sortBy, sortOrder` |
| `SessionInfoDto.NowPlayingQueueFullItems` | present | present | removed (PR #16976) |
| `UserDto.HasPassword` | meaningful bool | meaningful bool | obsolete; always `true` (`MediaBrowser.Model/Dto/UserDto.cs:58-59`) |
| `MediaStream.IsOriginal`, `LocalizedLanguage`, `LocalizedOriginal` | absent | absent | present |

---

## 2. Conventions that apply to every response

Source: `src/Jellyfin.Extensions/Json/JsonDefaults.cs`, `Jellyfin.Server/Extensions/ApiServiceCollectionExtensions.cs:137-156`.

- **PascalCase property names.** `PropertyNamingPolicy = null`. A client can request camelCase with `Accept: application/json; profile="CamelCase"` (`JsonDefaults.CamelCaseMediaType`). Don't; stay on PascalCase.
- **Null properties are omitted** (`DefaultIgnoreCondition = WhenWritingNull`). Treat every nullable field as optional. Go's zero values cover this, but use pointers where you need to tell "absent" apart from "0" or "false" (for example `PositionTicks` or `Bitrate`).
- **Guids** are written as 32 lowercase hex characters with no dashes (`JsonGuidConverter` uses `ToString("N")`), for example `"8f1e2b3c4d5e6f708192a3b4c5d6e7f8"`. A non-nullable empty Guid is `"00000000000000000000000000000000"`. A nullable empty Guid is written as JSON `null` (`JsonNullableGuidConverter`). On input the server accepts any `Guid.Parse` format.
- **Enums** are serialized as their names (`JsonStringEnumConverter`). Most are PascalCase. Two exceptions are lowercase: **`HardwareAccelerationType`** (`none`, `vaapi`, …) and **`CollectionTypeOptions`** (`movies`, `tvshows`, …).
- **`[Flags]` enums are serialized as JSON string arrays** (`JsonFlagEnumConverter`). This applies to `TranscodingInfo.TranscodeReasons`. The array is ordered by ascending bit value (`Enum.GetValues`), not alphabetically.
- **DateTimes** (`JsonDateTimeConverter`): if the millisecond component is 0, the value is written as `yyyy-MM-ddTHH:mm:ss.fffffffZ` (7 fractional digits, always `Z`). Otherwise the default ISO-8601 round-trip format is used, which includes `Z` only when `DateTimeKind` is `Utc`. Database dates are read back as `Utc` (`SqliteDatabaseProvider.cs:144` calls `SetDefaultDateTimeKind(DateTimeKind.Utc)`) and in-memory session dates use `DateTime.UtcNow`, so in practice everything ends in `Z`. `time.RFC3339Nano` parses both forms. For safety, fall back to "no offset means UTC".
- Unset non-nullable dates are `DateTime.MinValue`, which serializes as `"0001-01-01T00:00:00.0000000Z"`. Example: `LastPlaybackCheckIn` on a session that has never played anything.
- **Request bodies** are bound case-insensitively by MVC, but send PascalCase anyway. **WebSocket inbound messages are case-sensitive**: they are deserialized with `JsonDefaults.Options`, which does not enable case-insensitivity. Use exactly `MessageType` and `Data`.
- **Query parameter names** are case-insensitive (ASP.NET Core).
- **Arrays in query strings** are comma-delimited, for example `fields=DateCreated,Path` (`CommaDelimitedCollectionModelBinder`). A few parameters are pipe-delimited; the spec description says "pipe delimited" for those (genres, tags, studios, …).
- **Query DateTime parameters** are parsed with `DateTimeStyles.AdjustToUniversal` (`Jellyfin.Api/ModelBinders/LegacyDateTimeModelBinder.cs:16`). Send RFC 3339 with `Z`. The legacy `yyyyMMddHHmmss` format is assumed to be UTC.
- **Ticks:** 1 tick = 100 ns, so **10,000,000 ticks = 1 second**. This is .NET `TimeSpan.TicksPerSecond` (<https://learn.microsoft.com/dotnet/api/system.timespan.tickspersecond>). It applies to `RunTimeTicks`, `PositionTicks`, `seekPositionTicks`, `TimeOfDayTicks`, `IntervalTicks` and similar fields.

---

## 3. Authentication

Source: `Jellyfin.Server.Implementations/Security/AuthorizationContext.cs` (v12.4); the same file at v10.10.7 and v10.11.11 for comparison; `Jellyfin.Api/Auth/CustomAuthenticationHandler.cs`.

### 3.1 Where the token is looked for (12.4), in order

1. The `Authorization` header with scheme **`MediaBrowser`** (case-insensitive). Its `Token` key is the token.
   - Fallbacks used **only if `EnableLegacyAuthorization` is true**: the `X-Emby-Authorization` header, and the `Emby` scheme name.
2. Only if legacy auth is on: the `X-Emby-Token` header, then the `X-MediaBrowser-Token` header.
3. The **`ApiKey` query parameter**. This always works. Because ASP.NET query keys are case-insensitive, `apikey` also matches.
4. Only if legacy auth is on: the `api_key` query parameter.

`EnableLegacyAuthorization`:

- 10.10.7: no such setting; everything is always accepted.
- 10.11.x: setting exists, default `true`.
- 12.x: default `false` (`MediaBrowser.Model/Configuration/ServerConfiguration.cs:290`), and migration `Jellyfin.Server/Migrations/Routines/20260531160000_DisableLegacyAuthorization.cs` sets it to `false` on upgrade.
- See the release notes and PR #15559 (<https://github.com/jellyfin/jellyfin/pull/15559>).

**Use this header on every version:**

```
Authorization: MediaBrowser Token="<api-key>", Client="Waywatch", Device="Waywatch", DeviceId="<stable-per-install-id>", Version="<waywatch-version>"
```

How the header parser (`GetParts`) behaves:

- The scheme is everything before the first space.
- After that comes a comma-separated list of `Key="value"` pairs. Keys are trimmed.
- **Key names are case-sensitive.** Only `Token`, `Client`, `Device`, `DeviceId` and `Version` are read.
- **Values are URL-decoded** with `WebUtility.UrlDecode`, so a literal `+` becomes a space. URL-encode any value that contains `+`, `%` or `,`.
- For an API key, `Client`/`Device`/`DeviceId`/`Version` are optional. The server fills in the following (`AuthorizationContext.cs:195-217`):
  - `Client` is **overwritten with the API key's name**, even if you send one.
  - `DeviceId` defaults to the server's `SystemId`.
  - `Device` defaults to the server name.

### 3.2 API keys

- Created in Dashboard → API Keys, or with `POST /Auth/Keys?app=<name>`. That call needs `RequiresElevation` and returns 204 with no body, so you must list the keys to find the new token.
- `GET /Auth/Keys` (`RequiresElevation`) returns `AuthenticationInfoQueryResult`. Its `Items[]` contain `Id` (int64), `AccessToken`, `DeviceId`, `AppName`, `AppVersion`, `DeviceName`, `UserId`, `IsActive`, `DateCreated`, `DateRevoked?`, `DateLastActivity`, `UserName?`.
- `DELETE /Auth/Keys/{key}` revokes a key.
- **Name the key "Waywatch"** so the session the WebSocket creates (§6.6) is identifiable.
- **API keys are administrators:**
  - `CustomAuthenticationHandler` assigns `UserRoles.Administrator` when `IsApiKey`.
  - `DefaultAuthorizationHandler` lets API keys through unconditionally ("Api keys are unrestricted").
  - `SessionManager.GetSessions` treats `isApiKey` as admin and as allowed to control others.
- An API key has **no user**. Endpoints that need one return 400 or 404 without `userId`. Examples: `GET /Users/Me` returns 400 "Token is not owned by a user"; `GET /Items/Latest` returns 404 when `userId` is missing (§9.4).

### 3.3 Policy names you will see in the spec `security` blocks

All are defined in `MediaBrowser.Common/Api/Policies.cs`.

- `DefaultAuthorization`: any authenticated user or API key. A user can be refused when connecting remotely without `EnableRemoteAccess`, or when outside their parental schedule.
- `RequiresElevation`: an administrator user or an API key.
- `FirstTimeSetupOrElevated`: admin, or unauthenticated before the startup wizard completes.
- `IgnoreParentalControl` / `FirstTimeSetupOrIgnoreParentalControl`: like `DefaultAuthorization`, but the parental schedule is skipped.

### 3.4 Rate limits

The server registers **no inbound HTTP rate limiter**. The only `RateLimit` references in the source are for outbound metadata providers (MusicBrainz, ListenBrainz) and `RateLimitExceededException` in `MediaBrowser.Common`. Account lockout (`UserPolicy.LoginAttemptsBeforeLockout`, `InvalidLoginAttemptCount`) applies only to password logins, not to API keys. Even so, be polite: Waywatch's polling is the main load source.

---

## 4. Server identity and health

### 4.1 `GET /System/Info/Public`: anonymous

Response `PublicSystemInfo` (spec; built in `Emby.Server.Implementations/SystemManager.cs:112-123`):

| Field | Type | Notes |
|---|---|---|
| `LocalAddress` | string? | e.g. `http://192.168.1.10:8096` (`GetSmartApiUrl`) |
| `ServerName` | string? | Friendly name |
| `Version` | string? | `"12.4.0"` |
| `ProductName` | string? | **`"Jellyfin Server"`**: the `AssemblyProduct` attribute (`Jellyfin.Server/Properties/AssemblyInfo.cs:13`), read via `FileVersionInfo.ProductName` (`ApplicationHost.cs:265`) |
| `OperatingSystem` | string? | **Deprecated** in the spec; `SystemManager` does not set it, so it is normally omitted |
| `Id` | string? | Server `SystemId`, 32-hex (`Emby.Server.Implementations/Devices/DeviceId.cs:91`) |
| `StartupWizardCompleted` | bool? | |

**Telling Jellyfin and Emby apart:**

- Jellyfin always sends `"ProductName": "Jellyfin Server"`.
- Emby's published OpenAPI document (<https://swagger.emby.media/openapi.json>, `info.version` 4.1.1.0) defines `PublicSystemInfo` as `LocalAddress, WanAddress, ServerName, Version, OperatingSystem, Id`. It has **no `ProductName`** and does have `WanAddress`.
- Rule: `ProductName == "Jellyfin Server"` means Jellyfin. A missing `ProductName` plus a present `WanAddress` means probably Emby.
- Also, Jellyfin reports `Version` with 3 components and Emby uses 4 (e.g. `4.8.x.x`). **UNVERIFIED** for current Emby releases, which may add `ProductName`. Check `internal/providers/emby/testdata` against a real Emby server.

**During startup and migrations** (`Jellyfin.Server/ServerSetupApp/SetupServer.cs:160-192`), a temporary server answers instead:

- `/System/Info/Public` returns the same fields with `StartupWizardCompleted:false`, serialized with `WriteAsJsonAsync` defaults. That means **camelCase** keys (inferred from source). Go's case-insensitive unmarshalling handles it.
- **Every other path** returns `503` `text/html` with a `Retry-After` header.

### 4.2 `GET /System/Info`: any authenticated caller

Policies: `FirstTimeSetupOrIgnoreParentalControl, DefaultAuthorization`. Response `SystemInfo` = all the `PublicSystemInfo` fields plus:

- `OperatingSystemDisplayName` (deprecated)
- `PackageName`
- `HasPendingRestart` (bool)
- `IsShuttingDown` (bool)
- `SupportsLibraryMonitor` (bool)
- `WebSocketPortNumber` (int32)
- `CompletedInstallations` (`InstallationInfo[]`)
- `CastReceiverApplications`
- Deprecated, though still populated by `SystemManager.cs:55-82`: `CanSelfRestart`, `CanLaunchWebBrowser`, `ProgramDataPath`, `WebPath`, `ItemsByNamePath`, `CachePath`, `LogPath`, `InternalMetadataPath`, `TranscodingTempPath`, `HasUpdateAvailable`, `EncoderLocation`, `SystemArchitecture`

Useful for health: `Version`, `HasPendingRestart`, `IsShuttingDown`.

### 4.3 Health endpoints

| Endpoint | Auth | Response |
|---|---|---|
| `GET /health` | none | ASP.NET Core health check (`Startup.cs:128`, `MapHealthChecks("/health")`). The only check is the DB context. The body is the plain-text status (`Healthy` / `Degraded` / `Unhealthy`) with HTTP 200 / 200 / 503; these are ASP.NET Core defaults (<https://learn.microsoft.com/aspnet/core/host-and-deploy/health-checks>) and **UNVERIFIED** against a live server. During startup the setup server reports `Degraded` ("Server is still starting up.") or `Unhealthy` (`SetupServer.cs:285-293`). |
| `GET` or `POST /System/Ping` | none | JSON string containing the product name, e.g. `"Jellyfin Server"` (`SystemController.cs:102-106`) |
| `GET /System/Info/Storage` | `RequiresElevation` (10.11+) | `SystemStorageDto`. Per-folder `FolderStorageDto` objects (`Path`, `FreeSpace` int64, `UsedSpace` int64, `StorageType?`, `DeviceId?`) for `ProgramDataFolder`, `WebFolder`, `ImageCacheFolder`, `CacheFolder`, `LogFolder`, `InternalMetadataFolder`, `TranscodingTempFolder`, plus `Libraries[]` (`Id`, `Name`, `Folders[]`). Good for disk-space diagnostics. |
| `GET /System/Endpoint` | `DefaultAuthorization` | `EndPointInfo` (not detailed here) |

Suggested probe order: `/System/Info/Public` (reachability, identity, version), then `/System/Info` with the key (auth check, restart flags), then `/System/Info/Storage` (10.11+).

---

## 5. Sessions (REST)

### 5.1 `GET /Sessions`

- Auth: `DefaultAuthorization` (`SessionController.cs:52-69`).
- Query parameters, all optional:
  - `controllableByUserId` (uuid)
  - `deviceId` (string)
  - `activeWithinSeconds` (int32): keeps sessions with `LastActivityDate >= UtcNow - n`; ignored when ≤ 0
- Response: `SessionInfoDto[]`.
- Filtering (`SessionManager.GetSessions`, `SessionManager.cs:2081-2180`):
  - API keys and admins see **all** sessions.
  - Other users see only sessions they belong to, plus sessions with no user.
  - **For non-admins, `TranscodingInfo.HardwareAccelerationType` is forced to `"none"`.**
- Sessions stay in memory after playback ends. They disappear on logout or when their WebSocket closes. Use `activeWithinSeconds` (for example 600) and treat `NowPlayingItem != null` as "playing".
- Session `Id` is `MD5(client + deviceId + userId)` in `"N"` format (`SessionManager.cs:481, 549`). That makes it **stable per client, device and user**, not per playback. Build your own playback-instance key, e.g. `(Session.Id, NowPlayingItem.Id, PlayState.MediaSourceId, first-seen time)`.
- A playing session that stops checking in is closed after more than 5 minutes (`CheckForIdlePlayback`, 5-minute timer, `SessionManager.cs:608, 641-660`). The optional `InactiveSessionThreshold` (minutes, default 0 = off) stops sessions that have been paused for too long.

### 5.2 `SessionInfoDto`

Source: `MediaBrowser.Model/Dto/SessionInfoDto.cs`; mapped in `SessionManager.ToSessionInfoDto` (`SessionManager.cs:1253-1286`).

| Field | Type | Notes |
|---|---|---|
| `Id` | string? | Session id (32-hex MD5) |
| `UserId` | uuid (non-null) | `"000…0"` for user-less sessions, such as Waywatch's own API-key WS session |
| `UserName` | string? | |
| `AdditionalUsers` | `SessionUserInfo[]`? | `{UserId, UserName?}` |
| `Client` | string? | App name, e.g. "Jellyfin Web" |
| `DeviceName` | string? | |
| `DeviceType` | string? | Usually absent |
| `DeviceId` | string? | |
| `ApplicationVersion` | string? | |
| `RemoteEndPoint` | string? | **IP address only, no port** (`GetNormalizedRemoteIP().ToString()`, `RequestHelpers.cs:137`) |
| `LastActivityDate` | date-time | |
| `LastPlaybackCheckIn` | date-time | `0001-01-01…Z` if the session has never played |
| `LastPausedDate` | date-time? | Set when playback pauses |
| `PlayState` | `PlayerStateInfo`? | Always present in practice (initialized in the `SessionInfo` constructor) |
| `NowPlayingItem` | `BaseItemDto`? | Present only while playing |
| `NowViewingItem` | `BaseItemDto`? | |
| `TranscodingInfo` | `TranscodingInfo`? | Present only while an ffmpeg job runs for this device |
| `Capabilities` | `ClientCapabilitiesDto`? | `PlayableMediaTypes[]`, `SupportedCommands[]`, `SupportsMediaControl`, `SupportsPersistentIdentifier`, `DeviceProfile?`, `AppStoreUrl?`, `IconUrl?` |
| `PlayableMediaTypes` | `MediaType[]` | `Unknown`, `Video`, `Audio`, `Photo`, `Book` |
| `SupportedCommands` | `GeneralCommandType[]` | |
| `IsActive` | bool | |
| `SupportsMediaControl` | bool | |
| `SupportsRemoteControl` | bool | Same computation as `SupportsMediaControl` (`SessionInfo.cs:236-282`) |
| `NowPlayingQueue` | `QueueItem[]`? | `{Id, PlaylistItemId?}` |
| `HasCustomDeviceName` | bool | |
| `PlaylistItemId` | string? | |
| `ServerId` | string? | |
| `UserPrimaryImageTag` | string? | |

There is no per-playback "PlaySessionId" in this DTO.

### 5.3 `PlayerStateInfo`

Source: `MediaBrowser.Model/Session/PlayerStateInfo.cs`.

| Field | Type | Values |
|---|---|---|
| `PositionTicks` | int64? | |
| `CanSeek` | bool | |
| `IsPaused` | bool | |
| `IsMuted` | bool | |
| `VolumeLevel` | int32? | |
| `AudioStreamIndex` | int32? | Index into `MediaStreams` |
| `SubtitleStreamIndex` | int32? | |
| `MediaSourceId` | string? | Defaults to the item id ("N") when the client doesn't send one (`SessionManager.cs:396-399`) |
| `PlayMethod` | enum? | **`Transcode`, `DirectStream`, `DirectPlay`**. Omitted when not playing |
| `RepeatMode` | enum | `RepeatNone`, `RepeatAll`, `RepeatOne` |
| `PlaybackOrder` | enum | `Default`, `Shuffle` |
| `LiveStreamId` | string? | |

### 5.4 `TranscodingInfo`

Source: `MediaBrowser.Model/Session/TranscodingInfo.cs`; populated in `MediaBrowser.MediaEncoding/Transcoding/TranscodeManager.cs:349-366`.

| Field | Type | Source of value |
|---|---|---|
| `AudioCodec` | string? | Output audio codec (`"copy"` is not reported; check `IsAudioDirect`) |
| `VideoCodec` | string? | Output video codec |
| `Container` | string? | Output container (`state.OutputContainer`) |
| `IsVideoDirect` | bool | true when the video stream is copied |
| `IsAudioDirect` | bool | true when the audio stream is copied |
| `Bitrate` | int32? | Output bitrate in bits/s, or `TotalOutputBitrate` |
| `Framerate` | float? | Encoder fps (progress) |
| `CompletionPercentage` | double? | |
| `Width`, `Height` | int32? | Output resolution |
| `AudioChannels` | int32? | Output channels |
| `HardwareAccelerationType` | enum? | **`none`, `amf`, `qsv`, `nvenc`, `v4l2m2m`, `vaapi`, `videotoolbox`, `rkmpp`** (lowercase). Comes from the server's **configured** encoding option, not proof that hardware was used for this job. Forced to `none` for non-admin callers. |
| `TranscodeReasons` | **string array** | `[Flags]` enum, so a JSON array (§2), ordered by bit value |

`TranscodeReason` values (stable spec; bit positions from `MediaBrowser.Model/Session/TranscodeReason.cs`):

```
ContainerNotSupported, VideoCodecNotSupported, AudioCodecNotSupported, SubtitleCodecNotSupported,
AudioIsExternal, SecondaryAudioNotSupported, VideoProfileNotSupported, VideoLevelNotSupported,
VideoResolutionNotSupported, VideoBitDepthNotSupported, VideoFramerateNotSupported, RefFramesNotSupported,
AnamorphicVideoNotSupported, InterlacedVideoNotSupported, AudioChannelsNotSupported, AudioProfileNotSupported,
AudioSampleRateNotSupported, AudioBitDepthNotSupported, ContainerBitrateExceedsLimit, VideoBitrateNotSupported,
AudioBitrateNotSupported, UnknownVideoStreamInfo, UnknownAudioStreamInfo, DirectPlayError,
VideoRangeTypeNotSupported, VideoCodecTagNotSupported, StreamCountExceedsLimit, VideoRotationNotSupported
```

- `VideoCodecTagNotSupported` was added in 10.10, `StreamCountExceedsLimit` in 10.11, and `VideoRotationNotSupported` in 12.0.
- **Spec gotcha:** the 10.x specs wrongly describe `TranscodeReasons` as a single enum string. The runtime has used the flag-array converter since at least 10.10.7 (`v10.10.7` `JsonDefaults.cs:40` registers `JsonFlagEnumConverterFactory`). The 12.x spec correctly says `array<TranscodeReason>`. Always decode it as `[]string` and tolerate unknown values.
- **When `TranscodingInfo` is present:**
  - It is reported for any ffmpeg job (`ReportTranscodingInfo`) and cleared on stop (`ClearTranscodingInfo`, `SessionManager.cs:474, 781, 923`).
  - For `DirectPlay` it is absent.
  - For `DirectStream` (a remux) it is present, with `IsVideoDirect` and `IsAudioDirect` true where streams are copied. **(Inferred from source.)**
- Classify the stream from `PlayState.PlayMethod` first, then refine with `IsVideoDirect` / `IsAudioDirect`.

### 5.5 `NowPlayingItem` (`BaseItemDto`): what is actually filled in

`SessionManager.GetItemInfo` (`SessionManager.cs:1924-1975`) builds the DTO with the default `DtoOptions` (all `ItemFields`) **minus** these fields:

`CanDelete, CanDownload, ChildCount, CustomRating, DateLastMediaAdded, DateLastRefreshed, DateLastSaved, DisplayPreferencesId, Etag, ItemCounts, MediaSourceCount, MediaStreams, MediaSources, People, PlayAccess, ProductionLocations, RecursiveItemCount, RemoteTrailers, SeasonUserData, Settings, SortName, Tags`

It then **sets `MediaStreams` from the media source actually being played**, and `RunTimeTicks` from that media source. It has no user context, so `UserData` is absent.

Fields Waywatch needs, with their stable-spec types:

| Field | Type | Notes |
|---|---|---|
| `Id` | uuid | Item id |
| `Name` | string? | Episode or movie title |
| `ServerId` | string? | |
| `Type` | `BaseItemKind` | e.g. `Movie`, `Episode`, `Audio`, `MusicVideo`, `Video`, `TvChannel`, `LiveTvProgram`, `AudioBook`, `Book`, `Photo`, `Trailer`, … (37 values) |
| `MediaType` | `MediaType` | `Video` / `Audio` / … |
| `SeriesName`, `SeriesId`, `SeasonId`, `SeasonName` | string? / uuid? | Episodes |
| `ParentIndexNumber` | int32? | Season number |
| `IndexNumber` | int32? | Episode or track number |
| `RunTimeTicks` | int64? | |
| `ProductionYear` | int32? | |
| `PremiereDate` | date-time? | |
| `Container` | string? | Always set from the item (`DtoService.cs:1125`), e.g. `"mkv"` |
| `MediaStreams` | `MediaStream[]` | From the playing source |
| `ImageTags` | object `{ImageType: tag}` | e.g. `{"Primary":"…"}` |
| `BackdropImageTags` | string[] | |
| `SeriesPrimaryImageTag` | string? | Use with `SeriesId` |
| `ParentBackdropItemId` / `ParentBackdropImageTags` | uuid? / string[] | |
| `ParentThumbItemId` / `ParentThumbImageTag`, `ParentLogoItemId` / `ParentLogoImageTag`, `ParentPrimaryImageItemId` / `ParentPrimaryImageTag` | | |
| `Album`, `AlbumId`, `AlbumArtist`, `Artists[]`, `AlbumPrimaryImageTag` | | Music |
| `ProviderIds` | object `{string: string}` | e.g. `{"Tmdb":"…","Imdb":"tt…"}` |
| `Path` | string? | **A server filesystem path.** Treat it as sensitive and don't display it by default. |
| `Width`, `Height`, `IsHD` | | |
| `Genres`, `Overview`, `OfficialRating`, `CommunityRating`, `ProviderIds`, `DateCreated`, … | | Also present because they are in the default fields |

**There is no `Bitrate` property on `BaseItemDto`.** Bitrate lives on `MediaSourceInfo.Bitrate` (int32?, the container total) and `MediaStream.BitRate` (per stream). Since `MediaSources` is removed from `NowPlayingItem`, either:

- sum or pick from `NowPlayingItem.MediaStreams[].BitRate`, or
- fetch the item with `GET /Items?ids=<id>&fields=MediaSources` and read `MediaSources[].Bitrate`, matching `MediaSourceInfo.Id` against `PlayState.MediaSourceId`.

### 5.6 `MediaStream`: resolution, codec and HDR fields

Source: `MediaBrowser.Model/Entities/MediaStream.cs`.

| Field | Type | Notes |
|---|---|---|
| `Type` | enum | `Audio`, `Video`, `Subtitle`, `EmbeddedImage`, `Data`, `Lyric` |
| `Index` | int32 | Compare with `PlayState.AudioStreamIndex` / `SubtitleStreamIndex` |
| `Codec` | string? | ffprobe name: `h264`, `hevc`, `av1`, `aac`, `eac3`, `truehd`, `subrip`, `PGSSUB`, … |
| `CodecTag` | string? | e.g. `dvh1`, `hvc1` |
| `Profile` | string? | e.g. `Main 10`, `Dolby TrueHD + Dolby Atmos` |
| `Level` | double? | |
| `Width`, `Height` | int32? | |
| `BitRate` | int32? | bits/s |
| `BitDepth` | int32? | |
| `AverageFrameRate`, `RealFrameRate`, `ReferenceFrameRate` | float? | |
| `IsInterlaced` | bool | |
| `VideoRange` | enum (computed) | `Unknown`, `SDR`, `HDR` |
| `VideoRangeType` | enum (computed) | `Unknown`, `SDR`, `HDR10`, `HLG`, `DOVI`, `DOVIWithHDR10`, `DOVIWithHLG`, `DOVIWithSDR`, `DOVIWithEL`, `DOVIWithHDR10Plus`, `DOVIWithELHDR10Plus`, `DOVIInvalid`, `HDR10Plus` |
| `VideoDoViTitle` | string? (computed) | e.g. `"Dolby Vision Profile 8.1 (HDR10)"` |
| `ColorRange`, `ColorSpace`, `ColorTransfer`, `ColorPrimaries` | string? | `ColorTransfer` `smpte2084` means PQ; `arib-std-b67` means HLG (`GetVideoColorRange`) |
| `DvVersionMajor`, `DvVersionMinor`, `DvProfile`, `DvLevel`, `RpuPresentFlag`, `ElPresentFlag`, `BlPresentFlag`, `DvBlSignalCompatibilityId` | int32? | |
| `Hdr10PlusPresentFlag` | bool? | 10.11+ |
| `Rotation` | int32? | |
| `AudioSpatialFormat` | enum (computed) | `None`, `DolbyAtmos`, `DTSX` |
| `Channels` | int32? | |
| `ChannelLayout` | string? | e.g. `5.1` |
| `SampleRate` | int32? | |
| `Language` | string? | ISO 639-2, e.g. `eng` |
| `Title` | string? | |
| `DisplayTitle` | string? (computed) | Video: `"<res> <CODEC> <range>"` e.g. `"4K HEVC HDR"`, `"1080p H264 SDR"`. The resolution buckets come from `GetResolutionText()`: …`720p`, `1080p` (width ≤ 2560 and height ≤ 1440), `4K` (≤ 4096×3072), `8K`. Audio: `"<Language> - <Profile or codec friendly name> - <layout> - Default"` |
| `IsDefault`, `IsForced`, `IsHearingImpaired`, `IsOriginal` (12.x) | bool | |
| `IsExternal` | bool | |
| `IsTextSubtitleStream`, `SupportsExternalStream` | bool | |
| `DeliveryMethod` | enum? | `Encode`, `Embed`, `External`, `Hls`, `Drop` |
| `Path` | string? | External files only; sensitive |

Deriving a resolution label: prefer the first `Type=="Video"` stream's `Width`/`Height`, and use the same buckets as `GetResolutionText()` so labels match the Jellyfin UI.

---

## 6. WebSocket

Sources: `Emby.Server.Implementations/HttpServer/WebSocketManager.cs`, `WebSocketConnection.cs`, `Emby.Server.Implementations/Session/SessionWebSocketListener.cs`, `MediaBrowser.Controller/Net/BasePeriodicWebSocketListener.cs`, `Jellyfin.Api/WebSocketListeners/*.cs`, `MediaBrowser.Model/Session/SessionMessageType.cs`.

### 6.1 Endpoint and authentication

- `Jellyfin.Api/Middleware/WebSocketHandlerMiddleware.cs` accepts **any WebSocket upgrade request on any path**; it is not route-mapped. Clients conventionally use **`/socket`**, so use `ws(s)://host[:port][/baseurl]/socket`. (The 12.0 notes mention fixing "Duplicate `/socket` connections" in jellyfin-web.)
- Authentication is the same as HTTP (§3). `WebSocketManager.WebSocketRequestHandler` calls `Authenticate` and throws `SecurityException("Token is required")` when unauthenticated.
- With Go you can send headers on the dial, so use `Authorization: MediaBrowser Token="…", DeviceId="…"`. Fall back to `?ApiKey=<key>`. **Not `?api_key=`**: that is refused on 12.x defaults.

### 6.2 Message envelope

Server to client (`OutboundWebSocketMessage<T>`):

```json
{"MessageType":"Sessions","Data":[ ...SessionInfoDto... ],"MessageId":"3f2a…(32-hex guid)"}
```

Client to server (`InboundWebSocketMessage<T>`; property names are case-sensitive, so use PascalCase):

```json
{"MessageType":"SessionsStart","Data":"0,1500"}
{"MessageType":"KeepAlive"}
```

`MessageType` values (`SessionMessageType.cs`, all versions 10.10 to 12.4):

- **Server to client:** `ForceKeepAlive, GeneralCommand, UserDataChanged, Sessions, Play, SyncPlayCommand, SyncPlayGroupUpdate, Playstate, RestartRequired, ServerShuttingDown, ServerRestarting, LibraryChanged, UserDeleted, UserUpdated, SeriesTimerCreated, TimerCreated, SeriesTimerCancelled, TimerCancelled, RefreshProgress, ScheduledTaskEnded, PackageInstallationCancelled, PackageInstallationFailed, PackageInstallationCompleted, PackageInstalling, PackageUninstalled, ActivityLogEntry, ScheduledTasksInfo`
- **Client to server:** `ActivityLogEntryStart, ActivityLogEntryStop, SessionsStart, SessionsStop, ScheduledTasksInfoStart, ScheduledTasksInfoStop`
- **Both directions:** `KeepAlive`

**`PlaybackStart`, `PlaybackStopped` and `PlaybackProgress` are not WebSocket message types.** They are internal `ISessionManager` events. Each one triggers a forced `Sessions` push to subscribers (`SessionInfoWebSocketListener.cs`): `PlaybackStart`, `PlaybackStopped`, `SessionStarted`, `SessionEnded` and `CapabilitiesChanged` force a push; `PlaybackProgress` forces one unless the progress report is automated; `SessionActivity` triggers a throttled push. `Playstate` and `Play` are commands sent *to* player clients, not notifications.

### 6.3 Subscriptions (`SessionsStart`, `ScheduledTasksInfoStart`, `ActivityLogEntryStart`)

- `Data` must be `"<initialDelayMs>,<intervalMs>"`. Both parts are parsed with `long.Parse`; anything else throws and the subscription is ignored. The web client conventionally sends `"0,1500"`.
- **`initialDelayMs` is stored but never used, and nothing is sent when you subscribe.** Pushes happen only when a server event calls `SendData(force)` (`BasePeriodicWebSocketListener.cs`). A forced push always goes out; an unforced one goes out only if `intervalMs` has passed since the last push to that connection. So `intervalMs` is a **throttle, not a poll period**. Fetch a `GET /Sessions` snapshot after subscribing, and after every reconnect.
- **`SessionsStart`:** any authenticated user or API key on 10.11+ (admin or API key only on 10.10, and broken for API keys there; see §1). Non-admin users receive only their own sessions (`GetDataToSendForConnection`). The payload is `SessionInfoDto[]` with the same filtering as REST, except that the WS path does **not** blank `HardwareAccelerationType` for non-admins. That difference is inferred from source; it is irrelevant for API keys.
- **`ScheduledTasksInfoStart`:** pushes `TaskInfo[]` (non-hidden tasks, ordered by `Name`) when a task starts (forced), reports progress (throttled), or completes (forced).
- **`ActivityLogEntryStart`:** admin or API key only. **The `Data` of each `ActivityLogEntry` push is always an empty array** (`GetDataToSend` returns `Array.Empty`). It is only a "something new was logged" signal, so re-query `GET /System/ActivityLog/Entries`.
- The matching `*Stop` messages unsubscribe.

### 6.4 Event messages and who receives them

`SendMessageToUserSessions` delivers to sessions whose `UserId` (or additional users) is in the target list (`SessionManager.cs:2197-2218`). **A session created by an API key has an empty `UserId`, so it gets none of these:**

| MessageType | Data | Delivered to |
|---|---|---|
| `LibraryChanged` | `LibraryUpdateInfo`: `FoldersAddedTo[]`, `FoldersRemovedFrom[]`, `ItemsAdded[]`, `ItemsRemoved[]`, `ItemsUpdated[]`, `CollectionFolders[]`, `IsEmpty` (ids are strings) | Each user's sessions, filtered by that user's library access (`LibraryChangedNotifier.cs:274-305`) |
| `UserDataChanged` | `UserDataChangeInfo`: `UserId`, `UserDataList[]` of `UserItemDataDto` (`PlaybackPositionTicks`, `PlayCount`, `IsFavorite`, `Played`, `LastPlayedDate?`, `PlayedPercentage?`, `Key`, `ItemId`, …) | The owning user's sessions |
| `ScheduledTaskEnded` | `TaskResult` | Admin users' sessions (`TaskCompletedNotifier.cs:29`) |
| `UserUpdated` | `UserDto` | The user's sessions |

Messages an API-key socket **does** receive: `Sessions`, `ScheduledTasksInfo` and `ActivityLogEntry` (when subscribed), `ForceKeepAlive`, `KeepAlive`, `RestartRequired` (`SendMessageToSessions(Sessions, …)`, `SessionManager.cs:1618`), and `ServerShuttingDown` / `ServerRestarting` (`SessionManager.cs:2266`).

If you need `LibraryChanged`, open a second socket with an **admin user's access token** (from `POST /Users/AuthenticateByName`). Otherwise, poll `/Items?sortBy=DateCreated&sortOrder=Descending&limit=…` periodically.

### 6.5 Keepalive

From `SessionWebSocketListener.cs` (identical in 10.10.7, 10.11.11 and 12.4):

- `WebSocketLostTimeout = 60` s. The watchdog runs every 60 × 0.2 = **12 s**.
- When a socket connects, the server immediately sends `{"MessageType":"ForceKeepAlive","Data":60,"MessageId":"…"}`.
- If 45 s < time since last keepalive < 60 s, the server sends `ForceKeepAlive` again.
- At ≥ 60 s the socket counts as **lost**: it is disposed and its session ended.
- **Only an inbound `{"MessageType":"KeepAlive"}` resets the timer** (`WebSocketConnection.cs:236-238, 267-273`). The server answers with `{"MessageType":"KeepAlive","MessageId":"…"}`. Other inbound messages do not count.
- **Recommendation:** send `KeepAlive` every `Data/2` seconds (30 s for `Data=60`), starting right after connect, and send one immediately whenever `ForceKeepAlive` arrives. Reconnect with backoff, then re-send `SessionsStart` and re-fetch `GET /Sessions`.

### 6.6 Side effect: the socket creates a session

`SessionWebSocketListener.ProcessWebSocketConnectedAsync` calls `RequestHelpers.GetSession`, which calls `LogSessionActivity`. That creates or refreshes a session for the connection. With an API key it looks like this:

| Field | Value |
|---|---|
| `UserId` | `"000…0"` |
| `UserName` | absent |
| `Client` | the API key's name |
| `DeviceId` | your header `DeviceId`, or else the server's `SystemId` |
| `DeviceName` | your header `Device`, or else the server name |
| `ApplicationVersion` | your header `Version`, or else the server version |

Filter Waywatch's own session out of the dashboard, e.g. by `DeviceId` = your configured id, or `UserId` all zeros with `NowPlayingItem` absent. The REST session-control endpoints (§7) create or refresh that session too. Plain `GET`s such as `/Sessions` and `/Users` do not.

---

## 7. Session control

All of these are `DefaultAuthorization` and return **204** on success. A missing session throws `ResourceNotFoundException`, which becomes 404 (**UNVERIFIED**: status mapping inferred from the exception type). Control of another user's session needs the caller's user to have `EnableRemoteControlOfOtherUsers`; API keys are always allowed (`AssertCanControl`, `SessionManager.cs:1561-1590`).

| Action | Request |
|---|---|
| Stop, pause, etc. | `POST /Sessions/{sessionId}/Playing/{command}`. `command` is a `PlaystateCommand`: `Stop`, `Pause`, `Unpause`, `NextTrack`, `PreviousTrack`, `Seek`, `Rewind`, `FastForward`, `PlayPause`. Optional `seekPositionTicks` (int64) and `controllingUserId` (string). No body. |
| Send a message | `POST /Sessions/{sessionId}/Message` with a JSON body `MessageCommand`: `{"Header": string?, "Text": string (required), "TimeoutMs": int64?}`. An empty `Header` is replaced with `"Message from Server"`. The server turns it into a `GeneralCommand` `DisplayMessage` (`SessionManager.cs:1289-1307`). |
| General command | `POST /Sessions/{sessionId}/Command/{command}` (a `GeneralCommandType`), or `POST /Sessions/{sessionId}/Command` with a `GeneralCommand` body |
| System command | `POST /Sessions/{sessionId}/System/{command}` |

- **These are forwarded to the client app over its own WebSocket. Whether it obeys is up to the client.** Check `SupportsRemoteControl` or `SupportsMediaControl`, and `SupportedCommands` (`DisplayMessage` must be listed for messages), before you show the controls.
- **Jellyfin has no server-side "kill stream" endpoint.** Stopping an uncooperative transcode is **UNVERIFIED**. `DELETE /Videos/ActiveEncodings?deviceId=&playSessionId=` exists in the HLS controllers, which 12.0 hid from the spec ("The HLS controllers are hidden from the specification"), so do not depend on it.
- Terminating a user's access entirely is a policy change (§8.2), which revokes their tokens.

---

## 8. Users

### 8.1 `GET /Users`

- Auth: **`DefaultAuthorization`**. Any authenticated user can list all users (`UserController.cs:91-100`).
- Query: `isHidden` (bool?), `isDisabled` (bool?).
- Response: `UserDto[]`, sorted by username.
- `GET /Users/{userId}` returns a single user.

`UserDto` fields (`MediaBrowser.Model/Dto/UserDto.cs`, mapped in `Jellyfin.Server.Implementations/Users/UserManager.cs:450-532`):

| Field | Type | Notes |
|---|---|---|
| `Name` | string? | |
| `ServerId` | string? | |
| `ServerName` | string? | Client-side only; not set by the server |
| `Id` | uuid | |
| `PrimaryImageTag` | string? | Set only if the user has an avatar |
| `HasPassword` | bool? | **Obsolete in 12.x; always `true`**. 10.x computed it. |
| `HasConfiguredPassword` | bool? | Obsolete; always `true` in 12.x |
| `HasConfiguredEasyPassword` | bool? | Obsolete; always `false` |
| `EnableAutoLogin` | bool? | |
| `LastLoginDate` | date-time? | UTC |
| `LastActivityDate` | date-time? | UTC |
| `Configuration` | `UserConfiguration` | `AudioLanguagePreference?`, `PlayDefaultAudioTrack`, `SubtitleLanguagePreference?`, `DisplayMissingEpisodes`, `GroupedFolders[]`, `SubtitleMode` (`Default`/`Always`/`OnlyForced`/`None`/`Smart`), `DisplayCollectionsView`, `EnableLocalPassword`, `OrderedViews[]`, `LatestItemsExcludes[]`, `MyMediaExcludes[]`, `HidePlayedInLatest`, `RememberAudioSelections`, `RememberSubtitleSelections`, `EnableNextEpisodeAutoPlay`, `CastReceiverId?` |
| `Policy` | `UserPolicy` | See below |
| `PrimaryImageAspectRatio` | double? | Not set by the server |

`UserPolicy`. Both `AuthenticationProviderId` and `PasswordResetProviderId` are **required** in the spec.

- `IsAdministrator`, `IsHidden`, **`IsDisabled`** (bool)
- `EnableCollectionManagement`, `EnableSubtitleManagement`, `EnableLyricManagement`
- `MaxParentalRating?`, `MaxParentalSubRating?`, `BlockedTags[]`, `AllowedTags[]`, `EnableUserPreferenceAccess`, `AccessSchedules[]`, `BlockUnratedItems[]`
- `EnableRemoteControlOfOtherUsers`, `EnableSharedDeviceControl`, `EnableRemoteAccess`
- `EnableLiveTvManagement`, `EnableLiveTvAccess`
- `EnableMediaPlayback`, `EnableAudioPlaybackTranscoding`, `EnableVideoPlaybackTranscoding`, `EnablePlaybackRemuxing`, `ForceRemoteSourceTranscoding`
- `EnableContentDeletion`, `EnableContentDeletionFromFolders[]`, `EnableContentDownloading`, `EnableSyncTranscoding`, `EnableMediaConversion`
- `EnabledDevices[]`, `EnableAllDevices`, `EnabledChannels[]`, `EnableAllChannels`, `EnabledFolders[]`, `EnableAllFolders`
- `InvalidLoginAttemptCount`, `LoginAttemptsBeforeLockout` (-1 when unset), `MaxActiveSessions`
- `EnablePublicSharing`, `BlockedMediaFolders[]`, `BlockedChannels[]`, `RemoteClientBitrateLimit` (bits/s; 0 means none)
- `AuthenticationProviderId`, e.g. `Jellyfin.Server.Implementations.Users.DefaultAuthenticationProvider`
- `PasswordResetProviderId`, e.g. `Jellyfin.Server.Implementations.Users.DefaultPasswordResetProvider`
- `SyncPlayAccess` (`CreateAndJoinGroups` / `JoinGroups` / `None`)

User avatar: `GET /UserImage?userId=<id>&tag=<PrimaryImageTag>` (anonymous, 10.10+). The old `/Users/{id}/Images/Primary` route is not in the 10.10+ specs.

### 8.2 Enable or disable a user

`POST /Users/{userId}/Policy` with body `UserPolicy`. Auth: **`RequiresElevation`**. Response: 204.

- **This replaces the entire policy.** Do a read-modify-write: `GET /Users/{id}`, take `.Policy`, flip `IsDisabled`, and POST the whole object back. It must include `AuthenticationProviderId` and `PasswordResetProviderId`.
- Server rules (`UserController.cs:417-457`) return **403** for:
  - disabling an administrator ("Administrators cannot be disabled.")
  - disabling the last enabled user
  - removing admin rights from the last admin
- On a successful disable, the server **revokes all of that user's tokens** except the caller's (`RevokeUserTokens`), which ends their sessions.

---

## 9. Devices, libraries, items

### 9.1 `GET /Devices`: `RequiresElevation`

- Query: `userId` (uuid?).
- Response: `DeviceInfoDtoQueryResult` = `{Items: DeviceInfoDto[], TotalRecordCount, StartIndex}`.
- `DeviceInfoDto` fields: `Name?`, `CustomName?`, **`AccessToken?`**, `Id?` (the device id string), `LastUserName?`, `AppName?`, `AppVersion?`, `LastUserId?` (uuid), `DateLastActivity?`, `Capabilities` (`ClientCapabilitiesDto`), `IconUrl?`.
- **`AccessToken` is the device's live session token** (`DeviceManager.cs:284-292`). Never log or store it. Strip it in the adapter.
- `GET /Devices/Info?id=<deviceId>` returns a single device. `DELETE /Devices?id=` logs the device out.

### 9.2 `GET /Library/VirtualFolders`

- Auth: `FirstTimeSetupOrElevated` (in practice admin or API key).
- Response: `VirtualFolderInfo[]` with:
  - `Name?`
  - `Locations[]`: server paths; sensitive
  - `CollectionType?`: lowercase, one of `movies`, `tvshows`, `music`, `musicvideos`, `homevideos`, `boxsets`, `books`, `mixed`; absent for mixed or "other" libraries
  - `LibraryOptions` (large; ignore)
  - **`ItemId?`**: the library's item id as a 32-hex string. Use it as `parentId` for `/Items`.
  - `PrimaryImageItemId?`
  - `RefreshProgress?` (double)
  - `RefreshStatus?` (string)

### 9.3 `GET /Items/Counts`

- Auth: `DefaultAuthorization`. Query: `userId?`, `isFavorite?`.
- Response `ItemCounts` (all int32): `MovieCount`, `SeriesCount`, `EpisodeCount`, `ArtistCount`, `ProgramCount`, `TrailerCount`, `SongCount`, `AlbumCount`, `MusicVideoCount`, `BoxSetCount`, `BookCount`, `ItemCount`.
- With an API key and no `userId`, the counts are server-wide (non-virtual items, recursive) (`LibraryController.cs:454-470`).

### 9.4 `GET /Items` (paging) and `GET /Items/Latest`

`GET /Items`:

- Auth: `DefaultAuthorization`. Response: `BaseItemDtoQueryResult` = `{Items: BaseItemDto[], TotalRecordCount, StartIndex}`.
- **`userId` is optional only for API keys.** A user token without it gets 400 "userId is required".
- Paging parameters:

| Param | Example | Notes |
|---|---|---|
| `parentId` | library `ItemId` | Omit to search all libraries |
| `recursive` | `true` | Defaults to **false**. In 12.x, if `parentId` is a library and `includeItemTypes` is set, it defaults to true ("The same query can return a different result set than it did on 10.11"). Always send it explicitly. |
| `includeItemTypes` | `Movie,Series,Episode` | `BaseItemKind` names |
| `fields` | `DateCreated,Path,ProviderIds,MediaSources,MediaStreams,Genres` | `ItemFields`. **`DateCreated` is only returned when requested** (`DtoService.cs:1113`). |
| `sortBy` | `DateCreated,SortName` | `ItemSortBy` values: `Default, AiredEpisodeOrder, Album, AlbumArtist, Artist, DateCreated, OfficialRating, DatePlayed, PremiereDate, StartDate, SortName, Name, Random, Runtime, CommunityRating, ProductionYear, PlayCount, CriticRating, IsFolder, IsUnplayed, IsPlayed, SeriesSortName, VideoBitRate, AirTime, Studio, IsFavoriteOrLiked, DateLastContentAdded, SeriesDatePlayed, ParentIndexNumber, IndexNumber` |
| `sortOrder` | `Ascending` | `Ascending` / `Descending` |
| `startIndex`, `limit` | `0`, `200` | No server-side maximum found in `ItemsController`. Keep pages ≤ 500. |
| `enableTotalRecordCount` | `true` | Set `false` on later pages to save a COUNT query. With `false`, Jellyfin 12.4.0 still sends `TotalRecordCount`, set to the number of items on the page; 10.11.11 sends the full count either way (live, 2026-12-18). Read the total from the first page only |
| `enableImages`, `imageTypeLimit`, `enableImageTypes`, `enableUserData` | | Trim the payload |

Paging gotchas:

- Offset paging over a library that is changing can skip or repeat items. Sort ascending by `DateCreated` with a secondary key, and de-duplicate by `Id`.
- For incremental sync, re-query the newest N items with `sortBy=DateCreated&sortOrder=Descending` and stop when you hit known ids.

`GET /Items/Latest`:

- Auth: `DefaultAuthorization`.
- Query: `userId` (**required for API keys**; returns 404 when no user can be resolved, `UserLibraryController.cs:542-546`), `parentId?`, `fields[]`, `includeItemTypes[]`, `isPlayed?`, `enableImages?`, `imageTypeLimit?`, `enableImageTypes[]`, `enableUserData?`, `limit` (default **20**), `groupItems?`.
- Response: a **bare array** `BaseItemDto[]`, not a query result.
- `GET /Users/{userId}/Items/Latest` still exists but is `[ApiExplorerSettings(IgnoreApi = true)]` / legacy and absent from the spec (`UserLibraryController.cs:619`; similarly `GET /Users/{userId}/Items` is `[Obsolete]`, `ItemsController.cs:721-723`). Per the 12.0 API policy, endpoints outside the spec "can be removed in any major release without warning", so use the `/Items/...?userId=` forms.

### 9.5 Image URLs

`GET /Items/{itemId}/Images/{imageType}` is **anonymous** (no `security` in the spec).

- `imageType` values: `Primary, Art, Backdrop, Banner, Logo, Thumb, Disc, Box, Screenshot, Menu, Chapter, BoxRear, Profile`.
- Query parameters: `tag` (enables strong caching), `maxWidth`, `maxHeight`, `width`, `height`, `quality` (0-100, default 90), `fillWidth`, `fillHeight`, `format` (`ImageFormat`), `percentPlayed`, `unplayedCount`, `blur`, `backgroundColor`, `foregroundLayer`, `imageIndex`.
- Format:

```
{base}/Items/{Id}/Images/Primary?tag={ImageTags.Primary}&maxWidth=300&quality=90
```

- For an episode poster use `SeriesId` + `SeriesPrimaryImageTag`.
- For a backdrop use `ParentBackdropItemId` + `ParentBackdropImageTags[0]` with `/Images/Backdrop/0`. There is also an indexed form, `/Items/{id}/Images/{type}/{imageIndex}`.
- 12.0 change: "Image endpoints no longer upscale beyond the source resolution."
- Proxy images through Waywatch rather than exposing the Jellyfin base URL to browsers.

---

## 10. Activity log (for history)

`GET /System/ActivityLog/Entries`:

- Auth: **`RequiresElevation`**.
- Response: `ActivityLogEntryQueryResult` = `{Items, TotalRecordCount, StartIndex}`.

Query parameters:

| Param | Versions | Notes |
|---|---|---|
| `startIndex`, `limit` | all | **Default limit 100** (`ActivityManager.cs:121`) |
| `minDate` | all | Inclusive, compared with `DateCreated >= minDate` (UTC) |
| `hasUserId` | all | |
| `maxDate`, `name`, `overview`, `shortOverview`, `type`, `itemId`, `username`, `severity` (`LogLevel`), `sortBy` (`ActivityLogSortBy`: `Name, Overiew` [sic], `ShortOverview, Type, DateCreated, Username, LogSeverity`), `sortOrder` | **12.x only** | |

Default order is `DateCreated` **descending** (`ActivityManager.cs:166`). On 10.10/10.11 you cannot filter by `type` on the server: page with `minDate` and filter on the client.

`ActivityLogEntry` fields:

| Field | Type |
|---|---|
| `Id` | int64 |
| `Name` | string; a localized human sentence |
| `Overview` | string? |
| `ShortOverview` | string? |
| `Type` | string |
| `ItemId` | string?; "N" guid |
| `Date` | date-time, UTC |
| `UserId` | uuid; all zeros for system entries |
| `UserPrimaryImageTag` | string?; deprecated |
| `Severity` | `LogLevel`: `Trace`/`Debug`/`Information`/`Warning`/`Error`/`Critical`/`None` |

Playback-related `Type` values (`Jellyfin.Server.Implementations/Events/Consumers/Session/PlaybackStartLogger.cs`, `PlaybackStopLogger.cs`; `MediaBrowser.Model/Notifications/NotificationType.cs`):

- `VideoPlayback` and `AudioPlayback` (start). `Name` = `"{user} is playing {item} on {device}"`.
- `VideoPlaybackStopped` and `AudioPlaybackStopped`. `Name` = `"{user} has finished playing {item} on {device}"`.
  - Templates: `UserStartedPlayingItemWithValues` / `UserStoppedPlayingItemWithValues` in `Emby.Server.Implementations/Localization/Core/en-US.json:82-83`. They are **localized** to the server's language.
  - `{item}` is `"Series - Episode"` or `"Artist - Track"`.
  - `ItemId` is set; `Overview` and `ShortOverview` are not.
  - Theme media is skipped.
- Other types: `SessionStarted`, `SessionEnded`, `AuthenticationSucceeded`, `AuthenticationFailed`, `UserCreated`, `UserDeleted`, `UserPasswordChanged`, `UserLockedOut`, `UserDownloadingContent`, `SubtitleDownloadFailure`, `LyricDownloadFailure`, `TaskFailed`, `PluginInstalled`, `PluginUninstalled`, `PluginUpdateInstalled`, `InstallationFailed`.

**Limits for history import:**

- There is **no client name, play method, duration or position**.
- The device name exists only inside the localized `Name` string.
- Start and stop pairs must be matched by `(UserId, ItemId)` in time order.
- Retention: `ActivityLogRetentionDays`, **default 30** (`ServerConfiguration.cs:241`).

It is a usable fallback (approximate duration = stop − start), but prefer Playback Reporting (§12).

---

## 11. Scheduled tasks

`GET /ScheduledTasks`:

- Auth: `RequiresElevation`. Query: `isHidden?`, `isEnabled?`. Response: `TaskInfo[]`. `GET /ScheduledTasks/{taskId}` returns one task.

`TaskInfo` fields:

- `Name?`
- `State`: `Idle`, `Cancelling`, `Running`
- `CurrentProgressPercentage?` (double)
- `Id?`
- `LastExecutionResult?`: a `TaskResult`
- `Triggers[]`: `TaskTriggerInfo`
- `Description?`
- `Category?`
- `IsHidden`
- `Key?`

`TaskResult` fields: `StartTimeUtc`, `EndTimeUtc`, `Status` (`Completed`, `Failed`, `Cancelled`, `Aborted`), `Name?`, `Key?`, `Id?`, `ErrorMessage?`, `LongErrorMessage?`.

`TaskTriggerInfo` fields: `Type` (`TaskTriggerInfoType`), `TimeOfDayTicks?`, `IntervalTicks?`, `DayOfWeek?`, `MaxRuntimeTicks?`.

Diagnostics idea: flag tasks whose `LastExecutionResult.Status` is `Failed` or `Aborted`, and stale library scans. Live updates come from the WS `ScheduledTasksInfoStart` subscription (§6.3).

Plugins: `GET /Plugins` (`RequiresElevation`) returns `PluginInfo[]`:

- `Name`
- `Version`
- `ConfigurationFileName?`
- `Description`
- `Id` (uuid; "N" format on the wire)
- `CanUninstall`
- `HasImage`
- `Status`: `Active`, `Restart`, `Deleted`, `Superseded`, `Superceded`, `Malfunctioned`, `NotSupported`, `Disabled`

Use it to detect Playback Reporting: `Id == "5c53438191a343cb907a35aa02eb9d2c"` and `Status == "Active"`.

---

## 12. Playback Reporting plugin (historical import)

Repo: <https://github.com/jellyfin/jellyfin-plugin-playbackreporting> at `814e507`. Plugin GUID `5c534381-91a3-43cb-907a-35aa02eb9d2c` (`Plugin.cs:35`, `build.yaml`).

Manifest versions (from <https://repo.jellyfin.org/files/plugin/manifest.json>):

| Plugin version | targetAbi | Published |
|---|---|---|
| 19 | 12.0.0.0 | 2026-09-08 |
| 17 | 10.11.0.0 | 2025-10-19 build, 2026-05-22 manifest timestamp |
| 16 | 10.10.7.0 | 2025-04-13 |

### 12.1 Endpoint

```
POST /user_usage_stats/submit_custom_query
Authorization: MediaBrowser Token="<api-key>"
Content-Type: application/json

{"CustomQueryString": "SELECT ... FROM PlaybackActivity ...", "ReplaceUserId": false}
```

- **Auth:** the controller has `[Authorize(Policy = Policies.RequiresElevation)]` (`Api/PlaybackReportingActivityController.cs:36`), so **admin user or API key**. This was tightened in commit `f4ce683` (2025-04-01, "fix: require admin privileges to access API (#104)"), which predates plugin v16. Older builds (e.g. tag `v9`) used `DefaultAuthorization`.
- Request body (`CustomQueryData`): `CustomQueryString` (string), `ReplaceUserId` (bool). With `ReplaceUserId: true`, a `UserId` column is renamed `UserName` and its values are mapped to usernames.
- Response: a JSON object with **literal keys** (dictionary keys; the misspelling is real):

```json
{"colums": ["DateCreated","UserId", "..."], "results": [["2026-12-01 20:15:03.1234567","8f1e…", "..."]], "message": ""}
```

- **Every cell is a string** (`row[x].ToString()`, `ActivityRepository.cs:131-137`). Parse numbers yourself.
- SQL errors return **HTTP 200** with an HTML-ish `message` ("Error Running Query</br>…"). Treat any non-empty `message` as an error, except the "Query executed, no data returned." case.
- **The query runs on a read-write connection.** `CreateConnection(true)` still opens ReadWrite (`Data/BaseSqliteRepository.cs:80-86`), so `DELETE` and `UPDATE` would execute. Waywatch must send fixed `SELECT` statements only and never interpolate user input.

### 12.2 `PlaybackActivity` table

Schema from `Data/ActivityRepository.cs:87-97`. SQLite file: `<data>/playback_reporting.db`.

| Column | SQLite type | Content (from `EventMonitorEntryPoint.cs`) |
|---|---|---|
| `DateCreated` | DATETIME | **Server local time, no offset.** Written as `DateTime.Now` with `ToDateTimeParamValue()`, i.e. format `yyyy-MM-dd HH:mm:ss.FFFFFFF` (`Data/SqliteExtensions.cs:29-39, 57-86`). |
| `UserId` | TEXT | 32-hex user id |
| `ItemId` | TEXT | 32-hex item id |
| `ItemType` | TEXT | `BaseItemKind` name, e.g. `Movie`, `Episode`, `Audio` |
| `ItemName` | TEXT | Episodes: `"<Series> - sNNeNN - <Episode>"`. Audio: `"<AlbumArtists> - <Track> (<Album>)"`. Otherwise the item name. |
| `PlaybackMethod` | TEXT | `"DirectPlay"`, `"DirectStream"`, `"Transcode"`, or `"Transcode (v:<codec\|direct> a:<codec\|direct>)"`. `"na"` if unknown. |
| `ClientName` | TEXT | |
| `DeviceName` | TEXT | |
| `PlayDuration` | INT | **Seconds actually played.** Paused time is excluded (`Data/PlaybackTracker.cs:120-135`). Updated as playback continues. |

- SQLite's implicit `rowid` exists and the plugin itself uses it (`ActivityRepository.cs:266`). Use keyset paging:

```sql
SELECT rowid, DateCreated, UserId, ItemId, ItemType, ItemName, PlaybackMethod, ClientName, DeviceName, PlayDuration
FROM PlaybackActivity WHERE rowid > {lastRowId} ORDER BY rowid LIMIT 1000
```

- A row is inserted **about 20 s after playback starts** (`Task.Delay(20000)`, `EventMonitorEntryPoint.cs:184`). `PlayDuration` is updated on pause, stop and progress, so re-read recent rows, or only import rows older than a few hours.
- **Timezone:** `DateCreated` has no offset and is in the **Jellyfin host's** local time zone. Jellyfin exposes no API for the host's time zone (**UNVERIFIED** that none exists; I found none in the spec). Options: let the user set the server's TZ in Waywatch, or estimate the offset by matching plugin rows to `VideoPlayback` activity-log entries (UTC `Date`, same `UserId` + `ItemId`, about 20 s earlier).
- Retention: plugin setting `MaxDataAge` in **months**, default **3**; `-1` keeps everything (`Model/ReportPlaybackOptions.cs:21`, `TaskCleanDb.cs:75-93`).
- Other read endpoints under `/user_usage_stats/` (`PlayActivity`, `user_activity`, `HourlyReport`, `{breakdownType}/BreakdownReport`, `MoviesReport`, `GetTvShowsReport`, …) return aggregates shaped for the plugin's UI and are not needed.

### 12.3 Local database reads (`Config.LocalDB`)

With `LocalDB` set to Jellyfin's `data/jellyfin.db` (10.11+, EF Core schema), `internal/providers/jellyfin/local*.go` answers some reads from the file and falls back to the API on any failure. The file is opened read-only (`mode=ro`, `query_only`). **None of this was checked against a real Jellyfin database.** Table and column names are from memory of the 10.11 EF Core model, and each read checks the exact tables and columns it uses and refuses the file otherwise. Older `library.db` files (`TypedBaseItems`, `mediastreams`) fail that check and use the API.

| Read | Local | Tables and columns |
|---|---|---|
| Library item listing (all but music) | yes | `BaseItems` (`Id, Type, Name, SortName, ProductionYear, RunTimeTicks, DateCreated, Container, Path, Width, Height, IndexNumber, ParentIndexNumber, SeriesName, SeriesId, Size, TotalBitrate, IsVirtualItem, TopParentId, PrimaryVersionId, ExtraType, OwnerId`), `AncestorIds` (`ItemId, ParentItemId`), `MediaStreamInfos` (`ItemId, StreamIndex, StreamType, Codec, Width, Height, IsDefault, VideoRange, VideoRangeType, ColorTransfer, DvProfile`), `ItemValues` + `ItemValuesMap` (genres: `Type = 2`), `BaseItemProviders` (`ItemId, ProviderId, ProviderValue`), `Peoples` + `PeopleBaseItemMap` (cast: `PersonType = 'Actor'`, ordered by `ListOrder`) |
| Library item counts | yes, except box sets | `BaseItems`, `AncestorIds` |
| Playback Reporting history | yes | `playback_reporting.db` beside `jellyfin.db`: `PlaybackActivity` (same columns and SELECTs as 12.2) |
| Library list (names, kinds, ids) | no | `CollectionType` is not a column; still `GET /Library/VirtualFolders` |
| Recently added | no | `ImageItemID` needs image tags and parent-image rules |
| Users | no | admin and disabled flags are `Permissions` rows keyed by a `PermissionKind` number that was not verified |
| Devices | no | grouping per device id, `CustomName` and `LastUserName` rules not verified; the table also holds access tokens |
| Music item listing | no | a track's `AlbumId` is resolved by the server, not stored |

How the pieces map:

- **Ids.** The API prints Guids as 32 lowercase hex. The reader samples one `BaseItems.Id` to learn how the file stores them (EF Core TEXT, upper-case with dashes, or a 16-byte BLOB in .NET byte order) and converts both ways, so API ids are what is emitted and what is used in `WHERE`.
- **Types.** `BaseItems.Type` is the CLR type name (`MediaBrowser.Controller.Entities.Movies.Movie`); it is matched on its last segment against the same `includeItemTypes` lists as the API path.
- **Scope.** A library's items are rows with `TopParentId` = the library id, or with it in `AncestorIds`. `IsVirtualItem = 0` for listings (the API sends `excludeLocationTypes=Virtual`), no filter for counts.
- **Order.** `DateCreated, SortName, Id` ascending, offset paging, same cursor format as the API path.
- **Mapping.** Rows are rebuilt as the API's `BaseItemDto` fields and passed through the same `mapLibraryItem`, so codec, resolution, HDR label, audio codecs, size and bitrate use one code path. Size and bitrate come from the single `Size` and `TotalBitrate` columns.
- **Refusals (API is used):** a library holding alternate versions (`PrimaryVersionId`), extras (`ExtraType`) or owned items (`OwnerId`), since the API merges, sums or hides those in ways not reproduced; a demuxer-list `Container` with no entry matching the file extension; a numeric `VideoRangeType`.
- **Assumed, unverified:** `StreamType` integers (Audio 0, Video 1, Subtitle 2); `ItemValues.Type` 2 = Genre; the item-level `Container` column equals the API's item `Container`; genres are returned sorted by name (the API's order is unspecified); `DateCreated` is stored as UTC text.
- **History.** `ReadPlaybackReporting` runs unchanged against `playback_reporting.db`; `DateCreated` is read with `CAST(... AS TEXT)` because the replay key is the stored text. A failure before the first row falls back to the API; after rows were emitted the error is returned instead (a restart would emit rows twice).
- **Handles.** Opened on first use, shared, validated once per read type, closed on any failed read and not reopened for one minute.

---

## 13. Gotchas checklist

- Send `Authorization: MediaBrowser Token="…"`. Never use `X-Emby-Token` or `api_key`: they fail on default 12.x installs.
- PascalCase JSON. Absent means null. Guids are 32 hex with no dashes. Flag enums are arrays. `HardwareAccelerationType` and `CollectionType` are lowercase.
- Use `int64` for all `*Ticks` fields; 10,000,000 ticks per second.
- Session `Id` identifies a client, device and user, not a playback. Detect start and stop by diffing.
- WebSocket: there is no initial snapshot, there are no Playback* messages, you must send KeepAlive every ~30 s, and API-key sockets don't receive user-targeted events.
- Your own WS connection shows up as a session; filter it out.
- `NowPlayingItem` has no `Bitrate` and no `MediaSources`; use `MediaStreams[].BitRate` or fetch the item.
- `/Items/Latest` needs `userId` with an API key. `/Items` defaults to `recursive=false`.
- `GET /Devices` leaks access tokens; strip them.
- `POST /Users/{id}/Policy` is a full replace. Admins cannot be disabled.
- Activity log: localized `Name`, 30-day default retention, newest first, `type` filter only on 12.x.
- Playback Reporting: string cells, local-time `DateCreated`, `colums` [sic], errors come back as HTTP 200, SQL runs read-write.
- During startup the server returns 503 with `Retry-After` on everything except `/System/Info/Public` (camelCase) and `/health`.
- Servers can run under a base URL (e.g. `/jellyfin`). Always join paths onto the configured base URL. 12.x removed the `/emby` prefixes.

---

## 14. Not verified

Checked live on Jellyfin 12.4.0 and 10.11.11 on 2026-12-18
([live-verification.md](live-verification.md#second-run-2026-12-18)):

- `GET /health` answered `200` with the plain-text body `Healthy`.
- `Playing/Stop` and `Message` for an unknown session answered `404`.
- An API key's WebSocket received `Sessions` pushes after `SessionsStart`
  on 10.11.11.
- A partial body to `POST /Users/{id}/Policy` (only `IsDisabled`) was
  rejected with `400` because `AuthenticationProviderId` and
  `PasswordResetProviderId` are required. A disabled user's sign-in was
  refused with `403`, and tokens issued before were refused with `401`.
- For an MP4, the item-level `Container` in `/Items` is the demuxer list
  `mov,mp4,m4a,3gp,3g2,mj2`; the media source's `Container` is `mp4`.

Still not verified:

- Emby's current `PublicSystemInfo` shape. Only Emby's 4.1.1.0 OpenAPI document was checked.
- `/health` while the server is starting up or unhealthy.
- That `DirectStream` (remux) sessions always carry `TranscodingInfo`.
- That the WS `Sessions` push does not blank `HardwareAccelerationType` for non-admins (irrelevant with an API key).
- That 10.10.x API-key `SessionsStart` fails at runtime. This is inferred from a null dereference in the v10.10.7 source.
- Behavior on 10.9.x and older was not examined beyond spec diffs.
- No live server was queried. All JSON in `internal/providers/jellyfin/testdata/` is **synthesized from the schemas above**.

## 15. Fixtures

These live in `internal/providers/jellyfin/testdata/`. All are synthesized, and every DTO file was machine-validated against the 12.4.0 spec (names, types, enums, Guid and date formats). See the `README.md` there.

| File | Contents |
|---|---|
| `system_info_public.json` | `GET /System/Info/Public` |
| `system_info.json` | `GET /System/Info` |
| `sessions.json` | `GET /Sessions`: a DirectPlay movie (1080p H.264 SDR); a Transcode episode (4K HEVC HDR10 + EAC3 5.1 to 1080p H.264/AAC, `vaapi`, three transcode reasons); Waywatch's own idle API-key session |
| `users.json` | `GET /Users`: admin, normal user with a parental rating and bitrate limit, disabled user |
| `activity_log_entries.json` | `GET /System/ActivityLog/Entries`: playback start/stop and session-start entries |
| `playback_reporting_query.json` | `POST /user_usage_stats/submit_custom_query` response. Server-local `DateCreated` (UTC-8 assumed), which lines up about 20 s after the matching activity-log start entries. |

## Incremental listing (changed since)

Adapter state: `SupportsChangedSince()` is **true** for the API and local paths.

API: `GET /Items?minDateLastSaved=<ISO-8601 UTC>&minDateLastSavedForUser=<same>`,
sent as `2026-12-21T10:00:00.0000000Z`. Both parameters are sent with the same
value on purpose.

Verified from source (jellyfin/jellyfin):
- Both are `DateTime?` query parameters, "Optional. The minimum last saved date. Format = ISO",
  converted with `ToUniversalTime()`
  ([`ItemsController.cs`](https://github.com/jellyfin/jellyfin/blob/master/Jellyfin.Api/Controllers/ItemsController.cs)).
- 10.11: `e.DateLastSaved != null && e.DateLastSaved >= value` for each
  ([`BaseItemRepository.cs`, release-10.11.z](https://github.com/jellyfin/jellyfin/blob/release-10.11.z/Jellyfin.Server.Implementations/Item/BaseItemRepository.cs), around line 1874).
  So the bound is inclusive, and an item with no `DateLastSaved` is excluded by the API.
- 10.9 and 10.10: the `MinDateLastSaved` clause is written as
  `DateLastSaved>=@MinDateLastSavedForUser` but binds `@MinDateLastSaved`
  ([`SqliteItemRepository.cs`, release-10.10.z](https://github.com/jellyfin/jellyfin/blob/release-10.10.z/Emby.Server.Implementations/Data/SqliteItemRepository.cs), around line 3258),
  so `minDateLastSaved` alone compares with an unbound (null) value and matches
  nothing. Sending `minDateLastSavedForUser` as well binds it and makes the
  clause work; on 10.11 the two are identical.

Local (jellyfin.db, 10.11+): `BaseItems.DateLastSaved` (`DateTime?`, entity
[`BaseItemEntity.cs`](https://github.com/jellyfin/jellyfin/blob/release-10.11.z/src/Jellyfin.Database/Jellyfin.Database.Implementations/Entities/BaseItemEntity.cs)),
EF Core text such as `2026-12-21 10:00:00.5` (fraction trimmed). Compared as
`strftime('%Y-%m-%d %H:%M:%f', DateLastSaved) >= bound` (millisecond, UTC). A
row with a null or unreadable `DateLastSaved` is returned, not dropped. A
database without the column falls back to the API. Paging and cursor are
unchanged (offset over `DateCreated, SortName, Id`).

Not verified: a live run against a server (no result is recorded); items whose
`DateLastSaved` is null are not returned by the API path.
