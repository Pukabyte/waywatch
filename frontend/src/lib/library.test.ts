import { describe, expect, it } from 'vitest';
import {
	bucketLabel,
	coldNote,
	coldQuery,
	coverageNote,
	coverageShare,
	incompleteServers,
	itemLabel,
	noCompleteData,
	passProgress, passTotal,
	syncPhase,
	transcodeShare,
	type ServerStatus
} from './library.ts';

function status(over: Partial<ServerStatus> = {}, sync: Partial<ServerStatus['sync']> = {}): ServerStatus {
	return {
		server_id: 1,
		server_name: 'Home',
		provider: 'jellyfin',
		supported: true,
		syncing: false,
		libraries: [],
		items: 10,
		items_with_size: 10,
		complete: true,
		...over,
		sync: {
			server_id: 1,
			enabled: true,
			generation: 1,
			running: false,
			pass_started_at: null,
			last_complete_at: 1,
			last_attempt_at: 1,
			complete_passes: 1,
			baseline_at: 1,
			items_seen: 10,
			items_total: 10,
			last_error: '',
			last_added: 0,
			last_incremental_at: null,
			incremental: false,
			last_removed: 0,
			...sync
		}
	};
}

describe('itemLabel', () => {
	const base = {
		title: 'Pilot',
		parent_title: 'Show',
		season_number: 1,
		episode_number: 2,
		year: 2020
	};
	it('formats episodes, movies and tracks', () => {
		expect(itemLabel({ ...base, type: 'episode' })).toBe('Show S01E02 - Pilot');
		expect(itemLabel({ ...base, type: 'episode', season_number: null })).toBe('Show - Pilot');
		expect(itemLabel({ ...base, type: 'movie', title: 'Arrival' })).toBe('Arrival (2020)');
		expect(itemLabel({ ...base, type: 'movie', year: null })).toBe('Pilot');
		expect(
			itemLabel({
				...base,
				type: 'track',
				title: 'Song',
				parent_title: 'Album'
			})
		).toBe('Song (Album)');
	});
});

describe('labels and shares', () => {
	it('names unreported values honestly', () => {
		expect(bucketLabel('')).toBe('Not reported');
		expect(bucketLabel('hevc', 'codec')).toBe('HEVC');
		expect(bucketLabel('4K')).toBe('4K');
	});
	it('computes coverage and transcode shares', () => {
		expect(coverageShare({ plays: 0, matched: 0 })).toBeNull();
		expect(coverageShare({ plays: 4, matched: 3 })).toBe(75);
		expect(coverageNote({ plays: 4, matched: 4 })).toBeNull();
		expect(coverageNote({ plays: 4, matched: 3 })).toContain('1 of 4 plays');
		expect(transcodeShare(0, 0)).toBeNull();
		expect(transcodeShare(3, 2)).toBe(67);
	});
});

describe('sync state', () => {
	it('derives the phase', () => {
		expect(syncPhase(status({ supported: false }))).toBe('unsupported');
		expect(syncPhase(status({}, { enabled: false }))).toBe('disabled');
		expect(syncPhase(status({ complete: false }, { last_complete_at: null }))).toBe('never');
		expect(syncPhase(status({ syncing: true }))).toBe('running');
		expect(syncPhase(status({}, { running: true, last_error: 'boom' }))).toBe('error');
		expect(syncPhase(status())).toBe('complete');
	});
	it('reports progress only with a known total', () => {
		const lib = (items_total: number | null) => ({ id: '1', name: 'Movies', done: false, items_seen: 5, items_total });
		const pass = { running: true, items_seen: 5, items_total: 20 };
		expect(passProgress(status({ libraries: [lib(20)] }, pass))).toBe(25);
		// One library reports no total: the tracked items count, not the partial sum.
		const partial = { libraries: [lib(20), lib(null)], items: 50 };
		expect(passTotal(status(partial, pass))).toBe(50);
		expect(passTotal(status({ ...partial, complete: false }, pass))).toBeNull(); // a first sync
		expect(passTotal(status({ ...partial, items: 4 }, pass))).toBeNull(); // never less than was read
		expect(passProgress(status())).toBeNull();
	});
	it('lists incomplete servers with the reason', () => {
		expect(noCompleteData([status({ complete: false })])).toBe(true);
		expect(noCompleteData([status()])).toBe(false);
		expect(incompleteServers([status()])).toEqual([]);
		expect(incompleteServers([status({ supported: false, reason: 'Needs an admin key.' })])).toEqual([
			{ name: 'Home', why: 'Needs an admin key.' }
		]);
		expect(incompleteServers([status({ items_with_size: 7 })])[0].why).toBe('3 items without a reported file size');
		expect(incompleteServers([status({ complete: false }, { enabled: true, last_complete_at: null })])[0].why).toBe('not synced yet');
	});
});

describe('cold content', () => {
	const base = {
		items: [],
		total: 2,
		never_watched: 1,
		size_bytes: 10,
		without_size: 0,
		days: 90,
		history_start: null,
		coverage: { plays: 4, matched: 4 }
	};
	it('builds the query string', () => {
		expect(coldQuery({ days: 90 })).toBe('days=90');
		expect(coldQuery({ days: 30, type: 'movie', libraryId: 'a:b', serverId: 2 })).toBe('days=30&type=movie&library_id=a%3Ab&server_id=2');
	});
	it('says what is missing', () => {
		expect(coldNote(null)).toBeNull();
		expect(coldNote(base)).toBeNull();
		const n = coldNote({
			...base,
			without_size: 3,
			coverage: { plays: 4, matched: 3 }
		});
		expect(n).toContain('1 of 4 plays');
		expect(n).toContain('3 listed items report no file size');
	});
});
