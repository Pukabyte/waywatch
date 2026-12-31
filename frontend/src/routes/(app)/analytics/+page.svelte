<script lang="ts">
	import { untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, qs, type Query } from '#lib/api.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { scope, directory } from '#lib/directory.svelte.ts';
	import { chartColors } from '#lib/charts.ts';
	import {
		formatBytes,
		formatHours,
		formatNumber, plural,
		formatPercent,
		humanize,
		methodLabel,
		percentOf
	} from '#lib/format.ts';
	import {
		autoBucket,
		browserTz,
		bucketLabel,
		customRange,
		DAY_MS,
		DAYS,
		heatValues,
		hourLabel,
		percentChange,
		presetRange,
		previousRange,
		PRESETS,
		toDateInput,
		type Range
	} from '#lib/stats.ts';
	import type {
		Breakdown,
		BreakdownItem,
		Concurrency,
		Dimension,
		StatsSummary,
		Timeseries,
		TopList as TopListT
	} from '#lib/types.ts';
	import type { ECOption } from '#lib/echarts.ts';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import StatTile from '#lib/components/StatTile.svelte';
	import ChartCard from '#lib/components/ChartCard.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import UserRanking from '#lib/components/people/UserRanking.svelte';
	import TopList from '#lib/components/analytics/TopList.svelte';
	import LocationsCard from '#lib/components/analytics/LocationsCard.svelte';
	import type { BarDatum } from '#lib/components/analytics/BarList.svelte';
	import { lineOption, stackedOption } from '#lib/components/analytics/options.ts';

	const tz = browserTz();

	// ------------------------------------------------------------ range (URL-backed)

	const range = $derived.by<Range>(() => {
		const sp = page.url.searchParams;
		const f = sp.get('from');
		const t = sp.get('to');
		if (f && t) {
			const r = customRange(f, t);
			if (r) return r;
		}
		const days = Number(sp.get('range'));
		return presetRange((PRESETS as readonly number[]).includes(days) ? days : 30);
	});
	const rangeDays = $derived(Math.max(1, Math.round((range.to - range.from) / DAY_MS)));
	const bucket = $derived(autoBucket(range));

	let customOpen = $state(false);
	let customFrom = $state('');
	let customTo = $state('');
	let customError = $state('');

	function setQuery(q: Query) {
		void goto(resolve('analytics') + qs(q), { replace: true, reset: false });
	}

	function choosePreset(days: number) {
		customOpen = false;
		customError = '';
		setQuery({ range: days });
	}

	function openCustom() {
		customOpen = true;
		customFrom = toDateInput(range.from);
		customTo = toDateInput(range.to - 1);
	}

	function applyCustom(e: SubmitEvent) {
		e.preventDefault();
		const r = customRange(customFrom, customTo);
		if (!r) {
			customError = 'Enter a valid start and end date; the end must not be before the start.';
			return;
		}
		if (r.from > Date.now()) {
			customError = 'The start date is in the future.';
			return;
		}
		if ((r.to - r.from) / DAY_MS > 3660) {
			customError = 'Choose a range of at most ten years.';
			return;
		}
		customError = '';
		customOpen = false;
		setQuery({ from: customFrom, to: customTo });
	}

	// ------------------------------------------------------------ data

	const summary = new Async<StatsSummary>();
	const before = new Async<StatsSummary>();
	const series = new Async<Timeseries>();
	const conc = new Async<Concurrency>();
	const topMovies = new Async<TopListT>();
	const topShows = new Async<TopListT>();

	const DIMS = [
		'day_hour',
		'method',
		'server',
		'user',
		'client',
		'source_resolution',
		'stream_resolution',
		'video_codec',
		'transcode_reason',
		'item_type',
		'outcome'
	] as const satisfies readonly Dimension[];
	type Dim = (typeof DIMS)[number];
	const bd = Object.fromEntries(DIMS.map((d) => [d, new Async<Breakdown>()])) as Record<Dim, Async<Breakdown>>;

	function base(): Query {
		return { from: range.from, to: range.to, server_id: scope.serverId };
	}

	function loadSummary() {
		void summary.run((signal) => api.get<StatsSummary>('/api/v1/stats/summary', { query: base(), signal }), { keep: true });
		void before.run((signal) => api.get<StatsSummary>('/api/v1/stats/summary', { query: { ...base(), ...previousRange(range) }, signal }));
	}
	function loadSeries() {
		void series.run(
			(signal) =>
				api.get<Timeseries>('/api/v1/stats/timeseries', { query: { ...base(), bucket, tz }, signal }),
			{ keep: true }
		);
	}
	function loadConc() {
		void conc.run(
			(signal) =>
				api.get<Concurrency>('/api/v1/stats/concurrency', {
					query: { ...base(), bucket: rangeDays <= 7 ? 'hour' : 'day', tz },
					signal
				}),
			{ keep: true }
		);
	}
	function loadTop(kind: 'movie' | 'show') {
		const a = kind === 'movie' ? topMovies : topShows;
		void a.run(
			(signal) => api.get<TopListT>('/api/v1/stats/top', { query: { ...base(), kind, sort: 'watch_time', limit: 10 }, signal }),
			{ keep: true }
		);
	}
	function loadDim(d: Dim) {
		void bd[d].run(
			(signal) =>
				api.get<Breakdown>('/api/v1/stats/breakdown', {
					query: { ...base(), dimension: d, tz, limit: 10 },
					signal
				}),
			{ keep: true }
		);
	}

	$effect(() => {
		// Dependencies: the range and the global server filter.
		void range.from;
		void range.to;
		void scope.serverId;
		untrack(() => {
			loadSummary();
			loadSeries();
			loadConc();
			loadTop('movie');
			loadTop('show');
			for (const d of DIMS) loadDim(d);
		});
	});

	// ------------------------------------------------------------ derived views

	const s = $derived(summary.data);
	const knownMethods = $derived(s ? s.direct_play + s.direct_stream + s.transcode : 0);
	const scopeName = $derived(scope.serverId ? directory.name(scope.serverId) : 'all servers');

	const points = $derived(series.data?.points ?? []);
	const seriesBucket = $derived(series.data?.bucket ?? bucket);
	const seriesLabels = $derived(points.map((p) => bucketLabel(p.t, seriesBucket)));
	const seriesEmpty = $derived(points.length === 0 || points.every((p) => p.plays === 0));

	const playsOption = $derived.by<ECOption | null>(() => {
		if (seriesEmpty) return null;
		const c = chartColors();
		return stackedOption(c, seriesLabels, [
			{ name: 'Direct play', color: c.dp, values: points.map((p) => p.direct_play) },
			{ name: 'Direct stream', color: c.ds, values: points.map((p) => p.direct_stream) },
			{ name: 'Transcode', color: c.tc, values: points.map((p) => p.transcode) }
		]);
	});
	const playsTable = $derived({
		columns: ['Period', 'Plays', 'Direct play', 'Direct stream', 'Transcode'],
		rows: points.map((p, i) => [
			seriesLabels[i],
			formatNumber(p.plays),
			formatNumber(p.direct_play),
			formatNumber(p.direct_stream),
			formatNumber(p.transcode)
		])
	});

	const hoursFmt = (v: number) => `${Number(v).toFixed(v >= 10 ? 0 : 1)} h`;
	const watchOption = $derived.by<ECOption | null>(() => {
		if (seriesEmpty) return null;
		const c = chartColors();
		return lineOption(
			c,
			seriesLabels,
			points.map((p) => Math.round((p.watched_ms / 3_600_000) * 10) / 10),
			{ name: 'Watch time', color: c.accent, area: true, format: hoursFmt }
		);
	});
	const watchTable = $derived({
		columns: ['Period', 'Watch time'],
		rows: points.map((p, i) => [seriesLabels[i], formatHours(p.watched_ms)])
	});

	function items(d: Dim): BreakdownItem[] {
		return bd[d].data?.items ?? [];
	}
	function label(it: BreakdownItem): string {
		return it.label || it.key || 'Unknown';
	}

	const heat = $derived(heatValues(items('day_hour')));
	const heatTable = $derived(
		heat && {
			columns: ['Hour', ...DAYS],
			rows: Array.from({ length: 24 }, (_, h) => [hourLabel(h), ...DAYS.map((_, d) => heat[d * 24 + h])])
		}
	);

	function bars(d: Dim, mapLabel: (it: BreakdownItem) => string = label, color?: (it: BreakdownItem) => string): BarDatum[] {
		return items(d).map((it) => ({ label: mapLabel(it), value: it.plays, color: color?.(it) }));
	}
	function table(d: Dim, mapLabel: (it: BreakdownItem) => string = label, first = 'Value') {
		return {
			columns: [first, 'Plays', 'Watch time'],
			rows: items(d).map((it) => [mapLabel(it), formatNumber(it.plays), formatHours(it.watched_ms)])
		};
	}

	const METHOD_COLORS: Record<string, string> = { direct_play: 'var(--ww-m-dp)', direct_stream: 'var(--ww-m-ds)', transcode: 'var(--ww-m-tc)' };
	const methodColor = (it: BreakdownItem) => METHOD_COLORS[it.key] ?? 'var(--ww-m-unknown)';
	const methodName = (it: BreakdownItem) => methodLabel(it.key) || label(it);
	const reasonName = (it: BreakdownItem) => (it.label && it.label !== it.key ? it.label : humanize(it.key)) || 'Unknown';
	const plainName = (it: BreakdownItem) => humanize(it.label || it.key) || 'Unknown';

	const codecName = (it: BreakdownItem) => label(it).toUpperCase();

	const concPoints = $derived(conc.data?.points ?? []);
	const concBucket = $derived(rangeDays <= 7 ? 'hour' : 'day');
	const concLabels = $derived(concPoints.map((p) => bucketLabel(p.t, concBucket)));
	const concOption = $derived.by<ECOption | null>(() => {
		if (concPoints.length === 0 || concPoints.every((p) => p.peak === 0)) return null;
		const c = chartColors();
		return lineOption(c, concLabels, concPoints.map((p) => p.peak), { name: 'Peak streams', step: true });
	});
	const concMax = $derived(concPoints.reduce((m, p) => Math.max(m, p.peak), 0));

	// ------------------------------------------------------------ against the period before

	const since = 'the period of the same length before it';
	/** The change of a count, or in points of a share. */
	function change(of: (x: StatsSummary) => number, unit: '%' | ' pts' = '%') {
		const b = before.data;
		if (!s || !b || !b.plays) return null;
		const by = unit === '%' ? percentChange(of(s), of(b)) : Math.round(of(s) - of(b));
		return by === null ? null : { by, unit, since };
	}
	const share = (n: number, of: number) => percentOf(n, of) ?? 0;
	const completion = (x: StatsSummary) => share(x.completed, x.completed + x.abandoned);
</script>

<PageHeader title="Analytics" description="Plays, watch time and playback quality for {scopeName}.">
	{#snippet actions()}
		<div class="flex flex-wrap items-center gap-1 rounded-md border border-line bg-surface p-0.5" role="group" aria-label="Date range">
			{#each PRESETS as d (d)}
				<button
					type="button"
					class="btn btn-sm border-transparent {range.preset === d && !customOpen ? 'bg-accent-soft text-fg' : 'btn-ghost'}"
					aria-pressed={range.preset === d && !customOpen}
					onclick={() => choosePreset(d)}>{d} days</button
				>
			{/each}
			<button
				type="button"
				class="btn btn-sm border-transparent {range.preset === null || customOpen ? 'bg-accent-soft text-fg' : 'btn-ghost'}"
				aria-pressed={range.preset === null || customOpen}
				aria-expanded={customOpen}
				aria-controls="custom-range"
				onclick={() => (customOpen ? (customOpen = false) : openCustom())}>Custom</button
			>
		</div>
	{/snippet}
</PageHeader>

{#if customOpen}
	<form id="custom-range" class="card card-pad mb-5 flex flex-wrap items-end gap-3" onsubmit={applyCustom} novalidate>
		<div>
			<label class="label" for="cr-from">From</label>
			<input id="cr-from" type="date" class="input w-auto" bind:value={customFrom} max={toDateInput(Date.now())} aria-invalid={customError ? 'true' : undefined} aria-describedby="cr-err" />
		</div>
		<div>
			<label class="label" for="cr-to">To (inclusive)</label>
			<input id="cr-to" type="date" class="input w-auto" bind:value={customTo} aria-invalid={customError ? 'true' : undefined} aria-describedby="cr-err" />
		</div>
		<button type="submit" class="btn btn-primary">Apply</button>
		<button type="button" class="btn btn-ghost" onclick={() => ((customOpen = false), (customError = ''))}>Cancel</button>
		<p id="cr-err" class="w-full text-xs text-bad" role="alert">{customError}</p>
	</form>
{/if}

<p class="mb-3 text-xs text-subtle" aria-live="polite">
	Showing {range.label.toLowerCase()} by {bucket}, times in {tz}.{#if before.data?.plays}{' '}Changes compare it with {since}.{/if}
</p>

<!-- Summary tiles -->
{#if summary.error}
	<div class="mb-5"><ErrorState error={summary.error} what="summary statistics" onretry={loadSummary} /></div>
{:else}
	<div class="mb-5 grid grid-cols-2 gap-gutter sm:grid-cols-4 min-[1800px]:grid-cols-8">
		<StatTile label="Plays" loading={!s} change={change((x) => x.plays)} value={formatNumber(s?.plays)} sub="started in range" />
		<StatTile label="Watch time" loading={!s} change={change((x) => x.watched_ms)} value={formatHours(s?.watched_ms)} sub="excludes pauses" />
		<StatTile label="Unique users" loading={!s} change={change((x) => x.unique_users)} value={formatNumber(s?.unique_users)} />
		<StatTile label="Direct play" loading={!s} change={change((x) => share(x.direct_play, x.plays), ' pts')} value={formatPercent(percentOf(s?.direct_play ?? 0, s?.plays ?? 0))} sub={plural(s?.direct_play ?? 0, 'play')} />
		<StatTile label="Direct stream" loading={!s} change={change((x) => share(x.direct_stream, x.plays), ' pts')} value={formatPercent(percentOf(s?.direct_stream ?? 0, s?.plays ?? 0))} sub={plural(s?.direct_stream ?? 0, 'play')} />
		<StatTile label="Transcode" loading={!s} change={change((x) => share(x.transcode, x.plays), ' pts')} value={formatPercent(percentOf(s?.transcode ?? 0, s?.plays ?? 0))} sub={plural(s?.transcode ?? 0, 'play')} />
		<StatTile
			label="Data delivered"
			loading={!s}
			change={change((x) => x.est_bytes)}
			value={formatBytes(s?.est_bytes)}
			sub="estimated from bitrate"
			unavailable={s && !s.est_bytes && s.plays > 0 ? 'Bitrate not reported' : null}
		/>
		<StatTile
			label="Completion"
			loading={!s}
			change={s && s.completed + s.abandoned > 0 ? change(completion, ' pts') : null}
			value={formatPercent(percentOf(s?.completed ?? 0, (s?.completed ?? 0) + (s?.abandoned ?? 0)))}
			sub="{formatNumber(s?.completed)} completed, {formatNumber(s?.abandoned)} abandoned"
			unavailable={s && s.completed + s.abandoned === 0 ? 'No finished plays with known length' : null}
		/>
	</div>
	{#if s && s.unknown_method > 0}
		<p class="-mt-3 mb-5 text-xs text-subtle">
			{formatNumber(s.unknown_method)} plays had an unreported playback method and are excluded from the method shares
			({formatNumber(knownMethods)} plays with a known method).
		</p>
	{/if}
{/if}

<div class="grid gap-gutter lg:grid-cols-2">
	<ChartCard
		class="lg:col-span-2"
		title="Plays over time"
		note="Plays counted when they start, stacked by playback method. A play is one continuous viewing session."
		option={playsOption}
		label="Stacked bar chart of plays per {seriesBucket} by playback method, {range.label.toLowerCase()}. Total {formatNumber(points.reduce((a, p) => a + p.plays, 0))} plays."
		loading={series.loading}
		error={series.error}
		empty={!series.loading && seriesEmpty}
		table={playsTable}
		onretry={loadSeries}
		height={260}
	/>
	<ChartCard
		title="Watch time"
		note="Hours actually played. Watch time excludes pauses and skipped (seeked-over) segments."
		option={watchOption}
		label="Area chart of hours watched per {seriesBucket}, {range.label.toLowerCase()}. Total {formatHours(points.reduce((a, p) => a + p.watched_ms, 0))}."
		loading={series.loading}
		error={series.error}
		empty={!series.loading && seriesEmpty}
		table={watchTable}
		onretry={loadSeries}
		height={240}
	/>
	<ChartCard
		title="Peak concurrent streams"
		note="Highest number of simultaneous plays in each {concBucket}, from Waywatch's own session tracking."
		option={concOption}
		label="Step line chart of peak concurrent streams per {concBucket}, {range.label.toLowerCase()}. Maximum {formatNumber(concMax)}."
		loading={conc.loading}
		error={conc.error}
		empty={!conc.loading && concOption === null}
		table={{ columns: ['Period', 'Peak streams'], rows: concPoints.map((p, i) => [concLabels[i], formatNumber(p.peak)]) }}
		onretry={loadConc}
		height={240}
	/>
	<ChartCard
		class="lg:col-span-2"
		title="When people watch"
		note="Plays by the weekday and hour they started, in your browser's time zone ({tz})."
		{heat}
		label="Plays by weekday and hour"
		loading={bd.day_hour.loading}
		error={bd.day_hour.error}
		empty={!bd.day_hour.loading && !heat}
		table={heatTable}
		onretry={() => loadDim('day_hour')}
		height={220}
	/>
</div>

<div class="mt-gutter grid gap-gutter lg:grid-cols-2 xl:grid-cols-3">
	<section class="card flex min-w-0 flex-col" aria-labelledby="top-users-t">
		<header class="px-pad pt-4">
			<h2 id="top-users-t" class="text-[0.9375rem] font-semibold tracking-tight text-fg">Top users</h2>
			<p class="mt-0.5 text-xs leading-5 text-subtle">Plays and watch time per media server user. Select a name to open the profile.</p>
		</header>
		<div class="p-pad">
			{#if bd.user.error}
				<ErrorState error={bd.user.error} what="top users" onretry={() => loadDim('user')} />
			{:else if !bd.user.data}
				<div class="space-y-2" aria-hidden="true">{#each [0, 1, 2, 3, 4] as i (i)}<div class="skeleton h-7"></div>{/each}</div>
			{:else if items('user').length === 0}
				<p class="py-6 text-center text-sm text-subtle">No plays in this period.</p>
			{:else}
				<div class={bd.user.loading ? 'opacity-60 transition-opacity' : ''}><UserRanking rows={items('user')} /></div>
			{/if}
		</div>
	</section>
	<TopList
		title="Top movies"
		note="Ranked by watch time; posters come from the media server."
		kind="movie"
		rank="watch_time"
		items={topMovies.data?.items ?? null}
		loading={topMovies.loading}
		error={topMovies.error}
		onretry={() => loadTop('movie')}
	/>
	<TopList
		title="Top shows"
		note="Ranked by watch time, with episodes added up per series."
		kind="show"
		rank="watch_time"
		items={topShows.data?.items ?? null}
		loading={topShows.loading}
		error={topShows.error}
		onretry={() => loadTop('show')}
	/>
	<ChartCard
		title="Playback method"
		note="Direct play sends the file unchanged; direct stream repackages without re-encoding video; transcode re-encodes at least one stream. Method as first reported for each play."
		bars={bars('method', methodName, methodColor)}
		label="Plays by playback method"
		loading={bd.method.loading}
		error={bd.method.error}
		empty={!bd.method.loading && items('method').length === 0}
		table={table('method', methodName, 'Method')}
		onretry={() => loadDim('method')}
		height={160}
	/>
	{#if !scope.serverId}
		<ChartCard
			title="Servers"
			note="Plays per media server. Watch time is in the table view."
			bars={bars('server')}
			label="Plays by servers"
			loading={bd.server.loading}
			error={bd.server.error}
			empty={!bd.server.loading && items('server').length === 0}
			table={table('server', label, 'Server')}
			onretry={() => loadDim('server')}
			height={160}
		/>
	{/if}
	<ChartCard
		title="Clients"
		note="Plays by client application as reported by the media server."
		bars={bars('client')}
		label="Plays by clients"
		loading={bd.client.loading}
		error={bd.client.error}
		empty={!bd.client.loading && items('client').length === 0}
		table={table('client', label, 'Client')}
		onretry={() => loadDim('client')}
		height={160}
	/>
	<ChartCard
		title="Source resolution"
		note="Resolution of the file as stored, labelled by frame height (widened for cinema aspect ratios)."
		bars={bars('source_resolution')}
		label="Plays by source resolution"
		loading={bd.source_resolution.loading}
		error={bd.source_resolution.error}
		empty={!bd.source_resolution.loading && items('source_resolution').length === 0}
		table={table('source_resolution', label, 'Resolution')}
		onretry={() => loadDim('source_resolution')}
		height={160}
	/>
	<ChartCard
		title="Delivered resolution"
		note="Resolution sent to the client. Lower than the source when the server transcodes down."
		bars={bars('stream_resolution')}
		label="Plays by delivered resolution"
		loading={bd.stream_resolution.loading}
		error={bd.stream_resolution.error}
		empty={!bd.stream_resolution.loading && items('stream_resolution').length === 0}
		table={table('stream_resolution', label, 'Resolution')}
		onretry={() => loadDim('stream_resolution')}
		height={160}
	/>
	<ChartCard
		title="Video codecs"
		note="Codec of the source file's video stream."
		bars={bars('video_codec', codecName)}
		label="Plays by video codecs"
		loading={bd.video_codec.loading}
		error={bd.video_codec.error}
		empty={!bd.video_codec.loading && items('video_codec').length === 0}
		table={table('video_codec', codecName, 'Codec')}
		onretry={() => loadDim('video_codec')}
		height={160}
	/>
	<ChartCard
		title="Transcode reasons"
		note="Reason codes reported by the media server for transcoded plays. One play can have several reasons."
		bars={bars('transcode_reason', reasonName)}
		label="Plays by transcode reasons"
		loading={bd.transcode_reason.loading}
		error={bd.transcode_reason.error}
		empty={!bd.transcode_reason.loading && items('transcode_reason').length === 0}
		emptyText="No transcodes with a reported reason in this period."
		table={table('transcode_reason', reasonName, 'Reason')}
		onretry={() => loadDim('transcode_reason')}
		height={160}
	/>
	<ChartCard
		title="Media types"
		note="Plays by item type (movie, episode, track, …)."
		bars={bars('item_type', plainName)}
		label="Plays by media types"
		loading={bd.item_type.loading}
		error={bd.item_type.error}
		empty={!bd.item_type.loading && items('item_type').length === 0}
		table={table('item_type', plainName, 'Type')}
		onretry={() => loadDim('item_type')}
		height={160}
	/>
	<ChartCard
		title="Outcomes"
		note="Completed: reached the watched threshold. Abandoned: stopped earlier. Interrupted: the server went offline. Estimated: observation had gaps."
		bars={bars('outcome', plainName)}
		label="Plays by outcomes"
		loading={bd.outcome.loading}
		error={bd.outcome.error}
		empty={!bd.outcome.loading && items('outcome').length === 0}
		table={table('outcome', plainName, 'Outcome')}
		onretry={() => loadDim('outcome')}
		height={160}
	/>

	<LocationsCard from={range.from} to={range.to} serverId={scope.serverId} />
</div>

<Notice kind="info" class="mt-5">
	Watch time excludes pauses and seeks. Data volumes are estimated from the reported bitrate multiplied by time played,
	not measured on the network. Statistics cover only plays Waywatch has observed.
</Notice>
