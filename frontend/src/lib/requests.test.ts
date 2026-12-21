import { describe, expect, it } from 'vitest';
import {
	isTitleMatch,
	matchHelp,
	matchLabel,
	requesterHint,
	requestsQuery,
	requestTitle,
	watchState,
	type RequestEntry
} from './requests.ts';

const base: RequestEntry = {
	id: 1,
	type: 'movie',
	status: 'approved',
	media_status: 'available',
	tmdb_id: 603,
	title: 'The Matrix',
	year: 1999,
	requested_at: 1,
	requester_name: 'Alex',
	integration_id: 1,
	integration_name: 'Seerr',
	match: 'tmdb',
	tracked: true,
	plays: 0,
	viewers: [],
	viewer_count: 0,
	watched: false,
	requester_hints: [],
	unwatched_overdue: false
};

describe('requests helpers', () => {
	it('labels matches and flags guesses', () => {
		expect(matchLabel('tmdb')).toBe('TMDb id');
		expect(matchLabel('none')).toBe('No match');
		expect(isTitleMatch('title')).toBe(true);
		expect(isTitleMatch('title_year')).toBe(true);
		expect(isTitleMatch('tvdb')).toBe(false);
		expect(matchHelp('title_year')).toContain('not by an id');
		expect(matchHelp('none')).toContain('cannot tell');
	});

	it('titles fall back to the TMDb id', () => {
		expect(requestTitle(base)).toBe('The Matrix (1999)');
		expect(requestTitle({ ...base, year: undefined })).toBe('The Matrix');
		expect(requestTitle({ ...base, title: undefined, type: 'tv' })).toContain('TMDb 603 (series');
	});

	it('describes watch state', () => {
		expect(watchState({ ...base, tracked: false }).label).toBe('Not tracked by Waywatch');
		expect(watchState({ ...base, tracked: false, media_status: 'pending' }).label).toBe('Not in library yet');
		expect(watchState({ ...base, watched: true, viewer_count: 1 })).toEqual({ label: 'Watched by 1 person', tone: 'ok' });
		expect(watchState({ ...base, watched: true, viewer_count: 3 }).label).toBe('Watched by 3 people');
		expect(watchState({ ...base, unwatched_overdue: true, days_available: 21 })).toEqual({
			label: 'Unwatched for 21 days',
			tone: 'warn'
		});
		expect(watchState(base).label).toBe('Not watched yet');
	});

	it('words the requester link as an unconfirmed hint', () => {
		expect(requesterHint(base)).toBeNull();
		const hint = requesterHint({
			...base,
			requester_hints: [{ id: 1, server_id: 1, name: 'alex', plays: 0 }],
			requester_watched: false
		});
		expect(hint).toContain('"alex" has not played it');
		expect(hint).toContain('name only');
		expect(
			requesterHint({ ...base, requester_hints: [{ id: 1, server_id: 1, name: 'alex', plays: 2 }], requester_watched: true })
		).toContain('has played it');
	});

	it('builds the query', () => {
		expect(requestsQuery('all', 14)).toEqual({ unwatched_days: 14 });
		expect(requestsQuery('unwatched', 30)).toEqual({ unwatched_days: 30, filter: 'unwatched' });
		expect(requestsQuery('watched', 0)).toEqual({ unwatched_days: 14, filter: 'watched' });
	});
});
