// Package jellyfin is the Waywatch provider adapter for Jellyfin servers.
//
// It targets Jellyfin 10.11 and 12.x (the 12.0 release changed the version
// scheme, so 12.x follows 10.11). 10.10.x works with REST polling only: an
// API-key WebSocket cannot subscribe to session pushes there. See
// docs/research/jellyfin-api.md for every endpoint and field used here.
//
// Verification status: this adapter is verified against fixtures synthesized
// from the Jellyfin 12.4 OpenAPI spec and server source (testdata/); it has
// not yet been tested against a live server.
//
// Authentication uses only the header
//
//	Authorization: MediaBrowser Token="<key>", Client=..., Device=..., DeviceId=..., Version=...
//
// which is the only header scheme enabled by default since 12.0. The API key is
// never placed in a URL, error, or log line.
package jellyfin
