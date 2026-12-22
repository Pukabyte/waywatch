# Emby local catalog reader

Read-only inspection and API comparisons on Emby **4.11.0.21**, 2026-12-22.
This is an observed private schema, not an Emby compatibility guarantee.
Synthetic fixtures cover the supported schema; they are not live verification.

## Observed layout

- `MediaItems.Id` is the decimal API item id. Movie type is 5, series 6,
  season 7 and episode 8. Type 18 is Video, not Episode.
- Virtual library ids are not content ancestors. Resolve each configured
  location from `/Library/VirtualFolders/Query` to its folder `MediaItems`
  row (type 3), then check membership through `AncestorIds2`.
- `DateCreated` is Unix seconds; the year-one sentinel is not an added date.
- Provider ids are pipe-separated `key=value` values, not a JSON object.
- Genre links use `ItemLinks2.Type=2`; names come from linked `MediaItems`.
  Actors use `ItemPeople2.PersonType=0`, ordered by `ListOrder`.
- `MediaItems.Width` and `Height` match the API. In `MediaStreams2`, the
  stored column names are reversed: `Height` supplies API width and `Width`
  supplies API height. Stream type 1 is audio, 2 video and 3 subtitle.
- Observed extended-video enums: 0 None, 100 Hdr10, 130 DolbyVision.
  Unobserved enums must not be guessed.

Three sampled single-source movies matched the API for ids, title, runtime,
container, size, bitrate, dimensions, provider ids, genres, actors and streams.
TV library membership and Series/Episode type ids were also checked against
the live server. Virtual rows without media paths and extra-content rows must
not become ordinary inventory. These checks do not establish parity for
alternate/merged versions or all item types.
A deep OFFSET query still required a temporary sort, so the new reader uses
source-specific keyset continuation rather than claiming that SQLite alone
makes deep offsets fast.

Full scan completion and equivalence across every library are not established
by these bounded samples. Live sessions, controls and account stores remain
API-backed. Mount the database directory read-only with its WAL/SHM files;
never add indexes to the running media server as part of this integration.

The opt-in Go parity test compared five bounded pages (125 items), including
an explicit episode sample, across movie and TV libraries on this server.
All normalized `LibraryItem` fields matched API responses when
`ProductionYear` was explicitly requested. The API adapter now requests that
field as well. No full scan or production deployment is claimed.

Alternate/merged versions use a conservative hybrid path: duplicate non-empty
presentation keys are detected against the database, including matches outside
the current page. Only those selected ids receive one bounded `/Items?Ids=...`
metadata lookup, preserving the API's `MediaSources` size semantics. Items
missing from the response are unknown to the server and are left out. This is not an API offset scan.

The local cursor stores the library id and resolved folder ids. Continuation
therefore does not refetch virtual-folder configuration, and a cursor cannot
be reused for another library. The server version is
checked at most every 10 minutes, which catches an upgrade without recreating
the provider and without a request for every page. Compatibility
is currently limited to the 4.11 layout, with full parity sampled on 4.11.0.21.

Unknown native video-range enums use the same bounded API metadata lookup as
alternate versions. The database cursor continues unchanged; enum values are
not guessed. A failed request keeps the checkpoint.
