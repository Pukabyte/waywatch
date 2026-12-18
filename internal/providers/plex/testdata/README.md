# Plex fixtures

Every `*.synthesized.json` file here is **synthesized**: written by hand for Waywatch's tests from
the Plex Media Server API reference (developer.plex.tv/pms, OpenAPI 3.1,
API version 1.2.5), its schemas and its published examples. None was recorded
from a live server. Values (names, ids, addresses) are invented.

Deliberate quirks, taken from the reference's own examples:

- ids, flags and numbers appear both as JSON numbers and as strings
  (`"id": "221632"`, `"selected": "1"`);
- `TranscodeSession` on sessions is not in the documented `/status/sessions`
  schema. Its documented fields come from the download queue schema; the
  `videoDecision`, `audioDecision`, `subtitleDecision`, `transcodeHwDecoding`
  and `transcodeHwEncoding` fields are community-documented
  (python-plexapi's `TranscodeSession` attributes).

| File | Endpoint |
| --- | --- |
| `identity.synthesized.json` | `GET /identity` |
| `root.synthesized.json` | `GET /` |
| `sessions.synthesized.json` | `GET /status/sessions` |
| `metadata_4001.synthesized.json` | `GET /library/metadata/4001` (source of the transcoded episode) |
| `sections.synthesized.json` | `GET /library/sections/all` |
| `history.synthesized.json` | `GET /status/sessions/history/all` |
| `library_movies.synthesized.json` | `GET /library/sections/1/all?type=1` (shaped like the reference's section listing example, plus `Stream` and `Guid` elements) |
| `library_shows.synthesized.json` | `GET /library/sections/2/all?type=2` |
| `library_episodes.synthesized.json` | `GET /library/sections/2/all?type=4` |
| `library_tracks.synthesized.json` | `GET /library/sections/3/all?type=10` |

## Captured files

Captured on 2026-12-18 from an unclaimed Plex Media Server 1.43.6.11212 on
Windows (see `docs/research/live-verification.md`). The machine identifier is
replaced with an invented one.

| File | Endpoint |
| --- | --- |
| `identity.live_unclaimed.json` | `GET /identity` without a token |
| `root_401.live.html` | `GET /` without a usable token: `401` with `Content-Type: text/html`, although `Accept: application/json` was sent |
