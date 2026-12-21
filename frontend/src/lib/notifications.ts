// Types and framework-free helpers for notification rules, channels, the
// delivery log and the in-app inbox (internal/notify, internal/api/
// notifications_handlers.go). Form state is turned into API payloads here so
// the keep/clear secret semantics and rule payloads can be unit tested.

// ---------------------------------------------------------------- API types

export type Severity = 'info' | 'success' | 'warning' | 'critical';

export interface TemplateField {
	name: string;
	type: string;
	description: string;
}

export type ConditionKey =
	| 'users'
	| 'exclude_users'
	| 'item_types'
	| 'methods'
	| 'clients'
	| 'outcomes'
	| 'min_watched_minutes'
	| 'min_transcodes'
	| 'min_source_height'
	| 'max_output_height'
	| 'min_mbps'
	| 'days_before'
	| 'threshold_percent'
	| 'min_free_gib'
	| 'hold_minutes'
	| 'agents'
	| 'mounts'
	| 'gpu_metrics'
	| 'checks'
	| 'probe_statuses'
	| 'threshold_celsius'
	| 'temp_sources'
	| 'sensors'
	| 'interfaces'
	| 'directions'
	| 'min_errors_per_minute'
	| 'containers'
	| 'threshold_mib'
	| 'hysteresis'
	| 'cdn_metric'
	| 'cdn_limit'
	| 'cdn_slower_percent'
	| 'consecutive_runs';

export interface TriggerInfo {
	id: string;
	name: string;
	description: string;
	severity: Severity | '';
	available: boolean;
	reason?: string;
	fields: TemplateField[];
	conditions: ConditionKey[];
	default_cooldown_seconds: number;
	supports_escalation: boolean;
	dedup_key: string;
	/** Raised from monitoring agents or remote probes rather than a media server. */
	infrastructure?: boolean;
}

/** An agent or probe check that infrastructure rules can be limited to. */
export interface InfraTarget {
	id: number;
	name: string;
	location?: string;
	kind?: string;
	server_id: number | null;
	metrics?: boolean;
}

export interface TriggersResponse {
	triggers: TriggerInfo[];
	template_functions: TemplateField[];
	/** Present for accounts that manage notifications, rules or infrastructure. */
	agents?: InfraTarget[];
	checks?: InfraTarget[];
}

export type ChannelFieldType = 'string' | 'int' | 'bool' | 'string_list' | 'enum';

export interface ChannelFieldSpec {
	key: string;
	type: ChannelFieldType;
	required: boolean;
	secret: boolean;
	options?: (string | number)[];
	default?: string | number | boolean;
	description: string;
}

export interface ChannelKindInfo {
	kind: string;
	name: string;
	available: boolean;
	reason?: string;
	docs?: string;
	fields: ChannelFieldSpec[];
}

export interface QuietHours {
	enabled: boolean;
	start?: string;
	end?: string;
	timezone?: string;
}

export interface Channel {
	id: number;
	name: string;
	kind: string;
	enabled: boolean;
	config: Record<string, unknown> | null;
	has_secret: boolean;
	secret_fields: string[];
	quiet_hours: QuietHours;
	created_at: number;
	updated_at: number;
}

export interface ChannelInput {
	name: string;
	kind: string;
	enabled: boolean;
	config: Record<string, unknown>;
	secret: Record<string, string>;
	clear_secrets: string[];
	quiet_hours: QuietHours;
}

export interface Conditions {
	users?: string[];
	exclude_users?: string[];
	item_types?: string[];
	methods?: string[];
	clients?: string[];
	outcomes?: string[];
	min_watched_minutes?: number;
	min_transcodes?: number;
	min_source_height?: number;
	max_output_height?: number;
	min_mbps?: number;
	days_before?: number;
	threshold_percent?: number;
	min_free_gib?: number;
	hold_minutes?: number;
	agents?: number[];
	mounts?: string[];
	gpu_metrics?: string[];
	checks?: number[];
	probe_statuses?: string[];
	threshold_celsius?: number;
	temp_sources?: string[];
	sensors?: string[];
	interfaces?: string[];
	directions?: string[];
	min_errors_per_minute?: number;
	containers?: string[];
	threshold_mib?: number;
	hysteresis?: number;
	cdn_metric?: string;
	cdn_limit?: number;
	cdn_slower_percent?: number;
	consecutive_runs?: number;
}

export interface EmbedField {
	name: string;
	value: string;
	inline?: boolean;
}

export interface EmbedTemplate {
	title?: string;
	description?: string;
	url?: string;
	color?: string;
	footer?: string;
	fields?: EmbedField[];
}

export type DiscordMode = 'embed' | 'text' | 'both';

export interface DiscordTemplate {
	mode?: DiscordMode | '';
	content?: string;
	embed?: EmbedTemplate;
}

export interface Template {
	title?: string;
	body?: string;
	discord?: DiscordTemplate;
}

export interface Escalation {
	after_minutes: number;
	channel_ids: number[];
}

export interface Rule {
	id: number;
	name: string;
	trigger: string;
	enabled: boolean;
	server_ids: number[] | null;
	channel_ids: number[];
	conditions: Conditions;
	template: Template;
	cooldown_seconds: number;
	bypass_quiet_hours: boolean;
	escalation: Escalation | null;
	created_at: number;
	updated_at: number;
}

export interface RuleInput {
	name: string;
	trigger: string;
	enabled: boolean;
	server_ids: number[] | null;
	channel_ids: number[];
	conditions: Conditions;
	template: Template;
	cooldown_seconds: number | null;
	bypass_quiet_hours: boolean;
	escalation: Escalation | null;
}

export interface PreviewResult {
	sample: boolean;
	notice: string;
	trigger: string;
	kind: string;
	title: string;
	body: string;
	severity: Severity;
	payload: unknown;
	notes: string[];
}

export interface TestResult {
	ok: boolean;
	error?: string;
	delivery_id: number;
	title: string;
	notes: string[];
}

export type DeliveryStatus = 'queued' | 'retrying' | 'sent' | 'failed' | 'suppressed' | 'dropped';

export interface Delivery {
	id: number;
	ts: number;
	updated_at: number;
	rule_id: number | null;
	channel_id: number | null;
	channel_name: string;
	channel_kind: string;
	trigger: string;
	server_id: number | null;
	dedup_key: string;
	status: DeliveryStatus;
	reason: string;
	attempts: number;
	last_error: string;
	title: string;
	escalation: boolean;
	test: boolean;
}

export interface InboxItem {
	id: number;
	ts: number;
	trigger: string;
	server_id: number | null;
	severity: Severity | string;
	title: string;
	body: string;
	test: boolean;
	read: boolean;
}

export interface InboxResponse {
	notifications: InboxItem[];
	unread: number;
}

// ---------------------------------------------------------------- labels

export const DELIVERY_STATUSES: DeliveryStatus[] = [
	'queued',
	'retrying',
	'sent',
	'failed',
	'suppressed',
	'dropped'
];

const STATUS_LABELS: Record<DeliveryStatus, string> = {
	queued: 'Queued',
	retrying: 'Retrying',
	sent: 'Sent',
	failed: 'Failed',
	suppressed: 'Suppressed',
	dropped: 'Dropped'
};

export function statusLabel(s: string): string {
	return STATUS_LABELS[s as DeliveryStatus] ?? s;
}

const REASON_LABELS: Record<string, string> = {
	quiet_hours: 'Quiet hours were active for this channel',
	cooldown: 'The rule is cooling down for this event',
	duplicate: 'Already notified for this event',
	channel_disabled: 'The channel is disabled',
	queue_full: 'The delivery queue was full',
	rate_limited: 'The service asked Waywatch to wait too long (rate limited)',
	shutdown: 'Waywatch shut down before sending',
	restart: 'Waywatch restarted before sending',
	maintenance: 'A maintenance window covered this server'
};

/** Human-readable delivery reason; unknown codes are passed through. */
export function reasonLabel(reason: string | null | undefined): string {
	if (!reason) return '';
	return REASON_LABELS[reason] ?? reason;
}

export const SEVERITY_LABELS: Record<string, string> = {
	info: 'Info',
	success: 'Success',
	warning: 'Warning',
	critical: 'Critical'
};

export const ITEM_TYPES = ['movie', 'episode', 'track', 'audiobook', 'video', 'livetv', 'other'];
export const METHODS = ['direct_play', 'direct_stream', 'transcode', 'unknown'];
export const OUTCOMES = ['completed', 'abandoned', 'interrupted', 'estimated', 'unknown'];
export const GPU_METRICS: { id: string; label: string }[] = [
	{ id: 'utilization', label: 'GPU utilization' },
	{ id: 'encoder', label: 'Video encoder' },
	{ id: 'decoder', label: 'Video decoder' },
	{ id: 'engine', label: 'GPU engines' }
];
export const PROBE_STATUSES: { id: string; label: string }[] = [
	{ id: 'partial', label: 'Failing regionally (some locations)' },
	{ id: 'down', label: 'Down (every reporting location)' }
];
export const TEMP_SOURCES: { id: string; label: string }[] = [
	{ id: 'sensor', label: 'Temperature sensors' },
	{ id: 'gpu', label: 'GPUs' }
];
export const DIRECTIONS: { id: string; label: string }[] = [
	{ id: 'rx', label: 'Received' },
	{ id: 'tx', label: 'Sent' }
];

/**
 * Channel kinds whose payload format has not been checked against the live
 * service yet. Browser push follows the Web Push RFCs and their test vectors
 * but has not been tried against the browser vendors' push services.
 */
export const UNVERIFIED_KINDS = ['discord', 'slack', 'teams', 'telegram', 'gotify', 'ntfy', 'pushover', 'matrix', 'browser_push'];

// ---------------------------------------------------------------- small parsers

/** Splits a list typed as lines or comma-separated values. */
export function splitList(s: string): string[] {
	return s
		.split(/[\n,]/)
		.map((x) => x.trim())
		.filter((x) => x !== '');
}

function parseIntStrict(s: string): number | null {
	const t = s.trim();
	if (!/^-?\d+$/.test(t)) return null;
	return Number(t);
}

function parseNumber(s: string): number | null {
	const t = s.trim();
	if (t === '' || !/^-?\d+(\.\d+)?$/.test(t)) return null;
	return Number(t);
}

/** Inserts text into value, replacing the range [start, end). */
export function insertAt(value: string, start: number, end: number, text: string): { value: string; caret: number } {
	const s = Math.max(0, Math.min(start, value.length));
	const e = Math.max(s, Math.min(end, value.length));
	return { value: value.slice(0, s) + text + value.slice(e), caret: s + text.length };
}

// ---------------------------------------------------------------- channels

export interface ChannelForm {
	name: string;
	kind: string;
	enabled: boolean;
	/** Non-secret settings as typed: strings for text/number/list/enum, booleans for bool. */
	values: Record<string, string | boolean>;
	/** Newly typed secret values; empty keeps the stored value. */
	secrets: Record<string, string>;
	/** Stored secrets to remove. */
	clear: Record<string, boolean>;
	quiet: { enabled: boolean; start: string; end: string; timezone: string };
}

function fieldToText(f: ChannelFieldSpec, v: unknown): string | boolean {
	if (f.type === 'bool') return v === true;
	if (v === undefined || v === null) return '';
	if (f.type === 'string_list') return Array.isArray(v) ? v.map(String).join('\n') : String(v);
	return String(v);
}

/** Initial form state for a new channel of kind, with the kind's defaults. */
export function newChannelForm(kind: ChannelKindInfo | null, timezone: string): ChannelForm {
	const values: Record<string, string | boolean> = {};
	for (const f of kind?.fields ?? []) {
		if (!f.secret) values[f.key] = fieldToText(f, f.default);
	}
	return {
		name: kind ? kind.name : '',
		kind: kind?.kind ?? '',
		enabled: true,
		values,
		secrets: {},
		clear: {},
		quiet: { enabled: false, start: '22:00', end: '07:00', timezone }
	};
}

/** Form state for editing ch. Secret values are never known to the client. */
export function channelFormFrom(ch: Channel, kind: ChannelKindInfo | null, timezone: string): ChannelForm {
	const cfg = ch.config ?? {};
	const values: Record<string, string | boolean> = {};
	for (const f of kind?.fields ?? []) {
		if (!f.secret) values[f.key] = fieldToText(f, cfg[f.key]);
	}
	const q = ch.quiet_hours ?? { enabled: false };
	return {
		name: ch.name,
		kind: ch.kind,
		enabled: ch.enabled,
		values,
		secrets: {},
		clear: {},
		quiet: {
			enabled: q.enabled,
			start: q.start || '22:00',
			end: q.end || '07:00',
			timezone: q.timezone || (q.enabled ? 'UTC' : timezone)
		}
	};
}

export interface BuildResult<T> {
	input: T;
	/** Field key (or "name", "quiet") to message. Empty when valid. */
	errors: Record<string, string>;
}

/**
 * Builds a ChannelInput from form state. existing is the stored channel when
 * editing: a blank secret keeps its stored value, and a secret marked for
 * clearing is sent in clear_secrets (a newly typed value wins over clearing).
 */
export function buildChannelInput(
	form: ChannelForm,
	kind: ChannelKindInfo,
	existing: Channel | null = null
): BuildResult<ChannelInput> {
	const errors: Record<string, string> = {};
	const config: Record<string, unknown> = {};
	const secret: Record<string, string> = {};
	const clear: string[] = [];
	const stored = new Set(existing?.secret_fields ?? []);

	const name = form.name.trim();
	if (!name) errors.name = 'Enter a name.';
	else if (name.length > 100) errors.name = 'At most 100 characters.';

	for (const f of kind.fields) {
		if (f.secret) {
			const typed = (form.secrets[f.key] ?? '').trim();
			if (typed) {
				secret[f.key] = typed;
			} else if (form.clear[f.key] && stored.has(f.key)) {
				clear.push(f.key);
			}
			const willHave = typed !== '' || (stored.has(f.key) && !clear.includes(f.key));
			if (f.required && !willHave) errors[f.key] = 'Required.';
			continue;
		}
		const raw = form.values[f.key];
		switch (f.type) {
			case 'bool':
				config[f.key] = raw === true;
				break;
			case 'int': {
				const s = typeof raw === 'string' ? raw.trim() : '';
				if (s === '') {
					if (f.required) errors[f.key] = 'Required.';
					break;
				}
				const n = parseIntStrict(s);
				if (n === null) errors[f.key] = 'Enter a whole number.';
				else config[f.key] = n;
				break;
			}
			case 'string_list': {
				const list = splitList(typeof raw === 'string' ? raw : '');
				if (list.length) config[f.key] = list;
				else if (f.required) errors[f.key] = 'Required.';
				break;
			}
			default: {
				const s = typeof raw === 'string' ? raw.trim() : '';
				if (s !== '') config[f.key] = s;
				else if (f.required) errors[f.key] = 'Required.';
			}
		}
	}

	let quiet: QuietHours = { enabled: false };
	if (form.quiet.enabled) {
		const re = /^([01]\d|2[0-3]):[0-5]\d$/;
		if (!re.test(form.quiet.start) || !re.test(form.quiet.end)) {
			errors.quiet = 'Enter start and end as HH:MM.';
		} else if (form.quiet.start === form.quiet.end) {
			errors.quiet = 'Start and end must differ.';
		}
		quiet = {
			enabled: true,
			start: form.quiet.start,
			end: form.quiet.end,
			timezone: form.quiet.timezone || 'UTC'
		};
	}

	return {
		input: {
			name,
			kind: form.kind,
			enabled: form.enabled,
			config,
			secret,
			clear_secrets: clear,
			quiet_hours: quiet
		},
		errors
	};
}

/**
 * The full replacement payload for an unchanged channel with a different
 * enabled flag. Stored secrets are kept because no secret value is sent.
 */
export function channelToggleInput(ch: Channel, enabled: boolean): ChannelInput {
	return {
		name: ch.name,
		kind: ch.kind,
		enabled,
		config: { ...(ch.config ?? {}) },
		secret: {},
		clear_secrets: [],
		quiet_hours: ch.quiet_hours ?? { enabled: false }
	};
}

// ---------------------------------------------------------------- rules

export interface EmbedFieldForm {
	name: string;
	value: string;
	inline: boolean;
}

export interface RuleForm {
	name: string;
	trigger: string;
	enabled: boolean;
	bypassQuiet: boolean;
	allServers: boolean;
	serverIds: number[];
	channelIds: number[];
	users: string;
	excludeUsers: string;
	clients: string;
	itemTypes: string[];
	methods: string[];
	outcomes: string[];
	minWatchedMinutes: string;
	minTranscodes: string;
	minSourceHeight: string;
	maxOutputHeight: string;
	minMbps: string;
	daysBefore: string;
	/** Percent; blank uses the server default (90 %). */
	thresholdPercent: string;
	minFreeGib: string;
	holdMinutes: string;
	/** Empty: every agent. */
	agentIds: number[];
	mounts: string;
	gpuMetrics: string[];
	/** Empty: every probe check. */
	checkIds: number[];
	probeStatuses: string[];
	/** °C; blank uses the server default (85 °C). */
	thresholdCelsius: string;
	/** Empty: sensors and GPUs. */
	tempSources: string[];
	sensors: string;
	interfaces: string;
	/** Empty: received and sent. */
	directions: string[];
	/** Blank uses the server default (1 per minute). */
	minErrorsPerMinute: string;
	containers: string;
	thresholdMib: string;
	/** Re-arm only once the value is below the threshold minus this; blank re-arms below the threshold. */
	hysteresis: string;
	/** throughput or ttfb (CDN triggers). */
	cdnMetric: string;
	/** Mbit/s below, or ms above; blank is off. */
	cdnLimit: string;
	/** Worse than the origin by more than this %; blank is off. */
	cdnSlowerPercent: string;
	consecutiveRuns: string;
	/** Seconds; blank uses the trigger's default. */
	cooldown: string;
	escalate: boolean;
	escalateAfter: string;
	escalateChannelIds: number[];
	title: string;
	body: string;
	discordMode: '' | DiscordMode;
	discordContent: string;
	embedTitle: string;
	embedDescription: string;
	embedUrl: string;
	embedFooter: string;
	embedColorOn: boolean;
	embedColor: string;
	embedFields: EmbedFieldForm[];
}

export function newRuleForm(trigger = ''): RuleForm {
	return {
		name: '',
		trigger,
		enabled: true,
		bypassQuiet: false,
		allServers: true,
		serverIds: [],
		channelIds: [],
		users: '',
		excludeUsers: '',
		clients: '',
		itemTypes: [],
		methods: [],
		outcomes: [],
		minWatchedMinutes: '',
		minTranscodes: '',
		minSourceHeight: '',
		maxOutputHeight: '',
		minMbps: '',
		daysBefore: '',
		thresholdPercent: '',
		minFreeGib: '',
		holdMinutes: '',
		agentIds: [],
		mounts: '',
		gpuMetrics: [],
		checkIds: [],
		probeStatuses: [],
		thresholdCelsius: '',
		tempSources: [],
		sensors: '',
		interfaces: '',
		directions: [],
		minErrorsPerMinute: '',
		containers: '',
		thresholdMib: '',
		hysteresis: '',
		cdnMetric: 'throughput',
		cdnLimit: '',
		cdnSlowerPercent: '25',
		consecutiveRuns: '3',
		cooldown: '',
		escalate: false,
		escalateAfter: '15',
		escalateChannelIds: [],
		title: '',
		body: '',
		discordMode: '',
		discordContent: '',
		embedTitle: '',
		embedDescription: '',
		embedUrl: '',
		embedFooter: '',
		embedColorOn: false,
		embedColor: '#3498db',
		embedFields: []
	};
}

const numText = (n: number | undefined) => (n ? String(n) : '');

export function ruleFormFrom(r: Rule): RuleForm {
	const c = r.conditions ?? {};
	const d = r.template?.discord;
	const e = d?.embed;
	const color = e?.color ? (e.color.startsWith('#') ? e.color : `#${e.color}`) : '';
	return {
		name: r.name,
		trigger: r.trigger,
		enabled: r.enabled,
		bypassQuiet: r.bypass_quiet_hours,
		allServers: r.server_ids === null,
		serverIds: [...(r.server_ids ?? [])],
		channelIds: [...(r.channel_ids ?? [])],
		users: (c.users ?? []).join('\n'),
		excludeUsers: (c.exclude_users ?? []).join('\n'),
		clients: (c.clients ?? []).join('\n'),
		itemTypes: [...(c.item_types ?? [])],
		methods: [...(c.methods ?? [])],
		outcomes: [...(c.outcomes ?? [])],
		minWatchedMinutes: numText(c.min_watched_minutes),
		minTranscodes: numText(c.min_transcodes),
		minSourceHeight: numText(c.min_source_height),
		maxOutputHeight: numText(c.max_output_height),
		minMbps: numText(c.min_mbps),
		daysBefore: numText(c.days_before),
		thresholdPercent: numText(c.threshold_percent),
		minFreeGib: numText(c.min_free_gib),
		holdMinutes: numText(c.hold_minutes),
		agentIds: [...(c.agents ?? [])],
		mounts: (c.mounts ?? []).join('\n'),
		gpuMetrics: [...(c.gpu_metrics ?? [])],
		checkIds: [...(c.checks ?? [])],
		probeStatuses: [...(c.probe_statuses ?? [])],
		thresholdCelsius: numText(c.threshold_celsius),
		tempSources: [...(c.temp_sources ?? [])],
		sensors: (c.sensors ?? []).join('\n'),
		interfaces: (c.interfaces ?? []).join('\n'),
		directions: [...(c.directions ?? [])],
		minErrorsPerMinute: numText(c.min_errors_per_minute),
		containers: (c.containers ?? []).join('\n'),
		thresholdMib: numText(c.threshold_mib),
		hysteresis: numText(c.hysteresis),
		cdnMetric: c.cdn_metric || 'throughput',
		cdnLimit: numText(c.cdn_limit),
		cdnSlowerPercent: numText(c.cdn_slower_percent),
		consecutiveRuns: numText(c.consecutive_runs) || '3',
		cooldown: String(r.cooldown_seconds ?? ''),
		escalate: r.escalation !== null,
		escalateAfter: String(r.escalation?.after_minutes ?? 15),
		escalateChannelIds: [...(r.escalation?.channel_ids ?? [])],
		title: r.template?.title ?? '',
		body: r.template?.body ?? '',
		discordMode: d?.mode ?? '',
		discordContent: d?.content ?? '',
		embedTitle: e?.title ?? '',
		embedDescription: e?.description ?? '',
		embedUrl: e?.url ?? '',
		embedFooter: e?.footer ?? '',
		embedColorOn: color !== '',
		embedColor: color.toLowerCase() || '#3498db',
		embedFields: (e?.fields ?? []).map((f) => ({ name: f.name, value: f.value, inline: !!f.inline }))
	};
}

/** The Discord part of the template, or undefined when nothing is customized. */
export function buildDiscordTemplate(form: RuleForm): DiscordTemplate | undefined {
	const embed: EmbedTemplate = {};
	if (form.embedTitle.trim()) embed.title = form.embedTitle;
	if (form.embedDescription.trim()) embed.description = form.embedDescription;
	if (form.embedUrl.trim()) embed.url = form.embedUrl.trim();
	if (form.embedFooter.trim()) embed.footer = form.embedFooter;
	if (form.embedColorOn && form.embedColor) embed.color = form.embedColor;
	const fields = form.embedFields
		.filter((f) => f.name.trim() || f.value.trim())
		.map((f) => ({ name: f.name, value: f.value, inline: f.inline }));
	if (fields.length) embed.fields = fields;

	// The server's default mode is embed.
	const mode = form.discordMode || 'embed';
	const out: DiscordTemplate = {};
	if (form.discordMode) out.mode = form.discordMode;
	if (form.discordContent.trim() && mode !== 'embed') out.content = form.discordContent;
	if (Object.keys(embed).length && mode !== 'text') out.embed = embed;
	return Object.keys(out).length ? out : undefined;
}

/** The template payload. Discord settings are only sent when useDiscord. */
export function buildTemplate(form: RuleForm, useDiscord: boolean): Template {
	const t: Template = {};
	if (form.title.trim()) t.title = form.title;
	if (form.body.trim()) t.body = form.body;
	if (useDiscord) {
		const d = buildDiscordTemplate(form);
		if (d) t.discord = d;
	}
	return t;
}

/**
 * Builds a RuleInput. Only the trigger's own conditions are sent, escalation
 * only where the trigger supports it, and server_ids is null for every server.
 */
export function buildRuleInput(form: RuleForm, trigger: TriggerInfo | null, useDiscord: boolean): BuildResult<RuleInput> {
	const errors: Record<string, string> = {};
	const name = form.name.trim();
	if (!name) errors.name = 'Enter a name.';
	else if (name.length > 100) errors.name = 'At most 100 characters.';
	if (!trigger) errors.trigger = 'Choose a trigger.';
	else if (!trigger.available) errors.trigger = 'This trigger is not available.';
	if (!form.allServers && form.serverIds.length === 0) errors.servers = 'Choose at least one server, or all servers.';
	if (form.channelIds.length === 0) errors.channels = 'Choose at least one channel.';

	const conditions: Conditions = {};
	const allowed = new Set<string>(trigger?.conditions ?? []);
	const list = (key: 'users' | 'exclude_users' | 'clients', text: string) => {
		const v = splitList(text);
		if (allowed.has(key) && v.length) conditions[key] = v;
	};
	list('users', form.users);
	list('exclude_users', form.excludeUsers);
	list('clients', form.clients);
	if (allowed.has('item_types') && form.itemTypes.length) conditions.item_types = [...form.itemTypes];
	if (allowed.has('methods') && form.methods.length) conditions.methods = [...form.methods];
	if (allowed.has('outcomes') && form.outcomes.length) conditions.outcomes = [...form.outcomes];

	const intCond = (
		key:
			| 'min_watched_minutes'
			| 'min_transcodes'
			| 'min_source_height'
			| 'max_output_height'
			| 'days_before'
			| 'hold_minutes',
		text: string,
		min: number,
		max: number
	) => {
		if (!allowed.has(key) || text.trim() === '') return;
		const n = parseIntStrict(text);
		if (n === null || n < min || n > max) errors[key] = `Enter a whole number from ${min} to ${max}.`;
		else if (n !== 0) conditions[key] = n;
	};
	intCond('min_watched_minutes', form.minWatchedMinutes, 0, 100000);
	intCond('min_transcodes', form.minTranscodes, 1, 1000);
	intCond('min_source_height', form.minSourceHeight, 0, 20000);
	intCond('max_output_height', form.maxOutputHeight, 0, 20000);
	intCond('days_before', form.daysBefore, 1, 365);
	intCond('hold_minutes', form.holdMinutes, 0, 1440);
	if (allowed.has('threshold_percent') && form.thresholdPercent.trim() !== '') {
		const n = parseNumber(form.thresholdPercent);
		// Container CPU counts 100 % per core, so it goes past 100.
		const max = trigger?.id === 'container_cpu' ? 10000 : 100;
		if (n === null || n < 1 || n > max) errors.threshold_percent = `Enter a percentage from 1 to ${max}, or leave blank.`;
		else conditions.threshold_percent = n;
	}
	const numCond = (
		key: 'threshold_celsius' | 'min_errors_per_minute' | 'threshold_mib',
		text: string,
		min: number,
		max: number,
		required: boolean,
		unit: string
	) => {
		if (!allowed.has(key)) return;
		if (text.trim() === '') {
			if (required) errors[key] = `Required: enter ${unit} from ${min} to ${max}.`;
			return;
		}
		const n = parseNumber(text);
		if (n === null || n < min || n > max)
			errors[key] = `Enter ${unit} from ${min} to ${max}${required ? '' : ', or leave blank'}.`;
		else conditions[key] = n;
	};
	numCond('threshold_celsius', form.thresholdCelsius, 1, 150, false, '°C');
	numCond('min_errors_per_minute', form.minErrorsPerMinute, 0.01, 1000000, false, 'errors per minute');
	numCond('threshold_mib', form.thresholdMib, 1, 16 * 1024 * 1024, true, 'MiB');
	if (allowed.has('hysteresis') && form.hysteresis.trim() !== '') {
		const n = parseNumber(form.hysteresis);
		if (n === null || n < 0) errors.hysteresis = 'Enter a non-negative number, or leave blank.';
		else if (n !== 0) conditions.hysteresis = n;
	}
	const textList = (key: 'sensors' | 'interfaces' | 'containers', text: string) => {
		const v = splitList(text);
		if (allowed.has(key) && v.length) conditions[key] = v;
	};
	textList('sensors', form.sensors);
	textList('interfaces', form.interfaces);
	textList('containers', form.containers);
	if (allowed.has('temp_sources') && form.tempSources.length) conditions.temp_sources = [...form.tempSources];
	if (allowed.has('directions') && form.directions.length) conditions.directions = [...form.directions];
	if (allowed.has('min_free_gib') && form.minFreeGib.trim() !== '') {
		const n = parseNumber(form.minFreeGib);
		if (n === null || n < 0 || n > 1000000) errors.min_free_gib = 'Enter GiB from 0 to 1000000, or leave blank.';
		else if (n !== 0) conditions.min_free_gib = n;
	}
	if (allowed.has('agents') && form.agentIds.length) conditions.agents = [...form.agentIds];
	if (allowed.has('checks') && form.checkIds.length) conditions.checks = [...form.checkIds];
	if (allowed.has('mounts')) {
		const v = splitList(form.mounts);
		if (v.length) conditions.mounts = v;
	}
	if (allowed.has('gpu_metrics') && form.gpuMetrics.length) conditions.gpu_metrics = [...form.gpuMetrics];
	if (allowed.has('probe_statuses') && form.probeStatuses.length) conditions.probe_statuses = [...form.probeStatuses];
	if (allowed.has('cdn_metric')) {
		conditions.cdn_metric = form.cdnMetric === 'ttfb' ? 'ttfb' : 'throughput';
		const num = (key: 'cdn_limit' | 'cdn_slower_percent', text: string, max: number, what: string) => {
			if (text.trim() === '') return 0;
			const n = parseNumber(text);
			if (n === null || n < 0 || n > max) {
				errors[key] = `Enter ${what} from 0 to ${max}, or leave blank.`;
				return null;
			}
			if (n !== 0) conditions[key] = n;
			return n;
		};
		const limit = num('cdn_limit', form.cdnLimit, 100000, conditions.cdn_metric === 'ttfb' ? 'milliseconds' : 'Mbit/s');
		const pct = num('cdn_slower_percent', form.cdnSlowerPercent, 1000, 'a percentage');
		if (limit === 0 && pct === 0) errors.cdn_limit = 'Set an absolute limit, a percentage worse than the origin, or both.';
		const runs = form.consecutiveRuns.trim() === '' ? 3 : parseIntStrict(form.consecutiveRuns);
		if (runs === null || runs < 1 || runs > 20) errors.consecutive_runs = 'Enter a whole number from 1 to 20.';
		else conditions.consecutive_runs = runs;
	}
	if (allowed.has('min_mbps')) {
		const n = parseNumber(form.minMbps);
		if (form.minMbps.trim() === '') errors.min_mbps = 'Required: enter a threshold in Mbit/s.';
		else if (n === null || n <= 0) errors.min_mbps = 'Enter a positive number.';
		else conditions.min_mbps = n;
	}

	let cooldown: number | null = null;
	if (form.cooldown.trim() !== '') {
		const n = parseIntStrict(form.cooldown);
		if (n === null || n < 0 || n > 604800) errors.cooldown = 'Enter seconds from 0 to 604800, or leave blank.';
		else cooldown = n;
	}

	let escalation: Escalation | null = null;
	if (trigger?.supports_escalation && form.escalate) {
		const n = parseIntStrict(form.escalateAfter);
		if (n === null || n < 1 || n > 1440) errors.escalateAfter = 'Enter minutes from 1 to 1440.';
		if (form.escalateChannelIds.length === 0) errors.escalateChannels = 'Choose at least one escalation channel.';
		escalation = { after_minutes: n ?? 0, channel_ids: [...form.escalateChannelIds] };
	}

	if (form.embedColorOn && !/^#[0-9a-fA-F]{6}$/.test(form.embedColor)) errors.embedColor = 'Use a #RRGGBB colour.';

	return {
		input: {
			name,
			trigger: form.trigger,
			enabled: form.enabled,
			server_ids: form.allServers ? null : [...form.serverIds],
			channel_ids: [...form.channelIds],
			conditions,
			template: buildTemplate(form, useDiscord),
			cooldown_seconds: cooldown,
			bypass_quiet_hours: form.bypassQuiet,
			escalation
		},
		errors
	};
}

/** The full replacement payload for an unchanged rule with a different enabled flag. */
export function ruleToggleInput(r: Rule, enabled: boolean): RuleInput {
	return {
		name: r.name,
		trigger: r.trigger,
		enabled,
		server_ids: r.server_ids === null ? null : [...r.server_ids],
		channel_ids: [...r.channel_ids],
		conditions: { ...r.conditions },
		template: r.template ?? {},
		cooldown_seconds: r.cooldown_seconds,
		bypass_quiet_hours: r.bypass_quiet_hours,
		escalation: r.escalation ? { after_minutes: r.escalation.after_minutes, channel_ids: [...r.escalation.channel_ids] } : null
	};
}

// ---------------------------------------------------------------- misc

/** "5 min", "1 h 30 min", "1 d" for cooldown hints. */
export function formatSeconds(s: number): string {
	if (s <= 0) return 'none';
	const parts: string[] = [];
	const d = Math.floor(s / 86400);
	const h = Math.floor((s % 86400) / 3600);
	const m = Math.floor((s % 3600) / 60);
	const sec = s % 60;
	if (d) parts.push(`${d} d`);
	if (h) parts.push(`${h} h`);
	if (m) parts.push(`${m} min`);
	if (sec) parts.push(`${sec} s`);
	return parts.join(' ');
}

/** IANA time zones for a select: the browser's list plus UTC and extras. */
export function timeZoneOptions(extra: string[] = []): string[] {
	let zones: string[] = [];
	try {
		const intl = Intl as unknown as { supportedValuesOf?: (k: string) => string[] };
		zones = intl.supportedValuesOf?.('timeZone') ?? [];
	} catch {
		zones = [];
	}
	const set = new Set(zones);
	set.add('UTC');
	for (const z of extra) if (z) set.add(z);
	return [...set].sort((a, b) => (a === 'UTC' ? -1 : b === 'UTC' ? 1 : a.localeCompare(b)));
}

export function browserTimeZone(): string {
	try {
		return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
	} catch {
		return 'UTC';
	}
}
