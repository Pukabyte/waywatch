import { describe, expect, it } from 'vitest';
import {
	acceptIdMatches,
	approximations,
	buildMapping,
	guessColumns,
	initialChoice,
	isImportedSource,
	kindLabel,
	notRecorded,
	progressPercent,
	statusInfo,
	userChoiceKey,
	type GenericField,
	type MappingForm,
	type PreviewUser
} from './imports.ts';

const alice: PreviewUser = {
	server_key: 'srv',
	user_key: 'id:a1',
	user_id: 'a1',
	user_name: 'alice',
	plays: 4,
	target_server_id: 1,
	candidates: [{ media_user_id: 10, name: 'Alice', remote_id: 'a1', match: 'id' }],
	decision: null
};
const bob: PreviewUser = {
	server_key: 'srv',
	user_key: 'id:b1',
	user_id: 'b1',
	user_name: 'bob',
	plays: 2,
	target_server_id: 1,
	candidates: [{ media_user_id: 11, name: 'bob', remote_id: 'other', match: 'name' }],
	decision: null
};

function form(over: Partial<MappingForm> = {}): MappingForm {
	return {
		servers: { srv: 1 },
		users: {},
		defaultUserAction: '',
		windowMinutes: 5,
		skipProbable: true,
		includeAddresses: false,
		...over
	};
}

describe('user matching', () => {
	it('never preselects a suggestion', () => {
		expect(initialChoice(alice)).toEqual({ action: '', mediaUserId: null });
		expect(initialChoice(bob)).toEqual({ action: '', mediaUserId: null });
	});

	it('keeps a saved decision', () => {
		const u = { ...bob, decision: { server_key: 'srv', user_key: 'id:b1', action: 'unlinked' as const } };
		expect(initialChoice(u)).toEqual({ action: 'unlinked', mediaUserId: null });
	});

	it('accepts same-id matches only, and only on request', () => {
		const next = acceptIdMatches([alice, bob], {});
		expect(next[userChoiceKey(alice)]).toEqual({ action: 'map', mediaUserId: 10 });
		expect(next[userChoiceKey(bob)]).toBeUndefined();
	});

	it('does not override a choice already made', () => {
		const made = { [userChoiceKey(alice)]: { action: 'skip' as const, mediaUserId: null } };
		expect(acceptIdMatches([alice], made)[userChoiceKey(alice)].action).toBe('skip');
	});
});

describe('buildMapping', () => {
	it('requires a decision per user unless a default is chosen', () => {
		const { problems } = buildMapping(form(), [alice, bob]);
		expect(problems.join(' ')).toContain('2 users have no decision');
		const ok = buildMapping(form({ defaultUserAction: 'unlinked' }), [alice, bob]);
		expect(ok.problems).toEqual([]);
		expect(ok.mapping.users).toEqual([]);
		expect(ok.mapping.default_user_action).toBe('unlinked');
	});

	it('requires a server decision and a chosen user for map', () => {
		const f = form({
			servers: { srv: undefined },
			users: { [userChoiceKey(alice)]: { action: 'map', mediaUserId: null } },
			defaultUserAction: 'skip'
		});
		const { problems } = buildMapping(f, [alice]);
		expect(problems).toHaveLength(2);
	});

	it('builds decisions', () => {
		const f = form({
			servers: { srv: 1, other: null },
			users: {
				[userChoiceKey(alice)]: { action: 'map', mediaUserId: 10 },
				[userChoiceKey(bob)]: { action: 'create', mediaUserId: 11 }
			},
			includeAddresses: true
		});
		const { mapping, problems } = buildMapping(f, [alice, bob]);
		expect(problems).toEqual([]);
		expect(mapping.servers).toEqual([
			{ server_key: 'srv', target_server_id: 1 },
			{ server_key: 'other', target_server_id: null }
		]);
		expect(mapping.users).toEqual([
			{ server_key: 'srv', user_key: 'id:a1', action: 'map', media_user_id: 10 },
			{ server_key: 'srv', user_key: 'id:b1', action: 'create' }
		]);
		expect(mapping.include_addresses).toBe(true);
	});

	it('bounds the duplicate window', () => {
		expect(buildMapping(form({ windowMinutes: 500, defaultUserAction: 'skip' }), []).problems).toHaveLength(1);
		expect(buildMapping(form({ windowMinutes: 1.5, defaultUserAction: 'skip' }), []).problems).toHaveLength(1);
	});
});

describe('display helpers', () => {
	it('labels kinds and statuses', () => {
		expect(kindLabel('jellystat')).toBe('Jellystat backup');
		expect(kindLabel('tautulli')).toBe('Tautulli history');
		expect(kindLabel('something')).toBe('something');
		expect(statusInfo('committed').label).toBe('Imported');
		expect(statusInfo('weird').label).toBe('weird');
	});

	it('computes progress only with a known total', () => {
		expect(progressPercent({ phase: 'analyzing', done: 50, total: 200, unit: 'bytes' })).toBe(25);
		expect(progressPercent({ phase: 'analyzing', done: 5, total: 0, unit: 'rows' })).toBeNull();
		expect(progressPercent({ phase: 'committing', done: 300, total: 200, unit: 'rows' })).toBe(100);
		expect(progressPercent(undefined)).toBeNull();
	});

	it('recognizes imported plays', () => {
		expect(isImportedSource('import:jellystat')).toBe(true);
		expect(isImportedSource('live')).toBe(false);
		expect(isImportedSource('')).toBe(false);
	});

	it('lists unrecorded values and approximations', () => {
		const d = { not_recorded: ['stopped_at', 'paused', 'mystery', 3], start_approximate: true, watched_approximate: false };
		expect(notRecorded(d)).toEqual(['Stop time', 'Paused time', 'mystery']);
		expect(approximations(d)).toEqual(['The start time is approximate.']);
		expect(notRecorded(undefined)).toEqual([]);
	});
});

describe('guessColumns', () => {
	const fields: GenericField[] = [
		{ name: 'started_at', label: 'Start', kind: 'time', required: true },
		{ name: 'title', label: 'Title', kind: 'text' },
		{ name: 'user_name', label: 'User', kind: 'text' },
		{ name: 'source_id', label: 'Row id', kind: 'text' }
	];

	it('matches common header names once each', () => {
		expect(guessColumns(fields, ['Date', 'Name', 'User Name', 'ID', 'Other'])).toEqual({
			started_at: 'Date',
			title: 'Name',
			user_name: 'User Name',
			source_id: 'ID'
		});
	});

	it('leaves unknown headers unmapped', () => {
		expect(guessColumns(fields, ['When', 'What'])).toEqual({});
	});
});
