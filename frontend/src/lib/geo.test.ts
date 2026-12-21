import { describe, expect, it } from 'vitest';
import { bubbleRadius, formatDbSize, graticulePath, mapBubbles, MAP_HEIGHT, MAP_WIDTH, placeName, project, visiblePlaces } from './geo.ts';

describe('project', () => {
	it('maps the corners and the centre', () => {
		expect(project(0, 0)).toEqual({ x: 180, y: 90 });
		expect(project(90, -180)).toEqual({ x: 0, y: 0 });
		expect(project(-90, 180)).toEqual({ x: MAP_WIDTH, y: MAP_HEIGHT });
	});
	it('clamps out-of-range input', () => {
		expect(project(120, 200)).toEqual({ x: 360, y: 0 });
	});
});

describe('bubbleRadius', () => {
	it('grows with the square root of the value', () => {
		expect(bubbleRadius(0, 100)).toBe(2);
		expect(bubbleRadius(100, 100)).toBe(11);
		expect(bubbleRadius(25, 100)).toBeCloseTo(6.5);
		expect(bubbleRadius(5, 0)).toBe(2);
	});
});

describe('mapBubbles', () => {
	it('skips cities without coordinates and puts large bubbles first', () => {
		const b = mapBubbles([
			{ label: 'A', plays: 1, users: 1, latitude: 10, longitude: 20 },
			{ label: 'B', plays: 9, users: 1, latitude: -10, longitude: -20 },
			{ label: 'C', plays: 5, users: 1 }
		]);
		expect(b.map((x) => x.label)).toEqual(['B', 'A']);
		expect(b[1]).toMatchObject({ x: 200, y: 80 });
	});
});

describe('misc', () => {
	it('draws a graticule', () => {
		expect(graticulePath()).toContain('M180 0V180');
		expect(graticulePath()).toContain('M0 90H360');
	});
	it('formats the database size', () => {
		expect(formatDbSize(undefined)).toBe('');
		expect(formatDbSize(2048)).toBe('2 KB');
		expect(formatDbSize(5 * 1024 * 1024)).toBe('5.0 MB');
		expect(formatDbSize(70 * 1024 * 1024)).toBe('70 MB');
	});
});

describe('visiblePlaces', () => {
	const place = { label: 'Paris, France', plays: 3, last_seen: 1 };
	it('lists places only when available and non-empty', () => {
		expect(visiblePlaces({ available: true, places: [place] })).toEqual([place]);
		expect(visiblePlaces({ available: false, places: [place] })).toEqual([]);
		expect(visiblePlaces({ available: true, places: [] })).toEqual([]);
		expect(visiblePlaces(null)).toEqual([]);
	});
	it('names a place', () => {
		expect(placeName(place)).toBe('Paris, France');
		expect(placeName({ ...place, label: '', local: true })).toBe('Local network');
	});
});
