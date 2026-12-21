// Types and pure helpers for automated rules (/api/v1/rules). The editor
// form keeps text for list and number inputs; buildRuleInput turns it into
// the API body and reports field errors.

export type ActionKind = 'notify' | 'message' | 'stop';
export type ParamType = 'int' | 'float' | 'bool' | 'enum' | 'list';

export interface ParamDef {
	key: string;
	label: string;
	type: ParamType;
	description: string;
	unit?: string;
	min?: number;
	max?: number;
	default: unknown;
	options?: { value: string; label: string }[];
}

export interface ConditionDef {
	id: string;
	name: string;
	description: string;
	category: string;
	available: boolean;
	reason?: string;
	subject: string;
	params: ParamDef[];
	filters: string[];
	exceptions: string[];
	actions: ActionKind[];
	supports_hold: boolean;
	observation: boolean;
	replay: '' | 'plays' | 'server_checks';
	replay_note?: string;
	note?: string;
	default_cooldown_seconds: number;
	requires_capability?: string[];
}

export interface ServerSupport {
	id: number;
	name: string;
	provider: string;
	message: boolean;
	message_reason?: string;
	stop: boolean;
	stop_reason?: string;
}

export interface EnforcementSettings {
	allow_messages: boolean;
	allow_stops: boolean;
	updated_at?: number;
	updated_by?: string;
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

export interface Catalog {
	conditions: ConditionDef[];
	servers: ServerSupport[];
	settings: EnforcementSettings;
	max_replay_days: number;
	/** Built-in presets to start a rule from (read-only, notify-only). */
	templates?: RuleTemplate[];
	/** Present for accounts that manage notifications, rules or infrastructure. */
	agents?: InfraTarget[];
	checks?: InfraTarget[];
}

/** A built-in rule preset. It carries no notification channels. */
export interface RuleTemplate {
	id: string;
	name: string;
	category: string;
	description: string;
	notes?: string;
	rule: Partial<RuleInput> & { name: string; condition: string };
}

export interface RuleAction {
	kind: ActionKind;
	channel_ids?: number[];
	bypass_quiet_hours?: boolean;
	header?: string;
	text?: string;
}

export interface RuleFilters {
	server_ids: number[] | null;
	users?: string[];
	clients?: string[];
	devices?: string[];
	libraries?: string[];
	item_types?: string[];
	agent_ids?: number[];
	check_ids?: number[];
}

export interface RuleExceptions {
	users?: string[];
	devices?: string[];
	clients?: string[];
	ip_ranges?: string[];
}

export type ParamValue = number | boolean | string | string[];

export interface AutomatedRule {
	id: number;
	name: string;
	description: string;
	enabled: boolean;
	condition: string;
	params: Record<string, ParamValue>;
	filters: RuleFilters;
	exceptions: RuleExceptions;
	actions: RuleAction[];
	hold_seconds: number;
	cooldown_seconds: number;
	dry_run: boolean;
	enforce: boolean;
	enforce_account_id: number | null;
	enforce_account: string;
	created_at: number;
	updated_at: number;
}

export interface RuleInput {
	name: string;
	description: string;
	enabled: boolean;
	condition: string;
	params: Record<string, ParamValue>;
	filters: RuleFilters;
	exceptions: RuleExceptions;
	actions: RuleAction[];
	hold_seconds: number;
	cooldown_seconds: number;
	dry_run: boolean;
	enforce: boolean;
}

export interface RuleSession {
	server_id: number;
	server_name: string;
	session_id: string;
	play_id?: number;
	user_id: string;
	user: string;
	device: string;
	client: string;
	title: string;
	item_type: string;
	method: string;
	transcode_reasons?: string[];
	state: string;
	bitrate?: number;
	started_at?: string;
}

export type ResultStatus = 'done' | 'queued' | 'would' | 'skipped' | 'failed';

export interface ActionResult {
	kind: ActionKind;
	status: ResultStatus;
	reason?: string;
	target?: string;
	server_id?: number;
	session_id?: string;
}

export interface RuleMatch {
	subject_key: string;
	subject: string;
	server_id?: number;
	value: number;
	threshold: number;
	unit: string;
	summary: string;
	sessions: RuleSession[];
	targets: RuleSession[];
}

export interface TestMatch extends RuleMatch {
	at: string;
	decision?: 'fire' | 'cooldown';
	held_seconds?: number;
	actions: ActionResult[];
}

export interface TestResult {
	mode: 'now' | 'replay';
	from?: string;
	to: string;
	matches: TestMatch[];
	fired: number;
	cooldowns: number;
	truncated: boolean;
	scanned: number;
	notes: string[];
}

export type LogStatus = 'triggered' | 'dry_run' | 'cooldown';

export interface LogEntry {
	id: number;
	ts: number;
	rule_id: number | null;
	rule_name: string;
	condition: string;
	server_id: number | null;
	subject_key: string;
	subject: string;
	status: LogStatus;
	summary: string;
	details: { value: number; threshold: number; unit: string; held_seconds?: number; sessions: RuleSession[] };
	actions: ActionResult[];
}

export const LOG_STATUSES: LogStatus[] = ['triggered', 'dry_run', 'cooldown'];
export const ITEM_TYPES = ['movie', 'episode', 'track', 'audiobook', 'video', 'livetv', 'other'];

export function logStatusLabel(s: string): string {
	return ({ triggered: 'Acted', dry_run: 'Dry run', cooldown: 'Cooldown' } as Record<string, string>)[s] ?? s;
}

export function resultLabel(s: string): string {
	return (
		({ done: 'Done', queued: 'Queued', would: 'Would run', skipped: 'Skipped', failed: 'Failed' } as Record<string, string>)[s] ?? s
	);
}

export function actionLabel(k: string): string {
	return ({ notify: 'Notify', message: 'Message the viewer', stop: 'Stop the stream' } as Record<string, string>)[k] ?? k;
}

export function isEnforcement(k: ActionKind): boolean {
	return k === 'message' || k === 'stop';
}

// ---------------------------------------------------------------- form

export interface RuleForm {
	name: string;
	description: string;
	enabled: boolean;
	condition: string;
	/** Numbers and lists as typed; booleans and enums as values. */
	params: Record<string, string | boolean>;
	allServers: boolean;
	serverIds: number[];
	users: string;
	clients: string;
	devices: string;
	libraries: string[];
	itemTypes: string[];
	/** Empty: every agent / probe check. */
	agentIds: number[];
	checkIds: number[];
	exUsers: string;
	exDevices: string;
	exClients: string;
	exIpRanges: string;
	notify: boolean;
	channelIds: number[];
	bypassQuiet: boolean;
	message: boolean;
	messageHeader: string;
	messageText: string;
	stop: boolean;
	stopText: string;
	/** Minutes, as typed. */
	holdMinutes: string;
	cooldownMinutes: string;
	dryRun: boolean;
	enforce: boolean;
}

export function splitList(s: string): string[] {
	return s
		.split(/[\n,]/)
		.map((x) => x.trim())
		.filter((x) => x !== '');
}

function joinList(list: string[] | undefined): string {
	return (list ?? []).join('\n');
}

function minutesText(seconds: number): string {
	const m = seconds / 60;
	return String(Math.round(m * 100) / 100);
}

function paramFormValue(p: ParamDef, v: unknown): string | boolean {
	switch (p.type) {
		case 'bool':
			return v === true;
		case 'list':
			return Array.isArray(v) ? (v as string[]).join('\n') : '';
		case 'enum':
			return typeof v === 'string' ? v : String(p.default ?? p.options?.[0]?.value ?? '');
		default:
			return v === undefined || v === null ? '' : String(v);
	}
}

export function defaultParams(cond: ConditionDef | null): Record<string, string | boolean> {
	const out: Record<string, string | boolean> = {};
	for (const p of cond?.params ?? []) out[p.key] = paramFormValue(p, p.default);
	return out;
}

/** A new rule: dry-run on, enforcement off, the condition's defaults. */
export function newRuleForm(cond: ConditionDef | null = null): RuleForm {
	return {
		name: '',
		description: '',
		enabled: true,
		condition: cond?.id ?? '',
		params: defaultParams(cond),
		allServers: true,
		serverIds: [],
		users: '',
		clients: '',
		devices: '',
		libraries: [],
		itemTypes: [],
		agentIds: [],
		checkIds: [],
		exUsers: '',
		exDevices: '',
		exClients: '',
		exIpRanges: '',
		notify: true,
		channelIds: [],
		bypassQuiet: false,
		message: false,
		messageHeader: '',
		messageText: '',
		stop: false,
		stopText: '',
		holdMinutes: '0',
		cooldownMinutes: minutesText(cond?.default_cooldown_seconds ?? 900),
		dryRun: true,
		enforce: false
	};
}

/** Switches the condition, resetting parameters and dropping what no longer applies. */
export function changeCondition(form: RuleForm, cond: ConditionDef): RuleForm {
	const next: RuleForm = { ...form, condition: cond.id, params: defaultParams(cond) };
	next.cooldownMinutes = minutesText(cond.default_cooldown_seconds);
	if (!cond.supports_hold) next.holdMinutes = '0';
	if (!cond.actions.includes('message')) next.message = false;
	if (!cond.actions.includes('stop')) next.stop = false;
	if (!next.message && !next.stop) next.enforce = false;
	return next;
}

export function ruleFormFrom(r: AutomatedRule, cond: ConditionDef | null): RuleForm {
	const f = newRuleForm(cond);
	const notify = r.actions.find((a) => a.kind === 'notify');
	const message = r.actions.find((a) => a.kind === 'message');
	const stop = r.actions.find((a) => a.kind === 'stop');
	const params: Record<string, string | boolean> = { ...f.params };
	for (const p of cond?.params ?? []) {
		if (p.key in r.params) params[p.key] = paramFormValue(p, r.params[p.key]);
	}
	return {
		...f,
		name: r.name,
		description: r.description,
		enabled: r.enabled,
		condition: r.condition,
		params,
		allServers: r.filters.server_ids === null,
		serverIds: r.filters.server_ids ?? [],
		users: joinList(r.filters.users),
		clients: joinList(r.filters.clients),
		devices: joinList(r.filters.devices),
		libraries: r.filters.libraries ?? [],
		itemTypes: r.filters.item_types ?? [],
		agentIds: r.filters.agent_ids ?? [],
		checkIds: r.filters.check_ids ?? [],
		exUsers: joinList(r.exceptions.users),
		exDevices: joinList(r.exceptions.devices),
		exClients: joinList(r.exceptions.clients),
		exIpRanges: joinList(r.exceptions.ip_ranges),
		notify: !!notify,
		channelIds: notify?.channel_ids ?? [],
		bypassQuiet: !!notify?.bypass_quiet_hours,
		message: !!message,
		messageHeader: message?.header ?? '',
		messageText: message?.text ?? '',
		stop: !!stop,
		stopText: stop?.text ?? '',
		holdMinutes: minutesText(r.hold_seconds),
		cooldownMinutes: minutesText(r.cooldown_seconds),
		dryRun: r.dry_run,
		enforce: r.enforce
	};
}

/**
 * A form pre-filled from a template. Dry run stays on, enforcement stays off
 * and no channel is chosen: the administrator picks those before saving.
 */
export function ruleFormFromTemplate(t: RuleTemplate, cond: ConditionDef | null): RuleForm {
	const r = t.rule;
	const stored: AutomatedRule = {
		id: 0,
		name: r.name,
		description: r.description ?? t.description,
		enabled: true,
		condition: r.condition,
		params: r.params ?? {},
		filters: { server_ids: null, ...(r.filters ?? {}) },
		exceptions: r.exceptions ?? {},
		actions: r.actions ?? [{ kind: 'notify' }],
		hold_seconds: r.hold_seconds ?? 0,
		cooldown_seconds: r.cooldown_seconds ?? cond?.default_cooldown_seconds ?? 900,
		dry_run: true,
		enforce: false,
		enforce_account_id: null,
		enforce_account: '',
		created_at: 0,
		updated_at: 0
	};
	return ruleFormFrom(stored, cond);
}

/** The stored rule as an input, with enabled changed (for the list toggle). */
export function ruleToggleInput(r: AutomatedRule, enabled: boolean): RuleInput {
	return {
		name: r.name,
		description: r.description,
		enabled,
		condition: r.condition,
		params: r.params,
		filters: r.filters,
		exceptions: r.exceptions,
		actions: r.actions,
		hold_seconds: r.hold_seconds,
		cooldown_seconds: r.cooldown_seconds,
		dry_run: r.dry_run,
		enforce: r.enforce
	};
}

const IP_RANGE = /^[0-9a-fA-F:.]+(\/\d{1,3})?$/;

function nonEmpty<T>(list: T[]): T[] | undefined {
	return list.length ? list : undefined;
}

export interface BuildResult {
	input: RuleInput;
	errors: Record<string, string>;
}

/** Converts the form into an API body, with field errors keyed by field. */
export function buildRuleInput(form: RuleForm, cond: ConditionDef | null): BuildResult {
	const errors: Record<string, string> = {};
	const name = form.name.trim();
	if (!name) errors.name = 'Give the rule a name.';
	else if (name.length > 100) errors.name = 'At most 100 characters.';
	if (form.description.length > 500) errors.description = 'At most 500 characters.';
	if (!cond) errors.condition = 'Choose a condition.';
	else if (!cond.available) errors.condition = cond.reason || 'This condition is not available.';

	const params: Record<string, ParamValue> = {};
	for (const p of cond?.params ?? []) {
		const raw = form.params[p.key];
		const key = `param.${p.key}`;
		switch (p.type) {
			case 'bool':
				params[p.key] = raw === true;
				break;
			case 'enum':
				params[p.key] = String(raw ?? p.default ?? '');
				break;
			case 'list':
				params[p.key] = splitList(String(raw ?? ''));
				break;
			default: {
				const text = String(raw ?? '').trim();
				const n = Number(text);
				if (text === '' || !Number.isFinite(n)) {
					errors[key] = `${p.label} must be a number.`;
				} else if (p.type === 'int' && !Number.isInteger(n)) {
					errors[key] = `${p.label} must be a whole number.`;
				} else if ((p.min !== undefined && n < p.min) || (p.max !== undefined && p.max !== 0 && n > p.max)) {
					errors[key] = `${p.label} must be between ${p.min ?? 0} and ${p.max}.`;
				} else {
					params[p.key] = n;
				}
			}
		}
	}

	const applies = (k: string) => cond?.filters.includes(k) ?? false;
	const excepts = (k: string) => cond?.exceptions.includes(k) ?? false;
	const filters: RuleFilters = { server_ids: form.allServers ? null : form.serverIds };
	if (!form.allServers && form.serverIds.length === 0) errors.servers = 'Choose at least one server, or all servers.';
	if (applies('users')) filters.users = nonEmpty(splitList(form.users));
	if (applies('clients')) filters.clients = nonEmpty(splitList(form.clients));
	if (applies('devices')) filters.devices = nonEmpty(splitList(form.devices));
	if (applies('libraries')) filters.libraries = nonEmpty(form.libraries);
	if (applies('item_types')) filters.item_types = nonEmpty(form.itemTypes);
	if (applies('agent_ids')) filters.agent_ids = nonEmpty(form.agentIds);
	if (applies('check_ids')) filters.check_ids = nonEmpty(form.checkIds);

	const exceptions: RuleExceptions = {};
	if (excepts('users')) exceptions.users = nonEmpty(splitList(form.exUsers));
	if (excepts('devices')) exceptions.devices = nonEmpty(splitList(form.exDevices));
	if (excepts('clients')) exceptions.clients = nonEmpty(splitList(form.exClients));
	if (excepts('ip_ranges')) {
		const ranges = splitList(form.exIpRanges);
		const bad = ranges.find((r) => !IP_RANGE.test(r));
		if (bad) errors.exIpRanges = `“${bad}” is not an IP address or CIDR range.`;
		exceptions.ip_ranges = nonEmpty(ranges);
	}

	const actions: RuleAction[] = [];
	const allowed = cond?.actions ?? [];
	if (form.notify && allowed.includes('notify')) {
		if (form.channelIds.length === 0) errors.channels = 'Choose at least one channel.';
		actions.push({ kind: 'notify', channel_ids: form.channelIds, bypass_quiet_hours: form.bypassQuiet || undefined });
	}
	if (form.message && allowed.includes('message')) {
		const text = form.messageText.trim();
		if (!text) errors.messageText = 'Write the message the viewer sees.';
		else if (text.length > 500) errors.messageText = 'At most 500 characters.';
		if (form.messageHeader.length > 100) errors.messageHeader = 'At most 100 characters.';
		actions.push({ kind: 'message', header: form.messageHeader.trim() || undefined, text });
	}
	if (form.stop && allowed.includes('stop')) {
		if (form.stopText.length > 500) errors.stopText = 'At most 500 characters.';
		actions.push({ kind: 'stop', text: form.stopText.trim() || undefined });
	}
	if (actions.length === 0) errors.actions = 'Choose at least one action.';
	const hasEnforcement = actions.some((a) => isEnforcement(a.kind));
	if (form.enforce && !hasEnforcement) errors.enforce = 'Enforcement only applies to rules that message viewers or stop streams.';

	const minutes = (text: string, key: string, max: number): number => {
		const n = Number(text.trim() || '0');
		if (!Number.isFinite(n) || n < 0 || n * 60 > max) {
			errors[key] = `Enter 0 to ${max / 60} minutes.`;
			return 0;
		}
		return Math.round(n * 60);
	};
	const hold = cond?.supports_hold ? minutes(form.holdMinutes, 'hold', 86400) : 0;
	const cooldown = minutes(form.cooldownMinutes, 'cooldown', 7 * 86400);

	return {
		input: {
			name,
			description: form.description.trim(),
			enabled: form.enabled,
			condition: form.condition,
			params,
			filters,
			exceptions,
			actions,
			hold_seconds: hold,
			cooldown_seconds: cooldown,
			dry_run: form.dryRun,
			enforce: form.enforce && hasEnforcement
		},
		errors
	};
}

// ---------------------------------------------------------------- action availability

export interface Availability {
	/** The action can be chosen. */
	allowed: boolean;
	/** Why it cannot be chosen. */
	reason: string;
	/** Servers in scope that cannot run it (shown as a warning). */
	unsupported: { name: string; reason: string }[];
}

/**
 * Whether an action can be chosen for a condition, given the servers the
 * rule covers. Provider-specific actions are only offered where at least
 * one covered server supports them.
 */
export function actionAvailability(
	kind: ActionKind,
	cond: ConditionDef | null,
	servers: ServerSupport[],
	serverIds: number[] | null
): Availability {
	const none: Availability = { allowed: false, reason: '', unsupported: [] };
	if (!cond) return { ...none, reason: 'Choose a condition first.' };
	if (!cond.actions.includes(kind)) {
		if (cond.observation && isEnforcement(kind)) {
			return { ...none, reason: 'This condition is an observation for review. It can only notify, never act on viewers.' };
		}
		return { ...none, reason: `Not available for “${cond.name}”.` };
	}
	if (!isEnforcement(kind)) return { allowed: true, reason: '', unsupported: [] };
	const covered = serverIds === null ? servers : servers.filter((s) => serverIds.includes(s.id));
	if (servers.length === 0) return { ...none, reason: 'No enabled server is visible to your account.' };
	if (covered.length === 0) return { ...none, reason: 'No server is selected.' };
	const unsupported = covered
		.filter((s) => !(kind === 'stop' ? s.stop : s.message))
		.map((s) => ({ name: s.name, reason: (kind === 'stop' ? s.stop_reason : s.message_reason) ?? 'not supported' }));
	if (unsupported.length === covered.length) {
		return {
			allowed: false,
			reason:
				covered.length === 1
					? `${unsupported[0].name}: ${unsupported[0].reason}.`
					: 'None of the selected servers supports this action.',
			unsupported
		};
	}
	return { allowed: true, reason: '', unsupported };
}

/** Plain-language state of a rule, for the list. */
export function ruleMode(r: Pick<AutomatedRule, 'enabled' | 'dry_run' | 'enforce' | 'actions'>, s: EnforcementSettings | null): {
	label: string;
	tone: 'muted' | 'info' | 'ok' | 'warn';
} {
	if (!r.enabled) return { label: 'Off', tone: 'muted' };
	if (r.dry_run) return { label: 'Dry run', tone: 'info' };
	const enforcing = r.enforce && r.actions.some((a) => isEnforcement(a.kind));
	if (!enforcing) return { label: 'Live', tone: 'ok' };
	const stops = r.actions.some((a) => a.kind === 'stop');
	const messages = r.actions.some((a) => a.kind === 'message');
	const allowedSome = !!s && ((stops && s.allow_stops) || (messages && s.allow_messages));
	return !allowedSome ? { label: 'Live, enforcement off globally', tone: 'ok' } : { label: 'Live, enforcing', tone: 'warn' };
}

export function formatParam(p: ParamDef, v: ParamValue | undefined): string {
	if (v === undefined) return '';
	if (p.type === 'bool') return v ? 'yes' : 'no';
	if (p.type === 'enum') return p.options?.find((o) => o.value === v)?.label ?? String(v);
	if (p.type === 'list') return Array.isArray(v) && v.length ? v.join(', ') : 'any';
	// "Maximum streams 2", not "maximum streams 2 streams".
	const unit = p.unit && !p.label.toLowerCase().includes(p.unit.toLowerCase()) ? ' ' + p.unit : '';
	return `${v}${unit}`;
}

/** One-line description of a rule's condition and thresholds. */
export function conditionSummary(r: AutomatedRule, cond: ConditionDef | null): string {
	if (!cond) return r.condition;
	const parts = cond.params
		.filter((p) => p.type === 'int' || p.type === 'float' || p.type === 'enum')
		.map((p) => `${p.label.toLowerCase()} ${formatParam(p, r.params[p.key])}`);
	return parts.length ? `${cond.name}: ${parts.join(', ')}` : cond.name;
}
