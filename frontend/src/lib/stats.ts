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

/** Moves a "YYYY-MM-DD" day; counts days, not hours, so a clock change cannot shift it. */
export function addDays(day: string, n: number): string {
	const [y, m, d] = day.split('-').map(Number);
	return toDateInput(new Date(y, m - 1, d + n).getTime());
}

/** The same day n months on, or that month's last day when it is shorter. */
export function addMonths(day: string, n: number): string {
	const [y, m, d] = day.split('-').map(Number);
	return toDateInput(new Date(y, m - 1 + n, Math.min(d, new Date(y, m + n, 0).getDate())).getTime());
}

/** Months since January 1900, the count `new Date(0, n)` takes. */
export function monthIndex(day: string): number {
	return (Number(day.slice(0, 4)) - 1900) * 12 + Number(day.slice(5, 7)) - 1;
}

/** The days of a month in weeks from Monday; '' outside it. Always six weeks, so calendars keep their height. */
export function monthDays(month: number): string[][] {
	const first = new Date(0, month);
	const lead = (first.getDay() + 6) % 7;
	const count = new Date(0, month + 1, 0).getDate();
	return Array.from({ length: 6 }, (_, w) =>
		Array.from({ length: 7 }, (_, i) => {
			const d = w * 7 + i - lead + 1;
			return d < 1 || d > count ? '' : toDateInput(new Date(0, month, d).getTime());
		})
	);
}

/** Calendar periods as inclusive dates for the custom range; running ones end today. */
export function calendarPeriods(now: number = Date.now()): { label: string; from: string; to: string }[] {
	const d = new Date(now);
	const y = d.getFullYear();
	const m = d.getMonth();
	const day = (...at: [number, number, number]) => toDateInput(new Date(...at).getTime());
	const today = toDateInput(now);
	return [
		{ label: 'Today', from: today, to: today },
		{ label: 'Yesterday', from: addDays(today, -1), to: addDays(today, -1) },
		{ label: 'This month', from: day(y, m, 1), to: today },
		{ label: 'Last month', from: day(y, m - 1, 1), to: day(y, m, 0) },
		{ label: 'This year', from: day(y, 0, 1), to: today },
		{ label: 'Last year', from: day(y - 1, 0, 1), to: day(y - 1, 11, 31) }
	];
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

/** Weekdays in the order the server numbers them: Monday = 0. */
export const DAYS = ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday', 'Sunday'];

/** "21:00" for 21. */
export function hourLabel(hour: number): string {
	return `${String(hour).padStart(2, '0')}:00`;
}

/** Plays per weekday and hour (168 slots from Monday 00:00) from the day_hour breakdown; null without plays. */
export function heatValues(items: { key: string; plays: number }[]): number[] | null {
	const out = Array<number>(168).fill(0);
	for (const it of items) if (Number(it.key) in out) out[Number(it.key)] = it.plays;
	return out.some(Boolean) ? out : null;
}

/** The period of the same length just before a range. */
export function previousRange(r: { from: number; to: number }): { from: number; to: number } {
	return { from: r.from - (r.to - r.from), to: r.from };
}

/** How far a value moved, in percent of the value before; null when there was none to compare with. */
export function percentChange(now: number, before: number): number | null {
	return before > 0 ? Math.round(((now - before) / before) * 100) : null;
}

/**
 * Identifies a row of a top movies/shows list. Shows are grouped by series
 * title and have an empty item_id, so the title is part of the key.
 */
export function topItemKey(it: Pick<TopItem, 'server_id' | 'item_id' | 'series_title'>): string {
	return JSON.stringify([it.server_id, it.item_id, it.series_title]);
}
