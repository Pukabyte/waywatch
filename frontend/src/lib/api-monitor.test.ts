import { describe, it, expect } from 'vitest';
import { apiMonitorRows, type ManagedMonitor } from './api-monitor.ts';
import type { AutomatedRule } from './rules.ts';
const monitor: ManagedMonitor = {
	available: true,
	username: 'sample-account',
	server_id: 7,
	config: { enabled: false, thresholds: { '5m': 1000 } }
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
	it('does not fabricate an enabled alert when the bridge is unavailable or incomplete', () => {
		expect(apiMonitorRows([], null)).toEqual([]);
		expect(apiMonitorRows([], { ...monitor, available: false })).toEqual([]);
		expect(apiMonitorRows([], { ...monitor, config: undefined })).toEqual([]);
	});
});
