<script lang="ts">
	import { onMount } from 'svelte';
	import { api } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { can } from '../../session.svelte.ts';
	import { chartColors } from '../../charts.ts';
	import { directory } from '../../directory.svelte.ts';
	import { formatNumber, formatPercent } from '../../format.ts';
	import { RANGES, rangeFor, type RangeKey } from '../../ops.ts';
	import { causeTitle, hoursText, shareLine, type TranscodeInsights } from '../../transcodeInsights.ts';
	import ChartCard from '../ChartCard.svelte';
	import Empty from '../Empty.svelte';
	import { TableSort } from '../../sort.svelte.ts';
	import SortHeader from '../SortHeader.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Notice from '../Notice.svelte';
	import StatTile from '../StatTile.svelte';
	import { timeLineOption } from '../infra/timeChart.ts';
	import ConfidenceBadge from './ConfidenceBadge.svelte';

	interface Props {
		onplay: (id: number) => void;
	}
	let { onplay }: Props = $props();

	let range = $state<RangeKey>('30d');
	let serverId = $state<number | null>(null);
	const report = new Async<TranscodeInsights>();
	const allowed = can('history.view');

	function load() {
		if (!allowed) return;
		const r = rangeFor(range);
		void report.run(
			(signal) => api.get<TranscodeInsights>('/api/v1/diagnostics/transcode-insights', { signal, query: { from: r.from, to: r.to, server_id: serverId } }),
			{ keep: true }
		);
	}
	onMount(load);

	const r = $derived(rangeFor(range));
	const option = $derived.by(() => {
		const d = report.data;
		if (!d || d.series.length === 0) return null;
		return timeLineOption(chartColors(), [{ name: 'Transcode share', data: shareLine(d.series) }], {
			format: (v) => `${Math.round(v)}%`,
			gapMs: 3 * 86_400_000,
			from: r.from,
			to: r.to,
			max: 100,
			area: true
		});
	});
	const table = $derived(
		report.data
			? { columns: ['Day', 'Finished plays', 'Transcodes', 'Transcode hours'], rows: report.data.series.map((s) => [s.day, s.plays, s.transcode_plays, s.transcode_hours.toFixed(1)]) }
			: null
	);
	const sort = new TableSort<TranscodeInsights['reasons'][number]>(
		{ label: (x) => x.label, plays: (x) => x.plays, hours: (x) => x.hours },
		'plays_desc'
	);
</script>

{#if !allowed}
	<Empty icon="lock" title="No permission">Transcode insights read play history, which needs the history.view permission.</Empty>
{:else}
	<div class="space-y-gutter">
		<div class="flex flex-wrap items-end gap-3">
			<div>
				<label class="label" for="ti-range">Range</label>
				<select id="ti-range" class="select w-44" bind:value={range} onchange={load}>
					{#each RANGES as o (o.key)}<option value={o.key}>{o.label}</option>{/each}
				</select>
			</div>
			<div>
				<label class="label" for="ti-server">Server</label>
				<select id="ti-server" class="select w-52" bind:value={serverId} onchange={load}>
					<option value={null}>All servers</option>
					{#each directory.options as o (o.id)}<option value={o.id}>{o.name}</option>{/each}
				</select>
			</div>
			<button type="button" class="btn" onclick={load} disabled={report.loading}>{report.loading ? 'Analysing…' : 'Refresh'}</button>
		</div>

		{#if report.error}
			<ErrorState error={report.error} what="transcode insights" onretry={load} />
		{:else}
			{@const d = report.data}
			<div class="grid grid-cols-2 gap-gutter md:grid-cols-4">
				<StatTile label="Transcode share" value={d ? formatPercent(d.summary.transcode_share * 100, 1) : '—'} sub="Of finished plays" loading={!d} />
				<StatTile label="Transcodes" value={formatNumber(d?.summary.transcode_plays)} sub="Plays the server converted" loading={!d} />
				<StatTile label="Transcode hours" value={d ? hoursText(d.summary.transcode_hours) : '—'} sub="Watched time" loading={!d} />
				<StatTile label="Reasons reported" value={d ? `${formatNumber(d.summary.with_reasons)} of ${formatNumber(d.summary.transcode_plays)}` : '—'} sub="Plex reports decisions only" loading={!d} />
			</div>

			{#each d?.caveats ?? [] as c (c)}
				<Notice kind="info" title="Read this first">{c}</Notice>
			{/each}

			{#if d}
				{#if d.what_if}
					{@const w = d.what_if}
					<section class="card card-pad" aria-labelledby="ti-whatif">
						<h2 id="ti-whatif" class="text-sm font-semibold text-fg">What if the top cause were fixed?</h2>
						<p class="mt-1 text-sm text-muted">
							Fixing <span class="text-fg">{w.description}</span> would likely have avoided about
							<span class="num text-fg">{hoursText(w.hours_avoided)}</span> of transcoding
							({formatPercent(w.share_of_transcode_hours * 100)} of transcode hours, {formatNumber(w.plays_avoided)} plays) in this range, roughly
							{formatPercent(w.load_share * 100)} of the estimated transcoder load.
						</p>
						<p class="mt-1 text-xs text-subtle">{w.note}</p>
					</section>
				{/if}

				<ChartCard
					title="Transcode share over time"
					note="Transcodes as a share of finished plays, per UTC day."
					{option}
					label="Transcode share per day"
					empty={d.series.length === 0}
					loading={report.loading && !d}
					{table}
				/>

				<section class="card" aria-labelledby="ti-reasons">
					<header class="border-b border-line px-pad py-3">
						<h2 id="ti-reasons" class="text-sm font-semibold text-fg">Top reasons</h2>
						<p class="text-xs text-muted">As reported by the server. A play can have several. Plex plays have none.</p>
					</header>
					{#if d.reasons.length === 0}
						<div class="card-pad"><p class="text-sm text-muted">No reasons were reported in this range.</p></div>
					{:else}
						<div class="overflow-x-auto">
							<table class="table">
								<thead><tr><SortHeader key="label" sort={sort.current} onsort={sort.toggle}>Reason</SortHeader><SortHeader key="plays" sort={sort.current} onsort={sort.toggle} num>Plays</SortHeader><SortHeader key="hours" sort={sort.current} onsort={sort.toggle} num>Hours</SortHeader></tr></thead>
								<tbody>
									{#each sort.apply(d.reasons) as x (x.code)}
										<tr><td>{x.label}<span class="block text-xs text-subtle">{x.code}</span></td><td class="num text-right">{formatNumber(x.plays)}</td><td class="num text-right">{hoursText(x.hours)}</td></tr>
									{/each}
								</tbody>
							</table>
						</div>
					{/if}
				</section>

				<section class="card" aria-labelledby="ti-causes">
					<header class="border-b border-line px-pad py-3">
						<h2 id="ti-causes" class="text-sm font-semibold text-fg">Ranked causes</h2>
						<p class="text-xs text-muted">Grouped by client, kind of conversion and source format; largest watched time first. Load share is an estimate, not measured.</p>
					</header>
					{#if d.causes.length === 0}
						<div class="card-pad"><Empty icon="check-circle" title="No transcodes">Nothing was transcoded in this range.</Empty></div>
					{:else}
						<ol class="divide-y divide-line">
							{#each d.causes as c, i (c.id)}
								<li class="card-pad">
									<div class="flex flex-wrap items-baseline gap-x-3 gap-y-1">
										<span class="num text-xs text-subtle">#{i + 1}</span>
										<h3 class="text-sm font-semibold text-fg">{causeTitle(c)}</h3>
										<span class="text-xs text-muted">
											{formatNumber(c.plays)} plays · {hoursText(c.hours)} · {formatNumber(c.users)} user{c.users === 1 ? '' : 's'} · about {formatPercent(c.load_share * 100)} of load
										</span>
									</div>
									<p class="mt-1 text-xs text-muted">
										{c.reasons_known ? `Reported: ${c.reasons.join('; ') || 'no reason for this kind'}.` : 'The server gave no reason; this is inferred from which streams were converted.'}
									</p>
									{#if c.recommendation}
										{@const rec = c.recommendation}
										<div class="mt-2 rounded-md bg-sunken p-2.5 text-sm">
											<div class="mb-1"><ConfidenceBadge confidence={rec.confidence} /></div>
											<p class="text-fg">{rec.text}</p>
											{#if rec.caveat}<p class="mt-1 text-xs text-subtle">{rec.caveat}</p>{/if}
											<dl class="kv mt-2 text-xs">
												{#each rec.evidence as ev, j (j)}<dt>{ev.label}</dt><dd class="text-fg">{ev.value}</dd>{/each}
											</dl>
										</div>
									{:else}
										<p class="mt-1 text-xs text-subtle">Too few plays for a recommendation (at least 3 are needed).</p>
									{/if}
									{#if c.example_play_ids.length}
										<p class="mt-2 text-xs text-subtle">
											Example plays:
											{#each c.example_play_ids as id (id)}<button type="button" class="link num mr-1.5" onclick={() => onplay(id)}>#{id}</button>{/each}
										</p>
									{/if}
								</li>
							{/each}
						</ol>
					{/if}
				</section>
			{/if}
		{/if}
	</div>
{/if}
