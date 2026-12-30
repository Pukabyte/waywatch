<script lang="ts">
	// Most, least and never watched items, and genres and actors by plays.
	import { untrack } from 'svelte';
	import { api } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { scope } from '../../directory.svelte.ts';
	import { chartColors } from '../../charts.ts';
	import { formatBytes, formatDate, formatHours, formatNumber, plural, formatPercent } from '../../format.ts';
	import { presetRange } from '../../stats.ts';
	import {
		coverageNote,
		ITEM_TYPE_LABELS,
		itemLabel,
		type PopularResult,
		type WatchKind,
		type WatchResult
	} from '../../library.ts';
	import type { ECOption } from '../../echarts.ts';
	import ChartCard from '../ChartCard.svelte';
	import { nextSort, sortString, type Sort, type SortDir } from '../../sort.ts';
	import SortHeader from '../SortHeader.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Notice from '../Notice.svelte';
	import { hbarOption } from '../analytics/options.ts';

	const RANGES = [30, 90, 365] as const;
	let days = $state<(typeof RANGES)[number]>(90);
	let kind = $state<WatchKind>('most');
	let type = $state('');
	let minAge = $state(30);

	const DEFAULT_SORT: Record<WatchKind, Sort> = {
		most: { key: 'plays', dir: 'desc' },
		least: { key: 'plays', dir: 'asc' },
		never: { key: 'size', dir: 'desc' }
	};
	let sort = $state<Sort>(DEFAULT_SORT.most);
	const onsort = (key: string, first: SortDir) => (sort = nextSort(sort, key, first));

	const range = $derived(presetRange(days));
	const watch = new Async<WatchResult>();
	const genres = new Async<PopularResult>();
	const actors = new Async<PopularResult>();

	function base() {
		return { from: range.from, to: range.to, server_id: scope.serverId };
	}
	function loadWatch() {
		void watch.get('/api/v1/library/watch', { ...base(), kind, type, min_age_days: minAge, sort: sortString(sort), limit: 25 });
	}
	function loadPopular() {
		for (const [a, k] of [
			[genres, 'genre'],
			[actors, 'actor']
		] as const) {
			void a.get('/api/v1/library/popular', { ...base(), kind: k, limit: 12 });
		}
	}
	$effect(() => {
		void range.from;
		void scope.serverId;
		void kind;
		void type;
		void minAge;
		void sort;
		untrack(loadWatch);
	});
	$effect(() => {
		void range.from;
		void scope.serverId;
		untrack(loadPopular);
	});

	const w = $derived(watch.data);
	const note = $derived(coverageNote(w?.coverage));
	function tagOption(p: PopularResult | null): ECOption | null {
		if (!p || p.tags.length === 0) return null;
		return hbarOption(
			chartColors(),
			p.tags.map((t) => ({ label: t.name, value: t.plays })),
			{ name: 'Plays' }
		);
	}
	function tagTable(p: PopularResult | null) {
		return {
			columns: ['Name', 'Plays', 'Watch time', 'Items'],
			rows: (p?.tags ?? []).map((t) => [t.name, formatNumber(t.plays), formatHours(t.watched_ms), formatNumber(t.items)])
		};
	}
	const KIND_LABEL: Record<WatchKind, string> = { most: 'Most watched', least: 'Least watched', never: 'Never watched' };
</script>

<div class="space-y-gutter">
	<div class="flex flex-wrap items-end gap-3">
		<div role="group" aria-label="Period" class="flex gap-1">
			{#each RANGES as d (d)}
				<button type="button" class="btn btn-sm" aria-pressed={days === d} onclick={() => (days = d)}>
					{d === 365 ? '1 year' : `${d} days`}
				</button>
			{/each}
		</div>
		<label class="flex flex-col gap-1 text-xs text-muted">
			List
			<select class="select" bind:value={kind} onchange={() => (sort = DEFAULT_SORT[kind])}>
				<option value="most">Most watched</option>
				<option value="least">Least watched</option>
				<option value="never">Never watched</option>
			</select>
		</label>
		<label class="flex flex-col gap-1 text-xs text-muted">
			Type
			<select class="select" bind:value={type}>
				<option value="">Movies, episodes and other items</option>
				<option value="movie">Movies</option>
				<option value="episode">Episodes</option>
				<option value="series">Series (episodes combined)</option>
			</select>
		</label>
		{#if kind === 'never'}
			<label class="flex flex-col gap-1 text-xs text-muted">
				Added at least
				<select class="select" bind:value={minAge}>
					<option value={0}>any time ago</option>
					<option value={30}>30 days ago</option>
					<option value={90}>90 days ago</option>
					<option value={365}>1 year ago</option>
				</select>
			</label>
		{/if}
	</div>

	{#if note && kind !== 'never'}<Notice kind="info">{note}</Notice>{/if}

	<section class="card" aria-labelledby="lib-watch-h">
		<header class="px-pad pt-pad">
			<h2 id="lib-watch-h" class="text-sm font-semibold">{KIND_LABEL[kind]}</h2>
			<p class="mt-0.5 text-xs text-subtle">
				{#if kind === 'most'}
					Present items with the most finished plays in the last {days} days.
				{:else if kind === 'least'}
					Present items with at least one finished play in the last {days} days.
				{:else}
					Present items with no finished play in Waywatch's history{#if w?.history_start}
						{' '}(which starts {formatDate(w.history_start)}){/if}, added at least {minAge} days ago. Plays
					before Waywatch was installed are unknown unless imported.
				{/if}
			</p>
		</header>
		{#if watch.error}
			<div class="p-pad"><ErrorState error={watch.error} what="this list" onretry={loadWatch} /></div>
		{:else if !w}
			<div class="space-y-2 p-pad" aria-hidden="true">{#each [0, 1, 2] as i (i)}<div class="skeleton h-6"></div>{/each}</div>
		{:else if w.items.length === 0}
			<p class="p-pad text-sm text-muted">No items match.</p>
		{:else}
			{#if kind === 'never'}
				<p class="px-pad pt-2 text-sm text-fg">
					{plural(w.total, 'item')}, {formatBytes(w.size_bytes)} of reported storage.
				</p>
			{/if}
			<div class="overflow-x-auto p-pad pt-2">
				<table class="table">
					<caption class="sr-only">{KIND_LABEL[kind]}</caption>
					<thead>
						<tr>
							<SortHeader key="title" {sort} {onsort}>Item</SortHeader>
							<th scope="col">Type</th>
							<th scope="col">Server</th>
							{#if kind === 'never'}
								<SortHeader key="added" {sort} {onsort} first="asc">Added</SortHeader>
								<SortHeader key="size" {sort} {onsort} num>Size</SortHeader>
							{:else}
								<SortHeader key="plays" {sort} {onsort} num>Plays</SortHeader>
								<SortHeader key="watched" {sort} {onsort} num>Watch time</SortHeader>
								<SortHeader key="completion" {sort} {onsort} num>Completion</SortHeader>
							{/if}
						</tr>
					</thead>
					<tbody>
						{#each w.items as it (it.id)}
							<tr>
								<th scope="row" class="font-medium text-fg">{itemLabel(it)}</th>
								<td class="text-muted">{ITEM_TYPE_LABELS[it.type] ?? it.type}</td>
								<td class="text-muted">{it.server_name}</td>
								{#if kind === 'never'}
									<td class="text-muted">{formatDate(it.added_at ?? it.first_seen_at)}</td>
									<td class="num text-right">{it.size_bytes == null ? 'Not reported' : formatBytes(it.size_bytes)}</td>
								{:else}
									<td class="num text-right">{formatNumber(it.plays)}</td>
									<td class="num text-right">{formatHours(it.watched_ms)}</td>
									<td class="num text-right">{it.completion_pct == null ? 'Unknown' : formatPercent(it.completion_pct)}</td>
								{/if}
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/if}
	</section>

	<div class="grid gap-gutter lg:grid-cols-2">
		{#each [{ a: genres, title: 'Popular genres', what: 'genre' }, { a: actors, title: 'Popular actors', what: 'actor' }] as g (g.what)}
			{@const p = g.a.data}
			<ChartCard
				title={g.title}
				note="Finished plays in the last {days} days by the {g.what}s of the played item (an episode uses its series' {g.what}s when it has none).{p &&
				p.coverage.plays > 0
					? ` ${formatNumber(p.tagged)} of ${formatNumber(p.coverage.plays)} plays had a tracked item with ${g.what}s.`
					: ''}"
				option={tagOption(p)}
				label={g.title}
				height={260}
				loading={!p && !g.a.error}
				error={g.a.error}
				onretry={loadPopular}
				empty={!!p && p.tags.length === 0}
				emptyText="No plays of tracked items with {g.what}s in this period."
				table={tagTable(p)}
			/>
		{/each}
	</div>
</div>
