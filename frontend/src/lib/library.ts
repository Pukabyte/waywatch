// Types and pure helpers for library item tracking (/api/v1/library/*).
// Definitions of every figure are in docs/metrics.md.

export interface SyncState {
	server_id: number;
	enabled: boolean;
	generation: number;
	running: boolean;
	pass_started_at: number | null;
	last_complete_at: number | null;
	last_attempt_at: number | null;
	complete_passes: number;
	baseline_at: number | null;
	items_seen: number;
	items_total: number | null;
	last_error: string;
	last_added: number;
	last_removed: number;
	last_incremental_at: number | null;
	incremental: boolean;
}

export interface LibraryProgress {
	id: string;
	name: string;
	done: boolean;
	items_seen: number;
	items_total: number | null;
}

export interface ServerStatus {
	server_id: number;
	server_name: string;
	provider: string;
	supported: boolean;
	reason?: string;
	sync: SyncState;
	syncing: boolean;
	libraries: LibraryProgress[];
	items: number;
	items_with_size: number;
	complete: boolean;
}

export interface StatusResponse {
	servers: ServerStatus[];
	/** 0 when the scheduled sync is turned off. */
	interval_ms: number;
}

export interface Bucket {
	label: string;
	items: number;
	size_bytes: number;
}

export interface TypeTotal {
	type: string;
	items: number;
	items_with_size: number;
	size_bytes: number;
	runtime_ms: number;
}

export interface LibraryTotal {
	server_id: number;
	server_name: string;
	library_id: string;
	library_name: string;
	items: number;
	items_with_size: number;
	size_bytes: number;
}

export interface Item {
	id: number;
	server_id: number;
	server_name: string;
	remote_id: string;
	library_id: string;
	library_name: string;
	type: string;
	title: string;
	parent_title: string;
	season_number: number | null;
	episode_number: number | null;
	year: number | null;
	added_at: number | null;
	runtime_ms: number | null;
	container: string;
	video_codec: string;
	resolution: string;
	hdr: string;
	audio_codecs: string[];
	bitrate: number | null;
	size_bytes: number | null;
	imdb_id: string;
	tmdb_id: string;
	tvdb_id: string;
	first_seen_at: number;
	last_seen_at: number;
	removed_at: number | null;
}

export interface Overview {
	types: TypeTotal[];
	series: number;
	libraries: LibraryTotal[];
	items: number;
	items_with_size: number;
	size_bytes: number;
	resolution: Bucket[];
	video_codec: Bucket[];
	hdr: Bucket[];
	container: Bucket[];
	audio_codec: Bucket[];
	growth: { month: string; items: number; added: number }[];
	counts: { day: string; items: number }[];
	recently_added: Item[];
}

export interface Coverage {
	plays: number;
	matched: number;
}

export interface WatchItem extends Item {
	plays: number;
	watched_ms: number;
	last_played_at: number | null;
	completion_pct?: number | null;
}

export type WatchKind = 'most' | 'least' | 'never';

export interface WatchResult {
	kind: WatchKind;
	items: WatchItem[];
	total: number;
	size_bytes: number;
	history_start: number | null;
	min_age_days: number;
	coverage: Coverage;
}

export interface Tag {
	name: string;
	plays: number;
	watched_ms: number;
	items: number;
}

export interface PopularResult {
	kind: 'genre' | 'actor';
	tags: Tag[];
	coverage: Coverage;
	tagged: number;
}

export interface FormatStat {
	label: string;
	plays: number;
	transcodes: number;
	unknown: number;
}

export interface ItemTranscode extends Item {
	plays: number;
	transcodes: number;
}

export interface TranscodeResult {
	items: ItemTranscode[];
	resolution: FormatStat[];
	video_codec: FormatStat[];
	hdr: FormatStat[];
	container: FormatStat[];
	coverage: Coverage;
}

export interface Recommendation extends ItemTranscode {
	reason: string;
	reasons: { reason: string; plays: number }[];
	advice: string;
}

export interface RecommendationResult {
	items: Recommendation[];
	min_plays: number;
	min_share: number;
	coverage: Coverage;
	generated_at: number;
}

export interface Change {
	id: number;
	server_id: number;
	server_name: string;
	item_id: number | null;
	at: number;
	kind: 'added' | 'removed' | 'restored';
	library_id: string;
	library_name: string;
	type: string;
	title: string;
	parent_title: string;
	season_number: number | null;
	episode_number: number | null;
	year: number | null;
}

export interface DuplicateGroup {
	server_id: number;
	match: 'imdb' | 'tmdb' | 'tvdb' | 'title_year' | 'episode';
	key: string;
	items: Item[];
	size_bytes: number;
}

export interface DuplicateResult {
	groups: DuplicateGroup[];
	truncated: boolean;
}

export const ITEM_TYPE_LABELS: Record<string, string> = {
	movie: 'Movies',
	episode: 'Episodes',
	series: 'Series',
	track: 'Music tracks',
	audiobook: 'Audiobooks',
	video: 'Videos',
	other: 'Other'
};

export const MATCH_LABELS: Record<DuplicateGroup['match'], string> = {
	imdb: 'Same IMDb id',
	tmdb: 'Same TMDb id',
	tvdb: 'Same TVDb id',
	title_year: 'Same title and year',
	episode: 'Same series, season and episode'
};

export const REASON_LABELS: Record<string, string> = {
	video_codec: 'Video codec',
	audio_codec: 'Audio codec',
	container: 'Container',
	bitrate: 'Bitrate',
	subtitles: 'Subtitles',
	hdr: 'HDR',
	resolution: 'Resolution',
	other: 'Other reasons',
	unreported: 'Not reported'
};

/** "Series S01E02 - Title", "Title (2019)" or the title. */
export function itemLabel(it: {
	type: string;
	title: string;
	parent_title: string;
	season_number: number | null;
	episode_number: number | null;
	year: number | null;
}): string {
	if (it.type === 'episode') {
		const code = it.season_number != null && it.episode_number != null ? ` S${pad(it.season_number)}E${pad(it.episode_number)}` : '';
		const series = it.parent_title || 'Unknown series';
		return it.title ? `${series}${code} - ${it.title}` : `${series}${code}`;
	}
	if (it.type === 'track' && it.parent_title) return `${it.title} (${it.parent_title})`;
	return it.year != null ? `${it.title} (${it.year})` : it.title;
}

function pad(n: number): string {
	return String(n).padStart(2, '0');
}

/** A distribution label; an empty label means the server did not report it. */
export function bucketLabel(label: string, kind?: 'codec' | 'container' | 'plain'): string {
	if (!label) return 'Not reported';
	if (kind === 'codec' || kind === 'container') return label.toUpperCase();
	return label;
}

/** Share of a coverage, as a whole percentage, or null without plays. */
export function coverageShare(c: Coverage | null | undefined): number | null {
	if (!c || c.plays === 0) return null;
	return Math.round((c.matched / c.plays) * 100);
}

/**
 * Explains how complete a play-derived answer is: null when every play in
 * range belongs to a tracked item.
 */
export function coverageNote(c: Coverage | null | undefined): string | null {
	if (!c || c.plays === 0 || c.matched === c.plays) return null;
	const missing = c.plays - c.matched;
	return `${missing.toLocaleString()} of ${c.plays.toLocaleString()} plays in this period belong to items Waywatch does not track (live TV, items removed before tracking began, or servers that cannot list items), so they are not counted here.`;
}

export type SyncPhase = 'unsupported' | 'disabled' | 'never' | 'running' | 'error' | 'complete';

/** The state to show for a server's sync. */
export function syncPhase(s: ServerStatus): SyncPhase {
	if (!s.supported) return 'unsupported';
	if (!s.sync.enabled) return 'disabled';
	if (s.sync.last_error && s.sync.running) return 'error';
	if (s.syncing || s.sync.running) return 'running';
	if (s.sync.last_error) return 'error';
	if (!s.complete) return 'never';
	return 'complete';
}

/**
 * About how many items the current pass will read, or null when unknown. The
 * pass's own total misses every library that has not started or reports none
 * (local databases do not), so until it covers all of them a synced server
 * uses the number of items it already tracks.
 */
export function passTotal(s: ServerStatus): number | null {
	const whole = s.libraries.length > 0 && s.libraries.every((l) => l.items_total != null);
	const t = whole ? s.sync.items_total : s.complete ? s.items : null;
	return t && t >= s.sync.items_seen ? t : null;
}

/** Items read in the current pass as a percentage, when the total is known. */
export function passProgress(s: ServerStatus): number | null {
	const t = passTotal(s);
	return s.sync.running && t ? Math.round((s.sync.items_seen / t) * 100) : null;
}

/** True when none of the servers in view has completed a sync. */
export function noCompleteData(list: ServerStatus[] | null | undefined): boolean {
	return !list || !list.some((s) => s.complete);
}

/** Servers in view whose data is incomplete, with the reason. */
export function incompleteServers(list: ServerStatus[] | null | undefined): { name: string; why: string }[] {
	const out: { name: string; why: string }[] = [];
	for (const s of list ?? []) {
		const phase = syncPhase(s);
		if (phase === 'complete' && s.items_with_size === s.items) continue;
		let why = '';
		switch (phase) {
			case 'unsupported':
				why = s.reason || 'cannot list library items';
				break;
			case 'disabled':
				why = 'library sync is turned off';
				break;
			case 'never':
				why = 'not synced yet';
				break;
			case 'running':
				why = s.complete ? '' : 'first sync in progress';
				break;
			case 'error':
				why = s.complete ? '' : 'first sync failed';
				break;
		}
		if (!why && s.items > s.items_with_size) {
			why = `${(s.items - s.items_with_size).toLocaleString()} items without a reported file size`;
		}
		if (why) out.push({ name: s.server_name, why });
	}
	return out;
}

/** Transcoded share of plays, rounded to whole percent. */
export function transcodeShare(plays: number, transcodes: number): number | null {
	if (plays <= 0) return null;
	return Math.round((transcodes / plays) * 100);
}

export interface ColdItem extends Item {
	plays: number;
	watched_ms: number;
	last_played_at: number | null;
	completion_pct: number | null;
}

export interface ColdResult {
	items: ColdItem[];
	total: number;
	never_watched: number;
	size_bytes: number;
	without_size: number;
	days: number;
	history_start: number | null;
	coverage: Coverage;
}

export interface LibraryStat {
	server_id: number;
	server_name: string;
	library_id: string;
	library_name: string;
	items: number;
	size_bytes: number;
	without_size: number;
	plays: number;
	watched_ms: number;
	watched_items: number;
	never_watched: number;
	cold_items: number;
	cold_size_bytes: number;
	cold_without_size: number;
	completion_pct: number | null;
	top: { remote_id: string; title: string; plays: number } | null;
}

export interface LibraryStatsResult {
	libraries: LibraryStat[];
	days: number;
	coverage: Coverage;
	history_start: number | null;
}

/** Query string for the cold content list and its CSV export. */
export function coldQuery(p: { days: number; type?: string; libraryId?: string; serverId?: number | null }): string {
	const q = new URLSearchParams({ days: String(p.days) });
	if (p.type) q.set('type', p.type);
	if (p.libraryId) q.set('library_id', p.libraryId);
	if (p.serverId) q.set('server_id', String(p.serverId));
	return q.toString();
}

/**
 * Explains what cold content cannot know: plays that Waywatch cannot match
 * to a tracked item, and storage of items that report no size. Null when
 * nothing is missing.
 */
export function coldNote(r: ColdResult | null | undefined): string | null {
	if (!r) return null;
	const parts: string[] = [];
	const c = r.coverage;
	if (c.plays > c.matched) {
		parts.push(
			`${(c.plays - c.matched).toLocaleString()} of ${c.plays.toLocaleString()} plays in Waywatch's history belong to items it does not track (live TV, items removed before tracking began, or servers that cannot list items), so they cannot count as a play of any listed item.`
		);
	}
	if (r.without_size > 0) {
		parts.push(`${r.without_size.toLocaleString()} listed items report no file size; their storage is unknown and not in the total.`);
	}
	return parts.length > 0 ? parts.join(' ') : null;
}
