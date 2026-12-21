// Scheduled reports: API types, the editor form model and pure helpers.
// Unit-tested in reports.test.ts.

import { browserTimeZone } from './notifications.ts';

export type Frequency = 'daily' | 'weekly' | 'monthly';
export type RangeKind = 'previous_day' | 'previous_week' | 'previous_month';
export type DownloadFormat = 'html' | 'csv' | 'json';
export type RunStatus = 'running' | 'sent' | 'partial' | 'failed' | 'skipped';

export interface SectionInfo {
	id: string;
	name: string;
	description: string;
	note?: string;
}

export interface Catalog {
	sections: SectionInfo[];
	frequencies: Frequency[];
	ranges: RangeKind[];
	limits: { max_reports: number; top_n_min: number; top_n_max: number; channels_max: number };
}

export interface Schedule {
	frequency: Frequency;
	/** "HH:MM" in the schedule's time zone. */
	time: string;
	/** ISO weekday, 1 = Monday … 7 = Sunday (weekly only). */
	weekday?: number;
	/** 1–28 (monthly only). */
	day_of_month?: number;
	timezone: string;
}

export interface Branding {
	title: string;
	footer: string;
	show_logo: boolean;
	/** Posters next to movies and series in Recently added (needs inline-image support, such as email). */
	show_posters: boolean;
}

export interface ChannelRef {
	id: number;
	name: string;
	kind: string;
	enabled: boolean;
}

export interface DeliveryResult {
	channel_id: number;
	channel_name: string;
	channel_kind: string;
	ok: boolean;
	status: string;
	attempts: number;
	error?: string;
	delivery_id?: number;
}

export interface ReportRun {
	id: number;
	report_id: number;
	trigger: 'schedule' | 'manual';
	status: RunStatus;
	scheduled_at: number | null;
	started_at: number;
	finished_at: number | null;
	duration_ms: number | null;
	range_from: number;
	range_to: number;
	timezone: string;
	error: string;
	deliveries: DeliveryResult[];
	actor: string;
}

export interface Report {
	id: number;
	name: string;
	enabled: boolean;
	sections: string[];
	/** null means every server, including ones added later. */
	server_ids: number[] | null;
	schedule: Schedule;
	range: RangeKind;
	top_n: number;
	branding: Branding;
	channel_ids: number[];
	channels: ChannelRef[];
	next_run_at: number | null;
	last_run_at: number | null;
	last_run: ReportRun | null;
	created_at: number;
	updated_at: number;
}

export interface ReportInput {
	name: string;
	enabled: boolean;
	sections: string[];
	server_ids: number[] | null;
	schedule: Schedule;
	range: RangeKind | '';
	top_n: number;
	branding: Branding;
	channel_ids: number[];
}

export interface PreviewResult {
	html: string;
	text: string;
	lead: string;
	fields: { name: string; value: string; inline?: boolean }[];
	data: { period: { from: string; to: string; timezone: string; label: string } } & Record<string, unknown>;
	notice: string;
}

export const LIMITS = {
	name: 100,
	title: 120,
	footer: 500,
	topNMin: 3,
	topNMax: 25,
	topNDefault: 10,
	channels: 20
} as const;

export const WEEKDAYS = ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday', 'Sunday'];

export const FREQUENCY_LABELS: Record<Frequency, string> = {
	daily: 'Daily',
	weekly: 'Weekly',
	monthly: 'Monthly'
};

export const RANGE_LABELS: Record<RangeKind, string> = {
	previous_day: 'Previous day',
	previous_week: 'Previous week (Monday to Sunday)',
	previous_month: 'Previous calendar month'
};

/** The range a frequency covers when the form leaves it on "match". */
export function defaultRange(f: Frequency): RangeKind {
	return f === 'weekly' ? 'previous_week' : f === 'monthly' ? 'previous_month' : 'previous_day';
}

/** Default sections for a new report: the ones every server has data for. */
export const DEFAULT_SECTIONS = ['summary', 'trend', 'top_movies', 'top_shows', 'top_users'];

export interface ReportForm {
	name: string;
	enabled: boolean;
	sections: string[];
	allServers: boolean;
	serverIds: number[];
	frequency: Frequency;
	time: string;
	weekday: number;
	dayOfMonth: number;
	timezone: string;
	/** '' follows the frequency. */
	range: RangeKind | '';
	topN: string;
	title: string;
	footer: string;
	showLogo: boolean;
	showPosters: boolean;
	channelIds: number[];
}

export function newReportForm(timezone = browserTimeZone()): ReportForm {
	return {
		name: '',
		enabled: true,
		sections: [...DEFAULT_SECTIONS],
		allServers: true,
		serverIds: [],
		frequency: 'weekly',
		time: '08:00',
		weekday: 1,
		dayOfMonth: 1,
		timezone: timezone || 'UTC',
		range: '',
		topN: String(LIMITS.topNDefault),
		title: '',
		footer: '',
		showLogo: true,
		showPosters: false,
		channelIds: []
	};
}

/**
 * The "What's new" newsletter: a weekly list of what was added to the
 * libraries, with posters. Pick channels and save.
 */
export function newsletterForm(timezone = browserTimeZone()): ReportForm {
	return {
		...newReportForm(timezone),
		name: "What's new",
		sections: ['recently_added'],
		frequency: 'weekly',
		weekday: 5,
		time: '17:00',
		title: "What's new on the server",
		showPosters: true
	};
}

export function reportFormFrom(r: Report): ReportForm {
	const s = r.schedule;
	return {
		name: r.name,
		enabled: r.enabled,
		sections: [...r.sections],
		allServers: r.server_ids === null,
		serverIds: r.server_ids ? [...r.server_ids] : [],
		frequency: s.frequency,
		time: s.time,
		weekday: s.weekday || 1,
		dayOfMonth: s.day_of_month || 1,
		timezone: s.timezone,
		range: r.range === defaultRange(s.frequency) ? '' : r.range,
		topN: String(r.top_n),
		title: r.branding.title,
		footer: r.branding.footer,
		showLogo: r.branding.show_logo,
		showPosters: r.branding.show_posters ?? false,
		channelIds: [...r.channel_ids]
	};
}

const CLOCK = /^([01]\d|2[0-3]):[0-5]\d$/;
const CONTROL = /[\u0000-\u0008\u000b-\u001f\u007f]/;

function length(s: string): number {
	return [...s].length;
}

/**
 * Validates the form and builds the API input. Errors are keyed by field.
 * `preview` relaxes the rules that only matter for saving (name, channels).
 */
export function buildReportInput(
	f: ReportForm,
	opts: { preview?: boolean } = {}
): { input: ReportInput; errors: Record<string, string> } {
	const errors: Record<string, string> = {};
	const name = f.name.trim();
	if (!opts.preview && !name) errors.name = 'Enter a name.';
	else if (length(name) > LIMITS.name) errors.name = `At most ${LIMITS.name} characters.`;
	else if (CONTROL.test(name) || name.includes('\n')) errors.name = 'Remove line breaks and control characters.';

	if (f.sections.length === 0) errors.sections = 'Choose at least one section.';
	if (!f.allServers && f.serverIds.length === 0) errors.servers = 'Choose at least one server, or all servers.';
	if (!CLOCK.test(f.time)) errors.time = 'Use a 24-hour HH:MM time.';
	if (f.frequency === 'weekly' && !(f.weekday >= 1 && f.weekday <= 7)) errors.weekday = 'Choose a day.';
	if (f.frequency === 'monthly' && !(Number.isInteger(f.dayOfMonth) && f.dayOfMonth >= 1 && f.dayOfMonth <= 28)) {
		errors.dayOfMonth = 'Choose a day between 1 and 28.';
	}
	if (!f.timezone.trim()) errors.timezone = 'Choose a time zone.';

	const topRaw = f.topN.trim();
	const topN = topRaw === '' ? LIMITS.topNDefault : Number(topRaw);
	if (!Number.isInteger(topN) || topN < LIMITS.topNMin || topN > LIMITS.topNMax) {
		errors.topN = `Use a whole number from ${LIMITS.topNMin} to ${LIMITS.topNMax}.`;
	}

	const title = f.title.trim();
	if (length(title) > LIMITS.title) errors.title = `At most ${LIMITS.title} characters.`;
	else if (CONTROL.test(title) || title.includes('\n')) errors.title = 'Remove line breaks and control characters.';
	const footer = f.footer.replace(/\r\n/g, '\n').trim();
	if (length(footer) > LIMITS.footer) errors.footer = `At most ${LIMITS.footer} characters.`;
	else if (CONTROL.test(footer)) errors.footer = 'Remove control characters.';

	if (!opts.preview) {
		if (f.channelIds.length > LIMITS.channels) errors.channels = `At most ${LIMITS.channels} channels.`;
		else if (f.enabled && f.channelIds.length === 0) {
			errors.channels = 'Choose at least one channel, or turn the schedule off.';
		}
	}

	const schedule: Schedule = { frequency: f.frequency, time: f.time, timezone: f.timezone.trim() };
	if (f.frequency === 'weekly') schedule.weekday = f.weekday;
	if (f.frequency === 'monthly') schedule.day_of_month = f.dayOfMonth;

	return {
		input: {
			name: opts.preview && !name ? 'Preview' : name,
			enabled: opts.preview ? false : f.enabled,
			sections: [...f.sections],
			server_ids: f.allServers ? null : [...f.serverIds],
			schedule,
			range: f.range,
			top_n: Number.isInteger(topN) ? topN : LIMITS.topNDefault,
			branding: { title, footer, show_logo: f.showLogo, show_posters: f.showPosters && f.sections.includes('recently_added') },
			channel_ids: opts.preview ? [] : [...f.channelIds]
		},
		errors
	};
}

/** Keeps `sections` in catalog order so the report reads the same way as the editor. */
export function orderSections(selected: string[], catalog: SectionInfo[]): string[] {
	const set = new Set(selected);
	return catalog.map((s) => s.id).filter((id) => set.has(id));
}

function ordinal(n: number): string {
	const v = n % 100;
	if (v >= 11 && v <= 13) return `${n}th`;
	return `${n}${['th', 'st', 'nd', 'rd'][n % 10] ?? 'th'}`;
}

/** "Every Monday at 08:00 (Europe/Berlin)". */
export function describeSchedule(s: Schedule): string {
	const at = `at ${s.time} (${s.timezone})`;
	switch (s.frequency) {
		case 'weekly':
			return `Every ${WEEKDAYS[(s.weekday || 1) - 1]} ${at}`;
		case 'monthly':
			return `Monthly on the ${ordinal(s.day_of_month || 1)} ${at}`;
		default:
			return `Daily ${at}`;
	}
}

export function rangeLabel(r: RangeKind): string {
	return RANGE_LABELS[r] ?? r;
}

/** Mid-sentence form: "covers the previous week (Monday to Sunday)". */
export function rangePhrase(r: RangeKind): string {
	const l = RANGE_LABELS[r];
	return l ? `the ${l.charAt(0).toLowerCase()}${l.slice(1)}` : r;
}

/** Run duration: "850 ms", "12s", "1m". */
export function formatRunDuration(ms: number): string {
	if (ms < 1000) return `${ms} ms`;
	if (ms < 60_000) return `${(ms / 1000).toFixed(1)} s`;
	return `${Math.round(ms / 60_000)} min`;
}

export const RUN_STATUS: Record<RunStatus, { label: string; tone: 'ok' | 'warn' | 'bad' | 'info' | 'muted' }> = {
	running: { label: 'Running', tone: 'info' },
	sent: { label: 'Sent', tone: 'ok' },
	partial: { label: 'Partly sent', tone: 'warn' },
	failed: { label: 'Failed', tone: 'bad' },
	skipped: { label: 'Skipped', tone: 'muted' }
};

export function runStatusLabel(s: string): string {
	return RUN_STATUS[s as RunStatus]?.label ?? s;
}

export function runTriggerLabel(r: Pick<ReportRun, 'trigger' | 'actor'>): string {
	if (r.trigger === 'manual') return r.actor ? `Sent by ${r.actor}` : 'Sent manually';
	return 'Scheduled';
}

/** Download URL for the current period, or for a past run's period. */
export function downloadUrl(reportId: number, format: DownloadFormat, runId?: number): string {
	const q = new URLSearchParams({ format });
	if (runId) q.set('run_id', String(runId));
	return `/api/v1/reports/${reportId}/download?${q}`;
}

/** Toast text for a "send now" result. */
export function sendSummary(run: Pick<ReportRun, 'status' | 'deliveries' | 'error'>): {
	text: string;
	kind: 'ok' | 'bad' | 'info';
} {
	const total = run.deliveries.length;
	const ok = run.deliveries.filter((d) => d.ok).length;
	switch (run.status) {
		case 'sent':
			return { text: `Report sent to ${ok === 1 ? '1 channel' : `${ok} channels`}.`, kind: 'ok' };
		case 'partial':
			return { text: `Report sent to ${ok} of ${total} channels. See the run history for errors.`, kind: 'info' };
		default:
			return { text: run.error ? `Report not sent: ${run.error}` : 'Report not sent.', kind: 'bad' };
	}
}

/** A run's period in its own time zone: "1 Dec 2026 – 7 Dec 2026" (`to` is exclusive). */
export function formatPeriod(from: number, to: number, timeZone: string, locale?: string): string {
	const opts: Intl.DateTimeFormatOptions = { day: 'numeric', month: 'short', year: 'numeric' };
	let fmt: Intl.DateTimeFormat;
	try {
		fmt = new Intl.DateTimeFormat(locale, { ...opts, timeZone });
	} catch {
		fmt = new Intl.DateTimeFormat(locale, { ...opts, timeZone: 'UTC' });
	}
	const a = fmt.format(from);
	const b = fmt.format(Math.max(from, to - 1));
	return a === b ? a : `${a} – ${b}`;
}
