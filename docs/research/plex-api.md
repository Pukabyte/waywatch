# Plex Media Server API: reference for the Waywatch provider adapter

Researched 2026-12-17 for Waywatch's Plex provider (`internal/providers/plex`)
and the Tautulli importer.

**Method.** Every endpoint and field below was checked against at least one
source, named next to it:

- **The Plex Media Server API reference** at <https://developer.plex.tv/pms/>
  ("the reference"). It is an OpenAPI 3.1 document (`info.version` = `1.2.5`,
  licence Apache 2.0) with descriptive sections (*API Info*). API 1.2.5 is
  supported by PMS 1.43.6 and later. This is Plex's official documentation and
  the primary source for everything the adapter calls.
- **Plex support article 204059436**, *Finding an authentication token /
  X-Plex-Token* (<https://support.plex.tv/articles/204059436-finding-an-authentication-token-x-plex-token/>).
- **python-plexapi** (<https://github.com/pkkid/python-plexapi>, BSD-3-Clause),
  a community client library. Used **only** where the reference is silent,
  and every such use is called out as *community-documented* below. No code
  was copied.
- **Tautulli's API reference** (<https://docs.tautulli.com/api-reference>) for
  the importer; see also [import-formats.md §a](import-formats.md#a-tautulli).

Anything not confirmed in a source is marked **UNVERIFIED**. On 2026-12-18 an
unclaimed Plex Media Server 1.43.6.11212 was run (see §8 and
[live-verification.md](live-verification.md#plex-tautulli-and-silo-2026-12-18)):
only `/identity` and the 401 answer could be checked, because every other
endpoint needs a token from a plex.tv account. The test fixtures in
`internal/providers/plex/testdata/` are synthesized from the reference's
schemas and examples and are labelled as such.

---

## 0. TL;DR for the adapter author

1. **Authenticate with the server owner's `X-Plex-Token`**, sent as a header.
   Most endpoints the adapter needs are marked `user_token: [admin]` in the
   reference; a shared user's token gets 403.
2. **Ask for JSON** with `Accept: application/json`; XML is the default.
3. **Send `X-Plex-Client-Identifier`** (the reference says it is "typically
   required") plus `X-Plex-Product` and `X-Plex-Version`.
4. **Live sessions:** `GET /status/sessions`. Play method comes from
   `Part.decision` and `Stream.decision`; the reference does not document a
   `TranscodeSession` element on sessions or any transcode *reasons*.
5. **Stop a stream:** `POST /status/sessions/terminate?sessionId=…&reason=…`.
   A 401 means "Server does not have the feature enabled".
6. **Realtime:** `GET /:/websocket/notifications` exists in the reference, but
   its message format is **not** documented. Waywatch uses it only to wake the
   poller.
7. **History:** `GET /status/sessions/history/all` records views only (who,
   what, when). Full play history comes from Tautulli.
8. **Maintenance:** any request can answer `503` with `Retry-After` while PMS
   starts up or migrates its database.

---

## 1. Conventions (reference, *API Info*)

| Topic | What the reference says | How Waywatch uses it |
|---|---|---|
| Content types | XML by default; JSON "only … if it's explicitly requested (`Accept: application/json`)". "New applications should use JSON." | Always sends `Accept: application/json`. |
| Headers | `X-Plex-Client-Identifier` ("an opaque identifier unique to the client") is typically required, as is `X-Plex-Token`. Optional: `X-Plex-Product`, `X-Plex-Version`, `X-Plex-Platform`, `X-Plex-Device`, and others. All `X-Plex-*` headers may also be sent as query arguments. | Sends the identifier (the server's device id, or `waywatch`), product `Waywatch` and the Waywatch version as headers. **The token is never put in a URL**, so it cannot end up in proxy or access logs. |
| Auth | "Most endpoints require token based authentication … in the `X-Plex-Token` header. Tokens are obtained from plex.tv." The security scheme is `user_token` (header `X-Plex-Token`) with roles `shared user` and `admin`; the document default is both roles. | Header only. |
| API versioning | A client may send `X-Plex-Pms-Api-Version`; "If no header is provided, the version `0.0` is assumed." | Not sent: the adapter relies only on behaviour present before versioning. **UNVERIFIED** whether any field used differs between 0.0 and 1.2.5 responses. |
| Maintenance | While starting up, PMS answers everything except CORS preflight with `503`, a `Retry-After` header and a body `{"Response":{"code":503,"title":"Maintenance","state":…,"status":…}}`. | Mapped to a temporary error with the server's `Retry-After` (30 s when absent) and the hint *Plex Media Server is starting up or migrating its database (maintenance mode); retrying.* |
| Pagination | `X-Plex-Container-Start` and `X-Plex-Container-Size` (headers or query); size `0` returns only `totalSize`. | Sent as query arguments (not secret). Pages of 500, at most 400 pages per read. |
| Media queries | `type=<n>`, `sort=<field>:desc`, `limit=<n>` on library listings. Metadata types: movie 1, show 2, season 3, episode 4, trailer 5, artist 8, album 9, track 10, clip 12, photo 13. | Used for counts and recently added. |

Numbers and booleans are not always typed consistently in Plex responses
(the reference's examples mix `1`/`"1"`/`true`); the adapter's DTOs accept a
number, a numeric string or a boolean for those fields.

---

## 2. Authentication and tokens

### 2.1 Token entry (what Waywatch does)

The user pastes the owner's token into the server form. It is stored with the
other server credentials in the encrypted secret box, never returned by the
API, never logged (`providers.Credential` and `providers.Config` implement
`slog.LogValuer` and render as `redacted`; covered by
`internal/providers/redact_test.go` and `plex_test.go`).

Support article 204059436 describes finding the token by signing in to Plex
Web, opening an item's **Get Info → View XML** and reading `X-Plex-Token`
from the address. The article adds: "the method explained in this article
will get you a token that is valid temporarily". It also says that changing
the account password with *Sign out connected devices* invalidates tokens.
The adapter's 401 hint says both.

### 2.2 Sign-in flows (not implemented)

The reference's *Authenticating with Plex* section documents:

- **JWT authentication.** A device registers an ED25519 public key (JWK) and
  obtains JWTs that "expire after 7 days" and must be refreshed through
  `clients.plex.tv` (`/api/v2/pins`, `/api/v2/auth/nonce`,
  `/api/v2/auth/token`).
- **The PIN flow.** `POST https://plex.tv/api/v2/pins?strong=true`, send the
  user to `https://app.plex.tv/auth#?clientID=…&code=…`, then poll the PIN
  for a token.

Waywatch implements neither: they would require Waywatch to talk to plex.tv
on the user's behalf, store a device key and refresh tokens. A future opt-in
PIN sign-in could replace manual token entry; it must stay optional.

### 2.3 Plex Pass

The reference documents only that `POST /status/sessions/terminate` answers
401 "Server does not have the feature enabled". Whether that feature is
exactly Plex Pass is **UNVERIFIED** (forum posts only). The adapter reports
*Stop playback* as unavailable when `GET /` reports
`myPlexSubscription: false`, and turns a 401 from terminate into an
"unsupported" error with that explanation.

### 2.4 Terms of use

Plex's Terms of Service (<https://www.plex.tv/about/privacy-legal/plex-terms-of-service/>)
contain clauses on software that interfaces with Plex and on reverse
engineering. The page could not be read in full while researching, so its
exact wording is **UNVERIFIED**. Waywatch uses only the published API
reference with a token the server owner supplies, talks only to the owner's
own server, and does not contact plex.tv.

---

## 3. Endpoints Waywatch calls

All paths are on the Plex Media Server itself (default port 32400).

### 3.1 Identity: `GET /identity`

- Reference: *General → Get PMS identity*; `security: [{}]` (no token).
- Fields used: `machineIdentifier`, `version`, `claimed`.
- Used for platform detection (`Identify`). Detection requires a
  `MediaContainer` with a non-empty `machineIdentifier` and `version`.

### 3.2 Server information: `GET /`

- Reference: *General → Get PMS info*; document default security (any user
  token).
- Fields used: `friendlyName`, `machineIdentifier`, `version`, `platform`,
  `platformVersion`, `myPlexSubscription` (boolean), `eventStream` (boolean).
- Also documented but unused: `transcoderActiveVideoSessions`,
  `ownerFeatures` ("a comma-separated list of features which are enabled for
  the server owner"), `myPlexUsername`.

### 3.3 Live sessions: `GET /status/sessions`

- Reference: *Status → List Sessions*; `user_token: [admin]`.
- Each `Metadata` entry is a playing item with the standard metadata fields
  plus:
  - `User{id, title, thumb}`;
  - `Player{address, machineIdentifier, model, platform, platformVersion,
    product, remotePublicAddress, state, title, vendor, version, local,
    relayed, secure, userID}`;
  - `Session{id, bandwidth (kbps), location (lan|wan)}`;
  - `Media[]/Part[]/Stream[]` with `Part.decision` (`directplay`,
    `transcode`, `none`) and `Stream.decision` (`copy`, `transcode`, `burn`,
    `unavailable`, `ignore`, `none`) and `Stream.location`, as in the
    reference's `mediaContainerWithDecision` schema and the sessions example.
    For a transcoded session the `Media` element describes the **output**.
- Mapping in Waywatch (`sessions.go`):
  - session id: `Session.id`, else `sessionKey`;
  - state: `Player.state` `playing` (and the community-reported
    `buffering`) → playing, `paused` → paused;
  - local or remote: `Session.location`, else `Player.local`;
  - play method: `Part.decision = directplay` → direct play; any stream
    `transcode` → transcode; otherwise `copy` → direct stream; unknown when
    nothing is reported;
  - source media for a converted session: `GET /library/metadata/{ratingKey}`
    (§3.6), cached for 10 minutes;
  - dynamic range from the video stream's `colorTrc`: `smpte2084` → HDR10,
    `arib-std-b67` → HLG, `bt709`, `bt470bg`, `smpte170m`, `bt601` or
    `iec61966-2-1` → SDR, anything else unknown.
- **Not in the reference:** transcode *reasons*. Waywatch does not show any
  for Plex.

**Community-documented (`TranscodeSession` on sessions).** The reference
does not include a `TranscodeSession` element in the sessions schema. It does
document one on download-queue items with `key`, `throttled`, `complete`,
`progress`, `size`, `speed`, `error`, `duration`, `context`,
`sourceVideoCodec`, `sourceAudioCodec`, `protocol`,
`transcodeHwRequested` and `transcodeHwFullPipeline`. python-plexapi's
`TranscodeSession` class additionally reads `videoDecision`,
`audioDecision`, `subtitleDecision`, `transcodeHwDecoding`,
`transcodeHwEncoding` (and their `…Title` forms), `container`,
`videoCodec`, `audioCodec`, `width`, `height` and `audioChannels` from
sessions. Waywatch reads these when present and treats them as optional:
transcoder speed and progress, hardware engine names (lower-cased, e.g.
`qsv`, `nvenc`, `vaapi`) and decisions used when `Stream.decision` is absent.
That these fields appear on live sessions of current PMS versions is
**UNVERIFIED** against a live server.

### 3.4 Stop a stream: `POST /status/sessions/terminate`

- Reference: *Status → Terminate a session*; `user_token: [admin]`.
- Query: `sessionId` (from `Session.id`), `reason` (shown to the user).
- Responses: `200`; `401` "Server does not have the feature enabled";
  `403` "sessionId is empty"; `404` "Session not found".
- Waywatch: 404 → *The session has already ended*; 401 → unsupported (§2.3).
- Showing a message on a client without stopping playback has no endpoint in
  the reference; *Send message* is unavailable on Plex.

### 3.5 Libraries: `GET /library/sections/all`, `GET /library/sections/{id}/all`

- Reference: *Library → Get library sections*; `Directory{key, type, title,
  hidden, …}`.
- Counts: `GET /library/sections/{key}/all?type=<leaf type>` with
  `X-Plex-Container-Size=0`, reading `totalSize`. Leaf types: movie → 1,
  show → 4 (episodes), artist → 10 (tracks), photo → 13. Other section types
  have no count.

### 3.6 Item metadata: `GET /library/metadata/{ids}`

- Reference: *Library → Get a metadata item*.
- Used for the source media of a converted session and for artwork paths
  (`thumb`, `art`). An item with several `Media` versions is matched by
  `Media.id`; if that fails and there is one version, it is used.

### 3.7 Recently added: `GET /library/all`

- Reference: *Library → Get all items in library*, with media-query
  parameters.
- Waywatch: `type=1`, `type=4` and `type=10` separately, each with
  `sort=addedAt:desc&limit=<n>`, merged by `addedAt`.
- `GET /library/recentlyAdded` is used by community clients but is **not** in
  the reference, so it is not used. That `addedAt` is accepted as a sort
  field on `/library/all` follows the reference's general media-query
  description; it is **UNVERIFIED** against a live server.

### 3.8 Artwork: `GET /photo/:/transcode` and item image paths

- Reference: *Transcoder → Transcode an image*: `url`, `width`, `height`,
  `upscale`, `minSize`, `format`, `quality`, and more; `200` "The resulting
  image", `400`, `403`, `404`. On `url` the reference says: "if this URL
  requires a token such as `X-Plex-Token`, it should be given as a query
  parameter to this url", and a URL outside the server "must use http or
  https and name a public host; private, loopback and link-local
  destinations are refused".
- Waywatch resizes only artwork stored on the server: the item's `thumb` or
  `art` path must start with `/library/metadata/`. It passes that path as
  `url` **without** a token. Whether PMS accepts its own local paths without
  a token in the inner URL is **UNVERIFIED**; if the transcoder refuses, the
  adapter fetches the path directly (with the token header) and the browser
  resizes it.
- `GET /library/metadata/{ids}/{element}/{timestamp}` (element = `thumb`,
  `art`, `clearLogo`, …) answers with a redirect to an external URL and is
  not used.
- Responses must have an `image/` content type and are capped at 10 MiB.

### 3.9 Watch history: `GET /status/sessions/history/all`

- Reference: *Status → List Playback History*: "Admin can see all users,
  others can only see their own. Pagination should be used on this
  endpoint." Parameters: `accountID`, `viewedAt`, `librarySectionID`,
  `metadataItemID`, `sort`.
- Fields: `historyKey`, `key`, `ratingKey`, `librarySectionID`, `title`,
  `type`, `thumb`, `originallyAvailableAt`, `viewedAt`, `accountID`,
  `deviceID`.
- There is **no** duration, play method, client or stop time. Waywatch
  imports each entry as a completed play starting at `viewedAt` (marked
  approximate) with unknown watched time and method, and points to Tautulli
  for full history.
- Paged with `sort=viewedAt:desc`; a *since* date stops the read at the first
  older entry.

### 3.10 Realtime: `GET /:/websocket/notifications`

- Reference: *Events → Connect to WebSocket*, parameter `filter`. The
  reference also lists `/:/eventsource/notifications`. **Neither documents
  the message format.**
- Community-documented (python-plexapi `AlertListener`): messages are JSON
  objects of the form `{"NotificationContainer": {"type": "playing",
  "PlaySessionStateNotification": [{"sessionKey": …, "state": …}]}}`.
  python-plexapi connects to `/:/websockets/notifications` (plural); Waywatch
  uses the singular path from the reference.
- Waywatch sends the token as a header on the upgrade request, reacts only to
  `type: "playing"` (a `stopped` state signals a stop, anything else a
  change) and then re-reads `/status/sessions`. Positions and details always
  come from polling, so an unexpected message format degrades to polling.
- The capability is off when `GET /` reports `eventStream: false`.

### 3.11 Library items: `GET /library/sections/{sectionId}/all`

- Reference: *Library → Get items in the section*, with the media query
  `type=<n>` and the documented paging arguments
  (`X-Plex-Container-Start`/`Size`; a response "might include a different
  number of items than what was requested" and reports `totalSize`).
- Used for per-item library tracking (`LibraryItemLister`): movies (1),
  shows (2) then episodes (4), tracks (10), with `excludeFields=file` so the
  server's file paths are not sent. Fields, the cursor and what is
  unverified are listed in
  [library-items.md](library-items.md#plex).
- The reference's section-listing example includes `Media`, `Part`
  (`size`), `Genre` and `Role`, but no `Stream` or `Guid`. HDR (from the
  video stream's `colorTrc`) and IMDb/TMDb/TVDb ids are filled only when a
  server includes those elements; whether it does is **UNVERIFIED**.

---

## 4. Owner-only, Plex Pass and unavailable

| Feature | Endpoint | Who can use it |
|---|---|---|
| Live sessions | `/status/sessions` | Owner (admin token) |
| Stop a stream | `/status/sessions/terminate` | Owner; the server must have the feature (§2.3) |
| All users' history | `/status/sessions/history/all` | Owner sees all users; others only their own |
| Libraries, counts, library items, artwork, recently added | `/library/…`, `/photo/:/transcode` | Any token with access to the libraries |
| Server info, identity | `/`, `/identity` | Any token / none |

Not available from the reference, so marked unavailable on Plex:

- **User list.** `GET /accounts` appears in community clients but not in the
  reference. Users are recorded from sessions instead.
- **Devices.** `GET /devices` and `GET /clients` are not in the reference.
- **Messages to clients**, **user enable/disable** (plex.tv manages
  accounts), **server activity log**.
- **Client buffering.** The reference does not list `Player.state` values.
  Community clients report `buffering`; Waywatch treats it as playing and
  detects suspected stalls from positions as on other servers.

---

## 5. TLS and `plex.direct`

Plex's secure-connection addresses have the form
`https://<ip-with-dashes>.<hash>.plex.direct:32400`. They carry publicly
trusted certificates, so Waywatch verifies them like any other host; no
special case exists and TLS verification stays on. Because these names
resolve to private addresses, resolvers with DNS rebinding protection may
refuse them; the user can allow `plex.direct` or use the plain LAN address.
Outbound requests go through the same outbound request guard as every media
server, which allows private addresses for configured servers.

---

## 6. Tautulli `get_history` (importer)

Waywatch's Tautulli importer reads the JSON response of
`GET /api/v2?cmd=get_history` saved to a file. The command, its parameters
and its row fields are listed in
[import-formats.md §a.8](import-formats.md#a8-api-get_history-paged-json-no-file-export);
the current reference is <https://docs.tautulli.com/api-reference#get_history>,
which documents the `X-Api-Key` header (Tautulli 2.18.0 and later) alongside
the `apikey` parameter. Tautulli is GPL-3.0; its documentation and source were
read for the format only and nothing was copied.

Identity caveat: Tautulli's `user_id` is the plex.tv account id. In Plex
sessions the server owner may appear under a different id (community
reports say the owner's local id is `1`; **UNVERIFIED**). The importer
therefore never links on name alone; the owner is offered as a *same name*
candidate that the admin confirms.

---

## 7. Open questions (UNVERIFIED)

- Every response shape against a live PMS 1.43.6+ server.
- The WebSocket message format (§3.10).
- `TranscodeSession` fields on live sessions (§3.3).
- Whether terminate's "feature" is Plex Pass (§2.3).
- `sort=addedAt:desc` on `/library/all` (§3.7).
- Whether the image transcoder needs a token in the inner `url` for local
  paths (§3.8).
- The owner's account id in sessions versus Tautulli (§6).
- Whether section listings include `Stream` and `Guid` elements, and their
  default order while a library changes (§3.11).

---

## 8. Live check (2026-12-18)

An official Plex Media Server 1.43.6.11212-fa660d0cd for Windows (API
version 1.2.5), unpacked from its installer and never claimed, answered on
127.0.0.1:32400:

- `GET /identity` without a token: `200` with `apiVersion` (`"1.2.5"`),
  `claimed` (`false`), `machineIdentifier` and `version`. This confirms §3.1;
  `apiVersion` is not used.
- `GET /`, `/status/sessions`, `/library/sections/all` and
  `/status/sessions/history/all`: `401` without a token and with an invalid
  one, also from 127.0.0.1 and also with 127.0.0.1 in `allowedNetworks`. The
  body is HTML (`Content-Type: text/html`) even with
  `Accept: application/json`. The adapter only uses the status code, so this
  is handled.
- The HTTP port is fixed at 32400 and bound to every interface; 1.43.6 has no
  preference to change either.

Everything else in this document is still checked against the reference
only.
