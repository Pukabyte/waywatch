import { describe, expect, it } from 'vitest';
import { nextSort, parseSort, sortRows, sortString } from './sort.ts';

describe('sort', () => {
	it('parses and prints', () => {
		expect(parseSort('last_played_asc', 'plays_desc')).toEqual({ key: 'last_played', dir: 'asc' });
		expect(parseSort('nope', 'plays_desc')).toEqual({ key: 'plays', dir: 'desc' });
		expect(parseSort('evil_asc', 'plays_desc', ['plays'])).toEqual({ key: 'plays', dir: 'desc' });
		expect(sortString({ key: 'plays', dir: 'asc' })).toBe('plays_asc');
	});
	it('starts in the first direction, then flips', () => {
		const a = nextSort({ key: 'name', dir: 'asc' }, 'plays', 'desc');
		expect(a).toEqual({ key: 'plays', dir: 'desc' });
		expect(nextSort(a, 'plays', 'desc')).toEqual({ key: 'plays', dir: 'asc' });
	});
	it('sorts numbers and text, missing last both ways, without changing the input', () => {
		const rows = [3, null, 10, 1];
		expect(sortRows(rows, (x) => x, 'asc')).toEqual([1, 3, 10, null]);
		expect(sortRows(rows, (x) => x, 'desc')).toEqual([10, 3, 1, null]);
		expect(rows).toEqual([3, null, 10, 1]);
		expect(sortRows(['b10', 'a', 'B2', ''], (x) => x, 'asc')).toEqual(['a', 'B2', 'b10', '']);
	});
});
