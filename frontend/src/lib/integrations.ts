// External integrations: API shapes and pure helpers, unit-tested in
// integrations.test.ts. The settings form is built from each kind's field
// list returned by GET /api/v1/integrations/kinds.

import { formatBytes, formatNumber } from './format.ts';

export type IntegrationHealth = 'ok' | 'warning' | 'error' | 'unknown';
export type StatUnit = 'count' | 'bytes' | 'bytes_per_second' | 'bool';

export interface IntegrationField {
	key: string;
	label: string;
	type: 'string' | 'int' | 'bool';
	required: boolean;
	secret: boolean;
	default?: string | number | boolean;
	placeholder?: string;
	description: string;
}

export interface IntegrationKind {
	kind: string;
	name: string;
	category: string;
	description: string;
	docs: string;
	url_placeholder: string;
	fixed_url?: string;
	fields: IntegrationField[];
	stats: string[];
	api_reference: string;
	verified: boolean;
}

export interface StatSpec {
	key: string;
	label: string;
	unit: StatUnit;
	help: string;
}

export interface NotImplemented {
	name: string;
	reason: string;
}

export interface KindsResponse {
	kinds: IntegrationKind[];
	stats: StatSpec[];
	not_implemented: NotImplemented[];
}

export interface IntegrationIssue {
	level: IntegrationHealth;
	source?: string;
	message: string;
}

export interface IntegrationState {
	status: IntegrationHealth;
	up: boolean;
	message: string;
	product?: string;
	version: string;
	stats: Record<string, number>;
	issues: IntegrationIssue[];
	extra?: Record<string, string>;
	checked_at: number | null;
	success_at: number | null;
	changed_at: number | null;
	duration_ms: number | null;
}

export interface Integration {
	id: number;
	kind: string;
	name: string;
	url: string;
	enabled: boolean;
	tls_skip_verify: boolean;
	has_ca_cert: boolean;
	poll_interval_seconds: number;
	settings: Record<string, unknown>;
	secret_fields: string[];
	state: IntegrationState;
	created_at: number;
	updated_at: number;
}

export interface CheckResult {
	product?: string;
	version?: string;
	health: IntegrationHealth;
	message?: string;
	stats: Record<string, number>;
	issues: IntegrationIssue[];
	extra?: Record<string, string>;
}

export interface TestResult {
	ok: boolean;
	duration_ms: number;
	result?: CheckResult;
	error?: string;
}

export const CATEGORY_LABELS: Record<string, string> = {
	library_manager: 'Library managers',
	indexer_manager: 'Indexer managers',
	request_manager: 'Request managers',
	download_client: 'Download clients',
	monitoring: 'Monitoring'
};

export const CATEGORY_ORDER = ['library_manager', 'indexer_manager', 'request_manager', 'download_client', 'monitoring'];

/** Display status of an integration: disabled wins over the stored state. */
export type DisplayStatus = IntegrationHealth | 'disabled' | 'pending';

export function displayStatus(it: Integration): DisplayStatus {
	if (!it.enabled) return 'disabled';
	if (it.state.checked_at === null) return 'pending';
	return it.state.status;
}

export const STATUS_TEXT: Record<DisplayStatus, string> = {
	ok: 'Healthy',
	warning: 'Warning',
	error: 'Failing',
	unknown: 'Unknown',
	disabled: 'Disabled',
	pending: 'Not checked yet'
};

/** Formats one statistic value for display. */
export function formatStat(value: number | undefined, unit: StatUnit | undefined): string {
	if (value === undefined || value === null || !Number.isFinite(value)) return '—';
	switch (unit) {
		case 'bytes':
			return formatBytes(value);
		case 'bytes_per_second':
			return value === 0 ? '0 B/s' : `${formatBytes(value)}/s`;
		case 'bool':
			return value ? 'Yes' : 'No';
		default:
			return formatNumber(value);
	}
}

/** Statistics to show for an integration, in the kind's declared order, only those reported. */
export function statRows(
	stats: Record<string, number> | undefined,
	kind: IntegrationKind | null,
	specs: StatSpec[]
): { key: string; label: string; help: string; value: string; attention: boolean }[] {
	if (!stats) return [];
	const byKey = new Map(specs.map((s) => [s.key, s]));
	const order = kind?.stats ?? Object.keys(stats).sort();
	const rows = [];
	for (const key of order) {
		if (!(key in stats)) continue;
		const spec = byKey.get(key);
		const v = stats[key];
		rows.push({
			key,
			label: spec?.label ?? key,
			help: spec?.help ?? '',
			value: formatStat(v, spec?.unit),
			attention: ATTENTION_STATS.has(key) && v > 0
		});
	}
	return rows;
}

// Statistics that deserve a highlight when non-zero.
const ATTENTION_STATS = new Set([
	'health_errors',
	'queue_has_errors',
	'indexers_failing',
	'downloads_errored',
	'monitors_down',
	'update_available'
]);

// ------------------------------------------------------------------ form

export interface IntegrationForm {
	kind: string;
	name: string;
	url: string;
	enabled: boolean;
	tlsSkipVerify: boolean;
	caCertPem: string;
	/** True when the stored CA certificate should be replaced by caCertPem. */
	caCertTouched: boolean;
	interval: string;
	values: Record<string, string | boolean>;
	secrets: Record<string, string>;
	clear: Record<string, boolean>;
}

export function newForm(kind: IntegrationKind | null): IntegrationForm {
	const values: Record<string, string | boolean> = {};
	for (const f of kind?.fields ?? []) {
		if (f.secret) continue;
		if (f.type === 'bool') values[f.key] = f.default === true;
		else values[f.key] = f.default !== undefined ? String(f.default) : '';
	}
	return {
		kind: kind?.kind ?? '',
		name: kind?.name.split(' /')[0] ?? '',
		url: kind?.fixed_url ?? '',
		enabled: true,
		tlsSkipVerify: false,
		caCertPem: '',
		caCertTouched: false,
		interval: '60',
		values,
		secrets: {},
		clear: {}
	};
}

export function formFrom(it: Integration, kind: IntegrationKind | null): IntegrationForm {
	const f = newForm(kind);
	f.kind = it.kind;
	f.name = it.name;
	f.url = it.url;
	f.enabled = it.enabled;
	f.tlsSkipVerify = it.tls_skip_verify;
	f.interval = String(it.poll_interval_seconds);
	for (const [k, v] of Object.entries(it.settings ?? {})) {
		f.values[k] = typeof v === 'boolean' ? v : v === null || v === undefined ? '' : String(v);
	}
	return f;
}

export const MIN_INTERVAL = 30;
export const MAX_INTERVAL = 3600;

/**
 * Builds the API input from the form and reports field errors. Secret fields
 * left empty keep the stored value (on edit) unless "clear" is ticked.
 */
export function buildInput(
	form: IntegrationForm,
	kind: IntegrationKind,
	existing: Integration | null
): { input: Record<string, unknown>; errors: Record<string, string> } {
	const errors: Record<string, string> = {};
	const name = form.name.trim();
	if (!name) errors.name = 'Enter a name.';
	else if (name.length > 100) errors.name = 'Use at most 100 characters.';

	const url = kind.fixed_url ?? form.url.trim();
	if (!kind.fixed_url) {
		if (!url) errors.url = 'Enter the address of the service.';
		else if (!/^https?:\/\/[^\s/]+/i.test(url)) errors.url = 'Use an http:// or https:// address.';
	}

	const interval = Number(form.interval);
	if (!Number.isInteger(interval) || interval < MIN_INTERVAL || interval > MAX_INTERVAL) {
		errors.interval = `Use a whole number of seconds from ${MIN_INTERVAL} to ${MAX_INTERVAL}.`;
	}

	const stored = new Set(existing?.secret_fields ?? []);
	const settings: Record<string, unknown> = {};
	const secrets: Record<string, string> = {};
	const clear: string[] = [];
	for (const f of kind.fields) {
		if (f.secret) {
			const v = (form.secrets[f.key] ?? '').trim();
			if (v) secrets[f.key] = v;
			else if (form.clear[f.key] && stored.has(f.key)) clear.push(f.key);
			const will = v !== '' || (stored.has(f.key) && !form.clear[f.key]);
			if (f.required && !will) errors[f.key] = `Enter the ${f.label}.`;
			continue;
		}
		const raw = form.values[f.key];
		if (f.type === 'bool') {
			settings[f.key] = raw === true;
			continue;
		}
		const s = typeof raw === 'string' ? raw.trim() : '';
		if (f.type === 'int') {
			if (s === '') {
				if (f.required) errors[f.key] = `Enter the ${f.label}.`;
				continue;
			}
			const n = Number(s);
			if (!Number.isInteger(n)) {
				errors[f.key] = 'Use a whole number.';
				continue;
			}
			settings[f.key] = n;
			continue;
		}
		if (s === '' && f.required) errors[f.key] = `Enter the ${f.label}.`;
		if (s !== '') settings[f.key] = s;
	}

	const input: Record<string, unknown> = {
		kind: kind.kind,
		name,
		url,
		enabled: form.enabled,
		tls_skip_verify: form.tlsSkipVerify,
		poll_interval_seconds: interval,
		settings,
		secrets,
		clear_secrets: clear
	};
	// The CA certificate is only sent when changed, so an edit keeps it.
	if (!existing || form.caCertTouched) input.ca_cert_pem = form.caCertPem.trim();
	return { input, errors };
}

/** Input that only flips enabled, keeping every stored value (secrets included). */
export function toggleInput(it: Integration): Record<string, unknown> {
	return {
		kind: it.kind,
		name: it.name,
		url: it.url,
		enabled: !it.enabled,
		tls_skip_verify: it.tls_skip_verify,
		poll_interval_seconds: it.poll_interval_seconds,
		settings: it.settings ?? {},
		secrets: {},
		clear_secrets: []
	};
}

/** Groups items by category in the fixed category order. */
export function groupByCategory<T>(items: T[], categoryOf: (t: T) => string): { category: string; label: string; items: T[] }[] {
	const groups = new Map<string, T[]>();
	for (const it of items) {
		const c = categoryOf(it);
		const g = groups.get(c);
		if (g) g.push(it);
		else groups.set(c, [it]);
	}
	const known = CATEGORY_ORDER.filter((c) => groups.has(c));
	const other = [...groups.keys()].filter((c) => !CATEGORY_ORDER.includes(c)).sort();
	return [...known, ...other].map((c) => ({ category: c, label: CATEGORY_LABELS[c] ?? c, items: groups.get(c)! }));
}
