// Pure helpers for the diagnostics, incidents and status pages. Unit-tested
// in ops.test.ts.

import type {
	Confidence,
	EndpointInput,
	EndpointLimits,
	FindingSeverity,
	Incident,
	IncidentSeverity,
	MaintenanceWindow,
	PublicState,
	StatusPageConfig
} from './ops-types.ts';

export type Tone = 'ok' | 'warn' | 'bad' | 'info' | 'muted';

/** Text colour class for a tone (works with the .badge component). */
export const TONE_TEXT: Record<Tone, string> = {
	ok: 'text-ok',
	warn: 'text-warn',
	bad: 'text-bad',
	info: 'text-info',
	muted: 'text-subtle'
};

/** Background class for a tone (uptime bars and status dots). */
export const TONE_BG: Record<Tone, string> = {
	ok: 'bg-ok',
	warn: 'bg-warn',
	bad: 'bg-bad',
	info: 'bg-info',
	muted: 'bg-line-strong'
};

export const CONFIDENCE: Record<Confidence, { label: string; description: string; tone: Tone }> = {
	confirmed: {
		label: 'Confirmed',
		description: 'Reported by the media server itself, or observed directly by Waywatch.',
		tone: 'info'
	},
	likely: {
		label: 'Likely',
		description: 'Several independent signals agree, but none proves it on its own.',
		tone: 'warn'
	},
	suspected: {
		label: 'Suspected',
		description: 'A single indirect signal. Worth checking, not proof.',
		tone: 'muted'
	}
};

export const FINDING_SEVERITY: Record<FindingSeverity, { label: string; tone: Tone }> = {
	problem: { label: 'Problem', tone: 'bad' },
	warning: { label: 'Warning', tone: 'warn' },
	info: { label: 'Info', tone: 'info' }
};

export const INCIDENT_SEVERITY: Record<IncidentSeverity, { label: string; tone: Tone }> = {
	critical: { label: 'Critical', tone: 'bad' },
	major: { label: 'Major', tone: 'warn' },
	minor: { label: 'Minor', tone: 'info' }
};

export const PUBLIC_STATE: Record<PublicState, { label: string; tone: Tone; headline: string }> = {
	operational: { label: 'Operational', tone: 'ok', headline: 'All systems operational' },
	degraded: { label: 'Degraded', tone: 'warn', headline: 'Some systems are degraded' },
	outage: { label: 'Outage', tone: 'bad', headline: 'Some systems are unavailable' },
	maintenance: { label: 'Maintenance', tone: 'info', headline: 'Maintenance in progress' },
	unknown: { label: 'No data', tone: 'muted', headline: 'Status unknown' }
};

export function publicState(s: string): { label: string; tone: Tone; headline: string } {
	return PUBLIC_STATE[s as PublicState] ?? PUBLIC_STATE.unknown;
}

/** Uptime tone: no data, ≥ 99.5 % ok, ≥ 95 % degraded, otherwise bad. */
export function uptimeTone(pct: number | null | undefined): Tone {
	if (pct === null || pct === undefined || !Number.isFinite(pct)) return 'muted';
	if (pct >= 99.5) return 'ok';
	if (pct >= 95) return 'warn';
	return 'bad';
}

/** "100%", "99.95%", "87.3%"; "No data" when unknown. Never rounds up to 100. */
export function formatUptime(pct: number | null | undefined): string {
	if (pct === null || pct === undefined || !Number.isFinite(pct)) return 'No data';
	if (pct >= 100) return '100%';
	const digits = pct >= 99 ? 2 : 1;
	const f = 10 ** digits;
	return `${(Math.floor(pct * f) / f).toFixed(digits)}%`;
}

/** Mbit/s with sensible precision. */
export function formatMbps(v: number | null | undefined): string {
	if (v === null || v === undefined || !Number.isFinite(v)) return '—';
	return `${v >= 100 ? Math.round(v) : v.toFixed(1)} Mbit/s`;
}

/** Milliseconds with one decimal below 10 ms. */
export function formatMs(v: number | null | undefined): string {
	if (v === null || v === undefined || !Number.isFinite(v)) return '—';
	return v < 10 ? `${v.toFixed(1)} ms` : `${Math.round(v)} ms`;
}

export const STOPPED_BY: Record<string, string> = {
	complete: 'Whole file read',
	byte_limit: 'Byte limit reached',
	time_limit: 'Time limit reached',
	error: 'Stopped by an error'
};

// ---------------------------------------------------------------- date inputs

const pad = (n: number) => String(n).padStart(2, '0');

/** Unix ms to a value for <input type="datetime-local"> in local time. */
export function toLocalInput(ms: number): string {
	const d = new Date(ms);
	return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** Value of <input type="datetime-local"> to Unix ms; null when invalid. */
export function fromLocalInput(v: string): number | null {
	if (!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}/.test(v)) return null;
	const ms = new Date(v).getTime();
	return Number.isFinite(ms) ? ms : null;
}

export type RangeKey = '24h' | '7d' | '30d' | '90d';

export const RANGES: { key: RangeKey; label: string; ms: number }[] = [
	{ key: '24h', label: 'Last 24 hours', ms: 86_400_000 },
	{ key: '7d', label: 'Last 7 days', ms: 7 * 86_400_000 },
	{ key: '30d', label: 'Last 30 days', ms: 30 * 86_400_000 },
	{ key: '90d', label: 'Last 90 days', ms: 90 * 86_400_000 }
];

export function rangeFor(key: RangeKey, now: number = Date.now()): { from: number; to: number } {
	const r = RANGES.find((x) => x.key === key) ?? RANGES[1];
	return { from: now - r.ms, to: now };
}

// ---------------------------------------------------------------- endpoint form

export interface EndpointForm {
	server_id: number | null;
	label: string;
	kind: string;
	url: string;
	test_path: string;
	max_mib: number;
	max_seconds: number;
	parallel: number;
	max_mbps: number;
}

const MiB = 1 << 20;

export function endpointForm(
	defaults: EndpointLimits,
	from?: {
		server_id: number;
		label: string;
		kind: string;
		url: string;
		test_path: string;
		limits: EndpointLimits;
	}
): EndpointForm {
	const l = from?.limits ?? defaults;
	return {
		server_id: from?.server_id ?? null,
		label: from?.label ?? '',
		kind: from?.kind ?? 'public',
		url: from?.url ?? '',
		test_path: from?.test_path ?? '',
		max_mib: Math.round((l.max_bytes / MiB) * 100) / 100,
		max_seconds: l.max_seconds,
		parallel: l.parallel,
		max_mbps: l.max_mbps
	};
}

/** Builds the API body; the server validates and enforces the hard limits. */
export function endpointInput(f: EndpointForm): EndpointInput {
	return {
		server_id: f.server_id ?? 0,
		label: f.label.trim(),
		kind: f.kind,
		url: f.url.trim(),
		test_path: f.test_path.trim(),
		limits: {
			max_bytes: Math.round(f.max_mib * MiB),
			max_seconds: Math.round(f.max_seconds),
			parallel: Math.round(f.parallel),
			max_mbps: Math.round(f.max_mbps)
		}
	};
}

// ---------------------------------------------------------------- incidents

export function incidentVisibleIn(inc: Incident, serverId: number | null): boolean {
	return serverId === null || (inc.server_ids ?? []).includes(serverId);
}

export function windowServers(w: MaintenanceWindow, name: (id: number) => string): string {
	if (w.server_ids === null) return 'Every server';
	return w.server_ids.map(name).join(', ');
}

/** Copy of a status page configuration with a component list edited. */
export function withComponent(
	cfg: StatusPageConfig,
	serverId: number,
	include: boolean,
	displayName: string
): StatusPageConfig {
	const rest = cfg.components.filter((c) => c.server_id !== serverId);
	return {
		...cfg,
		components: include ? [...rest, { server_id: serverId, display_name: displayName }] : rest
	};
}

/** Whether a public display name looks like an address or hostname (warned in the editor). */
export function looksInternal(name: string): boolean {
	return /\b\d{1,3}(\.\d{1,3}){3}\b|:\/\/|\.(local|lan|internal|home)\b|:\d{2,5}\b/i.test(name);
}
