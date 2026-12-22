# Emby Server API: reference for the Waywatch Emby provider

Researched 2026-12-14 for the Waywatch Emby adapter (`internal/providers/emby`).

**Method.** Every endpoint and field below comes from one of these primary sources:

- The Emby SDK repository, which is the source of dev.emby.media. It includes the generated OpenAPI 3 specs at `Resources/OpenApi/openapi_v3.json`. We read the specs from six release tags so we could see when each field was added (table below).
- The dev.emby.media docs pages. Each cited URL returned HTTP 200 on 2026-12-14. A bogus path on the same site returns 404, so these are real pages, not soft-404s.
- The last open-source Emby server tree, `MediaBrowser/Emby@master` (version 3.5.3, last commit 2018-09-20). It shows protocol behaviour that the OpenAPI spec does not describe, such as the WebSocket subscription protocol. Treat it as historical evidence: the 4.x server is closed source.
- Emby's official Kodi add-on, `MediaBrowser/plugin.video.emby` on the `next-gen-dev-python3` branch, pushed 2026-12-05. It is a current first-party client and shows how Emby's own developers call the API today.
- The Playback Reporting plugin source, `faush01/playback_reporting` on `develop` at commit `30d39f9` (2025-06-04).
- The Jellyfin stable OpenAPI (`https://api.jellyfin.org/openapi/jellyfin-openapi-stable.json`, fetched 2026-12-14, `info.version` 12.4.0) and `jellyfin/jellyfin@master`. These were used only for the Jellyfin comparison section.

Anything we could not tie to a primary source is marked **UNVERIFIED**. Forum posts are cited only where nothing better exists, and are labelled as forum sources.

> [!note] Checked against Emby 4.10.3.0 on 2026-12-17
> A live run ([live-verification.md](live-verification.md)) settled several
> items still marked UNVERIFIED below. On that server:
>
> - **Identity and access**
>   - `/System/Info/Public` answered without credentials.
>   - A dashboard API key passed `/Users/Query` and `/Devices`.
>   - The key could open `/embywebsocket` and subscribe with `SessionsStart`.
> - **IDs**
>   - Item and library IDs were short numeric strings.
>   - `ReportedDeviceId` equalled the session `DeviceId`.
>   - The library `ItemId` worked as `ParentId`.
>   - `/Items` without a user ID worked with an API key.
> - **Sessions**
>   - `NowPlayingItem` in `/Sessions` included `MediaStreams`, and no
>     `PlayState.MediaSource` was sent.
>   - `RemoteEndPoint` was a bare address with no port (`127.0.0.1`, and
>     `::1` for a session over IPv6 loopback).
>   - `DisplayMessage` parameters were accepted as query strings.
> - **TranscodingInfo**
>   - `Bitrate` is bits per second.
>   - `CompletionPercentage` is on a 0–100 scale.
>   - `AudioChannels` is **not** the output channel count.
> - **Playback Reporting** was free in the plugin catalog (version 2.1.0.7).
>
> Other Emby versions remain unchecked.

> [!note] Checked again against Emby 4.10.3.0 on 2026-12-18
> A second run ([live-verification.md](live-verification.md#second-run-2026-12-18))
> settled more items:
>
> - **Library listing.** `/Items` with an API key and no user ID honoured
>   `Fields=MediaSources`, and every listed file had `Size` and `Bitrate`
>   both at the top level and in its media source. Null fields were omitted.
>   `Limit=0` returned `TotalRecordCount` with an empty `Items` list.
> - **Bare endpoints.** `GET /Users` (a bare array) and
>   `GET /Library/VirtualFolders` both still answered with an API key.
>   Waywatch keeps using `/Users/Query` and `/Library/VirtualFolders/Query`.
> - **Policies.** A **partial** body to `POST /Users/{Id}/Policy` resets
>   every field it leaves out: posting only `IsDisabled` cleared
>   `BlockedTags`, turned `EnableContentDownloading` back on and removed
>   `AuthenticationProviderId`. The full-object pattern is required, not
>   just safe. The answer was 204 with no body. Emby fills in
>   `AuthenticationProviderId` only at the account's first sign-in.
> - **Disabled accounts.** A disabled account's sign-in was refused with
>   403, and an access token issued before it was disabled was refused with
>   401.
> - **Images** were served without any credentials.
> - **`/Plugins`** is an array of `{Name, Version, ConfigurationFileName,
>   Description, Id, ImageTag}`. `/Features` listed only
>   `notifications` and `notifications.webhooknotifications`.
> - **`HardwareAccelerationRequiresPremiere`** was `true` on a server
>   without Emby Premiere. What it means is still not documented.
> - **Activity log types** are dotted lower-case names on 4.10, not the 3.5
>   names: `user.authenticated`, `user.created`, `user.deleted`,
>   `user.passwordchanged`, `user.policyupdated`, `plugins.plugininstalled`
>   and `plugins.pluginupdated` were seen. `UserId` was the user's short
>   internal number (`"2"`), not the user `Id`. Playback entries were not
>   produced in this run.
> - **Binding.** Emby listened on every interface (`::` for HTTP, UDP 7359
>   and 1900) even with `LocalNetworkAddresses` set to `127.0.0.1`.

| Source | Ref / date |
|---|---|
| MediaBrowser/Emby.SDK `master` | `45e7301` (2026-10-20), `Version.txt` = "4.10.2.0 Release" |
| MediaBrowser/Emby.SDK tags compared | `4.7.5.0`, `4.8.0.80`, `4.8.11.0`, `4.9.1.90`, `4.9.3.0`, `4.10.2.0`, `4.11.0.24-Beta` |
| MediaBrowser/Emby.Releases (GitHub releases) | listed 2026-12-14 |
| MediaBrowser/Emby `master` (open source, 3.5.3) | last commit 2018-09-20 |
| MediaBrowser/plugin.video.emby `next-gen-dev-python3` | pushed 2026-12-05 |
| faush01/playback_reporting `develop` | `30d39f9` (2025-06-04) |

Note: the online OpenAPI file at `dev.emby.media/Download/openapi_v2_noversion.json` returns 404. Use the files in the SDK repo, or ask a live server: `GET /emby/openapi`, `/emby/openapi.json`, `/emby/swagger` and `/emby/swagger.json` are all documented as "No authentication required" ([OpenApiService](https://dev.emby.media/reference/RestAPI/OpenApiService.html)).

---

## 0. Versions

- **Current stable: 4.10.3.0**, published 2026-12-04 and marked "Latest" on GitHub (`gh release list -R MediaBrowser/Emby.Releases`). The previous stable releases are 4.10.2.0 (2026-10-20), 4.10.1.0 (2026-09-29) and 4.10.0.40 (2026-09-08). The 4.9 line ended with 4.9.5.0 (2026-05-18).
- **Current beta: 4.11.0.24** (2026-12-09). Beta API docs are at `https://betadev.emby.media/`.
- **The newest SDK/OpenAPI release is 4.10.2.0.** There is no SDK tag for 4.10.3.0. The 4.11.0.24-Beta spec makes no changes to any DTO below except small additions (listed in section 13), so 4.10.3.0 is very unlikely to differ.

**Recommended minimum: Emby Server 4.8.0.80**, the first 4.8 stable release, published 2024-02-01. Reasons, all from the spec diffs:

- `SessionInfo.InternalDeviceId`, `TranscodingInfo.ProcessStatistics`, `MediaStream.ExtendedVideoType`/`ExtendedVideoSubType` (the HDR / Dolby Vision type), and `DeviceInfo.InternalId`/`IpAddress` first appear in 4.8.0.80. None of them is in 4.7.5.0.
- From 4.8.0.80 through 4.11.0.24-Beta, no field this adapter needs was removed from SessionInfo, PlayerStateInfo, TranscodingInfo, MediaStream, UserDto, UserPolicy, DeviceInfo, ActivityLogEntry, TaskInfo, PublicSystemInfo, SystemInfo, VirtualFolderInfo, ItemCounts or AuthenticationResult. The only removals were `UserDto.HasConfiguredEasyPassword` and `UserPolicy.BlockedMediaFolders`, and the adapter does not use either.
- Some fields are 4.9+ only, so treat them as optional: `PlayerStateInfo.MediaSource` (4.9.1.90+), `VirtualFolderInfo.PrimaryImageTag` (4.9.1.90+), `SessionInfo.PartyId` (4.9.1.90+) and `SystemInfo.IsInMaintenanceMode` (4.9.1.90+).

If supporting 4.7 matters, it works by ignoring the 4.8-only fields above. The supported-version claim is then less useful, and we do not recommend it.

---

## 1. Base URL, path prefix and conventions

- **Base path.** The docs say: "The Emby Server API can be reached via: `http[s]://hostname:port/emby/{apipath}`" ([REST API index](https://dev.emby.media/doc/restapi/index.html)). The OpenAPI `servers[0].url` is `http://emby.media/emby`, and the API-key doc's example is `http://localhost:8096/emby/System/Info?api_key=...` ([API-Key Authentication](https://dev.emby.media/doc/restapi/API-Key-Authentication.html)). **Use `{baseURL}/emby/{Path}` for every REST call.**
  - Historical evidence: the 3.5 server registered each route four times — bare, `/emby`, `/mediabrowser` and `/emby/emby` (`Emby.Server.Implementations/HttpServer/HttpListenerHost.cs`, `NormalizeEmbyRoutePath` and siblings). The official Kodi add-on still calls paths such as `Sessions` relative to the configured server URL (`emby/api.py` lines 805–835). Unprefixed paths probably still work, but the documented form is `/emby/...`, so use that.
  - A user may put Emby behind a reverse proxy with an extra sub-path. Let them configure the base URL and append `/emby`.
- **JSON property names are PascalCase** (`SessionInfo.NowPlayingItem`, `PlayState.PositionTicks`). Go struct tags must match exactly.
- **IDs are opaque strings.** In the docs' examples, user and session IDs are 32-character lowercase hex with no dashes (for example `"UserId": "e8837bc1ad67520e8cd2f629e3155721"` in [Remote Control](https://dev.emby.media/doc/restapi/Remote-Control.html)). Do not parse them as GUIDs or integers. Some objects also carry int64 `InternalId` / `InternalDeviceId`. That 4.x item IDs are short numeric strings is **UNVERIFIED**; treat them as opaque either way.
- **Ticks:** .NET ticks, 10,000,000 per second (`PositionTicks`, `RunTimeTicks`). Note that `TranscodingInfo.TranscodingPositionTicks` and `TranscodingStartPositionTicks` are typed `number(double)`, not int64. Decode them into `float64`.
- **Dates:** ISO 8601 with 7 fractional digits and a `Z` suffix, for example `"LastActivityDate": "2014-05-15T09:52:52.5898360Z"` ([Remote Control](https://dev.emby.media/doc/restapi/Remote-Control.html)). Go's `time.Time` JSON unmarshal (RFC 3339) accepts this.
- **Optional fields:** treat every field as optional (pointer or zero value). Whether the server omits nulls or sends `null` is **UNVERIFIED**.
- **Enums:** the spec defines string enums (for example `PlayMethod`). New values appear between versions — `TranscodeReason` gained `VideoCodecTagNotSupported` in 4.11 beta — so decode every enum as a plain `string`.
- **Spec auth annotations:** the generated spec labels almost every operation "Requires authentication as user" or "...as administrator". It also gives that label to endpoints that are public in practice (see 2.2), so treat these labels as approximate.

---

## 2. Authentication

### 2.1 API keys (recommended for Waywatch)

Source: [API-Key Authentication](https://dev.emby.media/doc/restapi/API-Key-Authentication.html) and OpenAPI `components.securitySchemes.apikeyauth`.

- **Created in the dashboard:** Server Dashboard → Advanced → Security → Add (the docs' wording: "Under Expert click Advanced. On the top bar click Security. Click Add..."). The docs recommend one key per integration.
- **Sending the key**, either way works:
  - Header `X-Emby-Token: <key>`
  - Query parameter `?api_key=<key>`
- Keys are "not tied to a certain user's context" (API-key doc). Keys can also be managed over the API: `GET/POST /Auth/Keys` and `DELETE /Auth/Keys/{Key}` (admin) ([getAuthKeys](https://dev.emby.media/reference/RestAPI/SessionsService/getAuthKeys.html)). The `GET /Auth/Keys` response schema is not declared ("Response content unknown").
- **UNVERIFIED:** that an API key passes every "Requires authentication as administrator" check, such as `/Users/Query`, `/Devices` and `/System/ActivityLog/Entries`. The docs describe keys as the integration mechanism but never say "admin-equivalent". Check this in the first integration test against a real server, and show a clear error if it returns 401 or 403.
- **Do not use** an API key to mint user tokens through `/Users/{Id}/Authenticate`. A forum thread reports that this stopped working in 4.8.0.39, and Emby staff did not endorse it ([forum topic 121627](https://emby.media/community/topic/121627-request-to-restore-api-key-authentication-for-token-generation), forum source).

### 2.2 User login (username/password → access token)

Source: [User Authentication](https://dev.emby.media/doc/restapi/User-Authentication.html) and [postUsersAuthenticatebyname](https://dev.emby.media/reference/RestAPI/UserService/postUsersAuthenticatebyname.html).

- **`POST /emby/Users/AuthenticateByName`**
  - Required header: `X-Emby-Authorization` (or `Authorization`). The spec says: "The authorization header can be either named 'Authorization' or 'X-Emby-Authorization'. It must be of the following schema: `Emby UserId="(guid)", Client="(string)", Device="(string)", DeviceId="(string)", Version="string", Token="(string)"`".
    - Example from the docs: `Authorization=Emby UserId="e8837bc1-ad67-520e-8cd2-f629e3155721", Client="Android", Device="Samsung Galaxy SIII", DeviceId="xxx", Version="1.0.0.0"`. Omit `UserId` and `Token` before login.
    - Waywatch should send a stable `DeviceId` (persist one per Waywatch install), `Client="Waywatch"`, `Device=<hostname>` and `Version=<waywatch version>`.
  - JSON body (schema `AuthenticateUserByName`): `{ "Username": string, "Pw": string }`. The prose doc says "pw - password in plain text"; the schema property is `Pw`.
  - Status codes: 200 means success; anything 4xx or 5xx is a failure (docs).
  - Response `Authentication.AuthenticationResult`:

    | Field | Type |
    |---|---|
    | `User` | `UserDto` (section 6) |
    | `SessionInfo` | `Session.SessionInfo` (section 3) |
    | `AccessToken` | string |
    | `ServerId` | string |

- Send `AccessToken` on later requests as `X-Emby-Token` (docs: "This should be included in all subsequent Http requests using the header X-Emby-Token"). It can also go as `Token="..."` inside `X-Emby-Authorization`, per the spec's header schema.
- Logout: `POST /emby/Sessions/Logout` revokes the token (docs). A 401 means the token was revoked.
- Store tokens per `ServerId`. The docs advise this to avoid sending one server's token to another.
- `GET /emby/Users/Public` returns `UserDto[]` for the login screen ([getUsersPublic](https://dev.emby.media/reference/RestAPI/UserService/getUsersPublic.html)).

**Recommendation:** use API keys. Username/password login creates a real session that shows up in `/Sessions` and in the dashboard's device list.

---

## 3. Server identity

### `GET /emby/System/Info/Public` → `PublicSystemInfo`

[getSystemInfoPublic](https://dev.emby.media/reference/RestAPI/SystemService/getSystemInfoPublic.html)

| Field | Type |
|---|---|
| `LocalAddress` | string |
| `LocalAddresses` | string[] |
| `WanAddress` | string |
| `RemoteAddresses` | string[] |
| `ServerName` | string |
| `Version` | string (for example `"4.10.3.0"`) |
| `Id` | string (server ID) |

Auth: the 4.10.2.0 spec says "Requires authentication as user". The 3.5 source declares `GetPublicSystemInfo` without `[Authenticated]`, while `/System/Info` has `[Authenticated(...)]` (`MediaBrowser.Api/System/SystemService.cs` lines 24–32). That 4.x still serves it without auth is **UNVERIFIED**. The adapter should call it without credentials first and retry with `X-Emby-Token` on a 401.

### `GET /emby/System/Info` (authenticated) → `SystemInfo`

[getSystemInfo](https://dev.emby.media/reference/RestAPI/SystemService/getSystemInfo.html)

`SystemInfo` has all the `PublicSystemInfo` fields above, plus:

| Field | Type |
|---|---|
| `SystemUpdateLevel` | enum string: `Release`, `Beta`, `Dev` |
| `OperatingSystemDisplayName`, `OperatingSystem`, `PackageName` | string |
| `HasPendingRestart`, `IsShuttingDown`, `HasUpdateAvailable`, `CanSelfRestart`, `CanSelfUpdate`, `CanLaunchWebBrowser` | bool |
| `IsInMaintenanceMode` | bool (4.9+) |
| `HasImageEnhancers` | bool (4.9+) |
| `SupportsLibraryMonitor`, `SupportsLocalPortConfiguration`, `SupportsWakeServer`, `SupportsHttps`, `SupportsAutoRunAtStartup` | bool |
| `HardwareAccelerationRequiresPremiere` | bool |
| `WebSocketPortNumber`, `HttpServerPortNumber`, `HttpsPortNumber` | int32 |
| `CompletedInstallations` | `InstallationInfo[]` |
| `WakeOnLanInfo` | `WakeOnLanInfo[]` (4.8.11+) |
| `ProgramDataPath`, `ItemsByNamePath`, `CachePath`, `LogPath`, `InternalMetadataPath`, `TranscodingTempPath` | string |

Useful for diagnostics: `HasPendingRestart`, `HasUpdateAvailable`, `IsShuttingDown`, `IsInMaintenanceMode`, `SystemUpdateLevel`, `HardwareAccelerationRequiresPremiere` and `OperatingSystemDisplayName`.

Other related endpoints:

- `GET /emby/System/Ping` (also POST/HEAD) is a health check.
- `GET /emby/System/Endpoint` → `{ IsLocal: bool, IsInNetwork: bool }`.

### Telling Emby from Jellyfin using only the public info

- Emby's `PublicSystemInfo` has **no `ProductName`, `OperatingSystem` or `StartupWizardCompleted`**. That holds in every spec from 4.7.5.0 to 4.11.0.24-Beta.
- Jellyfin's `PublicSystemInfo` has `LocalAddress, ServerName, Version, ProductName, OperatingSystem, Id, StartupWizardCompleted`. `ProductName` is documented as "the AssemblyProduct name" (Jellyfin stable OpenAPI).
- Detection rule:
  - `ProductName` present → Jellyfin (or another fork); hand off to the Jellyfin provider.
  - `ProductName` and `StartupWizardCompleted` both absent, and `Version` matches `^4\.\d+\.\d+\.\d+$` → Emby.
  - Emby versions are four-part 4.x (4.8–4.11 between 2024 and 2026). Jellyfin's are not 4.x.
- Emby's `/System/Info/Public` also returns `WanAddress`, `LocalAddresses` and `RemoteAddresses`, which Jellyfin's does not.
- A second signal after authenticating: Emby's `SystemInfo` has `HardwareAccelerationRequiresPremiere` and `SystemUpdateLevel`, which are not in Jellyfin's `SystemInfo`.
- That the actual `ProductName` value is "Jellyfin Server" is **UNVERIFIED** here, because the spec gives only the description. Do not match on the value; match on whether the key is present.

---

## 4. Sessions

### `GET /emby/Sessions` → `Session.SessionInfo[]` (a bare JSON array)

[getSessions](https://dev.emby.media/reference/RestAPI/SessionsService/getSessions.html). Labelled "Requires authentication as user".

Optional query parameters:

| Parameter | Meaning |
|---|---|
| `ControllableByUserId` | only sessions this user may remote-control |
| `DeviceId` | filter by device |
| `Id` | filter by session ID |

There is **no `ActiveWithinSeconds`** parameter; that is Jellyfin-only. Filter idle sessions client-side using `NowPlayingItem` and `LastActivityDate`.

#### `Session.SessionInfo`

| Field | Type | Notes |
|---|---|---|
| `Id` | string | session ID; use it in the control endpoints |
| `ServerId` | string | |
| `UserId` | string | empty for sessions with no user |
| `UserName` | string | |
| `UserPrimaryImageTag` | string | |
| `AdditionalUsers` | `SessionUserInfo[]` | `{UserId: string, UserName: string, UserInternalId: int64}` |
| `Client` | string | app name, for example "Emby Web", "Emby Theater" |
| `ApplicationVersion` | string | |
| `DeviceName` | string | |
| `DeviceId` | string | |
| `DeviceType` | string | values undocumented (**UNVERIFIED**) |
| `InternalDeviceId` | int64 | 4.8+; matches `Devices.DeviceInfo.InternalId` (the matching itself is **UNVERIFIED**) |
| `AppIconUrl` | string | |
| `RemoteEndPoint` | string (format `ipv4` in the spec) | client IP. The docs example is `"192.168.1.4"`. Whether IPv6 or a port can appear is **UNVERIFIED**; parse leniently with `net.SplitHostPort` and fall back to `net.ParseIP` |
| `Protocol` | string | 4.8+; values undocumented |
| `LastActivityDate` | date-time | |
| `PlayableMediaTypes` | string[] | |
| `SupportedCommands` | string[] | |
| `SupportsRemoteControl` | bool | |
| `NowPlayingItem` | `BaseItemDto` | absent or null when idle |
| `PlayState` | `PlayerStateInfo` | |
| `TranscodingInfo` | `TranscodingInfo` | present only while transcoding (presence semantics **UNVERIFIED**; key off `PlayState.PlayMethod`) |
| `PlaylistItemId` | string | |
| `PlaylistIndex`, `PlaylistLength` | int32 | |
| `PartyId` | string | 4.9+ (watch-party feature) |

There is **no** `NowViewingItem`, `IsActive`, `LastPlaybackCheckIn`, `LastPausedDate`, `NowPlayingQueue`, `Capabilities` or `SupportsMediaControl` in Emby's `SessionInfo`. Those are Jellyfin `SessionInfoDto` fields. The 2014-era docs example on the Remote Control page shows `NowViewingItem`, but the current schema does not have it.

#### `PlayerStateInfo` (`SessionInfo.PlayState`)

| Field | Type |
|---|---|
| `PositionTicks` | int64 |
| `CanSeek`, `IsPaused`, `IsMuted` | bool |
| `VolumeLevel` | int32 |
| `AudioStreamIndex`, `SubtitleStreamIndex` | int32 (index into `MediaStreams`) |
| `MediaSourceId` | string |
| `MediaSource` | `MediaSourceInfo` (4.9.1.90+, includes `MediaStreams`, `Bitrate`, `Container`, `Size`, `Path`, `RunTimeTicks`) |
| `PlayMethod` | enum string: **`Transcode`, `DirectStream`, `DirectPlay`** |
| `RepeatMode` | `RepeatNone`, `RepeatAll`, `RepeatOne` |
| `SleepTimerMode` | `None`, `AfterItem`, `AtTime` (4.9+) |
| `SleepTimerEndTime` | date-time (4.9+) |
| `SubtitleOffset` | int32 |
| `Shuffle` | bool (4.9+) |
| `PlaybackRate` | double |

4.11 beta adds `AspectRatio`, `CustomZoom` and `SubtitleEnableReason`.

#### `TranscodingInfo` (`SessionInfo.TranscodingInfo`)

| Field | Type | Notes |
|---|---|---|
| `AudioCodec`, `VideoCodec` | string | target codecs |
| `SubProtocol` | string | for example hls (values **UNVERIFIED**) |
| `Container` | string | |
| `IsVideoDirect`, `IsAudioDirect` | bool | copy versus re-encode for each stream |
| `Bitrate`, `AudioBitrate`, `VideoBitrate` | int32 | units are not stated in the spec; presumably bits/s (**UNVERIFIED**) |
| `Framerate` | float | transcoder output fps (**UNVERIFIED** semantics) |
| `CompletionPercentage` | double | 0–100 scale **UNVERIFIED** |
| `TranscodingPositionTicks` | **double** | |
| `TranscodingStartPositionTicks` | **double** | |
| `Width`, `Height` | int32 | output resolution |
| `AudioChannels` | int32 | |
| `TranscodeReasons` | `TranscodeReason[]` (JSON string array) | see enum below |
| `CurrentCpuUsage`, `AverageCpuUsage` | double | **deprecated**: "please use ProcessStatistics instead" |
| `CpuHistory` | `Tuple_Double-Double[]` | deprecated |
| `ProcessStatistics` | object | 4.8+: `CurrentCpu`, `AverageCpu`, `CurrentVirtualMemory`, `CurrentWorkingSet` (double), `Metrics` (`ProcessMetricPoint[]`) |
| `CurrentThrottle` | int32 | |
| `VideoDecoder`, `VideoEncoder` | string | |
| **`VideoDecoderIsHardware`, `VideoEncoderIsHardware`** | bool | the hardware-transcode flags (Emby's equivalent of Jellyfin's `HardwareAccelerationType`) |
| `VideoDecoderMediaType`, `VideoEncoderMediaType` | string | |
| `VideoDecoderHwAccel`, `VideoEncoderHwAccel` | string | name of the HW-accel API; values undocumented (**UNVERIFIED**) |
| `VideoPipelineInfo` | `Transcoding.VpStepInfo[]` | each step: `StepType` (enum: `Decoder, Encoder, Scaling, Deinterlace, SubtitleOverlay, ToneMapping, ColorConversion, SplitCaptions, TextSub2Video, GraphicSub2Video, GraphicSub2Text, BurnInTextSubs, BurnInGraphicSubs, ScaleSubs, TextMod, Censor, ShowSpeaker, StripStyles, ConnectTo, Rotate`), `StepTypeName`, `HardwareContextName`, `IsHardwareContext` (bool), `Name`, `Short`, `FfmpegName`, `FfmpegDescription`, `FfmpegOptions`, `Param`, `ParamShort` |
| `SubtitlePipelineInfos` | `VpStepInfo[][]` | |

Monitoring notes:

- **Hardware transcode:** `VideoDecoderIsHardware || VideoEncoderIsHardware`.
- **Tone mapping:** any `VideoPipelineInfo[].StepType == "ToneMapping"`.
- **Subtitle burn-in:** `StepType` is `BurnInTextSubs` or `BurnInGraphicSubs`.
- **CPU:** prefer `ProcessStatistics.CurrentCpu` and fall back to `CurrentCpuUsage`.

`TranscodeReason` values in 4.10.2.0: `ContainerNotSupported, VideoCodecNotSupported, AudioCodecNotSupported, ContainerBitrateExceedsLimit, AudioBitrateNotSupported, AudioChannelsNotSupported, VideoResolutionNotSupported, UnknownVideoStreamInfo, UnknownAudioStreamInfo, AudioProfileNotSupported, AudioSampleRateNotSupported, AnamorphicVideoNotSupported, InterlacedVideoNotSupported, SecondaryAudioNotSupported, RefFramesNotSupported, VideoBitDepthNotSupported, VideoBitrateNotSupported, VideoFramerateNotSupported, VideoLevelNotSupported, VideoProfileNotSupported, AudioBitDepthNotSupported, SubtitleCodecNotSupported, DirectPlayError, VideoRangeNotSupported, SubtitleContentOptionsEnabled, ExternalAudioNotSupported, AudioDelayNotSupported`. 4.11 beta adds `VideoCodecTagNotSupported`.

#### `BaseItemDto` (`NowPlayingItem`): fields that matter

| Field | Type |
|---|---|
| `Id`, `ServerId`, `Name`, `Type` | string. `Type` is the item type: "Movie", "Episode", "Audio", "TvChannel", and so on |
| `MediaType` | string |
| `SeriesName`, `SeriesId`, `SeasonId`, `SeasonName` | string |
| `IndexNumber` (episode), `ParentIndexNumber` (season) | int32 |
| `ProductionYear` | int32 |
| `PremiereDate`, `DateCreated` | date-time |
| `RunTimeTicks` | int64 |
| `Container`, `Path`, `FileName` | string |
| `Size` | int64 |
| `Bitrate`, `Width`, `Height` | int32 |
| `Album`, `AlbumId`, `AlbumArtist`, `AlbumPrimaryImageTag` | string |
| `Artists` | string[] |
| `ArtistItems` | `NameIdPair[]` = `{Name, Id}` |
| `ImageTags` | object, a map from image type to tag, for example `{"Primary":"<tag>"}` |
| `BackdropImageTags`, `ParentBackdropImageTags` | string[] |
| `SeriesPrimaryImageTag`, `PrimaryImageItemId`, `ParentThumbItemId`, `ParentThumbImageTag`, `ParentBackdropItemId` | string |
| `ParentId`, `CollectionType`, `ChannelId`, `ChannelName`, `OfficialRating`, `ExtraType` | string |
| `ProviderIds` | object, a string→string map (`ProviderIdDictionary`) |
| `MediaStreams` | `MediaStream[]` |
| `MediaSources` | `MediaSourceInfo[]` |
| `UserData` | `UserItemDataDto` = `{Rating, PlayedPercentage, UnplayedItemCount, PlaybackPositionTicks, PlayCount, IsFavorite, LastPlayedDate, Played, Key, ItemId, ServerId}` |

Whether `NowPlayingItem` inside `/Sessions` includes `MediaStreams` is **UNVERIFIED**. The schema allows it, but the server may trim the DTO. On 4.9+, `PlayState.MediaSource.MediaStreams` is the reliable source of stream data. On 4.8, fall back to `GET /emby/Items?Ids={id}&Fields=MediaStreams,Path` (or `MediaSources`) and cache the result per item.

#### `MediaStream` (codec, resolution, HDR)

| Field | Type |
|---|---|
| `Type` | `MediaStreamType`: `Unknown, Audio, Video, Subtitle, EmbeddedImage, Attachment, Data` |
| `Index` | int32 |
| `Codec`, `CodecTag`, `Profile` | string |
| `Level` | double |
| `Language`, `DisplayLanguage`, `Title` | string |
| **`DisplayTitle`** | string |
| `BitRate` | int32 (from ffprobe `bit_rate`) |
| `BitDepth`, `RefFrames`, `Rotation` | int32 |
| `Width`, `Height` | int32 |
| `AverageFrameRate`, `RealFrameRate` | float |
| `AspectRatio`, `PixelFormat` | string |
| `IsInterlaced`, `IsAnamorphic`, `IsAVC` | bool |
| `ColorTransfer`, `ColorPrimaries`, `ColorSpace` | string |
| **`VideoRange`** | string (read-only computed property; value set undocumented, **UNVERIFIED**) |
| **`ExtendedVideoType`** | `ExtendedVideoTypes` (4.8+): `None, Hdr10, Hdr10Plus, HyperLogGamma, DolbyVision` |
| **`ExtendedVideoSubType`** | `ExtendedVideoSubTypes` (4.8+): `None, Hdr10, HyperLogGamma, Hdr10Plus0, DoviProfile02, DoviProfile10, DoviProfile22, DoviProfile30, DoviProfile42, DoviProfile50, DoviProfile61, DoviProfile76, DoviProfile81, DoviProfile82, DoviProfile83, DoviProfile84, DoviProfile85, DoviProfile92` |
| `ExtendedVideoSubTypeDescription` | string |
| `Channels`, `SampleRate` | int32 |
| `ChannelLayout` | string |
| `IsDefault`, `IsForced`, `IsHearingImpaired`, `IsExternal`, `IsTextSubtitleStream`, `SupportsExternalStream` | bool |
| `DeliveryMethod` | `Encode, Embed, External, Hls, VideoSideData` |
| `DeliveryUrl`, `Path` | string |

4.11 beta adds `DolbyVisionLevel`.

**For HDR classification, use `ExtendedVideoType`.** Use `VideoRange` only as a display hint.

---

## 5. Session control

Both endpoints are labelled "Requires authentication as user" and return 200 with an empty body on success.

### Stop playback: `POST /emby/Sessions/{Id}/Playing/Stop`

[postSessionsByIdPlayingByCommand](https://dev.emby.media/reference/RestAPI/SessionsService/postSessionsByIdPlayingByCommand.html)

- `{Command}` is a path enum: `Stop, Pause, Unpause, NextTrack, PreviousTrack, Seek, Rewind, FastForward, PlayPause, SeekRelative`.
- The spec declares a required JSON body `PlaystateRequest` = `{ Command: PlaystateCommand, SeekPositionTicks: int64, ControllingUserId: string }`.
- The official Kodi add-on sends Stop and Pause with **no body** (`Content-Length: 0`; `emby/api.py` line 835 together with `emby/http.py` lines 132–138).
- Recommendation: send `Content-Type: application/json` with body `{"Command":"Stop"}`. It satisfies the spec and is harmless.
- Docs: `/Sessions/{Id}/Playing/Seek?SeekPositionTicks=xxx` ([Remote Control](https://dev.emby.media/doc/restapi/Remote-Control.html)).

### Send a message: `POST /emby/Sessions/{Id}/Message`

[postSessionsByIdMessage](https://dev.emby.media/reference/RestAPI/SessionsService/postSessionsByIdMessage.html)

- In the spec these are **query parameters**:
  - `Text` (string, required)
  - `Header` (string, required)
  - `TimeoutMs` (int64, optional; "If omitted the user will have to confirm viewing the message")
- No request body is declared.
- The official Kodi add-on sends the same fields as a JSON **body** (`{"Header":..., "Text":...}`; `emby/api.py` line 813 together with `http.py` line 133). This suggests the server binds either source, but that is **UNVERIFIED** as a contract.
- **Use query parameters**, as the spec says. This differs from Jellyfin, which takes a JSON body `MessageCommand`.
- Alternative: `POST /emby/Sessions/{Id}/Command` with body `GeneralCommand` = `{Name: "DisplayMessage", ControllingUserId, Arguments: {Header, Text, TimeoutMs}}` ([Remote Control](https://dev.emby.media/doc/restapi/Remote-Control.html)).
- Clients that lack `DisplayMessage` in `SessionInfo.SupportedCommands` probably will not show the message (**UNVERIFIED**). Check `SupportedCommands` and `SupportsRemoteControl` before offering the action in the UI.

There is no documented server-side "terminate session with reason" endpoint like Plex's. Stop plus Message is the available combination.

---

## 6. WebSocket

Sources:

- [Web Socket doc](https://dev.emby.media/doc/restapi/Web-Socket.html)
- The plugin API reference for [BasePeriodicWebSocketListener](https://dev.emby.media/reference/pluginapi/MediaBrowser.Controller.Net.BasePeriodicWebSocketListener-2.html)
- 3.5 source: `MediaBrowser.Controller/Net/BasePeriodicWebSocketListener.cs` (at commit `389e387`), `MediaBrowser.Api/Session/SessionInfoWebSocketListener.cs`, `Emby.Server.Implementations/Session/SessionWebSocketListener.cs`
- The Kodi add-on's `emby/websocket.py` and `hooks/websocket.py`

**URL**

- The doc gives `ws://{host}?api_key={authenticationtoken}&deviceId={deviceId}`, made by swapping `http:`→`ws:` and `https:`→`wss:` in the server URL.
- The official Kodi add-on connects to **`{serverUrl}/embywebsocket?api_key={AccessToken}&deviceId={DeviceId}`** (`emby/websocket.py` line 155).
- Use `wss?://host:port/embywebsocket?api_key=<token>&deviceId=<waywatch-device-id>`.
- In 3.5 the server resolved the connection to a session using `api_key` and `deviceId` (`SessionWebSocketListener.GetSession`: `_sessionManager.GetSessionByAuthenticationToken(token, deviceId, remoteEndpoint)`). If it found no session, it logged "Unable to determine session based on url" and did not attach a controller.
- **UNVERIFIED:** that a dashboard **API key**, as opposed to a user access token from AuthenticateByName, can open a working WebSocket on 4.x. Implement polling of `GET /Sessions` as the baseline, and add the WebSocket as an optional accelerator.

**Message envelope** (both directions):

```json
{ "MessageType": "Sessions", "Data": <string | object | array> }
```

**Subscribing to periodic feeds (`{Name}Start` / `{Name}Stop`).** The client sends:

```json
{ "MessageType": "SessionsStart", "Data": "0,2000" }
```

- `Data` is `"<initialDelayMs>,<intervalMs>"`, comma-separated, parsed as `long` (3.5 `BasePeriodicWebSocketListener.Start`: `var vals = message.Data.Split(','); dueTimeMs = long.Parse(vals[0]); periodMs = long.Parse(vals[1])`).
- To stop the feed, send `{"MessageType":"SessionsStop","Data":""}`.
- The server replies with messages whose `MessageType` equals the listener `Name`.
- Session events (start/end, playback start/stop/progress, capability changes) force an immediate send. Other sends are throttled to `intervalMs`.
- The Kodi add-on still uses this protocol today: `{"MessageType": "ScheduledTasksInfoStart", "Data": "0,1500"}` (`emby/websocket.py` line 172).

Listener names in the 3.5 source:

| Start message | Response `MessageType` | `Data` |
|---|---|---|
| `SessionsStart` | `Sessions` | `SessionInfo[]` (same shape as `GET /Sessions`) |
| `ScheduledTasksInfoStart` | `ScheduledTasksInfo` | `TaskInfo[]` |
| `ActivityLogEntryStart` | `ActivityLogEntry` | activity log entries (shape **UNVERIFIED**; poll the REST endpoint instead) |

That the 4.x server still offers all three is verified only for `ScheduledTasksInfo` (current Kodi add-on). `SessionsStart` on 4.x is **UNVERIFIED** but highly likely. Whether `SessionsStart` requires an admin token is **UNVERIFIED**.

**Server-pushed message types**

Each row gives a primary source: the doc, the 3.5 source, or the current Kodi handler (`hooks/websocket.py`).

| MessageType | Data | Source |
|---|---|---|
| `Sessions` | `SessionInfo[]` | 3.5 `SessionInfoWebSocketListener` |
| `ScheduledTasksInfo` | `TaskInfo[]` | 3.5 listener; Kodi `hooks/websocket.py` line 175 |
| `ScheduledTaskEnded` | `TaskResult` (admin sessions) | 3.5 `ServerEventNotifier.cs` line 95 |
| `LibraryChanged` | `{ItemsAdded: string[], ItemsUpdated: string[], ItemsRemoved: string[], FoldersAddedTo: string[], FoldersRemovedFrom: string[]}` (per user) | 3.5 `LibraryChangedNotifier.cs` lines 345–384; Kodi line 401 reads `ItemsUpdated`, `ItemsAdded` and `ItemsRemoved` |
| `UserDataChanged` | `{UserId: string, UserDataList: UserItemDataDto[]}` | doc; Kodi line 333 |
| `RefreshProgress` | `{ItemId: string, Progress: string}` (admin) | 3.5 `LibraryChangedNotifier.cs` lines 105–126 |
| `UserUpdated` / `UserPolicyUpdated` / `UserConfigurationUpdated` | `UserDto` | 3.5 `ServerEventNotifier.cs` lines 127–151 |
| `UserDeleted` | user ID string | doc; 3.5 source |
| `PackageInstalling`, `PackageInstallationCompleted`, `PackageInstallationFailed`, `PackageInstallationCancelled`, `PluginUninstalled` | installation/plugin info (admin) | 3.5 `ServerEventNotifier.cs` |
| `RestartRequired` | empty | doc; 3.5 `SessionManager.cs` line 1221 |
| `ServerRestarting`, `ServerShuttingDown` | empty | doc; 3.5 `SessionManager.cs` lines 1248 and 1277; Kodi lines 433 and 442 |
| `GeneralCommand`, `Play`, `Playstate` | remote-control commands sent *to* this client | doc |
| `NotificationAdded`, `NotificationsMarkedRead` | | doc |

**`PlaybackStart` / `PlaybackStopped` are not WebSocket message types in any Emby source we found.** The doc does not list them. In the 3.5 source, the `PlaybackStart`/`PlaybackStopped` session-manager events only trigger a forced `Sessions` push, and no message with those names is sent. Those names belong to Jellyfin-era clients and Emby's server-side .NET events. **Derive start and stop by diffing successive `Sessions` snapshots** (key: session `Id` + `NowPlayingItem.Id` + `PlayState.MediaSourceId`). The Playback Reporting plugin uses the same approach for its stop detection (section 12).

**Keepalive.**

- Emby documents **no** application-level `KeepAlive` or `ForceKeepAlive` message; those are Jellyfin's (they appear in Jellyfin's `SessionMessageType` enum and not in any Emby source).
- The Kodi add-on answers WebSocket control-frame pings (opcode 0x9 → pong 0xA) and sends no app-level keepalive (`emby/websocket.py`).
- Recommendation: rely on standard WebSocket ping/pong (Go: `nhooyr.io/websocket` or `gorilla/websocket` ping handlers). Send a client ping every 30 s. Reconnect with backoff, and re-send `SessionsStart` after each reconnect.
- That the server itself sends pings, and any idle timeout it enforces, are **UNVERIFIED**.

---

## 7. Users

### `GET /emby/Users/Query` (admin) → `QueryResult_UserDto`

[getUsersQuery](https://dev.emby.media/reference/RestAPI/UserService/getUsersQuery.html)

Optional query parameters:

| Parameter | Type / meaning |
|---|---|
| `IsHidden`, `IsDisabled` | bool |
| `StartIndex`, `Limit` | int32 |
| `NameStartsWithOrGreater` | string |
| `SortOrder` | `Ascending` or `Descending` |

The response is `{ "Items": UserDto[], "TotalRecordCount": int32 }`.

**`GET /emby/Users` (a bare array) is not in any Emby OpenAPI spec from 4.7.5.0 through 4.11.0.24-Beta.**

- It existed in 3.5 (`MediaBrowser.Api/UserService.cs`: `[Route("/Users", "GET")] [Authenticated] class GetUsers : IReturn<UserDto[]>`).
- A 2020 forum post says `../emby/Users?api_key=...` returns all users ([forum topic 88697](https://emby.media/community/topic/88697-search-user-api/), forum source).
- It still answered on 4.10.3.0 (checked 2026-12-18); it is not in the 4.x specs, so **use `/Users/Query`.**

Other user endpoints:

- `GET /emby/Users/{Id}` → `UserDto` (user auth).
- `GET /emby/Users/Public` → `UserDto[]`.

#### `UserDto`

| Field | Type |
|---|---|
| `Name`, `ServerId`, `Id`, `Prefix`, `ConnectUserName` | string |
| `DateCreated` | date-time |
| `ConnectLinkType` | `LinkedUser` or `Guest` |
| `PrimaryImageTag` | string |
| `HasPassword`, `HasConfiguredPassword`, `EnableAutoLogin` | bool |
| **`LastLoginDate`**, **`LastActivityDate`** | date-time |
| `Configuration` | `UserConfiguration` |
| **`Policy`** | `UserPolicy` |
| `PrimaryImageAspectRatio` | double |
| `UserItemShareLevel` | `None, Read, Write, Manage, ManageDelete` |

#### `UserPolicy`: fields relevant to monitoring

| Field | Type |
|---|---|
| **`IsAdministrator`**, `IsHidden`, `IsHiddenRemotely`, `IsHiddenFromUnusedDevices`, **`IsDisabled`** | bool |
| `LockedOutDate` | int64 |
| `InvalidLoginAttemptCount` | int32 |
| `EnableRemoteAccess`, `EnableMediaPlayback`, `EnableAudioPlaybackTranscoding`, `EnableVideoPlaybackTranscoding`, `EnablePlaybackRemuxing`, `EnableTranscodingQuality` | bool |
| `AutoRemoteQuality` | int32 |
| `RemoteClientBitrateLimit` | int32 |
| **`SimultaneousStreamLimit`** | int32 |
| `EnableContentDownloading`, `EnableSyncTranscoding`, `EnableMediaConversion` | bool |
| `EnableAllFolders`, `EnableAllDevices`, `EnableAllChannels` | bool |
| `EnabledFolders`, `EnabledDevices`, `EnabledChannels` | string[] |
| `AuthenticationProviderId` | string |
| `MaxParentalRating` | int32 |
| `BlockedTags`, `IncludeTags` | string[] |
| `AccessSchedules`, `BlockUnratedItems`, `ExcludedSubFolders`, `RestrictedFeatures`, `EnableContentDeletionFromFolders` | arrays |

### Updating a policy: `POST /emby/Users/{Id}/Policy` (admin)

[postUsersByIdPolicy](https://dev.emby.media/reference/RestAPI/UserService/postUsersByIdPolicy.html)

The required JSON body is a **full `UserPolicy`**. To change one flag, GET the user, modify `Policy`, and POST the whole object back, because a partial body would reset other fields. On Emby 4.10.3.0 a partial body did reset the fields it left out (verified 2026-12-18, see the note at the top), so the full-object pattern is required. The response was 204 with no body.

---

## 8. Devices

### `GET /emby/Devices` (admin) → `QueryResult_Devices.DeviceInfo`

[getDevices](https://dev.emby.media/reference/RestAPI/DeviceService/getDevices.html)

The only parameter is `SortOrder`. The response is `{Items: DeviceInfo[], TotalRecordCount}`.

`Devices.DeviceInfo`:

| Field | Type |
|---|---|
| `Name` | string |
| `Id` | string |
| `InternalId` | int64 (4.8+) |
| `ReportedDeviceId` | string (the client-reported device ID, compared with session `DeviceId`; equivalence **UNVERIFIED**) |
| `LastUserName`, `LastUserId` | string |
| `AppName`, `AppVersion` | string |
| `DateLastActivity` | date-time |
| `IconUrl` | string |
| `IpAddress` | string (4.8+) |

Related endpoints:

- `GET /emby/Devices/Info?Id=...` and `GET /emby/Devices/Options` (admin).
- `DELETE /emby/Devices?Id=...`, or `POST /emby/Devices/Delete`, removes a device.

---

## 9. Libraries and items

| Purpose | Endpoint | Auth | Response |
|---|---|---|---|
| Library list (admin view, with paths and options) | `GET /emby/Library/VirtualFolders/Query?StartIndex&Limit` ([doc](https://dev.emby.media/reference/RestAPI/LibraryStructureService/getLibraryVirtualfoldersQuery.html)) | user (labelled) | `QueryResult_VirtualFolderInfo` = `{Items, TotalRecordCount}` |
| Library list (simple) | `GET /emby/Library/SelectableMediaFolders` ([doc](https://dev.emby.media/reference/RestAPI/LibraryService/getLibrarySelectablemediafolders.html)) | user | `Library.MediaFolder[]` = `{Name, Id, Guid, SubFolders[], IsUserAccessConfigurable}` |
| Library list (per user) | `GET /emby/Users/{UserId}/Views?IncludeExternalContent=false` | user | `QueryResult_BaseItemDto` |
| Item counts | `GET /emby/Items/Counts?UserId=&IsFavorite=` ([doc](https://dev.emby.media/reference/RestAPI/LibraryService/getItemsCounts.html)) | user | `ItemCounts` |
| Paged items | `GET /emby/Items` (99 query params) ([doc](https://dev.emby.media/reference/RestAPI/ItemsService/getItems.html)); also `GET /emby/Users/{UserId}/Items` | user | `QueryResult_BaseItemDto` = `{Items, TotalRecordCount}` |
| Latest items | `GET /emby/Users/{UserId}/Items/Latest?Limit&ParentId&Fields&IncludeItemTypes&GroupItems&EnableImages&ImageTypeLimit&EnableImageTypes&EnableUserData&IsPlayed&MediaTypes&IsFolder` ([doc](https://dev.emby.media/reference/RestAPI/UserLibraryService/getUsersByUseridItemsLatest.html)) | user | `BaseItemDto[]` (bare array) |

**`GET /emby/Library/VirtualFolders` (bare) is not in the 4.7–4.11 specs**; only `/Query` and the POST/DELETE mutators are. Use `/Library/VirtualFolders/Query`.

`VirtualFolderInfo`:

| Field | Type / notes |
|---|---|
| `Name` | string |
| `Locations` | string[] |
| `CollectionType` | string |
| `LibraryOptions` | object |
| `ItemId` | string |
| `Id` | string ("ItemId came first, so that is left for compatability purposes") |
| `Guid` | string |
| `PrimaryImageItemId` | string |
| `PrimaryImageTag` | string (4.9+) |
| `RefreshProgress` | double |
| `RefreshStatus` | string |

The ID to pass as `ParentId` to `/Items` is the library's `ItemId` (verified on 4.10.3.0).

`ItemCounts`: `MovieCount, SeriesCount, EpisodeCount, GameCount, ArtistCount, ProgramCount, GameSystemCount, TrailerCount, SongCount, AlbumCount, MusicVideoCount, BoxSetCount, BookCount, ItemCount` (all int32). `/Items/Counts` takes **no `ParentId`**, so per-library counts need `/Items?ParentId=...&Recursive=true&IncludeItemTypes=...&Limit=0` and the `TotalRecordCount` from the result. `Limit=0` returned only the count on 4.10.3.0 (2026-12-18); Waywatch uses `Limit=1`, which works everywhere.

Key `/Items` parameters (verbatim names):

| Parameter | Notes |
|---|---|
| `StartIndex`, `Limit` | paging |
| `Recursive` | bool |
| `ParentId` | |
| `IncludeItemTypes`, `ExcludeItemTypes` | comma-separated |
| `Fields` | comma-separated. The docs list "Budget, Chapters, DateCreated, Genres, HomePageUrl, IndexOptions, MediaStreams, Overview, ParentId, Path, People, ProviderIds, PrimaryImageAspectRatio, Revenue, SortName, Studios, Taglines"; `MediaSources` is also used in practice (**UNVERIFIED** in the list) |
| `SortBy` | "Album, AlbumArtist, Artist, Budget, CommunityRating, CriticRating, DateCreated, DatePlayed, PlayCount, PremiereDate, ProductionYear, SortName, Random, Revenue, Runtime" |
| `SortOrder` | |
| `Ids` | comma-separated |
| `UserId` | |
| `MinDateLastSaved`, `MinDateLastSavedForUser` | incremental sync |
| `IsPlayed`, `IsFavorite`, `MediaTypes`, `AnyProviderIdEquals` | |
| `ExtendedVideoTypes`, `VideoCodecs`, `AudioCodecs`, `Containers` | |
| `EnableImages`, `ImageTypeLimit`, `EnableImageTypes`, `EnableUserData` | |

There is no `EnableTotalRecordCount` in the Emby spec.

### Image URLs

Source: [Images doc](https://dev.emby.media/doc/restapi/Images.html) and [getItemsByIdImagesByType](https://dev.emby.media/reference/RestAPI/ImageService/getItemsByIdImagesByType.html).

```
GET /emby/Items/{Id}/Images/{Type}[/{Index}]?tag={tag}&maxWidth=..&maxHeight=..&quality=90&format=jpg
GET /emby/Users/{Id}/Images/{Type}[/{Index}]
```

- `Type` (`ImageType`): `Primary, Art, Backdrop, Banner, Logo, Thumb, Disc, Box, Screenshot, Menu, Chapter, BoxRear, Thumbnail, LogoLight, LogoLightColor`.
- Query parameters: `MaxWidth, MaxHeight, Width, Height, Quality, Tag, CropWhitespace, EnableImageEnhancers, Format, BackgroundColor, ForegroundLayer, AutoOrient, KeepAnimation, Index`.
- Take tags from `ImageTags["Primary"]`, `BackdropImageTags[i]`, `SeriesPrimaryImageTag` (use it with `SeriesId`), `ParentThumbImageTag` (with `ParentThumbItemId`), and `ParentBackdropImageTags` (with `ParentBackdropItemId`).
- Passing `tag` gets strong cache headers (docs).
- An image that does not exist returns 404 (docs).
- Image endpoints are labelled "Requires authentication as user". Waywatch should **proxy** images server-side with its token rather than put `api_key` in browser URLs. Emby 4.10.3.0 served images without any credentials (2026-12-18); Waywatch still proxies them with its key.

---

## 10. Activity log

### `GET /emby/System/ActivityLog/Entries` (admin) → `QueryResult_ActivityLogEntry`

[getSystemActivitylogEntries](https://dev.emby.media/reference/RestAPI/ActivityLogService/getSystemActivitylogEntries.html)

Query parameters:

| Parameter | Type / format |
|---|---|
| `StartIndex` | int32 |
| `Limit` | int32 |
| `MinDate` | date-time, "Format = ISO" |

The 4.10 spec has no `HasUserId` filter; Jellyfin has one. The response is `{Items, TotalRecordCount}`.

`ActivityLogEntry`:

| Field | Type |
|---|---|
| `Id` | **int64** |
| `Name`, `Overview`, `ShortOverview`, `Type`, `ItemId`, `UserId`, `UserPrimaryImageTag` | string |
| `Date` | date-time |
| `Severity` | `Info, Debug, Warn, Error, Fatal` |

The `Type` values seen in the 3.5 source (`ActivityLogEntryPoint.cs`) are `AuthenticationSucceeded, AuthenticationFailed, SessionStarted, SessionEnded, VideoPlayback, VideoPlaybackStopped, AudioPlayback, AudioPlaybackStopped, UserCreated, UserDeleted, UserPasswordChanged, UserPolicyUpdated, UserLockedOut, ServerConfigurationUpdated, NamedConfigurationUpdated, SubtitlesDownloaded, SubtitleDownloadFailure, PluginInstalled, PluginUninstalled, PluginUpdateInstalled, ApplicationUpdateInstalled, InstallationFailed, TaskFailed, CameraImageUploaded`. Emby 4.10.3.0 uses different, dotted names (for example `user.authenticated`, `user.policyupdated`, `plugins.pluginupdated`; see the note at the top), so treat `Type` as an open string. Activity-log playback entries give a coarse fallback history source when the Playback Reporting plugin is absent.

---

## 11. Scheduled tasks

### `GET /emby/ScheduledTasks` (admin) → `TaskInfo[]` (a bare array)

[getScheduledtasks](https://dev.emby.media/reference/RestAPI/ScheduledTaskService/getScheduledtasks.html)

Optional parameters: `IsHidden`, `IsEnabled`.

`TaskInfo`:

| Field | Type |
|---|---|
| `Name`, `Id`, `Key`, `Description`, `Category` | string |
| `State` | `Idle`, `Cancelling`, `Running` |
| `CurrentProgressPercentage` | double |
| `IsHidden` | bool |
| `Triggers` | `TaskTriggerInfo[]` |
| `LastExecutionResult` | `TaskResult` |

`TaskResult`:

| Field | Type |
|---|---|
| `StartTimeUtc`, `EndTimeUtc` | date-time |
| `Status` | `Completed`, `Failed`, `Cancelled`, `Aborted` |
| `Name`, `Key`, `Id`, `ErrorMessage`, `LongErrorMessage` | string |

Related endpoints: `GET /emby/ScheduledTasks/{Id}`, `POST /emby/ScheduledTasks/Running/{Id}` (start), `DELETE /emby/ScheduledTasks/Running/{Id}` (stop). Diagnostics: flag any task whose `LastExecutionResult.Status` is not `Completed`.

Logs (admin): `GET /emby/System/Logs/Query`, `GET /emby/System/Logs/{Name}`, `GET /emby/System/Logs/{Name}/Lines`.

---

## 12. Emby Premiere: what is gated

The official [Premiere page](https://emby.media/premiere.html) lists these Premiere features: Offline Media (downloads), Emby DVR, Free Apps, **Hardware Accelerated Transcoding**, Cinema Intros, CarPlay/Android Auto, Skip Intros, Automatically Convert Content, Cover Art, Backup and Restore, Folder Sync and Smart Home. The page does **not** list notifications, playback reporting or server statistics as Premiere features.

Impact on monitoring:

- **No REST endpoint used in this document is documented as Premiere-gated.** The OpenAPI descriptions never mention Premiere apart from the field below.
- **`SystemInfo.HardwareAccelerationRequiresPremiere` (bool)** is the only Premiere signal in the API. On a server without Premiere, expect `TranscodingInfo.VideoDecoderIsHardware` and `VideoEncoderIsHardware` to be `false` even with a GPU present. Show "HW transcoding needs Emby Premiere" when that flag is true and no session is using hardware. (This interpretation is **UNVERIFIED**; the field has no description.)
- There is **no documented endpoint that returns Premiere / registration status**. `GET /emby/Features` (admin) returns `FeatureInfo[]` = `{Name, Id, FeatureType: System|User}`, but nothing ties it to Premiere (**UNVERIFIED**).
- DVR / Live TV recordings (`/LiveTv/Recordings`) need Premiere for recording but are out of scope for monitoring.
- The Playback Reporting plugin (section 13) appears in no Premiere list. That it is free in the Emby plugin catalog is **UNVERIFIED**; its GitHub source has no licence check.

---

## 13. Playback Reporting plugin (historical import)

Source: `github.com/faush01/playback_reporting` on `develop`, commit `30d39f9` (2025-06-04). Plugin name "Playback Reporting", plugin GUID `9E6EB40F-9A1A-4CA1-A299-62B4D252453E` (`Plugin.cs`). All routes are `[Authenticated(Roles = "admin")]` and sit under the normal API prefix, for example `http://localhost:8096/emby/user_usage_stats/submit_custom_query` (comment in `Api/UserActivityAPI.cs`).

Whether the catalog-distributed build matches this GitHub source is **UNVERIFIED**. Detect the plugin via `GET /emby/Plugins` (admin): look for `Name == "Playback Reporting"` or the GUID above. The `/Plugins` response shape was not checked here.

### Storage

SQLite file `playback_reporting.db` in the server data path. Table `PlaybackActivity` (`Data/ActivityRepository.cs`, `InitializeInternal`):

| Column | SQLite type | Meaning (from `EventMonitorEntryPoint.cs`) |
|---|---|---|
| `DateCreated` | DATETIME NOT NULL | playback start. **Written with `DateTime.Now`, i.e. server-local time, formatted `yyyy-MM-dd HH:mm:ss.FFFFFFF` with no offset** (`_datetimeFormats[19]`; `ToDateTimeParamValue` writes Local-kind values in that format). Convert using the Emby server's timezone, which Waywatch must ask the user for or infer. |
| `UserId` | TEXT | `session.UserId` (32-char hex) |
| `ItemId` | TEXT | `session.NowPlayingItem.Id` |
| `ItemType` | TEXT | `NowPlayingItem.Type` ("Movie", "Episode", "Audio", ...) |
| `ItemName` | TEXT | built name: episodes are `"{SeriesName} - s{SS}e{EE} - {Name}"`; audio includes the artist |
| `PlaybackMethod` | TEXT | `PlayState.PlayMethod` as a string (`DirectPlay`, `DirectStream`, `Transcode`), or `"na"`. For transcodes, a suffix is added: `"Transcode (v:{videoCodec\|direct} a:{audioCodec\|direct})"` |
| `ClientName` | TEXT | `session.Client` |
| `DeviceName` | TEXT | `session.DeviceName` |
| `PlayDuration` | INT | **seconds**, wall-clock from start to last seen, *including* pauses |
| `PauseDuration` | INT | seconds paused. Watch time = `PlayDuration - PauseDuration`; the plugin's own reports compute `(PlayDuration - PauseDuration) AS PlayDuration` |
| `RemoteAddress` | TEXT | `session.RemoteEndPoint` |
| `TranscodeReasons` | TEXT | `TranscodeReason` names, sorted and **space-separated** (empty if none) |

There is also a table `UserList (UserId TEXT)` for the plugin's user-filter settings.

How rows are tracked: one row per key `deviceId|userId|itemId|playMethod`. A change of play method mid-stream therefore starts a new row. The plugin polls sessions and updates durations, and finalises a row when its key disappears from active sessions.

### Endpoints (all GET unless noted, all admin)

| Route | Parameters | Purpose |
|---|---|---|
| **`POST /emby/user_usage_stats/submit_custom_query`** | JSON body `{ "CustomQueryString": string, "ReplaceUserId": bool }` | runs **arbitrary SQL** on the plugin DB |
| `/emby/user_usage_stats/PlayActivity` | `days`, `end_date` (yyyy-MM-dd), `filter` (e.g. `movies,series`), `data_type` (`count` or `time`) | chart data |
| `/emby/user_usage_stats/{UserID}/{Date}/GetItems` | `Filter` | one user-day: objects `{Time ("HH:mm" local), Id, Type, ItemName, ClientName, PlaybackMethod, DeviceName, PlayDuration (sec, minus pauses), RowId, RemoteAddress}` |
| `/emby/user_usage_stats/UserPlaylist` | `user_id`, `aggregate_data`, `filter_name`, `days`, `end_date`, `filter` | |
| `/emby/user_usage_stats/HourlyReport` | `user_id`, `days`, `end_date`, `filter` | |
| `/emby/user_usage_stats/{BreakdownType}/BreakdownReport` | `user_id`, `days`, `end_date` | |
| `/emby/user_usage_stats/TvShowsReport`, `/MoviesReport` | `user_id`, `days`, `end_date` | |
| `/emby/user_usage_stats/user_activity`, `/user_list`, `/session_list`, `/type_filter_list`, `/user_manage/{Action}/{Id}` | | |
| `/emby/user_usage_stats/get_items`, `/get_item_stats`, `/get_item_path` | | |
| `/emby/user_usage_stats/save_backup`, `/load_backup?backupfile=`, `POST /import_backup` | | backups |

The custom query response (`Post(CustomQuery)`) is a JSON object with three keys. **The column key is spelled `colums`**:

```json
{ "colums": ["DateCreated","UserId", "..."], "results": [["2025-01-02 20:15:01.1234567","abc...", "..."]], "message": "" }
```

- Every cell is returned as a **string** (`row.GetString(x)`), including INT columns.
- `ReplaceUserId: true` renames the `UserId` column to `UserName` and swaps in user names.
- SQL errors do not cause an HTTP error. They come back in `message` as HTML: `"Error Running Query</br>..."`.
- The SQL is run as given and can modify data. **Waywatch must only send its own fixed, read-only SELECT** with paging, for example:

```sql
SELECT rowid, DateCreated, UserId, ItemId, ItemType, ItemName, PlaybackMethod,
       ClientName, DeviceName, PlayDuration, PauseDuration, RemoteAddress, TranscodeReasons
FROM PlaybackActivity WHERE rowid > {lastRowId} ORDER BY rowid LIMIT 5000
```

`rowid` is SQLite's implicit column, which the plugin itself selects. Importing incrementally by `rowid` is our recommendation, not plugin behaviour. Rows still in progress have growing `PlayDuration`, so re-import the last N minutes, or skip rows whose `DateCreated + PlayDuration` is near the current time.

---

## 13a. Local database reads (`Config.LocalDB`)

When a server has a local database path, the adapter reads Playback Reporting history from `playback_reporting.db` instead of `POST /user_usage_stats/submit_custom_query`. The path may name that file or any file in the same data directory (for example `library.db`); the plugin database is then `<dir>/playback_reporting.db`. The file is opened read-only (`mode=ro`, `query_only`). Any failure (missing file, locked, missing table or column) falls back to the API, and an open failure is not retried for a minute.

Tables and columns used, all from section 13:

| Table | Columns |
|---|---|
| `PlaybackActivity` | `rowid`, `DateCreated`, `UserId`, `ItemId`, `ItemType`, `ItemName`, `PlaybackMethod`, `ClientName`, `DeviceName`, `PlayDuration` (required); `PauseDuration`, `RemoteAddress`, `TranscodeReasons` (read when present) |

The same fixed SELECT and the same row mapping as the API path are used, so `ItemId` values are the ids the API returns (they are written from `NowPlayingItem.Id`). User names still come from `GET /Users/Query`.

Catalog inventory also supports a schema-checked `library.db` reader. Library
configuration still comes from `GET /Library/VirtualFolders/Query`: virtual
library ids are not filesystem ancestors. Configured locations are resolved to
folder rows before inventory membership is checked through `AncestorIds2`.
`MediaItems.Id` supplies API item ids; media streams, provider ids, genre links
and people associations are mapped from their native tables. The reader is
read-only and uses source-specific keyset cursors, avoiding deep API offsets.

A new listing may fall back to the API when the database is unavailable or its
schema is unsupported. Existing API cursors remain API cursors. A resumed local
listing never continues at an API offset, because that can skip items and cause
incorrect removals at the end of a pass. It keeps its checkpoint for retry, and
starts over through the API after an hour of failures, or at once when the
option is off or the server version is unsupported. Users, devices and recently added remain API-backed.

The native schema is not a public stability guarantee. Compatibility is checked
at runtime; observed mappings and validation scope are recorded in
`docs/research/emby-local-catalog.md`.

---

## 14. Differences from Jellyfin that matter to an adapter

All Jellyfin facts below come from the Jellyfin stable OpenAPI fetched 2026-12-14, unless a different source is given.

| Topic | Emby (4.8–4.11) | Jellyfin |
|---|---|---|
| Path prefix | `/emby/...` documented | no `/emby` prefix (base URL + optional configured BaseUrl) |
| Public info | `PublicSystemInfo` has **no** `ProductName` / `OperatingSystem` / `StartupWizardCompleted`; has `WanAddress`, `LocalAddresses`, `RemoteAddresses` | has `ProductName`, `OperatingSystem`, `StartupWizardCompleted` |
| Version format | four-part `4.x.y.z` | different version line; never 4.x |
| Auth header | `X-Emby-Token`, `api_key` query, or `X-Emby-Authorization`/`Authorization: Emby UserId=..., Client=..., Device=..., DeviceId=..., Version=..., Token=...` | the spec declares only the `Authorization` header scheme (`CustomAuthentication`). Whether `X-Emby-Token` still works on current Jellyfin was not checked here. |
| List users | `GET /Users/Query` → `{Items, TotalRecordCount}`; bare `GET /Users` not in the spec | `GET /Users` → array |
| Sessions query | `ControllableByUserId`, `DeviceId`, `Id` | `controllableByUserId`, `deviceId`, `activeWithinSeconds` |
| Session DTO | `Session.SessionInfo`; has `InternalDeviceId`, `TranscodingInfo`, `PartyId`, `Protocol`, `AppIconUrl`; **no** `IsActive`, `NowViewingItem`, `LastPlaybackCheckIn`, `LastPausedDate`, `NowPlayingQueue`, `Capabilities`, `SupportsMediaControl` | `SessionInfoDto` with those fields |
| HW transcode | `VideoDecoderIsHardware`, `VideoEncoderIsHardware` (bool), `VideoDecoderHwAccel`, `VideoEncoderHwAccel` (string), `VideoPipelineInfo[]` | single `HardwareAccelerationType` enum (`none, amf, qsv, nvenc, v4l2m2m, vaapi, videotoolbox, rkmpp`) |
| Transcode position / CPU | `TranscodingPositionTicks` (double), `CompletionPercentage`, `ProcessStatistics.CurrentCpu`, deprecated `CurrentCpuUsage` | no `TranscodingPositionTicks` or CPU fields in `TranscodingInfo` |
| PlayState | adds `MediaSource` (4.9+), `PlaybackRate`, `SubtitleOffset`, `SleepTimer*`, `Shuffle` | adds `PlaybackOrder`, `LiveStreamId` |
| HDR info | `MediaStream.ExtendedVideoType` / `ExtendedVideoSubType` enums plus `VideoRange` | `VideoRange` and `VideoRangeType`, plus `DvProfile`, `DvLevel`, `Hdr10PlusPresentFlag`, etc. |
| Send message | **query parameters** `Header`, `Text`, `TimeoutMs` | JSON body `MessageCommand` |
| WebSocket URL | `/embywebsocket?api_key=&deviceId=` (official Kodi add-on); docs say `ws://{host}?api_key=&deviceId=` | path-agnostic middleware (`Jellyfin.Api/Middleware/WebSocketHandlerMiddleware.cs` checks only `IsWebSocketRequest`); clients use `/socket` (**UNVERIFIED** convention) |
| WS keepalive | no app-level keepalive message documented; use WebSocket ping/pong | `KeepAlive` / `ForceKeepAlive` message types (Jellyfin `SessionMessageType` enum) |
| WS events | `Sessions`, `ScheduledTasksInfo`, `LibraryChanged`, `UserDataChanged`, `ServerRestarting`, ... No `PlaybackStart`/`PlaybackStopped` messages found | `SessionMessageType` enum (also no `PlaybackStart` message type) |
| Libraries | `GET /Library/VirtualFolders/Query` (paged; bare GET not in the spec) | `GET /Library/VirtualFolders` → array |
| Activity log | `StartIndex`, `Limit`, `MinDate`; `Id` is int64 | also `hasUserId` |
| Built-in history | none in core; **Playback Reporting plugin** (section 13), SQLite with local-time `DateCreated`. (Jellyfin has its own fork of this plugin; not examined.) | |
| Premiere | HW transcoding needs Premiere (`HardwareAccelerationRequiresPremiere`) | no licensing |

Practical consequence: **do not share DTO structs with the Jellyfin provider.** Share only the domain model and a small common helper for ticks and dates.

---

## 15. Polling plan the adapter can implement directly

1. **Probe.** `GET {base}/emby/System/Info/Public`, unauthenticated first, retrying with the token on 401. Check for Emby (`ProductName` absent, version `4.x`) and check the version is at least 4.8.0.80.
2. **Validate the token.** `GET /emby/System/Info` with `X-Emby-Token`. Then `GET /emby/Users/Query?Limit=1` to confirm admin rights.
3. **Live data.** Poll `GET /emby/Sessions` every N seconds. Optionally open `/embywebsocket?api_key=&deviceId=` and send `SessionsStart` `"0,2000"`; fall back to polling on failure.
4. **Session identity.** Key by `SessionInfo.Id`. A "play" is (`Id`, `NowPlayingItem.Id`, `PlayState.MediaSourceId`). Derive start, stop, pause and transcode changes by diffing snapshots.
5. **Periodic metadata.** `GET /emby/Users/Query`, `/Devices`, `/Library/VirtualFolders/Query`, `/ScheduledTasks`, `/System/ActivityLog/Entries?MinDate=`, and `/Items/Counts`.
6. **History import.** If the Playback Reporting plugin is present, page `submit_custom_query` by `rowid`. Otherwise use activity-log `VideoPlayback` / `VideoPlaybackStopped` entries; their type names in 4.x are **UNVERIFIED**.

---

## 16. Fixtures

Files are in `internal/providers/emby/testdata/`. **All are synthesized from the OpenAPI schema (SDK 4.10.2.0). None was captured from a live server.** IDs, names and IPs are fake: documentation IP ranges 192.0.2.0/24 and 198.51.100.0/24, and made-up hex IDs. Field names and types match the schemas above exactly. Which fields a real server omits or sends as null is unknown.

| File | Shape |
|---|---|
| `system_info_public.synthesized.json` | `PublicSystemInfo` |
| `system_info.synthesized.json` | `SystemInfo` |
| `sessions.synthesized.json` | `SessionInfo[]`: one DirectPlay session (HDR10 movie, no `TranscodingInfo`), one Transcode session (episode, HW decode and encode, tone-mapping step), and one idle session with no `NowPlayingItem` |
| `users_query.synthesized.json` | `QueryResult_UserDto` (`GET /Users/Query`): admin, ordinary user with a stream limit, disabled user |

**Validation.** A script checked every key, JSON type and enum value in the four files against the 4.10.2.0 `openapi_v3.json`, and all passed. Against the 4.8.0.80 spec, the only unknown keys are the 4.9+ fields `PlayState.Shuffle`, `SystemInfo.HasImageEnhancers`, `IsInMaintenanceMode` and `WakeOnLanInfo`. That is expected; the decoder must tolerate their absence.

**Placeholder values.** Some free-text string values are placeholders because their real value sets are undocumented: `VideoDecoderHwAccel` / `VideoEncoderHwAccel` ("QuickSync"), `VideoPipelineInfo[].StepTypeName` / `Name` / `Short`, `VideoRange` ("HDR"/"SDR"), `Protocol`, `SubProtocol`, `Client` names and `AuthenticationProviderId`. Do not assert on them as if they were real server output.

---

## 17. Not verified (summary)

Settled by the live runs on Emby 4.10.3.0 (2026-12-17 and 2026-12-18, see
the notes at the top): API-key access to admin endpoints and the WebSocket,
unauthenticated `/System/Info/Public`, the bare `/Users` and
`/Library/VirtualFolders` endpoints, `MediaStreams` in `NowPlayingItem`,
`SessionsStart` with an API key, the units of `Bitrate` and
`CompletionPercentage`, the 4.10 activity-log `Type` names, the `/Plugins`
shape, omitted nulls and partial policy bodies. Still not verified:

- Any of this on Emby 4.8 or 4.9.
- The `VideoRange` value set; the `DeviceType`, `Protocol`, `SubProtocol` and `*HwAccel` value sets; the meaning of `Framerate` beyond following the encoder.
- `ActivityLogEntryStart` on 4.x, any admin requirement for the WebSocket messages, and whether the server sends pings or enforces an idle timeout.
- Activity-log playback entry types on 4.10 (no play was made in the run that read the log).
- Any API to read Premiere status, and the exact meaning of `HardwareAccelerationRequiresPremiere` (it was `true` on a server without Premiere).
- Whether the catalog build of Playback Reporting matches its GitHub `develop` source.

## 18. Incremental listing (changed since)

Adapter state: `SupportsChangedSince()` is **false**. The filter is implemented
(`MinDateLastSaved`, ISO-8601 UTC, for example `2026-12-21T10:00:00.0000000Z`)
but switched off by `embyChangedSince` in `internal/providers/emby/library_items.go`
until the semantics are confirmed. The local catalog reader also keeps
changed-since support disabled; full passes remain necessary for removals.

Evidence:
- `GET /Items` has `MinDateLastSaved` and `MinDateLastSavedForUser`, both
  `string`/`date-time`, in the official OpenAPI document
  ([`openapi_v3.json`](https://github.com/MediaBrowser/Emby.SDK/blob/master/Resources/OpenApi/openapi_v3.json))
  and the [getItems reference](https://dev.emby.media/reference/RestAPI/ItemsService/getItems.html).
- The description of both is "Optional. The minimum premiere date. Format = ISO",
  a copy of the premiere date text, so the documents do not say what is compared.
- Emby is closed source, so the comparison cannot be read. Community reports
  ([thread](https://emby.media/community/index.php?/topic/100545-mindatelastsaved-is-ignored-in-my-calls/))
  show a staff reply ("make sure it's in ISO UTC format") and a user seeing a
  plausible filter by save date, but no statement of what is compared, and
  reports that user data only changes are not matched.
- No answer from a real server is recorded here (`docs/research/live-verification.md`).

To enable: record a live check (change an item's metadata, list with
`MinDateLastSaved` just before and just after, confirm the item appears only
after) on 4.10 and set `embyChangedSince = true`. Until then incremental syncs
get the full listing; nothing is silently missed.
