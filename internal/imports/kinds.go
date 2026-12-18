// Package imports brings historical plays from other tools and from media
// servers' own records into Waywatch.
//
// An import moves through: upload (or server pull) → analysis, which parses
// the source in a streaming pass into a staging table → preview with record
// counts, date range, row errors, server and user mapping and duplicate
// counts → commit, which writes plays in batches tagged with the import's id
// → optional rollback, which deletes exactly those plays. Analysis, commit
// and rollback run as cancellable background jobs, one at a time.
//
// Imported plays keep their provenance: plays.source names the source,
// plays.import_id the import, plays.import_key the source's own identity
// and plays.provenance (JSON) the original ids and which values were derived
// rather than recorded. Values a source never recorded stay unknown.
package imports

// Kind identifies a source format.
type Kind string

const (
	KindWaywatchJSON      Kind = "waywatch_json"
	KindWaywatchCSV       Kind = "waywatch_csv"
	KindJellystat         Kind = "jellystat"
	KindPlaybackReporting Kind = "playback_reporting_tsv"
	KindGenericCSV        Kind = "generic_csv"
	KindTautulli          Kind = "tautulli"
	KindServerPull        Kind = "server_pull"
)

// fileKinds are the kinds that are uploaded as a file.
var fileKinds = map[Kind]bool{
	KindWaywatchJSON: true, KindWaywatchCSV: true, KindJellystat: true, KindPlaybackReporting: true, KindGenericCSV: true, KindTautulli: true,
}

// SourceInfo describes a supported source for the wizard.
type SourceInfo struct {
	Kind        Kind   `json:"kind"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Upload is true for file sources; false for reading from a server.
	Upload bool `json:"upload"`
	// Extensions are accepted file name endings (a hint for the file picker).
	Extensions []string `json:"extensions,omitempty"`
	// NeedsTimeZone: the source stores local times without an offset.
	NeedsTimeZone bool `json:"needs_time_zone"`
	// Records lists what the source recorded; everything else is imported as unknown.
	Records string `json:"records"`
	// Verification states how the format support was checked.
	Verification string `json:"verification"`
}

// Unsupported describes a requested source Waywatch deliberately does not import.
type Unsupported struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// Sources lists the supported sources in wizard order.
var Sources = []SourceInfo{
	{
		Kind: KindServerPull, Name: "Media server (Playback Reporting, Silo or Plex history)",
		Description:   "Read past plays directly from a configured server: the Playback Reporting plugin on Jellyfin or Emby, Silo's own playback history, or Plex's watch history.",
		NeedsTimeZone: true,
		Records:       "Playback Reporting: user, item, client, device, method and play time (Emby also pauses, client address and transcode reasons). Silo: full play records. Plex: only which account watched which item and when it was marked watched (no play time, method or client).",
		Verification:  "Implemented from the plugins' and Silo's source code and Plex's API reference, and tested against fixtures; not yet verified against live servers.",
	},
	{
		Kind: KindPlaybackReporting, Name: "Playback Reporting backup (TSV)", Upload: true, Extensions: []string{".tsv", ".txt"},
		Description:   "A PlaybackReportingBackup-*.tsv file saved by the Playback Reporting plugin on Jellyfin (9 columns) or Emby (12 columns).",
		NeedsTimeZone: true,
		Records:       "User id, item id, item name and type, client, device, method and play time. Emby backups add pauses and the client address.",
		Verification:  "Implemented from the plugins' source code (export writer); tested against synthesized files.",
	},
	{
		Kind: KindJellystat, Name: "Jellystat backup", Upload: true, Extensions: []string{".jsonl", ".json"},
		Description:  "A Jellystat v1 backup: backup_*.jsonl (1.1.12 and later) or the older single .json file. Only the playback activity table is imported.",
		Records:      "User, item, client, device, method, play time, end time and, when present, position, stream details and client address. Start times are derived.",
		Verification: "Implemented from Jellystat's backup writer and restore code; tested against synthesized files.",
	},
	{
		Kind: KindTautulli, Name: "Tautulli history (Plex)", Upload: true, Extensions: []string{".json"},
		Description:  "The JSON response of Tautulli's get_history API command, saved to a file (see the import guide for the exact request). Imports into a Plex server.",
		Records:      "User, item (with show, season and episode or artist), start and stop, played and paused time, method, player, product, client address, completion and watched status.",
		Verification: "Implemented from Tautulli's API reference; tested against synthesized files.",
	},
	{
		Kind: KindWaywatchJSON, Name: "Waywatch export (JSON)", Upload: true, Extensions: []string{".json"},
		Description:  "A history export from Waywatch (History → JSON), for moving history between instances.",
		Records:      "Everything in the export, except resolutions, which the export only has as labels.",
		Verification: "Round-trip tested against Waywatch's own exporter.",
	},
	{
		Kind: KindWaywatchCSV, Name: "Waywatch export (CSV)", Upload: true, Extensions: []string{".csv"},
		Description:  "A history export from Waywatch (History → CSV). The CSV has no item ids, so duplicate detection matches on titles.",
		Records:      "Everything in the export, except item ids and resolutions.",
		Verification: "Round-trip tested against Waywatch's own exporter.",
	},
	{
		Kind: KindGenericCSV, Name: "Other CSV file", Upload: true, Extensions: []string{".csv", ".tsv", ".txt"},
		Description:  "Any CSV with a header row. You choose which column holds each value; unmapped values are imported as unknown.",
		Records:      "Only the columns you map.",
		Verification: "Tested against synthesized files.",
	},
}

// NotSupported lists sources from the product scope that Waywatch does not
// import, with the reason.
var NotSupported = []Unsupported{
	{Name: "Tautulli database backups", Reason: "Only Tautulli's documented get_history API output is read; its SQLite database file is not imported."},
	{Name: "EmbyStat", Reason: "EmbyStat has no export or backup format and does not record individual plays; it only mirrors play counts the server already has."},
	{Name: "Tracearr", Reason: "Tracearr has no documented export format; its backups are PostgreSQL dumps that only Tracearr can restore."},
	{Name: "Jellystat v2 backups", Reason: "Jellystat v2's own backup format is undocumented. Jellystat v1 backups are supported."},
}
