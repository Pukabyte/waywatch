import { describe, expect, it } from 'vitest';
import {
	describeResult,
	dockerInstall,
	emptyProbeForm,
	formFromCheck,
	formatMetric,
	legendRows,
	agentImageTag,
	parseStatusList,
	probeBody,
	seriesFor,
	summarize,
	windowsInstall,
	withGaps,
	type ProbeCheck
} from './infra.ts';

describe('summarize', () => {
	it('keeps absent metrics undefined and picks the fullest disk and busiest GPU', () => {
		const s = summarize([
			{ metric: 'cpu.percent', label: '', value: 12.5 },
			{ metric: 'disk.percent', label: '/', value: 40 },
			{ metric: 'disk.percent', label: '/srv', value: 91 },
			{ metric: 'gpu.util_percent', label: 'GPU 0', value: 3 },
			{ metric: 'gpu.util_percent', label: 'GPU 1', value: 55 },
			{ metric: 'proc.transcodes', label: '', value: 0 }
		]);
		expect(s.cpu).toBe(12.5);
		expect(s.disk).toEqual({ label: '/srv', value: 91 });
		expect(s.gpu).toEqual({ label: 'GPU 1', value: 55 });
		expect(s.transcodes).toBe(0);
		expect(s.mem).toBeUndefined();
		expect(s.load1).toBeUndefined();
	});
	it('handles no data', () => {
		expect(summarize(null)).toEqual({});
	});
});

describe('formatMetric', () => {
	it('formats by unit', () => {
		expect(formatMetric(42.4, 'percent')).toBe('42%');
		expect(formatMetric(4.25, 'percent')).toBe('4.3%');
		expect(formatMetric(1_500_000, 'bytes')).toBe('1.5 MB');
		expect(formatMetric(2_000_000, 'bytes_per_second')).toBe('2.0 MB/s');
		expect(formatMetric(0, 'bytes_per_second')).toBe('0 B/s');
		expect(formatMetric(3.456, 'ms')).toBe('3.5 ms');
		expect(formatMetric(0.526, 'ms')).toBe('0.53 ms');
		expect(formatMetric(61.6, 'celsius')).toBe('62 °C');
		expect(formatMetric(1.5, 'load')).toBe('1.50');
		expect(formatMetric(null, 'percent')).toBe('—');
		expect(formatMetric(Number.NaN, 'bytes')).toBe('—');
	});
});

describe('describeResult', () => {
	it('summarizes each kind', () => {
		expect(describeResult('http', { status_code: 200, ttfb_ms: 42 })).toBe('HTTP 200 · first byte 42 ms');
		expect(describeResult('tls', { cert_verified: false, cert_days_left: 9.7, tls_version: 'TLS 1.3' })).toBe(
			'certificate not trusted · 9 days left · TLS 1.3'
		);
		expect(describeResult('latency', { min_ms: 1, max_ms: 20, jitter_ms: 2, sent: 5, lost: 1 })).toBe(
			'1.0 ms – 20 ms · jitter 2.0 ms · 1/5 failed'
		);
		expect(describeResult('throughput', { throughput_bps: 80e6, bytes: 25e6, seconds: 2.5, stopped_by: 'bytes' })).toBe(
			'80.0 Mbps · 25.0 MB · 2.5 s · stopped by bytes cap'
		);
		expect(describeResult('dns', { addresses: ['192.0.2.1', '192.0.2.2', '192.0.2.3', '192.0.2.4'] })).toBe(
			'192.0.2.1, 192.0.2.2, 192.0.2.3 …'
		);
		expect(describeResult('http', null)).toBe('');
	});
});

describe('series helpers', () => {
	const res = {
		from: 0,
		to: 100,
		resolution: 0,
		series: [
			{ metric: 'disk.percent', label: '/srv', points: [[1000, 5, 5, 5]] as [number, number, number, number][] },
			{ metric: 'disk.percent', label: '/', points: [[1000, 7, 7, 7]] as [number, number, number, number][] },
			{ metric: 'cpu.percent', label: '', points: [[1000, 1, 1, 1]] as [number, number, number, number][] }
		]
	};
	it('selects one metric sorted by label', () => {
		const s = seriesFor(res, 'disk.percent');
		expect(s.map((x) => x.label)).toEqual(['/', '/srv']);
		expect(s[0].data).toEqual([[1000, 7]]);
	});
	it('breaks lines across gaps', () => {
		expect(withGaps([[0, 1], [30_000, 2], [200_000, 3]], 90_000)).toEqual([
			[0, 1],
			[30_000, 2],
			[30_001, null],
			[200_000, 3]
		]);
	});
});

describe('probe form', () => {
	it('parses status lists', () => {
		expect(parseStatusList('')).toEqual([]);
		expect(parseStatusList('200, 204 301')).toEqual([200, 204, 301]);
		expect(parseStatusList('2xx')).toBeNull();
		expect(parseStatusList('700')).toBeNull();
	});
	it('sends only the config fields of the kind', () => {
		const f = { ...emptyProbeForm('throughput'), name: ' Speed ', target: 'https://media.example.com/big.bin' };
		const b = probeBody(f);
		expect(b.name).toBe('Speed');
		expect(b.timeout_ms).toBe(0);
		expect(b.config).toEqual({ max_bytes: 25 * 1024 * 1024, max_seconds: 15, max_bps: 100_000_000 });
		const h = probeBody({ ...emptyProbeForm('http'), expect_status: '200,204' });
		expect(h.config).toEqual({ method: 'GET', expect_status: [200, 204] });
	});
	it('round-trips a stored check', () => {
		const c: ProbeCheck = {
			id: 1,
			name: 'Range',
			kind: 'http_range',
			target: 'https://m.example.com/f.mkv',
			server_id: 3,
			interval_seconds: 300,
			timeout_ms: 8000,
			config: { range_bytes: 131072 },
			agent_ids: [4],
			enabled: false,
			created_at: 0,
			updated_at: 0
		};
		const f = formFromCheck(c);
		expect(f.range_kib).toBe(128);
		expect(probeBody(f)).toMatchObject({
			kind: 'http_range',
			server_id: 3,
			agent_ids: [4],
			enabled: false,
			timeout_ms: 8000,
			config: { range_bytes: 131072 }
		});
	});
});

describe('install commands', () => {
	const input = { serverUrl: 'https://ww.example.com', token: "wwe_abc'def" };
	it('quotes values for the shell', () => {
		expect(dockerInstall(input)).toContain(`-e WAYWATCH_AGENT_SERVER='https://ww.example.com'`);
		expect(dockerInstall(input)).not.toContain('docker.sock');
		expect(dockerInstall(input)).not.toContain('--privileged');
		expect(windowsInstall(input)).toContain(`$env:WAYWATCH_AGENT_TOKEN = 'wwe_abc''def'`);
	});

	it('pins the agent image to the running version', () => {
		expect(dockerInstall({ ...input, version: 'v0.1.0-beta.2' })).toContain(':0.1.0-beta.2 \\');
		expect(agentImageTag('v1.2.3')).toBe('1.2.3');
		expect(agentImageTag('dev')).toBe('latest');
		expect(agentImageTag(undefined)).toBe('latest');
		expect(agentImageTag('v0.0.0-dryrun.7')).toBe('0.0.0-dryrun.7');
	});
});

describe('legendRows', () => {
	it('wraps long legends', () => {
		expect(legendRows(['a', 'b'])).toBe(1);
		expect(legendRows(Array(10).fill('adapter 0x00000000_0x000135FC phys 0/VideoEncode'))).toBeGreaterThan(3);
	});
});
