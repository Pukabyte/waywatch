import { describe, expect, it } from 'vitest';
import { ApiError } from './api.ts';
import {
	changedPreview,
	confirmationChanges,
	destructive,
	draftChanges,
	groupPolicies,
	isShorter,
	periodChoices,
	periodLabel,
	reportSummary,
	type RetentionPolicy
} from './privacy.ts';

function policy(over: Partial<RetentionPolicy>): RetentionPolicy {
	return {
		key: 'plays',
		label: 'Playback history',
		description: '',
		group: 'History',
		unit: 'plays',
		action: 'delete',
		days: 0,
		default_days: 0,
		min_days: 1,
		max_days: 0,
		fixed: false,
		customized: false,
		due: 0,
		...over
	};
}

describe('periodLabel', () => {
	it('names periods the way people say them', () => {
		expect(periodLabel(0)).toBe('Forever');
		expect(periodLabel(1)).toBe('1 day');
		expect(periodLabel(30)).toBe('30 days');
		expect(periodLabel(90)).toBe('3 months');
		expect(periodLabel(365)).toBe('1 year');
		expect(periodLabel(730)).toBe('2 years');
		expect(periodLabel(45)).toBe('45 days');
	});
});

describe('periodChoices', () => {
	it('offers forever last when the policy has no maximum', () => {
		const c = periodChoices(policy({}));
		expect(c.at(-1)).toBe(0);
		expect(c).toContain(30);
	});
	it('respects minimum and maximum and keeps the current value', () => {
		const c = periodChoices(policy({ min_days: 30, max_days: 90, default_days: 90, days: 45 }));
		expect(c).not.toContain(0);
		expect(c).not.toContain(7);
		expect(c).not.toContain(180);
		expect(c).toEqual([30, 45, 60, 90]);
	});
});

describe('draft changes', () => {
	const ps = [policy({ key: 'a', days: 0 }), policy({ key: 'b', days: 30 }), policy({ key: 'c', fixed: true, days: 30 })];
	it('lists only edited, changeable policies', () => {
		expect(draftChanges(ps, { a: 0, b: 90, c: 1 })).toEqual({ b: 90 });
	});
	it('knows which direction keeps less', () => {
		expect(isShorter(0, 30)).toBe(true);
		expect(isShorter(90, 30)).toBe(true);
		expect(isShorter(30, 90)).toBe(false);
		expect(isShorter(30, 0)).toBe(false);
	});
	it('flags only shortening changes that affect rows', () => {
		const base = { key: 'x', label: 'X', unit: 'rows', from_days: 0, to_days: 30 };
		expect(
			destructive([
				{ ...base, shorter: true, due: 0 },
				{ ...base, shorter: true, due: 4 },
				{ ...base, shorter: false, due: 9 }
			])
		).toHaveLength(1);
	});
});

describe('groupPolicies', () => {
	it('keeps registration order', () => {
		const g = groupPolicies([
			policy({ key: 'a', group: 'History' }),
			policy({ key: 'b', group: 'Privacy' }),
			policy({ key: 'c', group: 'History' })
		]);
		expect(g.map((x) => x.group)).toEqual(['History', 'Privacy']);
		expect(g[0].items.map((p) => p.key)).toEqual(['a', 'c']);
	});
});

describe('conflict bodies', () => {
	it('reads the confirmation preview from a 409', () => {
		const changes = [{ key: 'plays', label: 'P', unit: 'plays', from_days: 0, to_days: 30, shorter: true, due: 3 }];
		const err = new ApiError(409, 'confirmation_required', 'm', '', null, { error: {}, changes });
		expect(confirmationChanges(err)).toEqual(changes);
		expect(confirmationChanges(new ApiError(409, 'busy', 'm'))).toBeNull();
		expect(confirmationChanges(new Error('x'))).toBeNull();
	});
	it('reads the fresh history preview from a 409', () => {
		const preview = { plays: 2, events: 4, with_ip: 1, users: 1, oldest: 1, newest: 2, active: 0 };
		expect(changedPreview(new ApiError(409, 'preview_changed', 'm', '', null, { preview }))).toEqual(preview);
		expect(changedPreview(new ApiError(400, 'bad_request', 'm'))).toBeNull();
	});
});

describe('reportSummary', () => {
	const base = { trigger: 'manual' as const, started_at: 0, finished_at: 1, reclaimed_bytes: 0 };
	it('says when nothing was due', () => {
		expect(reportSummary({ ...base, results: [] })).toBe('Nothing was due.');
	});
	it('summarises deletions and failures', () => {
		const r = {
			...base,
			results: [
				{ key: 'p', label: 'Playback history', action: 'delete' as const, days: 30, affected: 1200, batches: 2, duration_ms: 5 },
				{ key: 'i', label: 'IP addresses', action: 'clear' as const, days: 30, affected: 0, batches: 1, duration_ms: 1, error: 'x' }
			]
		};
		expect(reportSummary(r)).toBe(`Removed ${(1200).toLocaleString()} from playback history; 1 failed.`);
	});
});
