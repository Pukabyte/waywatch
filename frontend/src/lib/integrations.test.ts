import { describe, expect, it } from 'vitest';
import {
	buildInput,
	displayStatus,
	formatStat,
	formFrom,
	groupByCategory,
	newForm,
	statRows,
	toggleInput,
	type Integration,
	type IntegrationKind,
	type StatSpec
} from './integrations.ts';

const sonarr: IntegrationKind = {
	kind: 'sonarr',
	name: 'Sonarr',
	category: 'library_manager',
	description: '',
	docs: '',
	url_placeholder: 'http://sonarr:8989',
	fields: [{ key: 'api_key', label: 'API key', type: 'string', required: true, secret: true, description: '' }],
	stats: ['health_errors', 'queue_items', 'disk_free_min_bytes'],
	api_reference: '',
	verified: false
};

const transmission: IntegrationKind = {
	kind: 'transmission',
	name: 'Transmission',
	category: 'download_client',
	description: '',
	docs: '',
	url_placeholder: 'http://transmission:9091',
	fields: [
		{ key: 'username', label: 'Username', type: 'string', required: false, secret: false, description: '' },
		{ key: 'password', label: 'Password', type: 'string', required: false, secret: true, description: '' },
		{ key: 'rpc_path', label: 'RPC path', type: 'string', required: false, secret: false, default: '/transmission/rpc', description: '' }
	],
	stats: [],
	api_reference: '',
	verified: false
};

const cloudflare: IntegrationKind = {
	...sonarr,
	kind: 'cloudflare_tunnel',
	name: 'Cloudflare Tunnel',
	category: 'monitoring',
	fixed_url: 'https://api.cloudflare.com',
	fields: [{ key: 'api_token', label: 'API token', type: 'string', required: true, secret: true, description: '' }]
};

const specs: StatSpec[] = [
	{ key: 'health_errors', label: 'Health errors', unit: 'count', help: '' },
	{ key: 'queue_items', label: 'Queue', unit: 'count', help: '' },
	{ key: 'disk_free_min_bytes', label: 'Lowest free disk', unit: 'bytes', help: '' }
];

function integration(over: Partial<Integration> = {}): Integration {
	return {
		id: 3,
		kind: 'sonarr',
		name: 'Sonarr',
		url: 'http://sonarr:8989',
		enabled: true,
		tls_skip_verify: false,
		has_ca_cert: false,
		poll_interval_seconds: 120,
		settings: {},
		secret_fields: ['api_key'],
		state: {
			status: 'ok',
			up: true,
			message: '',
			version: '4.0.0',
			stats: {},
			issues: [],
			checked_at: 1,
			success_at: 1,
			changed_at: 1,
			duration_ms: 12
		},
		created_at: 1,
		updated_at: 1,
		...over
	};
}

describe('formatStat', () => {
	it('formats by unit', () => {
		expect(formatStat(1500, 'count')).toBe('1,500');
		expect(formatStat(2_500_000_000, 'bytes')).toBe('2.5 GB');
		expect(formatStat(1_000_000, 'bytes_per_second')).toBe('1.0 MB/s');
		expect(formatStat(0, 'bytes_per_second')).toBe('0 B/s');
		expect(formatStat(1, 'bool')).toBe('Yes');
		expect(formatStat(0, 'bool')).toBe('No');
		expect(formatStat(undefined, 'count')).toBe('—');
	});
});

describe('statRows', () => {
	it('keeps the kind order, skips unreported stats and flags attention', () => {
		const rows = statRows({ queue_items: 4, health_errors: 2 }, sonarr, specs);
		expect(rows.map((r) => r.key)).toEqual(['health_errors', 'queue_items']);
		expect(rows[0].attention).toBe(true);
		expect(rows[1].attention).toBe(false);
		expect(rows[1].value).toBe('4');
	});
});

describe('displayStatus', () => {
	it('prefers disabled, then not checked', () => {
		expect(displayStatus(integration({ enabled: false }))).toBe('disabled');
		expect(displayStatus(integration({ state: { ...integration().state, checked_at: null } }))).toBe('pending');
		expect(displayStatus(integration())).toBe('ok');
	});
});

describe('buildInput', () => {
	it('requires a secret on create and accepts it', () => {
		const form = newForm(sonarr);
		form.url = 'http://sonarr:8989';
		expect(buildInput(form, sonarr, null).errors.api_key).toBeTruthy();
		form.secrets.api_key = ' abc ';
		const { input, errors } = buildInput(form, sonarr, null);
		expect(errors).toEqual({});
		expect(input.secrets).toEqual({ api_key: 'abc' });
		expect(input.ca_cert_pem).toBe('');
		expect(input.poll_interval_seconds).toBe(60);
	});

	it('keeps a stored secret when left blank and clears it on request', () => {
		const it0 = integration();
		const form = formFrom(it0, sonarr);
		let built = buildInput(form, sonarr, it0);
		expect(built.errors).toEqual({});
		expect(built.input.secrets).toEqual({});
		expect(built.input.clear_secrets).toEqual([]);
		expect('ca_cert_pem' in built.input).toBe(false);
		expect(built.input.poll_interval_seconds).toBe(120);

		form.clear.api_key = true;
		built = buildInput(form, sonarr, it0);
		// Required secret cannot be cleared without a replacement.
		expect(built.errors.api_key).toBeTruthy();
	});

	it('validates the URL and interval', () => {
		const form = newForm(sonarr);
		form.secrets.api_key = 'k';
		form.url = 'sonarr:8989';
		form.interval = '5';
		const { errors } = buildInput(form, sonarr, null);
		expect(errors.url).toBeTruthy();
		expect(errors.interval).toBeTruthy();
	});

	it('uses the fixed URL and defaults', () => {
		const form = newForm(cloudflare);
		form.secrets.api_token = 't';
		expect(buildInput(form, cloudflare, null).input.url).toBe('https://api.cloudflare.com');

		const tf = newForm(transmission);
		tf.url = 'http://transmission:9091';
		const { input, errors } = buildInput(tf, transmission, null);
		expect(errors).toEqual({});
		expect(input.settings).toEqual({ rpc_path: '/transmission/rpc' });
		expect(input.secrets).toEqual({});
	});
});

describe('toggleInput', () => {
	it('flips enabled and sends no secrets', () => {
		const out = toggleInput(integration({ settings: { a: 'b' } }));
		expect(out.enabled).toBe(false);
		expect(out.secrets).toEqual({});
		expect(out.settings).toEqual({ a: 'b' });
		expect('ca_cert_pem' in out).toBe(false);
	});
});

describe('groupByCategory', () => {
	it('orders known categories first', () => {
		const groups = groupByCategory([cloudflare, transmission, sonarr], (k) => k.category);
		expect(groups.map((g) => g.category)).toEqual(['library_manager', 'download_client', 'monitoring']);
		expect(groups[0].label).toBe('Library managers');
	});
});
