import { describe, expect, it } from 'vitest';
import {
	addName,
	combinedCaption,
	entryHref,
	entryPlatforms,
	genreCoverage,
	type DirectoryEntry,
	groupByPerson,
	managesPeople,
	managesServerAccounts,
	nameError,
	nameHint,
	splitLabels,
	suggestionTargets,
	toggleLabel,
	userNames,
	withGroup,
	parseClientId,
	whmcsClients,
	whmcsHref,
	type LabelRef,
	type PersonAccount,
	type PeopleUser
} from './people.ts';
import type { Principal } from './types.ts';

const principal = (perms: string[], scope: number[] | null = null): Principal =>
	({ id: 1, username: 'a', role: 'r', permissions: perms, server_scope: scope, via_token: false, mfa_pending: false }) as Principal;

describe('picking by name', () => {
	it('takes the searchable part of an account name', () => {
		expect(nameHint('kkwok-trial-3068')).toBe('kkwok');
		expect(nameHint('42_zoë')).toBe('zoë');
		expect(nameHint('a1-b2')).toBe('');
	});
	it('lists a name once with all its servers', () => {
		const users = [
			{ id: 1, name: 'Bob', server_name: 'Home' },
			{ id: 2, name: 'bob', server_name: 'Cabin' },
			{ id: 3, name: 'Ann', server_name: 'Home' }
		];
		expect(userNames(users)).toEqual([
			{ id: 1, label: 'Bob', detail: 'Home, Cabin' },
			{ id: 3, label: 'Ann', detail: 'Home' }
		]);
	});
	it('adds a name to a text list once', () => {
		expect(addName('', 'Bob')).toBe('Bob');
		expect(addName('ann, bob\n', 'Zed')).toBe('ann, bob\nZed');
		expect(addName('ann, bob', 'Bob')).toBe('ann, bob');
	});
});

describe('permissions', () => {
	it('needs users.manage and no server scope to change people', () => {
		expect(managesPeople(principal(['users.manage']))).toBe(true);
		expect(managesPeople(principal(['*']))).toBe(true);
		expect(managesPeople(principal(['users.view']))).toBe(false);
		expect(managesPeople(principal(['*'], [1]))).toBe(false);
		expect(managesPeople(null)).toBe(false);
	});
	it('lets scoped managers enable and disable accounts in scope', () => {
		expect(managesServerAccounts(principal(['users.manage'], [1]))).toBe(true);
		expect(managesServerAccounts(principal(['users.view']))).toBe(false);
	});
});

const labels: LabelRef[] = [
	{ id: 1, name: 'Family', kind: 'group', color: '' },
	{ id: 2, name: 'friends', kind: 'group', color: '' },
	{ id: 3, name: 'Kids', kind: 'label', color: '' },
	{ id: 4, name: 'adults', kind: 'label', color: '' }
];

describe('labels', () => {
	it('splits and sorts groups and labels', () => {
		const s = splitLabels(labels);
		expect(s.groups.map((l) => l.id)).toEqual([1, 2]);
		expect(s.labels.map((l) => l.id)).toEqual([4, 3]);
	});
	it('keeps at most one group', () => {
		expect(withGroup([1, 3], labels, 2)).toEqual([2, 3]);
		expect(withGroup([1, 3], labels, null)).toEqual([3]);
	});
	it('toggles free labels', () => {
		expect(toggleLabel([3], 4, true)).toEqual([3, 4]);
		expect(toggleLabel([3, 4], 3, false)).toEqual([4]);
		expect(toggleLabel([3], 3, true)).toEqual([3]);
	});
	it('validates names', () => {
		expect(nameError('  ')).toBe('Enter a name.');
		expect(nameError('x'.repeat(101))).toMatch(/100/);
		expect(nameError(' Alice ')).toBe('');
	});
});

describe('people', () => {
	it('labels combined totals', () => {
		expect(combinedCaption(1)).toBe('One linked account');
		expect(combinedCaption(3)).toBe('Combined across 3 linked accounts');
	});
	it('links only the unlinked accounts of a suggestion', () => {
		expect(
			suggestionTargets({
				reason: '',
				person_id: 9,
				accounts: [
					{ id: 1, server_id: 1, server_name: 'A', provider: 'jellyfin', name: 'a', person_id: 9 },
					{ id: 2, server_id: 2, server_name: 'B', provider: 'emby', name: 'a', person_id: null }
				]
			})
		).toEqual([2]);
	});
	it('groups users by person with unlinked accounts last', () => {
		const u = (id: number, person_id: number | null, person_name: string | null) =>
			({ id, person_id, person_name }) as PeopleUser;
		const g = groupByPerson([u(1, null, null), u(2, 7, 'Zed'), u(3, 5, 'amy'), u(4, 7, 'Zed')]);
		expect(g.map((x) => x.person?.name ?? null)).toEqual(['amy', 'Zed', null]);
		expect(g[1].users.map((x) => x.id)).toEqual([2, 4]);
		expect(g[2].users.map((x) => x.id)).toEqual([1]);
	});
});

describe('users directory', () => {
	const acct = (id: number, server_id: number, provider: 'jellyfin' | 'emby') =>
		({ id, server_id, server_name: `S${server_id}`, provider, name: 'x' }) as unknown as DirectoryEntry['accounts'][number];
	const person: DirectoryEntry = {
		kind: 'person',
		person_id: 7,
		name: 'Dana',
		accounts: [acct(1, 1, 'jellyfin'), acct(2, 2, 'emby'), acct(3, 2, 'emby')],
		plays: 0,
		watched_ms: 0,
		last_activity_at: null
	};
	it('links people to the person page and accounts to the account page', () => {
		expect(entryHref(person)).toBe('users/person/7');
		expect(entryHref({ ...person, kind: 'account', person_id: null, accounts: [acct(9, 1, 'emby')] })).toBe('users/9');
	});
	it('lists each server once for the platform badges', () => {
		expect(entryPlatforms(person).map((p) => p.server_name)).toEqual(['S1', 'S2']);
	});
	it('computes genre coverage', () => {
		expect(genreCoverage(1, 3)).toBe(33);
		expect(genreCoverage(0, 0)).toBeNull();
	});
});

describe('contact details', () => {
	it('builds client links only when WHMCS and a client are known', () => {
		const link = 'https://b.example/admin/clientssummary.php?userid={id}';
		expect(whmcsHref(link, 42)).toBe('https://b.example/admin/clientssummary.php?userid=42');
		expect(whmcsHref(link, null)).toBeNull();
		expect(whmcsHref('', 42)).toBeNull();
	});
	it('reads a typed client ID', () => {
		expect(parseClientId(' 42 ')).toBe(42);
		expect(parseClientId('  ')).toBeNull();
		for (const bad of ['0', '-1', '4.2', 'abc', '1234567890123']) expect(parseClientId(bad)).toBeUndefined();
	});
	it('lists each client of a person once', () => {
		const acc = (whmcs_client_id: number | null) => ({ whmcs_client_id }) as PersonAccount;
		expect(whmcsClients([acc(7), acc(null), acc(7), acc(9)])).toEqual([7, 9]);
	});
});
