import { describe, expect, it } from 'vitest';
import {
	endpointForm,
	endpointInput,
	formatMbps,
	formatUptime,
	fromLocalInput,
	looksInternal,
	publicState,
	rangeFor,
	toLocalInput,
	uptimeTone,
	windowServers,
	withComponent
} from './ops.ts';
import type { MaintenanceWindow, StatusPageConfig } from './ops-types.ts';

describe('uptime formatting', () => {
	it('never rounds a partial outage up to 100%', () => {
		expect(formatUptime(99.999)).toBe('99.99%');
		expect(formatUptime(100)).toBe('100%');
		expect(formatUptime(87.36)).toBe('87.3%');
	});
	it('says no data instead of inventing a value', () => {
		expect(formatUptime(null)).toBe('No data');
		expect(uptimeTone(null)).toBe('muted');
	});
	it('maps tones by threshold', () => {
		expect(uptimeTone(100)).toBe('ok');
		expect(uptimeTone(99.5)).toBe('ok');
		expect(uptimeTone(97)).toBe('warn');
		expect(uptimeTone(50)).toBe('bad');
	});
});

describe('public states', () => {
	it('falls back to unknown for unexpected values', () => {
		expect(publicState('operational').tone).toBe('ok');
		expect(publicState('something-new').label).toBe('No data');
	});
});

describe('date inputs', () => {
	it('round-trips local datetime values', () => {
		const ms = new Date(2026, 11, 14, 21, 5).getTime();
		expect(toLocalInput(ms)).toBe('2026-12-14T21:05');
		expect(fromLocalInput('2026-12-14T21:05')).toBe(ms);
		expect(fromLocalInput('')).toBeNull();
		expect(fromLocalInput('yesterday')).toBeNull();
	});
	it('builds ranges ending now', () => {
		expect(rangeFor('24h', 1_000_000_000)).toEqual({ from: 1_000_000_000 - 86_400_000, to: 1_000_000_000 });
	});
});

describe('endpoint form', () => {
	const defaults = { max_bytes: 16 << 20, max_seconds: 15, parallel: 4, max_mbps: 100 };
	it('converts MiB to bytes and trims text', () => {
		const f = endpointForm(defaults);
		f.server_id = 3;
		f.label = '  CDN  ';
		f.url = ' https://media.example.com ';
		f.max_mib = 8;
		const input = endpointInput(f);
		expect(input).toEqual({
			server_id: 3,
			label: 'CDN',
			kind: 'public',
			url: 'https://media.example.com',
			test_path: '',
			limits: { max_bytes: 8 << 20, max_seconds: 15, parallel: 4, max_mbps: 100 }
		});
	});
	it('loads an existing endpoint', () => {
		const f = endpointForm(defaults, {
			server_id: 2,
			label: 'Proxy',
			kind: 'proxy',
			url: 'https://x.example',
			test_path: '/t.bin',
			limits: { max_bytes: 1 << 20, max_seconds: 5, parallel: 2, max_mbps: 10 }
		});
		expect(f.max_mib).toBe(1);
		expect(f.kind).toBe('proxy');
	});
	it('formats throughput', () => {
		expect(formatMbps(12.34)).toBe('12.3 Mbit/s');
		expect(formatMbps(456.7)).toBe('457 Mbit/s');
		expect(formatMbps(null)).toBe('—');
	});
});

describe('status page helpers', () => {
	const cfg: StatusPageConfig = {
		enabled: true,
		title: 'Status',
		description: '',
		footer: '',
		accent_color: '',
		components: [{ server_id: 1, display_name: 'Movies' }],
		show_uptime: true,
		publish_automatic: false,
		history_days: 14
	};
	it('adds, renames and removes components', () => {
		const added = withComponent(cfg, 2, true, 'Music');
		expect(added.components).toHaveLength(2);
		const renamed = withComponent(added, 1, true, 'Films');
		expect(renamed.components.find((c) => c.server_id === 1)?.display_name).toBe('Films');
		expect(withComponent(renamed, 2, false, '').components).toHaveLength(1);
		expect(cfg.components).toHaveLength(1);
	});
	it('flags names that look like addresses', () => {
		expect(looksInternal('Movies')).toBe(false);
		expect(looksInternal('192.168.1.5')).toBe(true);
		expect(looksInternal('nas.local')).toBe(true);
		expect(looksInternal('http://media')).toBe(true);
		expect(looksInternal('jellyfin:8096')).toBe(true);
	});
	it('describes maintenance scope', () => {
		const w = { server_ids: null } as MaintenanceWindow;
		expect(windowServers(w, String)).toBe('Every server');
		expect(windowServers({ ...w, server_ids: [1, 2] }, (id) => `S${id}`)).toBe('S1, S2');
	});
});
