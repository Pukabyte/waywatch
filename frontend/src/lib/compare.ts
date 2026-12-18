// Endpoint groups and comparisons (Diagnostics > Compare): API types and
// pure helpers. Unit-tested in compare.test.ts.

import type { EndpointResult, Finding } from './ops-types.ts';
import { formatMbps, formatMs, type Tone } from './ops.ts';

export interface GroupLimits {
	max_groups_per_server: number;
	min_members: number;
	max_members: number;
	max_probes: number;
	min_schedule_minutes: number;
	max_schedule_minutes: number;
	default_schedule_minutes: number;
	compare_cooldown_seconds: number;
}

export interface ComparisonRef {
	id: number;
	ts: number;
	source: 'manual' | 'scheduled' | string;
	duration_ms: number;
}

export interface Group {
	id: number;
	server_id: number;
	name: string;
	endpoint_ids: number[];
	probe_check_ids: number[];
	schedule_minutes: number;
	next_run_at: number | null;
	created_at: number;
	updated_at: number;
	last_comparison: ComparisonRef | null;
}

export interface GroupsResponse {
	groups: Group[];
	limits: GroupLimits;
	metrics: string[];
	probes_allowed: boolean;
	observed_from: string;
	regional_probe_note: string;
}

export interface GroupInput {
	server_id: number;
	name: string;
	endpoint_ids: number[];
	probe_check_ids: number[];
	schedule_minutes: number;
}

export interface ProbeOption {
	id: number;
	name: string;
	kind: string;
	target: string;
	enabled: boolean;
}

export interface Point {
	ok: boolean;
	dns_ms: number | null;
	connect_ms: number | null;
	tls_ms: number | null;
	ttfb_ms: number | null;
	range_ms: number | null;
	range_supported: boolean | null;
	single_mbps: number | null;
	parallel_mbps: number | null;
	capped: boolean;
	requests: number;
	failed_requests: number;
	error_rate: number | null;
	cache_first: string;
	cache_second: string;
	error?: string;
}

export interface ComparisonEndpoint {
	endpoint_id: number;
	label: string;
	kind: string;
	url: string;
	test_path: string;
	point: Point;
	cdn: { provider?: string; pop?: string; cache_status?: string; evidence: string[] | null } | null;
	cache_verdict: string;
	result: EndpointResult | null;
}

export interface RegionalRow {
	check_id: number;
	check_name: string;
	kind: string;
	target: string;
	location: string;
	agent_id: number;
	agent_name: string;
	status: string;
	ts: number | null;
	latency_ms: number | null;
	ttfb_ms: number | null;
	throughput_mbps: number | null;
	status_code?: number;
	error?: string;
}

export interface Comparison {
	id: number;
	group_id: number;
	group_name: string;
	server_id: number;
	ts: number;
	source: string;
	duration_ms: number;
	observed_from: string;
	note: string;
	sequential: boolean;
	bytes_total: number;
	endpoints: ComparisonEndpoint[];
	findings: Finding[];
	regional: RegionalRow[];
	regional_note?: string;
	regional_hidden?: boolean;
}

export interface ComparisonListItem extends ComparisonRef {
	points: { endpoint_id: number; ok: boolean; ttfb_ms: number | null; single_mbps: number | null }[];
}

export interface TrendPoint {
	ts: number;
	comparison_id: number;
	ok: boolean;
	dns_ms: number | null;
	connect_ms: number | null;
	tls_ms: number | null;
	ttfb_ms: number | null;
	range_ms: number | null;
	single_mbps: number | null;
	parallel_mbps: number | null;
	capped: boolean;
	error_rate: number | null;
	cache_second: string;
}

export interface TrendSeries {
	endpoint_id: number;
	label: string;
	kind: string;
	points: TrendPoint[];
	truncated: boolean;
}

// ---------------------------------------------------------------- cache

/** What the cache headers say about the two identical requests. */
export const CACHE_VERDICT: Record<string, { label: string; tone: Tone; description: string }> = {
	cached_on_repeat: {
		label: 'Cached on repeat',
		tone: 'ok',
		description: 'A cache header reported a miss for the first request and a hit for the repeat.'
	},
	cached: { label: 'Served from cache', tone: 'ok', description: 'A cache header reported a hit for both requests.' },
	not_cached: {
		label: 'Not cached',
		tone: 'warn',
		description: 'A cache header reported a miss or a bypass for both requests.'
	},
	no_cache_headers: {
		label: 'No cache headers',
		tone: 'muted',
		description: 'No documented cache header and no Age header: nothing can be said about caching.'
	},
	inconclusive: {
		label: 'Inconclusive',
		tone: 'muted',
		description: 'The headers disagreed, a request failed, or the value is not one Waywatch classifies.'
	}
};

export function cacheVerdict(v: string | undefined) {
	return CACHE_VERDICT[v ?? ''] ?? CACHE_VERDICT.inconclusive;
}

export const CACHE_CLASS: Record<string, string> = {
	hit: 'Hit',
	revalidated: 'Revalidated',
	miss: 'Miss',
	uncacheable: 'Not cacheable',
	other: 'Unclassified'
};

export function cacheClass(v: string | undefined): string {
	if (!v) return 'No header';
	return CACHE_CLASS[v] ?? v;
}

// ---------------------------------------------------------------- table

export interface CompareRow {
	key: string;
	label: string;
	values: string[];
	/** Index of the best measured value, when the row has a direction. */
	best: number | null;
}

function pickBest(vals: (number | null)[], lower: boolean): number | null {
	let best: number | null = null;
	let count = 0;
	vals.forEach((v, i) => {
		if (v === null || !Number.isFinite(v)) return;
		count++;
		if (best === null || (lower ? v < (vals[best] as number) : v > (vals[best] as number))) best = i;
	});
	return count > 1 ? best : null;
}

export function formatErrorRate(p: Point): string {
	if (!p.requests) return '—';
	return `${p.failed_requests} of ${p.requests} (${Math.round((p.failed_requests / p.requests) * 100)}%)`;
}

/** Side-by-side rows of a comparison, one column per endpoint. */
export function compareRows(c: Comparison): CompareRow[] {
	const eps = c.endpoints;
	const num = (key: keyof Point, label: string, fmt: (v: number | null) => string, lower: boolean): CompareRow => {
		const vals = eps.map((e) => (e.point[key] as number | null) ?? null);
		return { key, label, values: vals.map(fmt), best: pickBest(vals, lower) };
	};
	return [
		{ key: 'ok', label: 'Test', values: eps.map((e) => (e.point.ok ? 'Passed' : `Failed${e.point.error ? `: ${e.point.error}` : ''}`)), best: null },
		num('dns_ms', 'DNS lookup', formatMs, true),
		num('connect_ms', 'TCP connect', formatMs, true),
		num('tls_ms', 'TLS handshake', formatMs, true),
		num('ttfb_ms', 'Time to first byte', formatMs, true),
		{
			key: 'range',
			label: 'Range request',
			values: eps.map((e) =>
				e.point.range_supported === null
					? '—'
					: `${e.point.range_supported ? 'Supported' : 'Not supported'}${e.point.range_ms !== null ? ` · ${formatMs(e.point.range_ms)}` : ''}`
			),
			best: null
		},
		num('single_mbps', 'Throughput, one connection', formatMbps, false),
		num('parallel_mbps', 'Throughput, parallel', formatMbps, false),
		{ key: 'errors', label: 'Failed requests', values: eps.map((e) => formatErrorRate(e.point)), best: null },
		{
			key: 'cdn',
			label: 'CDN (from headers)',
			values: eps.map((e) => (e.cdn?.provider ? `${e.cdn.provider}${e.cdn.pop ? ` · POP ${e.cdn.pop}` : ''}` : 'None detected')),
			best: null
		},
		{
			key: 'cache',
			label: 'Cache: first, repeat',
			values: eps.map((e) => `${cacheClass(e.point.cache_first)}, ${cacheClass(e.point.cache_second)}`),
			best: null
		},
		{ key: 'verdict', label: 'Cache verdict', values: eps.map((e) => cacheVerdict(e.cache_verdict).label), best: null }
	];
}

// ---------------------------------------------------------------- trend

export type TrendMetric = 'single_mbps' | 'parallel_mbps' | 'ttfb_ms' | 'connect_ms' | 'tls_ms' | 'dns_ms';

export const TREND_METRICS: { key: TrendMetric; label: string; unit: 'mbps' | 'ms' }[] = [
	{ key: 'single_mbps', label: 'Throughput, one connection', unit: 'mbps' },
	{ key: 'parallel_mbps', label: 'Throughput, parallel', unit: 'mbps' },
	{ key: 'ttfb_ms', label: 'Time to first byte', unit: 'ms' },
	{ key: 'connect_ms', label: 'TCP connect', unit: 'ms' },
	{ key: 'tls_ms', label: 'TLS handshake', unit: 'ms' },
	{ key: 'dns_ms', label: 'DNS lookup', unit: 'ms' }
];

/** One line per endpoint; unmeasured points are left out (not zero). */
export function trendLines(series: TrendSeries[], metric: TrendMetric): { name: string; data: [number, number][] }[] {
	return series
		.map((s) => ({
			name: s.label,
			data: s.points.filter((p) => p[metric] !== null && p[metric] !== undefined).map((p) => [p.ts, p[metric] as number] as [number, number])
		}))
		.filter((l) => l.data.length > 0);
}

/** Line gap: a missing comparison breaks the line after 3 schedule intervals (1 day without schedule). */
export function trendGapMs(scheduleMinutes: number): number {
	return scheduleMinutes > 0 ? 3 * scheduleMinutes * 60_000 : 86_400_000;
}

// ---------------------------------------------------------------- form

export interface GroupForm {
	server_id: number | null;
	name: string;
	endpoint_ids: number[];
	probe_check_ids: number[];
	scheduled: boolean;
	schedule_minutes: number;
}

export function groupForm(limits: GroupLimits, from?: Group): GroupForm {
	return {
		server_id: from?.server_id ?? null,
		name: from?.name ?? '',
		endpoint_ids: [...(from?.endpoint_ids ?? [])],
		probe_check_ids: [...(from?.probe_check_ids ?? [])],
		scheduled: (from?.schedule_minutes ?? 0) > 0,
		schedule_minutes: from && from.schedule_minutes > 0 ? from.schedule_minutes : limits.default_schedule_minutes
	};
}

/** Client-side checks mirroring the server's; the server stays authoritative. */
export function groupProblems(f: GroupForm, limits: GroupLimits): string[] {
	const out: string[] = [];
	if (!f.server_id) out.push('Choose a server.');
	if (!f.name.trim()) out.push('Enter a name.');
	if (f.endpoint_ids.length < limits.min_members || f.endpoint_ids.length > limits.max_members)
		out.push(`Choose ${limits.min_members} to ${limits.max_members} endpoints.`);
	if (new Set(f.endpoint_ids).size !== f.endpoint_ids.length) out.push('Each endpoint can be in the group once.');
	if (f.probe_check_ids.length > limits.max_probes) out.push(`Attach at most ${limits.max_probes} probe checks.`);
	if (
		f.scheduled &&
		(!Number.isInteger(f.schedule_minutes) || f.schedule_minutes < limits.min_schedule_minutes || f.schedule_minutes > limits.max_schedule_minutes)
	)
		out.push(`The schedule must be between ${limits.min_schedule_minutes} and ${limits.max_schedule_minutes} minutes.`);
	return out;
}

export function groupInput(f: GroupForm): GroupInput {
	return {
		server_id: f.server_id ?? 0,
		name: f.name.trim(),
		endpoint_ids: [...f.endpoint_ids],
		probe_check_ids: [...f.probe_check_ids],
		schedule_minutes: f.scheduled ? Math.round(f.schedule_minutes) : 0
	};
}

/** Moves the item at i by dir (-1 up, 1 down); returns a new array. */
export function move<T>(list: T[], i: number, dir: -1 | 1): T[] {
	const j = i + dir;
	if (i < 0 || i >= list.length || j < 0 || j >= list.length) return [...list];
	const out = [...list];
	[out[i], out[j]] = [out[j], out[i]];
	return out;
}

export function scheduleText(minutes: number): string {
	if (minutes <= 0) return 'Manual only';
	if (minutes % 60 === 0) return minutes === 60 ? 'Every hour' : `Every ${minutes / 60} hours`;
	return `Every ${minutes} minutes`;
}
