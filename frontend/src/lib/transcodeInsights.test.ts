import { describe, expect, it } from 'vitest';
import { causeTitle, hoursText, shareLine, type InsightCause } from './transcodeInsights.ts';

describe('transcode insights helpers', () => {
	it('computes the daily share', () => {
		const l = shareLine([
			{ day: '2026-06-01', plays: 10, transcode_plays: 3, transcode_hours: 2 },
			{ day: '2026-06-02', plays: 0, transcode_plays: 0, transcode_hours: 0 }
		]);
		expect(l[0]).toEqual([Date.UTC(2026, 5, 1), 30]);
		expect(l[1][1]).toBe(0);
	});
	it('titles a cause', () => {
		expect(causeTitle({ client: 'Roku', kind_label: 'Audio', source: 'truehd' } as InsightCause)).toBe('Roku · Audio · TRUEHD');
		expect(causeTitle({ client: 'Web', kind_label: 'Video', source: '' } as InsightCause)).toBe('Web · Video');
	});
	it('formats hours', () => {
		expect(hoursText(2.345)).toBe('2.3 h');
		expect(hoursText(123.4)).toBe('123 h');
	});
});
