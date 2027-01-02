<script lang="ts">
	// Transcoding frequency per stored format and per item, and format
	// recommendations. Recommendations are advice; Waywatch never changes media.
	import { untrack } from 'svelte';
	import { api } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { scope } from '../../directory.svelte.ts';
	import { formatNumber, formatPercent } from '../../format.ts';
	import { presetRange } from '../../stats.ts';
	import {
		bucketLabel,
		coverageNote,
		itemLabel,
		REASON_LABELS,
		transcodeShare,
		type FormatStat,
		type ItemTranscode,
		type RecommendationResult,
		type TranscodeResult
	} from '../../library.ts';
	import { TableSort } from '../../sort.svelte.ts';
	import SortHeader from '../SortHeader.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Notice from '../Notice.svelte';

	const RANGES = [30, 90, 365] as const;
	let days = $state<(typeof RANGES)[number]>(90);
	const range = $derived(presetRange(days));

	const tc = new Async<TranscodeResult>();
	const rec = new Async<RecommendationResult>();
	function load() {
		const q = { from: range.from, to: range.to, server_id: scope.serverId };
		void tc.get('/api/v1/library/transcoding', { ...q, limit: 25 });
		void rec.get('/api/v1/library/recommendations', { ...q, limit: 25 });
	}
	$effect(() => {
		void range.from;
		void scope.serverId;
		untrack(load);
	});

	const t = $derived(tc.data);
	const note = $derived(coverageNote(t?.coverage));
	const FORMATS: { key: 'resolution' | 'video_codec' | 'hdr' | 'container'; title: string; kind: 'plain' | 'codec' | 'container' }[] =
		[
			{ key: 'resolution', title: 'Resolution', kind: 'plain' },
			{ key: 'video_codec', title: 'Video codec', kind: 'codec' },
			{ key: 'hdr', title: 'Dynamic range', kind: 'plain' },
			{ key: 'container', title: 'Container', kind: 'container' }
		];
	function share(f: { plays: number; transcodes: number }): string {
		const s = transcodeShare(f.plays, f.transcodes);
		return s == null ? '—' : formatPercent(s);
	}
	function known(f: FormatStat): string {
		return f.unknown > 0 ? ` (${formatNumber(f.unknown)} with unknown method)` : '';
	}
	// One sort for the four format tables, so they stay comparable.
	const fmtSort = new TableSort<FormatStat>(
		{ label: (f) => f.label, plays: (f) => f.plays, transcodes: (f) => f.transcodes, share: (f) => transcodeShare(f.plays, f.transcodes) },
		'plays_desc'
	);
	const itemSort = new TableSort<ItemTranscode>(
		{ name: (i) => itemLabel(i), plays: (i) => i.plays, transcodes: (i) => i.transcodes },
		'transcodes_desc'
	);
</script>

<div class="space-y-gutter">
	<div role="group" aria-label="Period" class="segmented">
		{#each RANGES as d (d)}
			<button type="button" class="btn btn-sm btn-ghost" aria-pressed={days === d} onclick={() => (days = d)}>
				{d === 365 ? '1 year' : `${d} days`}
			</button>
		{/each}
	</div>
	{#if note}<Notice kind="info">{note}</Notice>{/if}

	{#if tc.error}
		<ErrorState error={tc.error} what="transcoding statistics" onretry={load} />
	{:else}
		<div class="grid gap-gutter lg:grid-cols-2">
			{#each FORMATS as f (f.key)}
				<section class="card" aria-labelledby="lib-fmt-{f.key}">
					<h2 id="lib-fmt-{f.key}" class="px-pad pt-pad text-sm font-semibold">Transcoding by {f.title.toLowerCase()}</h2>
					{#if !t}
						<div class="space-y-2 p-pad" aria-hidden="true">{#each [0, 1] as i (i)}<div class="skeleton h-6"></div>{/each}</div>
					{:else if t[f.key].length === 0}
						<p class="p-pad pt-2 text-sm text-muted">No plays of tracked items in this period.</p>
					{:else}
						<div class="overflow-x-auto p-pad pt-2">
							<table class="table">
								<caption class="sr-only">Transcoding by {f.title.toLowerCase()} of the stored file</caption>
								<thead>
									<tr>
										<SortHeader key="label" sort={fmtSort.current} onsort={fmtSort.toggle}>{f.title}</SortHeader>
										<SortHeader key="plays" sort={fmtSort.current} onsort={fmtSort.toggle} num>Plays</SortHeader>
										<SortHeader key="transcodes" sort={fmtSort.current} onsort={fmtSort.toggle} num>Transcoded</SortHeader>
										<SortHeader key="share" sort={fmtSort.current} onsort={fmtSort.toggle} num>Share</SortHeader>
									</tr>
								</thead>
								<tbody>
									{#each fmtSort.apply(t[f.key]) as row (row.label)}
										<tr>
											<th scope="row" class="font-medium text-fg">{bucketLabel(row.label, f.kind)}</th>
											<td class="num text-right" title={known(row) || undefined}>{formatNumber(row.plays)}</td>
											<td class="num text-right">{formatNumber(row.transcodes)}</td>
											<td class="num text-right">{share(row)}</td>
										</tr>
									{/each}
								</tbody>
							</table>
						</div>
					{/if}
				</section>
			{/each}
		</div>

		<section class="card" aria-labelledby="lib-tc-items">
			<header class="px-pad pt-pad">
				<h2 id="lib-tc-items" class="text-sm font-semibold">Most transcoded items</h2>
				<p class="mt-0.5 text-xs text-subtle">Tracked items by the number of finished plays in the last {days} days that were transcoded.</p>
			</header>
			{#if t && t.items.length === 0}
				<p class="p-pad text-sm text-muted">No transcoded plays of tracked items in this period.</p>
			{:else if t}
				<div class="overflow-x-auto p-pad pt-2">
					<table class="table">
						<caption class="sr-only">Most transcoded items</caption>
						<thead>
							<tr>
								<SortHeader key="name" sort={itemSort.current} onsort={itemSort.toggle}>Item</SortHeader>
								<th scope="col">Format</th>
								<SortHeader key="plays" sort={itemSort.current} onsort={itemSort.toggle} num>Plays</SortHeader>
								<SortHeader key="transcodes" sort={itemSort.current} onsort={itemSort.toggle} num>Transcoded</SortHeader>
							</tr>
						</thead>
						<tbody>
							{#each itemSort.apply(t.items) as it (it.id)}
								<tr>
									<th scope="row" class="font-medium text-fg">{itemLabel(it)}</th>
									<td class="text-muted">
										{[it.resolution, bucketLabel(it.video_codec, 'codec'), it.hdr, bucketLabel(it.container, 'container')]
											.filter((x) => x && x !== 'Not reported')
											.join(' · ') || 'Not reported'}
									</td>
									<td class="num text-right">{formatNumber(it.plays)}</td>
									<td class="num text-right">{formatNumber(it.transcodes)} ({share(it)})</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			{/if}
		</section>
	{/if}

	<section class="card" aria-labelledby="lib-rec-h">
		<header class="px-pad pt-pad">
			<h2 id="lib-rec-h" class="text-sm font-semibold">Format recommendations</h2>
			<p class="mt-0.5 text-xs text-subtle">
				Items played at least {rec.data?.min_plays ?? 3} times in the last {days} days, at least half of them transcoded, with the
				reason the server reported most often. These are suggestions only: Waywatch never changes, converts or deletes media.
			</p>
		</header>
		{#if rec.error}
			<div class="p-pad"><ErrorState error={rec.error} what="recommendations" onretry={load} /></div>
		{:else if rec.data && rec.data.items.length === 0}
			<p class="p-pad text-sm text-muted">No item is transcoded often enough for a recommendation.</p>
		{:else if rec.data}
			<ul class="divide-y divide-line">
				{#each rec.data.items as r (r.id)}
					<li class="space-y-1 px-pad py-3">
						<p class="flex flex-wrap items-baseline gap-2">
							<span class="font-medium text-fg">{itemLabel(r)}</span>
							<span class="badge text-warn">{REASON_LABELS[r.reason] ?? r.reason}</span>
							<span class="text-xs text-muted"
								>{r.server_name} · {formatNumber(r.transcodes)} of {formatNumber(r.plays)} plays transcoded</span
							>
						</p>
						<p class="text-sm text-muted">{r.advice}</p>
						{#if r.reasons.length > 0}
							<p class="text-xs text-subtle">
								Reported: {r.reasons.map((x) => `${x.reason} (${formatNumber(x.plays)})`).join(', ')}
							</p>
						{/if}
					</li>
				{/each}
			</ul>
		{/if}
	</section>
</div>
