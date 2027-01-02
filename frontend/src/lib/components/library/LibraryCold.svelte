<script lang="ts">
	// Cold content: present items nobody has watched for a while, what they
	// would free if removed, per-library watch statistics and a CSV export.
	// Nothing is removed by Waywatch.
	import { untrack } from 'svelte';
	import { api } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { scope } from '../../directory.svelte.ts';
	import { formatBytes, formatDate, formatHours, formatNumber, plural, formatPercent } from '../../format.ts';
	import { presetRange } from '../../stats.ts';
	import {
		coldNote,
		coldQuery,
		ITEM_TYPE_LABELS,
		itemLabel,
		type ColdResult,
		type LibraryStat,
		type LibraryStatsResult
	} from '../../library.ts';
	import { nextSort, sortString, type Sort, type SortDir } from '../../sort.ts';
	import Icon from '../Icon.svelte';
	import { TableSort } from '../../sort.svelte.ts';
	import SortHeader from '../SortHeader.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Notice from '../Notice.svelte';

	const DAYS = [30, 90, 180, 365] as const;
	let days = $state<(typeof DAYS)[number]>(90);
	let type = $state('');
	let libraryKey = $state(''); // "serverId:libraryId" or ''

	let sort = $state<Sort>({ key: 'size', dir: 'desc' });
	const onsort = (key: string, first: SortDir) => (sort = nextSort(sort, key, first));

	const range = $derived(presetRange(days));
	const cold = new Async<ColdResult>();
	const stats = new Async<LibraryStatsResult>();

	const selected = $derived.by(() => {
		if (!libraryKey) return null;
		const [s, ...rest] = libraryKey.split(':');
		return { serverId: Number(s), libraryId: rest.join(':') };
	});
	const exportHref = $derived(
		'/api/v1/library/cold/export?' +
			coldQuery({ days, type, libraryId: selected?.libraryId, serverId: selected?.serverId ?? scope.serverId })
	);

	function loadCold() {
		void cold.get('/api/v1/library/cold', {
						days,
						type,
						library_id: selected?.libraryId ?? '',
						server_id: selected?.serverId ?? scope.serverId,
						sort: sortString(sort),
						limit: 50
					});
	}
	function loadStats() {
		void stats.get('/api/v1/library/stats', { days, from: range.from, to: range.to, server_id: scope.serverId });
	}
	$effect(() => {
		void days;
		void type;
		void libraryKey;
		void sort;
		void scope.serverId;
		untrack(loadCold);
	});
	$effect(() => {
		void days;
		void range.from;
		void scope.serverId;
		untrack(loadStats);
	});

	const c = $derived(cold.data);
	const note = $derived(coldNote(c));
	const statSort = new TableSort<LibraryStat>(
		{
			name: (l) => `${l.server_name}: ${l.library_name || l.library_id}`,
			items: (l) => l.items,
			plays: (l) => l.plays,
			watched: (l) => l.watched_ms,
			completion: (l) => l.completion_pct,
			never: (l) => l.never_watched,
			cold: (l) => l.cold_items,
			size: (l) => l.cold_size_bytes
		},
		'name_asc'
	);
</script>

<div class="space-y-gutter">
	<Notice kind="info">
		Candidates only. Waywatch reads your servers and never removes, moves or converts media. Storage counts only items whose
		server reports a file size.
	</Notice>

	<div class="flex flex-wrap items-end gap-3">
		<div role="group" aria-label="Not watched for" class="segmented">
			{#each DAYS as d (d)}
				<button type="button" class="btn btn-sm btn-ghost" aria-pressed={days === d} onclick={() => (days = d)}>
					{d === 365 ? '1 year' : `${d} days`}
				</button>
			{/each}
		</div>
		<label class="flex flex-col gap-1 text-xs text-muted">
			Type
			<select class="select" bind:value={type}>
				<option value="">All playable items</option>
				<option value="movie">Movies</option>
				<option value="episode">Episodes</option>
				<option value="track">Tracks</option>
			</select>
		</label>
		<label class="flex flex-col gap-1 text-xs text-muted">
			Library
			<select class="select" bind:value={libraryKey}>
				<option value="">All libraries</option>
				{#each stats.data?.libraries ?? [] as l (l.server_id + ':' + l.library_id)}
					<option value={l.server_id + ':' + l.library_id}>{l.server_name}: {l.library_name || l.library_id}</option>
				{/each}
			</select>
		</label>
		<a class="btn btn-sm ml-auto" href={exportHref} download>
			<Icon name="download" size={14} /> Export CSV
		</a>
	</div>

	<section class="card" aria-labelledby="lib-cold-h">
		<header class="px-pad pt-pad">
			<h2 id="lib-cold-h" class="text-sm font-semibold">Not watched in {days} days</h2>
			<p class="mt-0.5 text-xs text-subtle">
				Present items added at least {days} days ago with no finished play in the last {days} days.
				{#if c?.history_start}Waywatch's history starts {formatDate(c.history_start)}; earlier plays are unknown unless
					imported, so "never watched" means "not since then".{/if}
			</p>
		</header>
		{#if cold.error}
			<div class="p-pad"><ErrorState error={cold.error} what="cold content" onretry={loadCold} /></div>
		{:else if !c}
			<div class="space-y-2 p-pad" aria-hidden="true">{#each [0, 1, 2] as i (i)}<div class="skeleton h-6"></div>{/each}</div>
		{:else if c.total === 0}
			<p class="p-pad text-sm text-muted">No items match.</p>
		{:else}
			<p class="px-pad pt-2 text-sm text-fg">
				{plural(c.total, 'item')} ({formatNumber(c.never_watched)} never watched), {formatBytes(c.size_bytes)} reclaimable
				if removed, counting only items with a reported size.
			</p>
			{#if note}<p class="px-pad pt-1 text-xs text-muted">{note}</p>{/if}
			<div class="overflow-x-auto p-pad pt-2">
				<table class="table">
					<caption class="sr-only">Items not watched in {days} days</caption>
					<thead>
						<tr>
							<SortHeader key="title" {sort} {onsort}>Item</SortHeader>
							<th scope="col">Type</th>
							<th scope="col">Library</th>
							<SortHeader key="added" {sort} {onsort} first="asc">Added</SortHeader>
							<th scope="col">Last played</th>
							<th scope="col" class="text-right">Plays</th>
							<th scope="col" class="text-right">Completion</th>
							<SortHeader key="size" {sort} {onsort} num>Size</SortHeader>
						</tr>
					</thead>
					<tbody>
						{#each c.items as it (it.id)}
							<tr>
								<th scope="row" class="font-medium text-fg">{itemLabel(it)}</th>
								<td class="text-muted">{ITEM_TYPE_LABELS[it.type] ?? it.type}</td>
								<td class="text-muted">{it.server_name}: {it.library_name || 'Unknown library'}</td>
								<td class="text-muted">{formatDate(it.added_at ?? it.first_seen_at)}</td>
								<td class="text-muted">{it.last_played_at ? formatDate(it.last_played_at) : 'Never'}</td>
								<td class="num text-right">{formatNumber(it.plays)}</td>
								<td class="num text-right">{it.completion_pct == null ? 'Unknown' : formatPercent(it.completion_pct)}</td>
								<td class="num text-right">{it.size_bytes == null ? 'Not reported' : formatBytes(it.size_bytes)}</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
			{#if c.total > c.items.length}
				<p class="px-pad pb-pad text-xs text-muted">Showing the first {c.items.length} of {formatNumber(c.total)}. The CSV has all of them.</p>
			{/if}
		{/if}
	</section>

	<section class="card" aria-labelledby="lib-stats-h">
		<header class="px-pad pt-pad">
			<h2 id="lib-stats-h" class="text-sm font-semibold">Per library</h2>
			<p class="mt-0.5 text-xs text-subtle">
				Plays, watch time, average completion and the most watched item over the last {days} days; never watched and
				cold items over the whole history.
			</p>
		</header>
		{#if stats.error}
			<div class="p-pad"><ErrorState error={stats.error} what="library statistics" onretry={loadStats} /></div>
		{:else if !stats.data}
			<div class="space-y-2 p-pad" aria-hidden="true">{#each [0, 1] as i (i)}<div class="skeleton h-6"></div>{/each}</div>
		{:else if stats.data.libraries.length === 0}
			<p class="p-pad text-sm text-muted">No tracked libraries.</p>
		{:else}
			<div class="overflow-x-auto p-pad pt-2">
				<table class="table">
					<caption class="sr-only">Watch statistics per library</caption>
					<thead>
						<tr>
							<SortHeader key="name" sort={statSort.current} onsort={statSort.toggle}>Library</SortHeader>
							<SortHeader key="items" sort={statSort.current} onsort={statSort.toggle} num>Items</SortHeader>
							<SortHeader key="plays" sort={statSort.current} onsort={statSort.toggle} num>Plays</SortHeader>
							<SortHeader key="watched" sort={statSort.current} onsort={statSort.toggle} num>Watch time</SortHeader>
							<SortHeader key="completion" sort={statSort.current} onsort={statSort.toggle} num>Completion</SortHeader>
							<th scope="col">Most watched</th>
							<SortHeader key="never" sort={statSort.current} onsort={statSort.toggle} num>Never watched</SortHeader>
							<SortHeader key="cold" sort={statSort.current} onsort={statSort.toggle} num>Cold</SortHeader>
							<SortHeader key="size" sort={statSort.current} onsort={statSort.toggle} num>Reclaimable</SortHeader>
						</tr>
					</thead>
					<tbody>
						{#each statSort.apply(stats.data.libraries) as l (l.server_id + ':' + l.library_id)}
							<tr>
								<th scope="row" class="font-medium text-fg">{l.server_name}: {l.library_name || l.library_id}</th>
								<td class="num text-right">{formatNumber(l.items)}</td>
								<td class="num text-right">{formatNumber(l.plays)}</td>
								<td class="num text-right">{formatHours(l.watched_ms)}</td>
								<td class="num text-right">{l.completion_pct == null ? 'Unknown' : formatPercent(l.completion_pct)}</td>
								<td class="text-muted">{l.top ? `${l.top.title} (${formatNumber(l.top.plays)})` : 'No plays'}</td>
								<td class="num text-right">{formatNumber(l.never_watched)}</td>
								<td class="num text-right">{formatNumber(l.cold_items)}</td>
								<td class="num text-right">
									{formatBytes(l.cold_size_bytes)}{#if l.cold_without_size > 0}
										{' '}<span class="text-xs text-muted">({formatNumber(l.cold_without_size)} without size)</span>{/if}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/if}
	</section>
</div>
