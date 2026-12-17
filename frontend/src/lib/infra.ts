// Infrastructure agents and probes: API types and pure helpers.
import { formatBitrate, formatBytes, formatDuration, formatNumber, formatPercent } from './format.ts';

export type AgentRole = 'metrics' | 'probe';
export type AgentStatus = 'online' | 'offline' | 'revoked' | 'enrolled';
export type CheckState = 'ok' | 'partial' | 'down' | 'unknown' | 'disabled';

export interface AgentCapability {
	id: string;
	supported: boolean;
	source?: string;
	reason?: string;
}

export interface LatestValue {
	metric: string;
	label: string;
	value: number;
}

export interface Agent {
	id: number;
	name: string;
	location: string;
	roles: AgentRole[];
	agent_roles: AgentRole[];
	interval_seconds: number;
	status: AgentStatus;
	credential_prefix: string;
	revoked_at: number | null;
	created_at: number;
	last_seen_at: number | null;
	last_sample_at: number | null;
	last_ip: string;
	version: string;
	hostname: string;
	os: string;
	arch: string;
	capabilities: AgentCapability[] | null;
	/** Media server the agent is linked to for alert routing, or null. */
	server_id: number | null;
}

export interface AgentWithLatest extends Agent {
	latest_at: number;
	latest: LatestValue[] | null;
}

export interface AgentDetail {
	agent: Agent;
	latest_at: number;
	latest: LatestValue[] | null;
	/** Servers the agent can be linked to. */
	servers?: { id: number; name: string }[];
	/** Name of the linked server ('' when not linked or not visible). */
	server_name?: string;
}

export interface Enrollment {
	id: number;
	prefix: string;
	name: string;
	location: string;
	roles: AgentRole[];
	created_at: number;
	expires_at: number;
	used_at: number | null;
	agent_id: number | null;
}

export interface EnrollmentCreated {
	token: string;
	enrollment: Enrollment;
	server_url: string;
	note: string;
}

export interface MetricInfo {
	name: string;
	unit: MetricUnit;
	description: string;
	group: string;
}

export type MetricUnit = 'percent' | 'bytes' | 'bytes_per_second' | 'ms' | 'celsius' | 'seconds' | 'count' | 'load';

/** [ts, avg, min, max] */
export type SeriesPoint = [number, number, number, number];

export interface Series {
	metric: string;
	label: string;
	points: SeriesPoint[];
}

export interface SeriesResult {
	from: number;
	to: number;
	/** Bucket width in seconds; 0 = raw samples. */
	resolution: number;
	series: Series[] | null;
}

export type ProbeKind = 'http' | 'dns' | 'tcp' | 'latency' | 'tls' | 'http_range' | 'throughput';

export interface ProbeKindInfo {
	kind: string;
	label: string;
	description: string;
	target: string;
	available: boolean;
	reason?: string;
	min_interval_seconds?: number;
}

export interface ProbeConfig {
	method?: string;
	expect_status?: number[];
	expect_contains?: string;
	record_type?: string;
	resolver?: string;
	expect?: string;
	count?: number;
	server_name?: string;
	min_days?: number;
	range_bytes?: number;
	max_bytes?: number;
	max_seconds?: number;
	/** Bits per second. */
	max_bps?: number;
}

export interface ProbeDetail {
	status_code?: number;
	ttfb_ms?: number;
	bytes?: number;
	/** Bits per second. */
	throughput_bps?: number;
	seconds?: number;
	stopped_by?: string;
	content_range?: string;
	addresses?: string[];
	remote_addr?: string;
	min_ms?: number;
	max_ms?: number;
	jitter_ms?: number;
	sent?: number;
	lost?: number;
	tls_version?: string;
	cert_subject?: string;
	cert_issuer?: string;
	cert_not_after?: number;
	cert_days_left?: number;
	cert_verified?: boolean;
	cert_dns_names?: string[];
}

export interface ProbeCheck {
	id: number;
	name: string;
	kind: ProbeKind;
	target: string;
	server_id: number | null;
	interval_seconds: number;
	timeout_ms: number;
	config: ProbeConfig;
	agent_ids: number[] | null;
	enabled: boolean;
	created_at: number;
	updated_at: number;
}

export interface AgentResult {
	agent_id: number;
	agent_name: string;
	status: 'ok' | 'down' | 'unknown';
	ts: number | null;
	latency_ms: number | null;
	error: string;
	detail: ProbeDetail | null;
}

export interface RegionStatus {
	location: string;
	status: CheckState;
	agents: AgentResult[];
}

export interface ProbeView extends ProbeCheck {
	server_name: string;
	status: CheckState;
	regions: RegionStatus[] | null;
}

export interface ProbeList {
	checks: ProbeView[];
	servers: { id: number; name: string }[];
}

export interface ProbeResultRow {
	id: number;
	check_id: number;
	agent_id: number;
	agent_name: string;
	location: string;
	ts: number;
	ok: boolean;
	latency_ms: number | null;
	error: string;
	detail: ProbeDetail;
}

// ---------------------------------------------------------------- labels

export const ROLE_LABELS: Record<AgentRole, string> = {
	metrics: 'Host metrics',
	probe: 'Probes'
};

export const CAPABILITY_LABELS: Record<string, string> = {
	cpu: 'CPU',
	load: 'Load average',
	memory: 'Memory',
	swap: 'Swap',
	disk_usage: 'Disk usage',
	disk_io: 'Disk I/O',
	network: 'Network',
	uptime: 'Uptime',
	temperature: 'Temperatures',
	gpu_nvidia: 'NVIDIA GPU',
	gpu_amd: 'AMD GPU',
	gpu_intel: 'Intel GPU',
	gpu_drm_engines: 'GPU engines (DRM)',
	gpu_windows_engines: 'GPU engines (Windows)',
	vaapi: 'VA-API devices',
	transcodes: 'Transcodes (ffmpeg)',
	containers: 'Containers',
	probe: 'Probes'
};

export function capabilityLabel(id: string): string {
	return CAPABILITY_LABELS[id] ?? id;
}

/** Tone for a status chip: text color class and a short word. */
export function statusTone(status: string): { cls: string; text: string } {
	switch (status) {
		case 'online':
			return { cls: 'text-ok', text: 'Online' };
		case 'ok':
			return { cls: 'text-ok', text: 'OK' };
		case 'offline':
			return { cls: 'text-bad', text: 'Offline' };
		case 'down':
			return { cls: 'text-bad', text: 'Down' };
		case 'partial':
			return { cls: 'text-warn', text: 'Partial' };
		case 'revoked':
			return { cls: 'text-subtle', text: 'Revoked' };
		case 'disabled':
			return { cls: 'text-subtle', text: 'Disabled' };
		case 'enrolled':
			return { cls: 'text-info', text: 'Waiting for first report' };
		default:
			return { cls: 'text-warn', text: 'No data' };
	}
}

// ---------------------------------------------------------------- values

/** Formats a metric value by unit. */
export function formatMetric(value: number | null | undefined, unit: MetricUnit | string): string {
	if (value === null || value === undefined || !Number.isFinite(value)) return '—';
	switch (unit) {
		case 'percent':
			return formatPercent(value, value < 10 ? 1 : 0);
		case 'bytes':
			return formatBytes(value);
		case 'bytes_per_second':
			return value === 0 ? '0 B/s' : `${formatBytes(value)}/s`;
		case 'ms':
			return `${value < 1 ? value.toFixed(2) : value < 10 ? value.toFixed(1) : Math.round(value)} ms`;
		case 'celsius':
			return `${Math.round(value)} °C`;
		case 'seconds':
			return formatDuration(value * 1000);
		case 'load':
			return value.toFixed(2);
		default:
			return formatNumber(value);
	}
}

/** Bits-per-second throughput. */
export function formatThroughput(bps: number | null | undefined): string {
	return formatBitrate(bps);
}

/** The headline numbers for an agent row, from its latest sample. Absent
 * metrics stay undefined (never zero). */
export interface AgentSummary {
	cpu?: number;
	mem?: number;
	memUsed?: number;
	memTotal?: number;
	/** Fullest file system. */
	disk?: { label: string; value: number };
	gpu?: { label: string; value: number };
	transcodes?: number;
	load1?: number;
}

export function summarize(latest: LatestValue[] | null | undefined): AgentSummary {
	const out: AgentSummary = {};
	for (const v of latest ?? []) {
		switch (v.metric) {
			case 'cpu.percent':
				out.cpu = v.value;
				break;
			case 'mem.percent':
				out.mem = v.value;
				break;
			case 'mem.used_bytes':
				out.memUsed = v.value;
				break;
			case 'mem.total_bytes':
				out.memTotal = v.value;
				break;
			case 'disk.percent':
				if (!out.disk || v.value > out.disk.value) out.disk = { label: v.label, value: v.value };
				break;
			case 'gpu.util_percent':
				if (!out.gpu || v.value > out.gpu.value) out.gpu = { label: v.label, value: v.value };
				break;
			case 'proc.transcodes':
				out.transcodes = v.value;
				break;
			case 'load.1':
				out.load1 = v.value;
				break;
		}
	}
	return out;
}

/** One-line description of a probe result's detail. */
export function describeResult(kind: string, d: ProbeDetail | null | undefined): string {
	if (!d) return '';
	const parts: string[] = [];
	switch (kind) {
		case 'http':
			if (d.status_code) parts.push(`HTTP ${d.status_code}`);
			if (d.ttfb_ms !== undefined) parts.push(`first byte ${formatMetric(d.ttfb_ms, 'ms')}`);
			break;
		case 'dns':
			if (d.addresses?.length) parts.push(d.addresses.slice(0, 3).join(', ') + (d.addresses.length > 3 ? ' …' : ''));
			break;
		case 'tcp':
			if (d.remote_addr) parts.push(d.remote_addr);
			break;
		case 'latency':
			if (d.min_ms !== undefined && d.max_ms !== undefined)
				parts.push(`${formatMetric(d.min_ms, 'ms')} – ${formatMetric(d.max_ms, 'ms')}`);
			if (d.jitter_ms !== undefined) parts.push(`jitter ${formatMetric(d.jitter_ms, 'ms')}`);
			if (d.sent) parts.push(`${d.lost ?? 0}/${d.sent} failed`);
			break;
		case 'tls':
			if (d.cert_verified === false) parts.push('certificate not trusted');
			if (d.cert_days_left !== undefined) parts.push(`${Math.floor(d.cert_days_left)} days left`);
			if (d.tls_version) parts.push(d.tls_version);
			break;
		case 'http_range':
			if (d.status_code) parts.push(`HTTP ${d.status_code}`);
			if (d.content_range) parts.push(d.content_range);
			break;
		case 'throughput':
			if (d.throughput_bps !== undefined) parts.push(formatThroughput(d.throughput_bps));
			if (d.bytes !== undefined) parts.push(formatBytes(d.bytes));
			if (d.seconds !== undefined) parts.push(`${d.seconds.toFixed(1)} s`);
			if (d.stopped_by) parts.push(`stopped by ${d.stopped_by === 'eof' ? 'end of file' : `${d.stopped_by} cap`}`);
			break;
	}
	return parts.join(' · ');
}

// ---------------------------------------------------------------- charts

/** Groups series of one metric by label, as [ms, value] pairs. */
export function seriesFor(res: SeriesResult | null | undefined, metric: string): { label: string; data: [number, number][] }[] {
	return (res?.series ?? [])
		.filter((s) => s.metric === metric)
		.map((s) => ({ label: s.label, data: s.points.map((p) => [p[0], p[1]] as [number, number]) }))
		.sort((a, b) => a.label.localeCompare(b.label));
}

/** Inserts nulls where consecutive points are further apart than gap ms,
 * so a chart line breaks across missing data instead of bridging it. */
export function withGaps(data: [number, number][], gapMs: number): [number, number | null][] {
	const out: [number, number | null][] = [];
	for (let i = 0; i < data.length; i++) {
		if (i > 0 && data[i][0] - data[i - 1][0] > gapMs) out.push([data[i - 1][0] + 1, null]);
		out.push(data[i]);
	}
	return out;
}

/** Rough number of legend rows at about 480 px of width (11 px labels). */
export function legendRows(names: string[], width = 480): number {
	let rows = 1;
	let x = 0;
	for (const n of names) {
		const w = 10 + 5 + n.length * 6 + 14;
		if (x > 0 && x + w > width) {
			rows++;
			x = 0;
		}
		x += w;
	}
	return rows;
}

/** Expected spacing of points for a query result. */
export function pointSpacingMs(res: SeriesResult, intervalSeconds: number): number {
	return (res.resolution > 0 ? res.resolution : intervalSeconds) * 1000;
}

// ---------------------------------------------------------------- install commands

export interface InstallInput {
	serverUrl: string;
	token: string;
}

function shQuote(s: string): string {
	return `'${s.replace(/'/g, `'\\''`)}'`;
}

function psQuote(s: string): string {
	return `'${s.replace(/'/g, "''")}'`;
}

export const AGENT_IMAGE = 'ghcr.io/taakoofficial/waywatch-agent';

/** Linux with systemd: binary, enrollment, hardened service unit. */
export function linuxInstall({ serverUrl, token }: InstallInput): string {
	return [
		'# 1. Install the binary (waywatch-agent-<version>-linux-<arch> from the release page)',
		'sudo install -m 0755 ./waywatch-agent /usr/local/bin/waywatch-agent',
		'',
		'# 2. Enroll. The token works once; the credential is saved with mode 0600.',
		`printf '%s' ${shQuote(token)} | sudo waywatch-agent enroll \\`,
		`  --server ${shQuote(serverUrl)} \\`,
		'  --config /etc/waywatch-agent/agent.json --token-file /dev/stdin',
		'',
		'# 3. Run it as a service',
		"sudo tee /etc/systemd/system/waywatch-agent.service >/dev/null <<'EOF'",
		'[Unit]',
		'Description=Waywatch agent',
		'After=network-online.target',
		'Wants=network-online.target',
		'',
		'[Service]',
		'ExecStart=/usr/local/bin/waywatch-agent run --config /etc/waywatch-agent/agent.json',
		'Restart=on-failure',
		'RestartSec=10',
		'# Exit code 3: the credential was revoked; do not restart.',
		'RestartPreventExitStatus=3',
		'NoNewPrivileges=yes',
		'ProtectSystem=strict',
		'ReadWritePaths=/etc/waywatch-agent',
		'ProtectHome=read-only',
		'PrivateTmp=yes',
		'',
		'[Install]',
		'WantedBy=multi-user.target',
		'EOF',
		'sudo systemctl daemon-reload && sudo systemctl enable --now waywatch-agent'
	].join('\n');
}

/** Docker: unprivileged, host root mounted read-only, no Docker socket. */
export function dockerInstall({ serverUrl, token }: InstallInput): string {
	return [
		'docker run -d --name waywatch-agent --restart unless-stopped \\',
		'  --pid host --network host \\',
		'  -v /:/host:ro,rslave \\',
		'  -v waywatch-agent:/config \\',
		`  -e WAYWATCH_AGENT_SERVER=${shQuote(serverUrl)} \\`,
		`  -e WAYWATCH_AGENT_TOKEN=${shQuote(token)} \\`,
		`  ${AGENT_IMAGE}:latest \\`,
		'  run --proc-path /host/proc --sys-path /host/sys --rootfs /host'
	].join('\n');
}

/** Windows: PowerShell as Administrator; installs a Windows service. */
export function windowsInstall({ serverUrl, token }: InstallInput): string {
	return [
		'# PowerShell as Administrator, in the folder holding waywatch-agent-<version>-windows-amd64.exe',
		"$bin = 'C:\\Program Files\\Waywatch'; $cfg = 'C:\\ProgramData\\Waywatch'",
		'New-Item -ItemType Directory -Force $bin, $cfg | Out-Null',
		'# Only SYSTEM and Administrators may read the credential',
		'icacls $cfg /inheritance:r /grant:r "*S-1-5-18:(OI)(CI)F" "*S-1-5-32-544:(OI)(CI)F" | Out-Null',
		"Copy-Item (Get-Item .\\waywatch-agent*.exe | Select-Object -First 1) \"$bin\\waywatch-agent.exe\"",
		`$env:WAYWATCH_AGENT_TOKEN = ${psQuote(token)}`,
		`& "$bin\\waywatch-agent.exe" enroll --server ${psQuote(serverUrl)} --config "$cfg\\agent.json"`,
		'Remove-Item Env:WAYWATCH_AGENT_TOKEN',
		'New-Service -Name WaywatchAgent -DisplayName \'Waywatch Agent\' -StartupType Automatic `',
		'  -BinaryPathName "`"$bin\\waywatch-agent.exe`" run --config `"$cfg\\agent.json`""',
		'Start-Service WaywatchAgent'
	].join('\n');
}

// ---------------------------------------------------------------- probe form

export interface ProbeForm {
	name: string;
	kind: ProbeKind;
	target: string;
	server_id: number | null;
	interval_seconds: number;
	timeout_ms: number;
	enabled: boolean;
	/** null = every probe agent. */
	agent_ids: number[] | null;
	method: string;
	expect_status: string;
	expect_contains: string;
	record_type: string;
	resolver: string;
	expect: string;
	count: number;
	server_name: string;
	min_days: number;
	range_kib: number;
	max_mib: number;
	max_seconds: number;
	max_mbps: number;
}

export const PROBE_DEFAULT_INTERVAL: Record<ProbeKind, number> = {
	http: 60,
	dns: 60,
	tcp: 60,
	latency: 60,
	tls: 3600,
	http_range: 300,
	throughput: 3600
};

export function emptyProbeForm(kind: ProbeKind = 'http'): ProbeForm {
	return {
		name: '',
		kind,
		target: '',
		server_id: null,
		interval_seconds: PROBE_DEFAULT_INTERVAL[kind],
		timeout_ms: 10000,
		enabled: true,
		agent_ids: null,
		method: 'GET',
		expect_status: '',
		expect_contains: '',
		record_type: 'A',
		resolver: '',
		expect: '',
		count: 5,
		server_name: '',
		min_days: 14,
		range_kib: 64,
		max_mib: 25,
		max_seconds: 15,
		max_mbps: 100
	};
}

export function formFromCheck(c: ProbeCheck): ProbeForm {
	const f = emptyProbeForm(c.kind);
	const cfg = c.config ?? {};
	return {
		...f,
		name: c.name,
		target: c.target,
		server_id: c.server_id,
		interval_seconds: c.interval_seconds,
		timeout_ms: c.timeout_ms,
		enabled: c.enabled,
		agent_ids: c.agent_ids,
		method: cfg.method || f.method,
		expect_status: (cfg.expect_status ?? []).join(', '),
		expect_contains: cfg.expect_contains ?? '',
		record_type: cfg.record_type || f.record_type,
		resolver: cfg.resolver ?? '',
		expect: cfg.expect ?? '',
		count: cfg.count || f.count,
		server_name: cfg.server_name ?? '',
		min_days: cfg.min_days || f.min_days,
		range_kib: cfg.range_bytes ? Math.round(cfg.range_bytes / 1024) : f.range_kib,
		max_mib: cfg.max_bytes ? Math.round(cfg.max_bytes / (1024 * 1024)) : f.max_mib,
		max_seconds: cfg.max_seconds || f.max_seconds,
		max_mbps: cfg.max_bps ? Math.round(cfg.max_bps / 1e6) : f.max_mbps
	};
}

/** Parses "200, 204" into status codes; returns null when invalid. */
export function parseStatusList(s: string): number[] | null {
	const t = s.trim();
	if (!t) return [];
	const out: number[] = [];
	for (const part of t.split(/[\s,]+/)) {
		if (!/^\d{3}$/.test(part)) return null;
		const n = Number(part);
		if (n < 100 || n > 599) return null;
		out.push(n);
	}
	return out;
}

/** Builds the API body: only the config fields that apply to the kind. */
export function probeBody(f: ProbeForm): Record<string, unknown> {
	const config: ProbeConfig = {};
	switch (f.kind) {
		case 'http': {
			config.method = f.method;
			const st = parseStatusList(f.expect_status);
			if (st && st.length) config.expect_status = st;
			if (f.expect_contains.trim()) config.expect_contains = f.expect_contains;
			break;
		}
		case 'dns':
			config.record_type = f.record_type;
			if (f.resolver.trim()) config.resolver = f.resolver.trim();
			if (f.expect.trim()) config.expect = f.expect.trim();
			break;
		case 'latency':
			config.count = f.count;
			break;
		case 'tls':
			if (f.server_name.trim()) config.server_name = f.server_name.trim();
			config.min_days = f.min_days;
			break;
		case 'http_range':
			config.range_bytes = Math.round(f.range_kib * 1024);
			break;
		case 'throughput':
			config.max_bytes = Math.round(f.max_mib * 1024 * 1024);
			config.max_seconds = f.max_seconds;
			config.max_bps = Math.round(f.max_mbps * 1e6);
			break;
	}
	return {
		name: f.name.trim(),
		kind: f.kind,
		target: f.target.trim(),
		server_id: f.server_id,
		interval_seconds: f.interval_seconds,
		timeout_ms: f.kind === 'throughput' ? 0 : f.timeout_ms,
		enabled: f.enabled,
		agent_ids: f.agent_ids,
		config
	};
}
