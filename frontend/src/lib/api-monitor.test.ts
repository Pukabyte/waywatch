import { describe, it, expect } from 'vitest';
import { apiMonitorRows, monitorHealth, type ManagedMonitor } from './api-monitor.ts';
import type { AutomatedRule } from './rules.ts';

const monitor: ManagedMonitor = {
	available: true,
	username: 'sample-account',
	server_id: 7,
	account_id: 82,
	config: { enabled: false, thresholds: { '5m': 1000 }, cooldown_seconds: 60, quiet_seconds: 60 }
};

describe('source-managed API monitor rows', () => {
	it('is visible in an otherwise empty automated-rules table, even disabled', () => {
		expect(apiMonitorRows([], monitor)).toEqual([{ kind: 'monitor' }]);
	});
	it('retains native execution rules and adds one display-only managed row', () => {
		const rule = { id: 12, name: 'Playback review' } as AutomatedRule;
		const rows = apiMonitorRows([rule], monitor);
		expect(rows).toEqual([{ kind: 'native', rule }, { kind: 'monitor' }]);
		expect(rows[0].kind === 'native' && rows[0].rule).toBe(rule);
		expect(monitor.config?.enabled).toBe(false);
	});
	it('has no row without a bridge, and keeps it when the bridge is broken', () => {
		expect(apiMonitorRows([], null)).toEqual([]);
		expect(apiMonitorRows([], { ...monitor, available: false })).toEqual([]);
		expect(apiMonitorRows([], { ...monitor, config: undefined, problem: 'config.json is missing' })).toEqual([{ kind: 'monitor' }]);
	});
});

describe('collector health', () => {
	const now = Date.parse('2027-01-01T12:00:00Z');
	const label = (checked_utc: string, collector_healthy = true) =>
		monitorHealth(
			{ ...monitor, status: { checked_utc, collector_healthy, counts: null, coverage_seconds: 0, full_24h_coverage: false } },
			now
		).label;

	it('trusts only a recent report', () => {
		expect(label('2027-01-01T11:58:00Z')).toBe('Collecting');
		expect(label('2027-01-01T11:58:00Z', false)).toBe('Collection failed');
		expect(label('2027-01-01T11:56:00Z')).toBe('Not reporting');
		expect(label('2027-01-01T13:00:00Z')).toBe('Not reporting');
		expect(monitorHealth(monitor, now).label).toBe('Not reporting');
	});
	it('does not take an unreadable time for a healthy one', () => {
		expect(label('yesterday')).toBe('Not reporting');
		expect(label('')).toBe('Not reporting');
	});
	it('puts broken bridge files first', () => {
		expect(monitorHealth({ ...monitor, problem: 'config.json is missing' }, now).label).toBe('Needs attention');
	});
});
