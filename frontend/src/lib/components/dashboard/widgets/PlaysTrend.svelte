<script lang="ts">
	import { chartColors } from '../../../charts.ts';
	import { formatHours, formatNumber } from '../../../format.ts';
	import { browserTz, bucketLabel, DAY_MS, startOfDay } from '../../../stats.ts';
	import type { Timeseries } from '../../../types.ts';
	import type { WidgetProps } from '../../../dashboard/layout.ts';
	import { RANGE_DAYS, settingsOf } from '../../../dashboard/widgets.ts';
	import { fixedServerNote, minuteCeil, useShared, widgetServer } from '../../../dashboard/shared.svelte.ts';
	import { lineOption, stackedOption } from '../../analytics/options.ts';
	import ChartCard from '../../ChartCard.svelte';

	let { item, title }: WidgetProps = $props();
	const s = $derived(settingsOf(item));
	const days = $derived(RANGE_DAYS[String(s.range)] ?? 30);
	const watch = $derived(s.metric === 'watch_time');

	// One request per period and server, whichever metric is shown.
	const series = useShared<Timeseries>(() => {
		const to = minuteCeil();
		return {
			path: '/api/v1/stats/timeseries',
			query: { bucket: 'day', from: startOfDay(to - (days - 1) * DAY_MS), to, server_id: widgetServer(s.server), tz: browserTz() }
		};
	});

	const pts = $derived(series.data?.points ?? []);
	const labels = $derived(pts.map((p) => bucketLabel(p.t, 'day')));
	const totalPlays = $derived(pts.reduce((n, p) => n + p.plays, 0));
	const totalWatch = $derived(pts.reduce((n, p) => n + p.watched_ms, 0));
	const hoursFmt = (v: number) => `${Number(v).toFixed(v >= 10 ? 0 : 1)} h`;

	const option = $derived.by(() => {
		if (!pts.length) return null;
		const c = chartColors();
		if (watch) {
			return lineOption(c, labels, pts.map((p) => Math.round((p.watched_ms / 3_600_000) * 10) / 10), {
				name: 'Watch time',
				color: c.accent,
				area: true,
				format: hoursFmt
			});
		}
		return stackedOption(c, labels, [
			{ name: 'Direct play', color: c.dp, values: pts.map((p) => p.direct_play) },
			{ name: 'Direct stream', color: c.ds, values: pts.map((p) => p.direct_stream) },
			{ name: 'Transcode', color: c.tc, values: pts.map((p) => p.transcode) }
		]);
	});
	const table = $derived(
		series.data
			? watch
				? { columns: ['Day', 'Watch time'], rows: pts.map((p, i) => [labels[i], formatHours(p.watched_ms)]) }
				: {
						columns: ['Day', 'Plays', 'Direct play', 'Direct stream', 'Transcode'],
						rows: pts.map((p, i) => [labels[i], p.plays, p.direct_play, p.direct_stream, p.transcode])
					}
			: null
	);
	const note = $derived.by(() => {
		const server = fixedServerNote(s.server);
		const prefix = server ? `${server}. ` : '';
		if (!series.data) return `${prefix}Last ${days} days.`;
		return watch
			? `${prefix}${formatHours(totalWatch)} watched in the last ${days} days.`
			: `${prefix}${formatNumber(totalPlays)} plays in the last ${days} days, by playback method. A play counts on the day it started.`;
	});
</script>

<ChartCard
	{title}
	{note}
	{option}
	label={watch
		? `Area chart of hours watched per day over the last ${days} days.`
		: `Stacked bar chart of plays per day over the last ${days} days, split into direct play, direct stream and transcode.`}
	loading={series.loading}
	error={series.error}
	empty={!!series.data && totalPlays === 0}
	{table}
	onretry={series.retry}
	height={item.size === 'm' ? 240 : 260}
	class="h-full"
/>
