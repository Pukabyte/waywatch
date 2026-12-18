// Package silo is the Waywatch adapter for the Silo media server's native
// API (/api/v2). See docs/research/silo-api.md for the facts it relies on.
//
// Status: the adapter is verified only against fixtures synthesized from
// Silo's OpenAPI schemas at commit 8e36c6b (pre-1.0; the API may still change)
// and has not yet been exercised against a live server (Silo publishes no
// release or build that runs without Docker; see
// docs/research/live-verification.md).
//
// Licensing: Silo is AGPL-3.0-or-later. Nothing here is copied from Silo or
// from other Silo clients. The DTOs below are written for Waywatch and mirror
// only the documented JSON field names.
//
// Authentication is an API key sent as "Authorization: Bearer sa_...". The
// recommended key holds the admin:monitor:read scope (sessions, users,
// devices, catalog, history, realtime events), plus admin:sessions:control for
// stop and message. The library list and scheduled tasks need an unscoped
// admin key; DetectCapabilities probes each endpoint and reports a 403 as
// unavailable with a note naming what the key lacks.
//
// The Jellyfin-compatible listener Silo also runs (default port 8096) is not
// used: it shows only the calling account's own sessions and cannot be told
// apart from real Jellyfin, so identification relies solely on the native
// GET /api/v2/system/info.
//
// Mapping decisions:
//   - Positions and durations arrive in seconds and are converted to
//     milliseconds. The position is never extrapolated; position_updated_at
//     is passed through as Session.PositionAt so the state machine can tell a
//     repeated progress report from a fresh one.
//   - Silo's play methods map as: direct -> direct_play, remux and
//     direct_stream (video copied) -> direct_stream, transcode -> transcode.
//     effective_play_method is preferred over the raw play_method.
//   - IsRemote comes from Silo's stream_location; only when that is absent is
//     it derived from client_ip (loopback, private, CGNAT and link-local
//     addresses count as local).
//   - Silo reports no dynamic range on live sessions. HDR is only inferred
//     when the server is tone-mapping, which implies an HDR source and an SDR
//     output; otherwise it is left unknown.
//   - Silo reports no transcoder framerate, speed or progress, and no client
//     buffering state.
package silo
