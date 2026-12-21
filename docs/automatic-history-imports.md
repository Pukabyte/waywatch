# Automatic Emby history imports

`PATCH /api/v1/imports/schedules/{server}` enables an Emby schedule. The
request accepts `enabled`, `interval_seconds` (300 to 86400) and `time_zone`.
Schedules are disabled by default.

Waywatch rereads the most recent seven days of Playback Reporting on every
run. It imports only rows that
have a recorded stop at least two minutes old, and defers an active user/item
pair. A person can therefore watch one item while their finished sessions for
other items import. Deferred rows are reread on the next run; no cursor moves
past them. A session still active after seven days falls outside this automatic
window and needs a manual history import after it ends. Exact Playback Reporting keys and the normal five-minute duplicate
window prevent duplicate imports and overlap with live tracking.

Automatic runs require exact media-user ID matches. Unknown or ambiguous
accounts, an unavailable tracker snapshot, or an active session without a
user/item ID fail closed and are reported through the schedule's `last_error`.
Only Emby is currently supported because its Playback Reporting rows and live
session item IDs can be matched reliably.
