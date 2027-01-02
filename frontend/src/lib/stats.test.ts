import { describe, expect, it } from 'vitest';
import { addDays, addMonths, calendarPeriods, DAYS, monthDays, monthIndex, heatValues, percentChange, previousRange, topItemKey } from './stats.ts';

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

describe('calendarPeriods', () => {
	it('crosses the year in January and ends running periods today', () => {
		expect(calendarPeriods(new Date(2028, 0, 15, 22).getTime())).toEqual([
			{ label: 'Today', from: '2028-01-15', to: '2028-01-15' },
			{ label: 'Yesterday', from: '2028-01-14', to: '2028-01-14' },
			{ label: 'This month', from: '2028-01-01', to: '2028-01-15' },
			{ label: 'Last month', from: '2027-12-01', to: '2027-12-31' },
			{ label: 'This year', from: '2028-01-01', to: '2028-01-15' },
			{ label: 'Last year', from: '2027-01-01', to: '2027-12-31' }
		]);
	});
	it('knows how long the month before was', () => {
		expect(calendarPeriods(new Date(2028, 2, 31).getTime())[3]).toMatchObject({ from: '2028-02-01', to: '2028-02-29' });
	});
});

describe('calendar days', () => {
	it('moves by days and months across years and short months', () => {
		expect(addDays('2027-01-01', -1)).toBe('2026-12-31');
		expect(addMonths('2027-01-31', 1)).toBe('2027-02-28');
		expect(addMonths('2027-01-15', -1)).toBe('2026-12-15');
		expect(addMonths('2026-12-31', 2)).toBe('2027-02-28');
	});
	it('lays a month out from Monday', () => {
		const weeks = monthDays(monthIndex('2027-01-20'));
		expect(weeks.length).toBe(6);
		expect(weeks[0]).toEqual(['', '', '', '', '2027-01-01', '2027-01-02', '2027-01-03']);
		expect(weeks.flat().filter(Boolean).length).toBe(31);
		expect(monthDays(monthIndex('2028-02-01')).flat().filter(Boolean).at(-1)).toBe('2028-02-29');
	});
});
