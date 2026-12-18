# Import test files

Every `*.synthesized.*` file here was written by hand from the source formats documented in
`docs/research/import-formats.md` (which cites the upstream source at fixed
commits). None was exported from a real installation. All ids, names and
addresses are fake (documentation ranges such as 192.0.2.0/24).

`*.live.*` files were captured from a real installation and are listed
with their source below.

| File | Format |
|---|---|
| `jellystat_backup.synthesized.jsonl` | Jellystat v1 JSONL backup (`backend/classes/backup.js`): table markers and rows, including library item and episode tables used for enrichment, a row copied from Playback Reporting (`imported: true`), an unrelated table and a malformed line |
| `jellystat_backup_legacy.synthesized.json` | Jellystat v1 legacy JSON backup: an array of one-key objects mapping table names to rows |
| `playback_reporting_backup.synthesized.tsv` | Playback Reporting TSV backup: Jellyfin rows (9 columns), one Emby row (12 columns), a duplicate row and a broken row |
| `generic.synthesized.csv` | A semicolon-separated CSV for the column-mapping importer |
| `tautulli_history.synthesized.json` | Tautulli `get_history` API response (docs.tautulli.com/api-reference#get_history): an episode, a movie with a grouped row, a track, a live TV play, a play still in progress and a row without a start |
| `tautulli_history_empty.live.json` | Captured on 2026-12-18 from Tautulli 2.19.2 (no recorded plays): the answer to the documented `get_history` command with `grouping=0&include_activity=0&include_archived=1` |
