// Requests: API shapes and pure helpers for the Requests page (recent
// Seerr/Jellyseerr/Overseerr requests joined with the library and play
// history), unit-tested in requests.test.ts.

export type RequestMatch = 'tmdb' | 'tvdb' | 'imdb' | 'title_year' | 'title' | 'none';
export type RequestFilter = 'all' | 'unwatched' | 'watched' | 'waiting';

export interface RequestUserHint {
	id: number;
	server_id: number;
	name: string;
	person_id?: number;
	plays: number;
}

export interface RequestViewer {
	name: string;
	server_id: number;
	plays: number;
	last_played_at: number;
}

export interface RequestEntry {
	id: number;
	type: 'movie' | 'tv';
	status: string;
	media_status: string;
	tmdb_id: number;
	title?: string;
	year?: number;
	requested_at: number;
	available_at?: number;
	requester_name: string;
	requester_aliases?: string[];
	integration_id: number;
	integration_name: string;
	match: RequestMatch;
	tracked: boolean;
	library_added_at?: number;
	available_since?: number;
	plays: number;
	viewers: RequestViewer[];
	viewer_count: number;
	last_played_at?: number;
	watched: boolean;
	requester_hints: RequestUserHint[];
	requester_watched?: boolean;
	unwatched_overdue: boolean;
	days_available?: number;
}

export interface RequestSource {
	id: number;
	name: string;
	ok: boolean;
	error?: string;
	count: number;
}

export interface RequestsResponse {
	requests: RequestEntry[];
	sources: RequestSource[];
	summary: { total: number; in_library: number; watched: number; unwatched_overdue: number; waiting: number };
	unwatched_days: number;
	generated_at: number;
}

export const FILTERS: { id: RequestFilter; label: string }[] = [
	{ id: 'all', label: 'All requests' },
	{ id: 'unwatched', label: 'Unwatched after N days' },
	{ id: 'watched', label: 'Watched' },
	{ id: 'waiting', label: 'Not in library yet' }
];

/** True for matches that are a guess from the title rather than an id. */
export function isTitleMatch(m: RequestMatch): boolean {
	return m === 'title_year' || m === 'title';
}

export function matchLabel(m: RequestMatch): string {
	switch (m) {
		case 'tmdb':
			return 'TMDb id';
		case 'tvdb':
			return 'TVDb id';
		case 'imdb':
			return 'IMDb id';
		case 'title_year':
			return 'Title and year';
		case 'title':
			return 'Title only';
		default:
			return 'No match';
	}
}

export function matchHelp(m: RequestMatch): string {
	switch (m) {
		case 'title_year':
			return 'Matched by title and year, not by an id. It can be wrong for remakes or re-used titles.';
		case 'title':
			return 'Matched by title only, because the year was unknown on one side. Check it by hand.';
		case 'none':
			return 'No tracked library item matches. Waywatch cannot tell whether it was watched.';
		default:
			return `Matched by ${matchLabel(m)}.`;
	}
}

export function requestTitle(r: Pick<RequestEntry, 'title' | 'year' | 'tmdb_id' | 'type'>): string {
	if (!r.title) return `TMDb ${r.tmdb_id} (${r.type === 'tv' ? 'series' : 'movie'}, title unavailable)`;
	return r.year ? `${r.title} (${r.year})` : r.title;
}

export type WatchTone = 'ok' | 'warn' | 'muted';

/** One line saying whether anyone watched the request. */
export function watchState(r: RequestEntry): { label: string; tone: WatchTone } {
	if (!r.tracked) return { label: r.media_status === 'available' ? 'Not tracked by Waywatch' : 'Not in library yet', tone: 'muted' };
	if (r.watched) return { label: r.viewer_count === 1 ? 'Watched by 1 person' : `Watched by ${r.viewer_count} people`, tone: 'ok' };
	if (r.unwatched_overdue) return { label: `Unwatched for ${r.days_available ?? 0} days`, tone: 'warn' };
	return { label: 'Not watched yet', tone: 'muted' };
}

/**
 * What name matching says about the requester. Always worded as a guess: the
 * request manager and the media server share no account identifier.
 */
export function requesterHint(r: RequestEntry): string | null {
	if (!r.tracked || r.requester_hints.length === 0) return null;
	const names = [...new Set(r.requester_hints.map((h) => h.name))].join(', ');
	const verdict = r.requester_watched ? 'has played it' : 'has not played it';
	return `A media user named "${names}" ${verdict} (matched by name only, not confirmed).`;
}

export function requestsQuery(filter: RequestFilter, days: number): Record<string, string | number> {
	const q: Record<string, string | number> = { unwatched_days: Math.max(1, Math.round(days) || 14) };
	if (filter !== 'all') q.filter = filter;
	return q;
}
