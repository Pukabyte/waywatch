// Date-range and label helpers for the analytics endpoints.

import type { Bucket, TopItem } from './types.ts';

export const DAY_MS = 86_400_000;

export interface Range {
	from: number;
	to: number;
	/** Preset days, or null for a custom range. */
	preset: number | null;
	label: string;
}

export const PRESETS = [7, 30, 90] as const;

export function browserTz(): string {
	try {
		return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
	} catch {
		return 'UTC';
	}
}

/** Local midnight of the given time. */
export function startOfDay(ms: number): number {
	const d = new Date(ms);
	d.setHours(0, 0, 0, 0);
	return d.getTime();
}

/** "YYYY-MM-DD" in local time. */
export function toDateInput(ms: number): string {
	const d = new Date(ms);
	const p = (n: number) => String(n).padStart(2, '0');
	return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

/** Parses "YYYY-MM-DD" as local midnight; null when invalid. */
export function fromDateInput(s: string | null | undefined): number | null {
	if (!s || !/^\d{4}-\d{2}-\d{2}$/.test(s)) return null;
	const [y, m, d] = s.split('-').map(Number);
	const date = new Date(y, m - 1, d);
	if (date.getFullYear() !== y || date.getMonth() !== m - 1 || date.getDate() !== d) return null;
	return date.getTime();
}

/** Last N days ending now (from local midnight N-1 days ago). */
export function presetRange(days: number, now: number = Date.now()): Range {
	return {
		from: startOfDay(now) - (days - 1) * DAY_MS,
		to: now,
		preset: days,
		label: `Last ${days} days`
	};
}

/** Custom inclusive date range: from local midnight to the end of the last day. */
export function customRange(fromStr: string, toStr: string): Range | null {
	const f = fromDateInput(fromStr);
	const t = fromDateInput(toStr);
	if (f === null || t === null || t < f) return null;
	return { from: f, to: t + DAY_MS, preset: null, label: `${fromStr} – ${toStr}` };
}

export function autoBucket(r: { from: number; to: number }): Bucket {
	const days = (r.to - r.from) / DAY_MS;
	if (days <= 2) return 'hour';
	if (days <= 120) return 'day';
	return 'week';
}

/** Axis label for a bucket start timestamp. */
export function bucketLabel(t: number, bucket: Bucket): string {
	const d = new Date(t);
	switch (bucket) {
		case 'hour':
			return `${d.toLocaleDateString(undefined, { weekday: 'short' })} ${d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })}`;
		case 'day':
			return d.toLocaleDateString(undefined, { day: 'numeric', month: 'short' });
		case 'week':
			return `w/c ${d.toLocaleDateString(undefined, { day: 'numeric', month: 'short' })}`;
		case 'month':
			return d.toLocaleDateString(undefined, { month: 'short', year: 'numeric' });
	}
}

const DOW = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];

/** Labels for hour_of_day ("0".."23") and day_of_week ("0"=Sunday) keys. */
export function hourLabel(key: string): string {
	const h = Number(key);
	return Number.isInteger(h) ? `${String(h).padStart(2, '0')}:00` : key;
}

export function dowLabel(key: string, label?: string): string {
	const n = Number(key);
	if (Number.isInteger(n) && n >= 0 && n < 7) return DOW[n];
	return label || key;
}

/**
 * Identifies a row of a top movies/shows list. Shows are grouped by series
 * title and have an empty item_id, so the title is part of the key.
 */
export function topItemKey(it: Pick<TopItem, 'server_id' | 'item_id' | 'series_title'>): string {
	return JSON.stringify([it.server_id, it.item_id, it.series_title]);
}
