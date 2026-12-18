import { describe, expect, it } from 'vitest';
import {
	cacheClass,
	cacheVerdict,
	compareRows,
	groupForm,
	groupInput,
	groupProblems,
	move,
	scheduleText,
	trendGapMs,
	trendLines,
	type Comparison,
	type GroupLimits,
	type Point,
	type TrendSeries
} from './compare.ts';

const limits: GroupLimits = {
	max_groups_per_server: 10,
	min_members: 2,
	max_members: 6,
	max_probes: 10,
	min_schedule_minutes: 30,
	max_schedule_minutes: 1440,
	default_schedule_minutes: 60,
	compare_cooldown_seconds: 60
};

function point(p: Partial<Point>): Point {
	return {
		ok: true,
		dns_ms: null,
		connect_ms: null,
		tls_ms: null,
		ttfb_ms: null,
		range_ms: null,
		range_supported: null,
		single_mbps: null,
		parallel_mbps: null,
		capped: false,
		requests: 0,
		failed_requests: 0,
		error_rate: null,
		cache_first: '',
		cache_second: '',
		...p
	};
}

describe('group form', () => {
	it('defaults to manual with the default interval prepared', () => {
		const f = groupForm(limits);
		expect(f.scheduled).toBe(false);
		expect(f.schedule_minutes).toBe(60);
		expect(groupInput(f).schedule_minutes).toBe(0);
	});

	it('reports every problem', () => {
		const f = groupForm(limits);
		f.endpoint_ids = [1];
		f.scheduled = true;
		f.schedule_minutes = 5;
		expect(groupProblems(f, limits)).toEqual([
			'Choose a server.',
			'Enter a name.',
			'Choose 2 to 6 endpoints.',
			'The schedule must be between 30 and 1440 minutes.'
		]);
		f.server_id = 1;
		f.name = ' Paths ';
		f.endpoint_ids = [1, 2];
		f.schedule_minutes = 120;
		expect(groupProblems(f, limits)).toEqual([]);
		expect(groupInput(f)).toEqual({ server_id: 1, name: 'Paths', endpoint_ids: [1, 2], probe_check_ids: [], schedule_minutes: 120 });
	});

	it('moves members without mutating', () => {
		const list = [1, 2, 3];
		expect(move(list, 0, 1)).toEqual([2, 1, 3]);
		expect(move(list, 0, -1)).toEqual([1, 2, 3]);
		expect(list).toEqual([1, 2, 3]);
	});

	it('describes schedules', () => {
		expect(scheduleText(0)).toBe('Manual only');
		expect(scheduleText(60)).toBe('Every hour');
		expect(scheduleText(180)).toBe('Every 3 hours');
		expect(scheduleText(45)).toBe('Every 45 minutes');
	});
});

describe('comparison table', () => {
	const c = {
		endpoints: [
			{
				endpoint_id: 1,
				label: 'CDN',
				kind: 'cdn',
				cdn: { provider: 'Cloudflare', pop: 'FRA', evidence: [] },
				cache_verdict: 'cached_on_repeat',
				point: point({ ttfb_ms: 40, single_mbps: 80, requests: 8, failed_requests: 1, cache_first: 'miss', cache_second: 'hit', range_supported: true, range_ms: 30 })
			},
			{
				endpoint_id: 2,
				label: 'Origin',
				kind: 'origin',
				cdn: null,
				cache_verdict: 'no_cache_headers',
				point: point({ ttfb_ms: 25, single_mbps: null, requests: 8 })
			}
		]
	} as unknown as Comparison;

	it('formats values and marks the best only when compared', () => {
		const rows = Object.fromEntries(compareRows(c).map((r) => [r.key, r]));
		expect(rows.ttfb_ms.values).toEqual(['40 ms', '25 ms']);
		expect(rows.ttfb_ms.best).toBe(1);
		// Only one endpoint measured: nothing to compare, no "best".
		expect(rows.single_mbps.values).toEqual(['80.0 Mbit/s', '—']);
		expect(rows.single_mbps.best).toBeNull();
		expect(rows.errors.values).toEqual(['1 of 8 (13%)', '0 of 8 (0%)']);
		expect(rows.cdn.values).toEqual(['Cloudflare · POP FRA', 'None detected']);
		expect(rows.cache.values).toEqual(['Miss, Hit', 'No header, No header']);
		expect(rows.verdict.values).toEqual(['Cached on repeat', 'No cache headers']);
		expect(rows.range.values).toEqual(['Supported · 30 ms', '—']);
	});

	it('labels cache values', () => {
		expect(cacheClass('uncacheable')).toBe('Not cacheable');
		expect(cacheVerdict('weird').label).toBe('Inconclusive');
	});
});

describe('trend', () => {
	it('leaves unmeasured points out instead of drawing zero', () => {
		const series = [
			{
				endpoint_id: 1,
				label: 'CDN',
				kind: 'cdn',
				truncated: false,
				points: [
					{ ts: 1, single_mbps: 10 },
					{ ts: 2, single_mbps: null }
				]
			},
			{ endpoint_id: 2, label: 'Origin', kind: 'origin', truncated: false, points: [{ ts: 1, single_mbps: null }] }
		] as unknown as TrendSeries[];
		expect(trendLines(series, 'single_mbps')).toEqual([{ name: 'CDN', data: [[1, 10]] }]);
		expect(trendGapMs(60)).toBe(3 * 3_600_000);
		expect(trendGapMs(0)).toBe(86_400_000);
	});
});
