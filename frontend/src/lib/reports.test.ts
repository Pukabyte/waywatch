import { describe, expect, it } from 'vitest';
import {
	buildReportInput,
	describeSchedule,
	downloadUrl,
	formatPeriod,
	formatRunDuration,
	rangePhrase,
	newReportForm,
	newsletterForm,
	orderSections,
	reportFormFrom,
	runTriggerLabel,
	sendSummary,
	type DeliveryResult,
	type Report
} from './reports.ts';

const report: Report = {
	id: 7,
	name: 'Weekly',
	enabled: true,
	sections: ['summary', 'top_movies'],
	server_ids: [2],
	schedule: { frequency: 'monthly', time: '07:30', day_of_month: 3, timezone: 'Europe/Berlin' },
	range: 'previous_week',
	top_n: 5,
	branding: { title: 'Home', footer: 'Thanks', show_logo: false, show_posters: false },
	channel_ids: [4],
	channels: [{ id: 4, name: 'Mail', kind: 'email', enabled: true }],
	next_run_at: null,
	last_run_at: null,
	last_run: null,
	created_at: 0,
	updated_at: 0
};

function delivery(ok: boolean): DeliveryResult {
	return { channel_id: 1, channel_name: 'x', channel_kind: 'webhook', ok, status: ok ? 'sent' : 'failed', attempts: 1 };
}

describe('newsletter preset', () => {
	it('is a weekly recently-added list with posters', () => {
		const f = newsletterForm('Europe/Berlin');
		f.channelIds = [2];
		const { input, errors } = buildReportInput(f);
		expect(errors).toEqual({});
		expect(input.sections).toEqual(['recently_added']);
		expect(input.schedule).toEqual({ frequency: 'weekly', time: '17:00', weekday: 5, timezone: 'Europe/Berlin' });
		expect(input.branding.show_posters).toBe(true);
	});

	it('drops posters when the section is removed', () => {
		const f = newsletterForm('UTC');
		f.channelIds = [2];
		f.sections = ['summary'];
		expect(buildReportInput(f).input.branding.show_posters).toBe(false);
	});
});

describe('report form', () => {
	it('builds input for a new weekly report', () => {
		const f = newReportForm('America/Chicago');
		f.name = '  Weekly digest ';
		f.channelIds = [3];
		const { input, errors } = buildReportInput(f);
		expect(errors).toEqual({});
		expect(input.name).toBe('Weekly digest');
		expect(input.server_ids).toBeNull();
		expect(input.schedule).toEqual({ frequency: 'weekly', time: '08:00', weekday: 1, timezone: 'America/Chicago' });
		expect(input.range).toBe('');
		expect(input.top_n).toBe(10);
		expect(input.branding).toEqual({ title: '', footer: '', show_logo: true, show_posters: false });
	});

	it('round-trips an existing report and keeps an explicit range', () => {
		const f = reportFormFrom(report);
		expect(f.allServers).toBe(false);
		expect(f.range).toBe('previous_week');
		const { input, errors } = buildReportInput(f);
		expect(errors).toEqual({});
		expect(input.schedule).toEqual({ frequency: 'monthly', time: '07:30', day_of_month: 3, timezone: 'Europe/Berlin' });
		expect(input.server_ids).toEqual([2]);
		expect(input.range).toBe('previous_week');
		expect(input.top_n).toBe(5);
		expect(input.channel_ids).toEqual([4]);
	});

	it('maps the default range back to "follow the frequency"', () => {
		expect(reportFormFrom({ ...report, range: 'previous_month' }).range).toBe('');
	});

	it('reports field errors', () => {
		const f = newReportForm('UTC');
		f.sections = [];
		f.allServers = false;
		f.time = '24:00';
		f.topN = '30';
		f.title = 'a\nb';
		f.frequency = 'monthly';
		f.dayOfMonth = 31;
		const { errors } = buildReportInput(f);
		expect(Object.keys(errors).sort()).toEqual(
			['channels', 'dayOfMonth', 'name', 'sections', 'servers', 'time', 'title', 'topN'].sort()
		);
	});

	it('allows a disabled report without channels', () => {
		const f = newReportForm('UTC');
		f.name = 'Draft';
		f.enabled = false;
		expect(buildReportInput(f).errors).toEqual({});
	});

	it('relaxes name and channel rules for previews and never sends', () => {
		const f = newReportForm('UTC');
		f.channelIds = [1];
		const { input, errors } = buildReportInput(f, { preview: true });
		expect(errors).toEqual({});
		expect(input.name).toBe('Preview');
		expect(input.enabled).toBe(false);
		expect(input.channel_ids).toEqual([]);
	});

	it('counts characters, not UTF-16 units', () => {
		const f = newReportForm('UTC');
		f.name = 'x';
		f.enabled = false;
		f.title = '🎬'.repeat(120);
		expect(buildReportInput(f).errors.title).toBeUndefined();
		f.title += '🎬';
		expect(buildReportInput(f).errors.title).toBeDefined();
	});
});

describe('report helpers', () => {
	it('describes schedules', () => {
		expect(describeSchedule({ frequency: 'daily', time: '06:00', timezone: 'UTC' })).toBe('Daily at 06:00 (UTC)');
		expect(describeSchedule({ frequency: 'weekly', time: '08:00', weekday: 7, timezone: 'UTC' })).toBe(
			'Every Sunday at 08:00 (UTC)'
		);
		expect(describeSchedule({ frequency: 'monthly', time: '08:00', day_of_month: 2, timezone: 'UTC' })).toBe(
			'Monthly on the 2nd at 08:00 (UTC)'
		);
		expect(describeSchedule({ frequency: 'monthly', time: '08:00', day_of_month: 11, timezone: 'UTC' })).toBe(
			'Monthly on the 11th at 08:00 (UTC)'
		);
		expect(describeSchedule({ frequency: 'monthly', time: '08:00', day_of_month: 23, timezone: 'UTC' })).toBe(
			'Monthly on the 23rd at 08:00 (UTC)'
		);
	});

	it('orders sections by the catalog', () => {
		const catalog = ['summary', 'trend', 'top_movies'].map((id) => ({ id, name: id, description: '' }));
		expect(orderSections(['top_movies', 'summary', 'gone'], catalog)).toEqual(['summary', 'top_movies']);
	});

	it('builds download URLs', () => {
		expect(downloadUrl(3, 'csv')).toBe('/api/v1/reports/3/download?format=csv');
		expect(downloadUrl(3, 'html', 9)).toBe('/api/v1/reports/3/download?format=html&run_id=9');
	});

	it('labels run triggers', () => {
		expect(runTriggerLabel({ trigger: 'schedule', actor: '' })).toBe('Scheduled');
		expect(runTriggerLabel({ trigger: 'manual', actor: 'ana' })).toBe('Sent by ana');
	});

	it('summarises send results', () => {
		expect(sendSummary({ status: 'sent', deliveries: [delivery(true)], error: '' })).toEqual({
			text: 'Report sent to 1 channel.',
			kind: 'ok'
		});
		expect(sendSummary({ status: 'partial', deliveries: [delivery(true), delivery(false)], error: 'x' }).text).toBe(
			'Report sent to 1 of 2 channels. See the run history for errors.'
		);
		expect(sendSummary({ status: 'failed', deliveries: [delivery(false)], error: 'boom' })).toEqual({
			text: 'Report not sent: boom',
			kind: 'bad'
		});
	});

	it('formats run periods in the run time zone', () => {
		// 2026-11-30 00:00 to 2026-12-07 00:00 in Berlin (UTC+1).
		const from = Date.UTC(2026, 10, 29, 23);
		const to = Date.UTC(2026, 11, 6, 23);
		expect(formatPeriod(from, to, 'Europe/Berlin', 'en-GB')).toBe('30 Nov 2026 – 6 Dec 2026');
		expect(formatPeriod(from, from + 86_400_000, 'Europe/Berlin', 'en-GB')).toBe('30 Nov 2026');
		expect(formatPeriod(from, to, 'Not/AZone', 'en-GB')).toBe('29 Nov 2026 – 6 Dec 2026');
	});

	it('phrases ranges and durations', () => {
		expect(rangePhrase('previous_week')).toBe('the previous week (Monday to Sunday)');
		expect(rangePhrase('previous_day')).toBe('the previous day');
		expect(formatRunDuration(850)).toBe('850 ms');
		expect(formatRunDuration(12_340)).toBe('12.3 s');
		expect(formatRunDuration(125_000)).toBe('2 min');
	});
});
