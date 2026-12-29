import { describe, expect, it } from 'vitest';
import type { Item } from './library.ts';
import type { Person, PeopleUser } from './people.ts';
import { closest, titleEntries, userEntries } from './quicksearch.ts';

describe('quick search', () => {
	it('puts the closest label first and keeps the order otherwise', () => {
		const labels = ['Shared addresses', 'My history', 'Import history', 'History', 'Historical'].map((label) => ({ label }));
		expect(closest(labels, ' HISTOR ', 9).map((e) => e.label)).toEqual(['History', 'Historical', 'My history', 'Import history']);
		expect(closest(labels, 'history', 1)).toEqual([{ label: 'History' }]);
		expect(closest(labels, 'zzz', 9)).toEqual([]);
		expect(closest(labels, 'hare', 9)).toHaveLength(1);
		expect(closest(labels, 'hare', 9, true)).toEqual([]);
		expect(closest([{ label: 'Home (Plex)' }], 'plex', 9, true)).toHaveLength(1);
	});

	it('lists a title once with every server that has it', () => {
		const item = (id: number, title: string, server_name: string, type = 'movie', year: number | null = 2010) =>
			({ id, title, server_name, type, year }) as Item;
		const got = titleEntries(
			[item(1, 'The Sintel', 'Atlas'), item(2, 'Sintel', 'Atlas'), item(3, 'sintel', 'Harbor'), item(4, 'Sintel', 'Atlas'), item(5, 'Sintel', 'Atlas', 'series', null)],
			'sintel',
			5,
			(t) => `/x?q=${t}`
		);
		expect(got.map((e) => [e.key, e.detail])).toEqual([
			['title-2', 'Movie · 2010 · Atlas, Harbor'],
			['title-5', 'Show · Atlas'],
			['title-1', 'Movie · 2010 · Atlas']
		]);
	});

	it('does not repeat the accounts of a listed person', () => {
		const people = [{ id: 7, name: 'Ann', accounts: [{ id: 1, name: 'ann', server_name: 'Atlas' }] }] as Person[];
		const users = [
			{ id: 1, name: 'ann', server_name: 'Atlas' },
			{ id: 2, name: 'anna', server_name: 'Harbor' }
		] as PeopleUser[];
		expect(userEntries(people, users, 5, '/users').map((e) => e.href)).toEqual(['/users/person/7', '/users/2']);
		expect(userEntries(people, users, 1, '/users')).toHaveLength(1);
	});
});
