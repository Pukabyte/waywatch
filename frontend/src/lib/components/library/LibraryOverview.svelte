<script lang="ts">
	// Totals, storage, growth, format distributions and the newest items of
	// the tracked libraries in view.
	import { untrack } from 'svelte';
	import { api } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { scope } from '../../directory.svelte.ts';
	import { chartColors } from '../../charts.ts';
	import { formatBytes, formatDate, formatHours, formatNumber } from '../../format.ts';
	import { bucketLabel, ITEM_TYPE_LABELS, itemLabel, type Bucket, type LibraryTotal, type Overview, type TypeTotal } from '../../library.ts';
	import type { ECOption } from '../../echarts.ts';
	import ChartCard from '../ChartCard.svelte';
	import StatTile from '../StatTile.svelte';
	import { TableSort } from '../../sort.svelte.ts';
	import SortHeader from '../SortHeader.svelte';
	import ErrorState from '../ErrorState.svelte';
	import { hbarOption, lineOption } from '../analytics/options.ts';

	const ov = new Async<Overview>();
	function load() {
		void ov.get('/api/v1/library/overview', { server_id: scope.serverId });
	}
	$effect(() => {
		void scope.serverId;
		untrack(load);
	});

	const o = $derived(ov.data);
	const sizeNote = $derived(
		o && o.items_with_size < o.items
			? `${formatNumber(o.items - o.items_with_size)} of ${formatNumber(o.items)} items have no reported file size and are not included.`
			: 'Sum of the file sizes the servers report.'
	);

	const growthOption = $derived.by<ECOption | null>(() => {
		if (!o || o.growth.every((g) => g.items === 0)) return null;
		return lineOption(
			chartColors(),
			o.growth.map((g) => g.month),
			o.growth.map((g) => g.items),
			{ name: 'Items', area: true }
		);
	});

	type DistKey = 'resolution' | 'video_codec' | 'hdr' | 'container' | 'audio_codec';
	const DISTS: { key: DistKey; title: string; kind: 'plain' | 'codec' | 'container'; note: string }[] = [
		{ key: 'resolution', title: 'Resolution', kind: 'plain', note: 'Video items by the size of their main video stream.' },
		{ key: 'video_codec', title: 'Video codec', kind: 'codec', note: 'Video items by the codec of their main video stream.' },
		{ key: 'hdr', title: 'Dynamic range', kind: 'plain', note: 'Video items by the dynamic range the server reports.' },
		{ key: 'container', title: 'Container', kind: 'container', note: 'All items by file container.' },
		{ key: 'audio_codec', title: 'Audio codec', kind: 'codec', note: 'Items count once for each audio codec they contain.' }
	];
	function distOption(b: Bucket[], kind: 'plain' | 'codec' | 'container'): ECOption | null {
		if (b.length === 0) return null;
		return hbarOption(
			chartColors(),
			b.slice(0, 10).map((x) => ({ label: bucketLabel(x.label, kind), value: x.items })),
			{ name: 'Items' }
		);
	}
	function distTable(b: Bucket[], kind: 'plain' | 'codec' | 'container') {
		return {
			columns: ['Value', 'Items', 'Size'],
			rows: b.map((x) => [bucketLabel(x.label, kind), formatNumber(x.items), formatBytes(x.size_bytes)])
		};
	}
	const typeSort = new TableSort<TypeTotal>(
		{ type: (t) => ITEM_TYPE_LABELS[t.type] ?? t.type, items: (t) => t.items, size: (t) => t.size_bytes, sized: (t) => t.items_with_size },
		'items_desc'
	);
	const libSort = new TableSort<LibraryTotal>(
		{ name: (l) => l.library_name || l.library_id, server: (l) => l.server_name, items: (l) => l.items, size: (l) => l.size_bytes },
		'size_desc'
	);
</script>

{#if ov.error}
	<ErrorState error={ov.error} what="the library overview" onretry={load} />
{:else}
	<div class="space-y-gutter">
		<div class="grid grid-cols-2 gap-gutter lg:grid-cols-4">
			<StatTile label="Items" value={formatNumber(o?.items)} loading={!o} sub="Movies, episodes and other playable items" />
			<StatTile label="Series" value={formatNumber(o?.series)} loading={!o} />
			<StatTile label="Storage" value={formatBytes(o?.size_bytes)} loading={!o} sub={sizeNote} />
			<StatTile
				label="Run time"
				value={formatHours(o?.types.reduce((a, t) => a + t.runtime_ms, 0) ?? 0)}
				loading={!o}
				sub="Of items with a reported run time"
			/>
		</div>

		{#if o && o.types.length > 0}
			<section class="card" aria-labelledby="lib-types-h">
				<h2 id="lib-types-h" class="px-pad pt-pad text-sm font-semibold">By type</h2>
				<div class="overflow-x-auto p-pad pt-2">
					<table class="table">
						<caption class="sr-only">Items and storage by type</caption>
						<thead>
							<tr>
								<SortHeader key="type" sort={typeSort.current} onsort={typeSort.toggle}>Type</SortHeader>
								<SortHeader key="items" sort={typeSort.current} onsort={typeSort.toggle} num>Items</SortHeader>
								<SortHeader key="size" sort={typeSort.current} onsort={typeSort.toggle} num>Size</SortHeader>
								<SortHeader key="sized" sort={typeSort.current} onsort={typeSort.toggle} num>Size reported for</SortHeader>
							</tr>
						</thead>
						<tbody>
							{#each typeSort.apply(o.types) as t (t.type)}
								<tr>
									<th scope="row" class="font-medium text-fg">{ITEM_TYPE_LABELS[t.type] ?? t.type}</th>
									<td class="num text-right">{formatNumber(t.items)}</td>
									<td class="num text-right">{formatBytes(t.size_bytes)}</td>
									<td class="num text-right">{formatNumber(t.items_with_size)}</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			</section>
		{/if}

		<ChartCard
			title="Library growth"
			note="Tracked items present at the end of each month, from the date each server reports an item was added. Items removed before tracking began are not known, so earlier months may be lower than they were."
			option={growthOption}
			label="Tracked items per month"
			loading={!o}
			empty={!!o && !growthOption}
			emptyText="No tracked items yet."
			table={o ? { columns: ['Month', 'Items', 'Added'], rows: o.growth.map((g) => [g.month, formatNumber(g.items), formatNumber(g.added)]) } : null}
		/>

		<div class="grid gap-gutter lg:grid-cols-2">
			{#each DISTS as d (d.key)}
				{@const b = o?.[d.key] ?? []}
				<ChartCard
					title={d.title}
					note={d.note}
					option={distOption(b, d.kind)}
					label="{d.title} distribution"
					height={200}
					loading={!o}
					empty={!!o && b.length === 0}
					emptyText="No tracked items."
					table={distTable(b, d.kind)}
				/>
			{/each}
		</div>

		{#if o && o.libraries.length > 0}
			<section class="card" aria-labelledby="lib-size-h">
				<h2 id="lib-size-h" class="px-pad pt-pad text-sm font-semibold">Storage by library</h2>
				<div class="overflow-x-auto p-pad pt-2">
					<table class="table">
						<caption class="sr-only">Storage by library</caption>
						<thead>
							<tr>
								<SortHeader key="name" sort={libSort.current} onsort={libSort.toggle}>Library</SortHeader>
								<SortHeader key="server" sort={libSort.current} onsort={libSort.toggle}>Server</SortHeader>
								<SortHeader key="items" sort={libSort.current} onsort={libSort.toggle} num>Items</SortHeader>
								<SortHeader key="size" sort={libSort.current} onsort={libSort.toggle} num>Size</SortHeader>
							</tr>
						</thead>
						<tbody>
							{#each libSort.apply(o.libraries) as l (l.server_id + ':' + l.library_id)}
								<tr>
									<th scope="row" class="font-medium text-fg">{l.library_name || l.library_id || 'Unknown library'}</th>
									<td class="text-muted">{l.server_name}</td>
									<td class="num text-right">{formatNumber(l.items)}</td>
									<td class="num text-right">
										{formatBytes(l.size_bytes)}
										{#if l.items_with_size < l.items}
											<span class="block text-xs text-subtle">{formatNumber(l.items - l.items_with_size)} without size</span>
										{/if}
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			</section>
		{/if}

		{#if o}
			<section class="card" aria-labelledby="lib-recent-h">
				<h2 id="lib-recent-h" class="px-pad pt-pad text-sm font-semibold">Recently added</h2>
				{#if o.recently_added.length === 0}
					<p class="p-pad pt-2 text-sm text-muted">No tracked items yet.</p>
				{:else}
					<ul class="divide-y divide-line p-pad pt-2">
						{#each o.recently_added as it (it.id)}
							<li class="flex flex-wrap items-baseline justify-between gap-x-3 py-1.5 text-sm">
								<span class="min-w-0 text-fg">{itemLabel(it)}</span>
								<span class="text-xs text-muted">{it.server_name} · {formatDate(it.added_at ?? it.first_seen_at)}</span>
							</li>
						{/each}
					</ul>
				{/if}
			</section>
		{/if}
	</div>
{/if}
