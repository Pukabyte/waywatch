// Package emby is the Waywatch adapter for Emby Server.
//
// The API facts it relies on are documented, with sources, in
// docs/research/emby-api.md. Supported servers: Emby 4.x; the recommended
// minimum is 4.8.0.80, and DetectCapabilities notes what is degraded below it.
//
// Verification status: the adapter is verified against fixtures synthesized
// from the Emby SDK 4.10.2.0 OpenAPI schema (testdata/*.synthesized.json),
// not yet against a live server. Every behaviour the research marks as
// UNVERIFIED is implemented defensively (absent fields are tolerated and
// reported as unknown) and called out in comments next to the code.
//
// Conventions:
//
//   - Every REST call goes to {BaseURL}/emby/{Path}. A BaseURL that already
//     ends in /emby is accepted and normalized.
//   - REST authentication uses the X-Emby-Token header only. The API key never
//     appears in a REST URL, a log line or a returned error.
//   - The WebSocket (/embywebsocket) is the one place Emby requires the key in
//     the query string. Dial errors are rebuilt without the URL and scrubbed
//     of the key before they are returned.
//   - DTOs are private to this package and are not shared with the Jellyfin
//     adapter: the two APIs diverge in field names and semantics.
package emby
