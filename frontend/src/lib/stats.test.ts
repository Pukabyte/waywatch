import { describe, expect, it } from 'vitest';
import { DAYS, heatValues, percentChange, previousRange, topItemKey } from './stats.ts';

describe('topItemKey', () => {
	it('keeps shows from one server apart although they have no item id', () => {
		const a = topItemKey({ server_id: 1, item_id: '', series_title: 'Show A' });
		const b = topItemKey({ server_id: 1, item_id: '', series_title: 'Show B' });
		expect(a).not.toBe(b);
	});

	it('keeps movies with the same id on different servers apart', () => {
		expect(topItemKey({ server_id: 1, item_id: 'x', series_title: '' })).not.toBe(
			topItemKey({ server_id: 2, item_id: 'x', series_title: '' })
		);
	});

	it('cannot be confused by separators inside titles', () => {
		expect(topItemKey({ server_id: 1, item_id: 'a:b', series_title: '' })).not.toBe(
			topItemKey({ server_id: 1, item_id: 'a', series_title: 'b' })
		);
	});
});

describe('heatValues', () => {
	it('puts hours since Monday 00:00 in their slot and ignores anything else', () => {
		const v = heatValues([{ key: '45', plays: 3 }, { key: 'x', plays: 9 }, { key: '168', plays: 9 }])!;
		expect(v.length).toBe(168);
		expect(v[45]).toBe(3);
		expect(DAYS[Math.floor(45 / 24)]).toBe('Tuesday');
		expect(v.reduce((a, b) => a + b, 0)).toBe(3);
	});
	it('is null without plays', () => {
		expect(heatValues([])).toBeNull();
		expect(heatValues([{ key: '3', plays: 0 }])).toBeNull();
	});
});

describe('comparing periods', () => {
	it('compares with the same length just before', () => {
		expect(previousRange({ from: 100, to: 130 })).toEqual({ from: 70, to: 100 });
	});
	it('has no change without earlier plays', () => {
		expect(percentChange(5, 0)).toBeNull();
		expect(percentChange(15, 10)).toBe(50);
		expect(percentChange(5, 10)).toBe(-50);
	});
});
