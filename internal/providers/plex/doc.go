// Package plex is the Waywatch adapter for Plex Media Server. See
// docs/research/plex-api.md for the facts it relies on and their sources.
//
// Status: the adapter follows Plex's published Plex Media Server API
// reference (developer.plex.tv/pms, OpenAPI 3.1, API version 1.2.5, Apache
// 2.0). It is verified only against fixtures synthesized from that schema and
// its examples. Against a live server only detection (GET /identity) and the
// 401 of an unclaimed Plex Media Server 1.43.6.11212 were checked; see
// docs/research/live-verification.md.
//
// Authentication is a Plex token sent in the X-Plex-Token header together with
// X-Plex-Client-Identifier, X-Plex-Product and X-Plex-Version. The token is
// never put in a URL, so it cannot leak through error messages or logs. Most
// monitoring endpoints (/status/sessions, terminate, all users' history) are
// documented as admin-only, so the token must belong to the server owner.
//
// Every request asks for JSON (Accept: application/json). Plex's JSON is
// loosely typed: the published examples send ids and flags both as numbers
// and as strings ("id": "1328", "allowSync": "1"), so the DTOs decode numbers,
// booleans and ids leniently.
//
// Mapping decisions:
//   - The play method comes from the selected Part's documented decision
//     (directplay, transcode) refined by the video and audio Stream decisions
//     (copy, transcode): any re-encoded stream is a transcode, copied streams
//     only are a direct stream.
//   - When a session is not direct play, the session's Media describes what
//     is delivered (the official decision example shows the transcoded output
//     there), so the source is read from /library/metadata/{ratingKey} and
//     cached briefly.
//   - TranscodeSession is not part of the documented /status/sessions schema.
//     The fields Waywatch reads from it (speed, progress, hardware requested,
//     source codecs) are documented on the same object in the download queue
//     schema; videoDecision, audioDecision and the hardware engine names
//     (transcodeHwEncoding, transcodeHwDecoding) are community-documented
//     only and are used as a fallback, labelled as such in the research notes.
//   - Plex does not report transcode reasons on sessions, so Reasons stays
//     empty.
//   - Session.location (lan or wan) decides local versus remote; Player.local
//     is the fallback.
//   - The realtime notification payload is not described in the reference.
//     Stream only reacts to the community-documented "playing" notification
//     type and otherwise relies on polling.
package plex
