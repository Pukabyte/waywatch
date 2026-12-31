// Historical data import: types mirroring internal/imports and pure helpers
// for the import wizard (routes/(app)/history/import).

import { ApiError, getCsrfToken } from './api.ts';
import type { ItemType, PlayMethod, ProviderKind } from './types.ts';

export type ImportKind =
	| 'server_pull'
	| 'playback_reporting_tsv'
	| 'jellystat'
	| 'tautulli'
	| 'waywatch_json'
	| 'waywatch_csv'
	| 'generic_csv';

export type ImportStatus =
	| 'uploaded'
	| 'analyzing'
	| 'ready'
	| 'committing'
	| 'committed'
	| 'rolling_back'
	| 'rolled_back'
	| 'failed'
	| 'expired';

export type UserAction = 'map' | 'create' | 'unlinked' | 'skip';

export interface SourceInfo {
	kind: ImportKind;
	name: string;
	description: string;
	upload: boolean;
	extensions?: string[];
	needs_time_zone: boolean;
	records: string;
	verification: string;
}

export interface Unsupported {
	name: string;
	reason: string;
}

export interface PullServer {
	id: number;
	name: string;
	provider: ProviderKind;
	available: boolean;
	status: { support: string; note?: string };
}

/** An automatic import of one server's recent history. */
export interface ImportSchedule {
	server_id: number;
	enabled: boolean;
	interval_seconds: number;
	time_zone: string;
	last_started_at?: number;
	last_success_at?: number;
	last_error?: string;
}

export interface GenericField {
	name: string;
	label: string;
	kind: 'time' | 'duration' | 'int' | 'text';
	required?: boolean;
	help?: string;
}

export interface SourcesResponse {
	sources: SourceInfo[];
	not_supported: Unsupported[];
	servers: PullServer[];
	csv_fields: GenericField[];
	max_upload: number;
}

export interface CSVOptions {
	delimiter: string;
	time_format: 'rfc3339' | 'local' | 'unix_s' | 'unix_ms';
	duration_unit: 's' | 'ms' | 'min';
	columns: Record<string, string>;
}

export interface ImportOptions {
	time_zone?: string;
	since?: number;
	csv?: CSVOptions;
}

export interface ServerDecision {
	server_key: string;
	target_server_id: number | null;
}

export interface UserDecision {
	server_key: string;
	user_key: string;
	action: UserAction;
	media_user_id?: number | null;
}

export interface Mapping {
	servers: ServerDecision[] | null;
	users: UserDecision[] | null;
	default_user_action: '' | 'unlinked' | 'skip';
	duplicate_window_minutes: number;
	skip_probable_duplicates: boolean;
	include_addresses: boolean;
}

export interface ImportResult {
	imported: number;
	existing_duplicates: number;
	probable_duplicates: number;
	skipped_users: number;
	skipped_servers: number;
	users_created: number;
	rolled_back?: number;
}

export interface Summary {
	rows: number;
	staged: number;
	invalid: number;
	duplicates_in_file: number;
	first_started_at?: number;
	last_started_at?: number;
	approx_start: number;
	derived_stop: number;
	approx_watched: number;
	with_address: number;
	notes?: string[];
	result?: ImportResult;
}

export interface Progress {
	phase: string;
	done: number;
	total: number;
	unit: 'bytes' | 'rows';
}

export interface Import {
	id: number;
	kind: ImportKind;
	status: ImportStatus;
	file_name: string;
	file_size: number;
	source_server_id: number | null;
	source_server_name?: string;
	options: ImportOptions;
	mapping: Mapping;
	summary: Summary;
	errors: { row: string; message: string }[];
	error_count: number;
	message: string;
	created_by: string;
	created_at: number;
	updated_at: number;
	committed_at: number | null;
	rolled_back_at: number | null;
	progress?: Progress;
	targets?: number[];
}

export interface Candidate {
	media_user_id: number;
	name: string;
	remote_id: string;
	match: 'id' | 'name';
}

export interface PreviewServer {
	server_key: string;
	server_name: string;
	plays: number;
	first_started_at: number;
	last_started_at: number;
	suggested_server_id: number | null;
	suggested_by?: 'source' | 'server_id' | 'name' | 'only_server';
	decided: boolean;
	target_server_id: number | null;
}

export interface PreviewUser {
	server_key: string;
	user_key: string;
	user_id: string;
	user_name: string;
	plays: number;
	target_server_id: number | null;
	candidates: Candidate[];
	decision: UserDecision | null;
}

export interface HistoricalPlay {
	key: string;
	user_name?: string;
	user_id?: string;
	item: { title?: string; series_title?: string; type?: ItemType; season_number?: number; episode_number?: number };
	client?: string;
	device_name?: string;
	remote_address?: string;
	method?: PlayMethod;
	started_at: string;
	start_approx?: boolean;
	stopped_at?: string;
	watched_ms: number;
	watched_approx?: boolean;
}

export interface Preview {
	servers: PreviewServer[] | null;
	users: PreviewUser[];
	users_total: number;
	users_truncated: boolean;
	targets: { id: number; name: string; provider: ProviderKind; remote_id: string }[];
	sample: { server_key: string; play: HistoricalPlay }[];
	mapping: Mapping;
	missing: string[];
	can_create_users: boolean;
}

export interface Duplicates {
	existing: number;
	probable: number;
	checked: number;
}

export interface Sniff {
	delimiter: string;
	columns: string[];
	sample: string[][];
}

export interface Provenance {
	play_id: number;
	source: string;
	imported: boolean;
	details?: Record<string, unknown>;
	import?: {
		id: number;
		kind: ImportKind;
		file_name: string;
		status: ImportStatus;
		created_by: string;
		created_at: number;
		committed_at: number | null;
	};
}

const KIND_LABELS: Record<ImportKind, string> = {
	server_pull: 'Media server',
	playback_reporting_tsv: 'Playback Reporting backup',
	jellystat: 'Jellystat backup',
	tautulli: 'Tautulli history',
	waywatch_json: 'Waywatch export (JSON)',
	waywatch_csv: 'Waywatch export (CSV)',
	generic_csv: 'CSV file'
};

export function kindLabel(k: string): string {
	return KIND_LABELS[k as ImportKind] ?? k;
}

const STATUS: Record<ImportStatus, { label: string; cls: string }> = {
	uploaded: { label: 'Uploaded', cls: 'text-muted' },
	analyzing: { label: 'Analyzing', cls: 'text-info' },
	ready: { label: 'Ready to import', cls: 'text-info' },
	committing: { label: 'Importing', cls: 'text-info' },
	committed: { label: 'Imported', cls: 'text-ok' },
	rolling_back: { label: 'Rolling back', cls: 'text-warn' },
	rolled_back: { label: 'Rolled back', cls: 'text-muted' },
	failed: { label: 'Failed', cls: 'text-bad' },
	expired: { label: 'Expired', cls: 'text-subtle' }
};

export function statusInfo(s: string): { label: string; cls: string } {
	return STATUS[s as ImportStatus] ?? { label: s, cls: 'text-muted' };
}

/** A background job is running (poll for progress). */
export function isRunning(s: ImportStatus): boolean {
	return s === 'analyzing' || s === 'committing' || s === 'rolling_back';
}

/** The import can still be analyzed, mapped or committed. */
export function isOpen(s: ImportStatus): boolean {
	return s === 'uploaded' || s === 'ready' || s === 'failed' || s === 'analyzing' || s === 'committing';
}

/** Percentage of a job's progress, or null when the total is unknown. */
export function progressPercent(p: Progress | undefined | null): number | null {
	if (!p || p.total <= 0) return null;
	return Math.max(0, Math.min(100, Math.round((p.done / p.total) * 100)));
}

/** The play was written by an import rather than observed live. */
export function isImportedSource(source: string | null | undefined): boolean {
	return !!source && source.startsWith('import:');
}

const UNKNOWN_LABELS: Record<string, string> = {
	stopped_at: 'Stop time',
	paused: 'Paused time',
	position: 'Stop position',
	play_method: 'Play method',
	stream_details: 'Stream details (codecs, resolution, bitrate)'
};

/** Human list of the values the source never recorded for a play. */
export function notRecorded(details: Record<string, unknown> | undefined): string[] {
	const v = details?.not_recorded;
	if (!Array.isArray(v)) return [];
	return v.filter((x): x is string => typeof x === 'string').map((x) => UNKNOWN_LABELS[x] ?? x);
}

/** Approximations the source forced on a play. */
export function approximations(details: Record<string, unknown> | undefined): string[] {
	const out: string[] = [];
	if (details?.start_approximate === true) out.push('The start time is approximate.');
	if (details?.stop_derived === true) out.push('The stop time was derived from the start and the play duration.');
	if (details?.watched_approximate === true) out.push('The watched time was derived from the wall-clock time.');
	return out;
}

export interface UserChoice {
	action: UserAction | '';
	mediaUserId: number | null;
}

/** The saved choice for a user, or none. Suggestions are never preselected. */
export function initialChoice(u: PreviewUser): UserChoice {
	if (u.decision) return { action: u.decision.action, mediaUserId: u.decision.media_user_id ?? null };
	return { action: '', mediaUserId: null };
}

/** Choices that accept every match on the same account id (an explicit action). */
export function acceptIdMatches(
	users: PreviewUser[],
	choices: Record<string, UserChoice>
): Record<string, UserChoice> {
	const next = { ...choices };
	for (const u of users) {
		const k = userChoiceKey(u);
		if (next[k]?.action) continue;
		const ids = u.candidates.filter((c) => c.match === 'id');
		if (ids.length === 1) next[k] = { action: 'map', mediaUserId: ids[0].media_user_id };
	}
	return next;
}

export function userChoiceKey(u: { server_key: string; user_key: string }): string {
	return `${u.server_key}\u0000${u.user_key}`;
}

export interface MappingForm {
	servers: Record<string, number | null | undefined>; // undefined = undecided, null = skip
	users: Record<string, UserChoice>;
	defaultUserAction: '' | 'unlinked' | 'skip';
	windowMinutes: number;
	skipProbable: boolean;
	includeAddresses: boolean;
}

/** Builds the mapping body; returns the problems that block saving. */
export function buildMapping(
	form: MappingForm,
	users: PreviewUser[]
): { mapping: Mapping; problems: string[] } {
	const problems: string[] = [];
	const servers: ServerDecision[] = [];
	for (const [key, target] of Object.entries(form.servers)) {
		if (target === undefined) problems.push(`Choose where plays from ${key || 'the file'} go.`);
		else servers.push({ server_key: key, target_server_id: target });
	}
	const decisions: UserDecision[] = [];
	let undecided = 0;
	for (const u of users) {
		const c = form.users[userChoiceKey(u)];
		if (!c || !c.action) {
			undecided++;
			continue;
		}
		if (c.action === 'map' && !c.mediaUserId) {
			problems.push(`Choose which user ${u.user_name || u.user_id} is.`);
			continue;
		}
		decisions.push({
			server_key: u.server_key,
			user_key: u.user_key,
			action: c.action,
			...(c.action === 'map' ? { media_user_id: c.mediaUserId } : {})
		});
	}
	if (undecided > 0 && !form.defaultUserAction) {
		problems.push(`${undecided} ${undecided === 1 ? 'user has' : 'users have'} no decision; decide each or choose a default.`);
	}
	if (!Number.isInteger(form.windowMinutes) || form.windowMinutes < 0 || form.windowMinutes > 120) {
		problems.push('The duplicate window must be 0 to 120 minutes.');
	}
	return {
		mapping: {
			servers,
			users: decisions,
			default_user_action: form.defaultUserAction,
			duplicate_window_minutes: form.windowMinutes,
			skip_probable_duplicates: form.skipProbable,
			include_addresses: form.includeAddresses
		},
		problems
	};
}

/** Columns that look like a field, for preselecting the CSV mapping. */
export function guessColumns(fields: GenericField[], columns: string[]): Record<string, string> {
	const norm = (s: string) => s.toLowerCase().replace(/[^a-z0-9]/g, '');
	const aliases: Record<string, string[]> = {
		started_at: ['startedat', 'start', 'starttime', 'started', 'date', 'datecreated', 'timestamp', 'startedatutc'],
		stopped_at: ['stoppedat', 'stop', 'stoptime', 'stopped', 'end', 'endtime', 'stoppedatutc'],
		watched: ['watched', 'watchedtime', 'playduration', 'duration', 'watcheds', 'playtime'],
		paused: ['paused', 'pauseduration', 'pauseds'],
		user_name: ['user', 'username', 'usersname'],
		user_id: ['userid'],
		title: ['title', 'name', 'itemname'],
		item_id: ['itemid'],
		series_title: ['series', 'show', 'seriesname', 'seriestitle'],
		season: ['season', 'seasonnumber'],
		episode: ['episode', 'episodenumber'],
		year: ['year'],
		item_type: ['type', 'itemtype', 'mediatype'],
		client: ['client', 'clientname', 'app'],
		device: ['device', 'devicename'],
		play_method: ['method', 'playmethod', 'playbackmethod'],
		ip_address: ['ip', 'ipaddress', 'remoteaddress'],
		media_duration: ['mediaduration', 'runtime', 'length'],
		source_id: ['id', 'rowid', 'playid']
	};
	const out: Record<string, string> = {};
	const used = new Set<string>();
	for (const f of fields) {
		const want = aliases[f.name] ?? [norm(f.name)];
		const hit = columns.find((c) => !used.has(c) && want.includes(norm(c)));
		if (hit) {
			out[f.name] = hit;
			used.add(hit);
		}
	}
	return out;
}

/** The browser's IANA time zone, for preselecting the server's zone. */
export function browserTimeZone(): string {
	try {
		return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
	} catch {
		return 'UTC';
	}
}

/** IANA zones offered in the picker (the browser's list, or a short fallback). */
export function timeZones(): string[] {
	const intl = Intl as unknown as { supportedValuesOf?: (k: string) => string[] };
	try {
		const list = intl.supportedValuesOf?.('timeZone');
		if (list && list.length) return list.includes('UTC') ? list : ['UTC', ...list];
	} catch {
		// fall through
	}
	return ['UTC', browserTimeZone()].filter((v, i, a) => a.indexOf(v) === i);
}

/** Uploads a file as the request body, reporting progress (0-100). */
export function uploadFile(
	kind: ImportKind,
	file: File,
	onProgress: (pct: number) => void,
	signal?: AbortSignal
): Promise<Import> {
	return new Promise((resolvePromise, reject) => {
		const xhr = new XMLHttpRequest();
		const q = new URLSearchParams({ kind, name: file.name });
		xhr.open('POST', `/api/v1/imports/upload?${q}`);
		xhr.setRequestHeader('Content-Type', 'application/octet-stream');
		xhr.setRequestHeader('Accept', 'application/json');
		const token = getCsrfToken();
		if (token) xhr.setRequestHeader('X-CSRF-Token', token);
		xhr.upload.onprogress = (e) => {
			if (e.lengthComputable) onProgress(Math.round((e.loaded / e.total) * 100));
		};
		xhr.onload = () => {
			let data: unknown = null;
			try {
				data = xhr.responseText ? JSON.parse(xhr.responseText) : null;
			} catch {
				data = null;
			}
			if (xhr.status >= 200 && xhr.status < 300) {
				resolvePromise(data as Import);
				return;
			}
			const e = (data as { error?: { code?: string; message?: string; hint?: string } } | null)?.error;
			reject(new ApiError(xhr.status, e?.code ?? `http_${xhr.status}`, e?.message ?? `Upload failed (HTTP ${xhr.status}).`, e?.hint ?? '', null, data));
		};
		xhr.onerror = () => reject(new ApiError(0, 'network', 'The upload was interrupted.', 'Check the connection and try again.'));
		xhr.onabort = () => reject(new DOMException('Upload cancelled', 'AbortError'));
		signal?.addEventListener('abort', () => xhr.abort(), { once: true });
		xhr.send(file);
	});
}
