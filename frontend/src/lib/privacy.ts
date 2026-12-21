// Privacy and data retention: API types and pure helpers.

import { ApiError } from './api.ts';

export type IpStorage = 'full' | 'truncated' | 'none';
export type IpMasking = 'hidden' | 'network';

export interface PrivacySettings {
	ip_storage: IpStorage;
	ip_masking: IpMasking;
}

export interface PrivacySettingsResponse {
	settings: PrivacySettings;
	defaults: PrivacySettings;
	/** True only when a local geolocation database is loaded (off by default). */
	geolocation: boolean;
}

export interface RetentionPolicy {
	key: string;
	label: string;
	description: string;
	group: string;
	unit: string;
	action: 'delete' | 'clear';
	note?: string;
	/** Effective period; 0 keeps forever. */
	days: number;
	default_days: number;
	min_days: number;
	/** 0 = no upper limit. */
	max_days: number;
	fixed: boolean;
	customized: boolean;
	/** Rows the next run would affect; null when counting failed. */
	due: number | null;
}

export interface RetentionChange {
	key: string;
	label: string;
	unit: string;
	from_days: number;
	to_days: number;
	shorter: boolean;
	due: number;
}

export interface RetentionResult {
	key: string;
	label: string;
	action: 'delete' | 'clear';
	days: number;
	affected: number;
	batches: number;
	duration_ms: number;
	error?: string;
}

export interface RetentionReport {
	trigger: 'schedule' | 'manual';
	started_at: number;
	finished_at: number;
	results: RetentionResult[];
	reclaimed_bytes: number;
	error?: string;
}

export interface RetentionList {
	policies: RetentionPolicy[];
	last_run: RetentionReport | null;
	schedule: string;
}

export interface TableRows {
	name: string;
	rows: number;
}

export interface StorageInfo {
	database_bytes: number;
	wal_bytes: number;
	free_bytes: number;
	auto_vacuum: 'none' | 'full' | 'incremental';
	tables: TableRows[];
	elapsed_ms: number;
}

export interface HistoryCounts {
	plays: number;
	events: number;
	with_ip: number;
	users: number;
	oldest: number | null;
	newest: number | null;
	active: number;
}

export interface ForgetCounts {
	user_id: number;
	server_id: number;
	user_name: string;
	plays: number;
	events: number;
	with_ip: number;
	devices: number;
	active: number;
}

/** Periods offered in the retention editor, in days (0 = forever). */
export const PERIOD_PRESETS = [7, 14, 30, 60, 90, 180, 365, 730, 1095, 1825, 3650, 0] as const;

/** "Forever", "1 day", "30 days", "1 year", "18 months". */
export function periodLabel(days: number): string {
	if (days <= 0) return 'Forever';
	if (days % 365 === 0) {
		const y = days / 365;
		return y === 1 ? '1 year' : `${y} years`;
	}
	if (days >= 60 && days % 30 === 0) return `${days / 30} months`;
	return days === 1 ? '1 day' : `${days} days`;
}

/** Choices valid for a policy, always including its current and default period. */
export function periodChoices(p: RetentionPolicy): number[] {
	const ok = (d: number) =>
		d === 0 ? p.max_days === 0 : d >= p.min_days && (p.max_days === 0 || d <= p.max_days);
	const set = new Set<number>(PERIOD_PRESETS.filter(ok));
	for (const d of [p.days, p.default_days, p.max_days, p.min_days]) if (d > 0 && ok(d)) set.add(d);
	if (ok(0)) set.add(0);
	// Ascending, with "forever" last.
	return [...set].sort((a, b) => (a === 0 ? 1 : b === 0 ? -1 : a - b));
}

/** Policies whose draft period differs from the saved one. */
export function draftChanges(
	policies: RetentionPolicy[],
	draft: Record<string, number>
): Record<string, number> {
	const out: Record<string, number> = {};
	for (const p of policies) {
		if (p.fixed) continue;
		const d = draft[p.key];
		if (d !== undefined && d !== p.days) out[p.key] = d;
	}
	return out;
}

/** True when `to` keeps less data than `from` (0 = forever). */
export function isShorter(from: number, to: number): boolean {
	return to > 0 && (from === 0 || to < from);
}

/** Changes that delete (or clear) existing rows at the next run. */
export function destructive(changes: RetentionChange[]): RetentionChange[] {
	return changes.filter((c) => c.shorter && c.due > 0);
}

/** Policies grouped for display, keeping registration order within and across groups. */
export function groupPolicies(policies: RetentionPolicy[]): { group: string; items: RetentionPolicy[] }[] {
	const out: { group: string; items: RetentionPolicy[] }[] = [];
	for (const p of policies) {
		const g = p.group || 'Other';
		let entry = out.find((x) => x.group === g);
		if (!entry) {
			entry = { group: g, items: [] };
			out.push(entry);
		}
		entry.items.push(p);
	}
	return out;
}

/** The change list from a 409 confirmation_required response, if that is what err is. */
export function confirmationChanges(err: unknown): RetentionChange[] | null {
	if (!(err instanceof ApiError) || err.status !== 409 || err.code !== 'confirmation_required') return null;
	const body = err.body as { changes?: RetentionChange[] } | null;
	return Array.isArray(body?.changes) ? body.changes : null;
}

/** The fresh preview from a 409 preview_changed response, if that is what err is. */
export function changedPreview(err: unknown): HistoryCounts | null {
	if (!(err instanceof ApiError) || err.status !== 409 || err.code !== 'preview_changed') return null;
	const body = err.body as { preview?: HistoryCounts } | null;
	return body?.preview ?? null;
}

/** What a run did, in one line. */
export function reportSummary(r: RetentionReport): string {
	const done = r.results.filter((x) => x.affected > 0);
	const failed = r.results.filter((x) => x.error);
	const parts: string[] = [];
	if (done.length === 0) parts.push('Nothing was due');
	else
		parts.push(
			done
				.map((x) => `${x.action === 'clear' ? 'cleared' : 'removed'} ${x.affected.toLocaleString()} from ${x.label.toLowerCase()}`)
				.join(', ')
		);
	if (failed.length) parts.push(`${failed.length} failed`);
	const s = parts.join('; ');
	return s.charAt(0).toUpperCase() + s.slice(1) + '.';
}

export const IP_STORAGE_OPTIONS: { value: IpStorage; label: string; help: string }[] = [
	{ value: 'full', label: 'Full address', help: 'Keep the address the media server reports.' },
	{
		value: 'truncated',
		label: 'Network only',
		help: 'Keep only the /24 (IPv4) or /48 (IPv6) network, e.g. 203.0.113.0/24.'
	},
	{ value: 'none', label: 'Do not store', help: 'Drop addresses; local or remote is still recorded.' }
];

export const IP_MASKING_OPTIONS: { value: IpMasking; label: string; help: string }[] = [
	{ value: 'hidden', label: 'Hidden', help: 'Accounts without the permission see no address.' },
	{ value: 'network', label: 'Network only', help: 'They see the /24 or /48 network, never the full address.' }
];
