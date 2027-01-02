import { toMs } from './format.ts';
import type { AutomatedRule } from './rules.ts';

export interface MonitorConfig {
	enabled: boolean;
	thresholds: Record<string, number>;
	cooldown_seconds: number;
	quiet_seconds: number;
}

export interface ManagedMonitor {
	available: boolean;
	/** Why the bridge files cannot be used; config is then missing. */
	problem?: string;
	username: string;
	server_id: number;
	account_id: number;
	service_id?: number;
	config?: MonitorConfig;
	status?: {
		checked_utc: string;
		last_successful_utc?: string;
		error_summary?: string;
		error?: { type: string; at: number };
		incident_id?: number;
		active_incident_id?: number;
		counts: Record<string, number> | null;
		collector_healthy: boolean;
		coverage_seconds: number;
		full_24h_coverage: boolean;
		pending_delivery?: boolean;
	};
}

export type DisplayRow = { kind: 'native'; rule: AutomatedRule } | { kind: 'monitor' };

/** Display-only rows. Source-managed monitors never become execution-engine rules. */
export function apiMonitorRows(rules: AutomatedRule[], monitor: ManagedMonitor | null): DisplayRow[] {
	return [
		...rules.map((rule) => ({ kind: 'native' as const, rule })),
		...(monitor?.available ? [{ kind: 'monitor' as const }] : [])
	];
}

/** A collector that has not reported for this long counts as not running. */
const STALE_MS = 180_000;

/** What the collector is doing, as far as its last report can tell. */
export function monitorHealth(m: ManagedMonitor, now: number): { ok: boolean; label: string; tone: string } {
	if (m.problem) return { ok: false, label: 'Needs attention', tone: 'text-bad' };
	const checked = toMs(m.status?.checked_utc);
	// A time far ahead is as little proof of a recent check as an old one.
	if (checked === null || Math.abs(now - checked) > STALE_MS) return { ok: false, label: 'Not reporting', tone: 'text-warn' };
	if (!m.status?.collector_healthy) return { ok: false, label: 'Collection failed', tone: 'text-bad' };
	return { ok: true, label: 'Collecting', tone: 'text-ok' };
}
