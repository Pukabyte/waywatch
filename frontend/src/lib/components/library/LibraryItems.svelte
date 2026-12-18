<script lang="ts">
	// Searchable, paged list of tracked items (present or removed).
	import { untrack } from 'svelte';
	import { api } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { scope } from '../../directory.svelte.ts';
	import { formatBytes, formatDate, formatDuration, formatNumber } from '../../format.ts';
	import { bucketLabel, ITEM_TYPE_LABELS, itemLabel, type Item } from '../../library.ts';
	import ErrorState from '../ErrorState.svelte';
	import Pagination from '../Pagination.svelte';

	const LIMIT = 50;
	let q = $state('');
	let applied = $state('');
	let type = $state('');
	let sort = $state<'added' | 'title' | 'size'>('added');
	let removed = $state(false);
	let offset = $state(0);

	const list = new Async<{ items: Item[]; total: number }>();
	function load() {
		void list.run(
			(signal) =>
				api.get<{ items: Item[]; total: number }>('/api/v1/library/items', {
					query: {
						server_id: scope.serverId,
						q: applied,
						type,
						sort: removed && sort === 'added' ? 'removed' : sort,
						removed: removed ? 'true' : undefined,
						limit: LIMIT,
						offset
					},
					signal
				}),
			{ keep: true }
		);
	}
	$effect(() => {
		void scope.serverId;
		void applied;
		void type;
		void sort;
		void removed;
		void offset;
		untrack(load);
	});
	function search(e: SubmitEvent) {
		e.preventDefault();
		offset = 0;
		applied = q.trim();
	}
	function format(it: Item): string {
		return (
			[it.resolution, bucketLabel(it.video_codec, 'codec'), it.hdr && it.hdr !== 'SDR' ? it.hdr : '', bucketLabel(it.container, 'container')]
				.filter((x) => x && x !== 'Not reported')
				.join(' · ') || 'Not reported'
		);
	}
</script>

<section class="card" aria-labelledby="lib-items-h">
	<header class="space-y-3 px-pad pt-pad">
		<h2 id="lib-items-h" class="text-sm font-semibold">{removed ? 'Removed items' : 'Items'}</h2>
		<form class="flex flex-wrap items-end gap-3" onsubmit={search} role="search">
			<label class="flex min-w-48 flex-1 flex-col gap-1 text-xs text-muted">
				Title
				<input class="input" type="search" bind:value={q} maxlength="200" placeholder="Search titles and series" />
			</label>
			<label class="flex flex-col gap-1 text-xs text-muted">
				Type
				<select class="select" bind:value={type} onchange={() => (offset = 0)}>
					<option value="">All playable items</option>
					{#each Object.entries(ITEM_TYPE_LABELS) as [k, v] (k)}<option value={k}>{v}</option>{/each}
				</select>
			</label>
			<label class="flex flex-col gap-1 text-xs text-muted">
				Sort
				<select class="select" bind:value={sort} onchange={() => (offset = 0)}>
					<option value="added">{removed ? 'Recently removed' : 'Recently added'}</option>
					<option value="title">Title</option>
					<option value="size">Largest</option>
				</select>
			</label>
			<label class="flex items-center gap-2 pb-2 text-sm text-muted">
				<input type="checkbox" bind:checked={removed} onchange={() => (offset = 0)} />
				Removed items
			</label>
			<button type="submit" class="btn btn-sm">Search</button>
		</form>
	</header>
	{#if list.error}
		<div class="p-pad"><ErrorState error={list.error} what="library items" onretry={load} /></div>
	{:else if !list.data}
		<div class="space-y-2 p-pad" aria-hidden="true">{#each [0, 1, 2, 3] as i (i)}<div class="skeleton h-6"></div>{/each}</div>
	{:else if list.data.items.length === 0}
		<p class="p-pad text-sm text-muted">No items match.</p>
	{:else}
		<div class="overflow-x-auto p-pad pt-3">
			<table class="table">
				<caption class="sr-only">Tracked items</caption>
				<thead>
					<tr>
						<th scope="col">Item</th>
						<th scope="col">Library</th>
						<th scope="col">Format</th>
						<th scope="col" class="text-right">Run time</th>
						<th scope="col" class="text-right">Size</th>
						<th scope="col">{removed ? 'Removed' : 'Added'}</th>
					</tr>
				</thead>
				<tbody>
					{#each list.data.items as it (it.id)}
						<tr>
							<th scope="row" class="font-medium text-fg">
								{itemLabel(it)}
								<span class="block text-xs font-normal text-subtle">{ITEM_TYPE_LABELS[it.type] ?? it.type}</span>
							</th>
							<td class="text-muted">{it.library_name || '—'}<span class="block text-xs text-subtle">{it.server_name}</span></td>
							<td class="text-muted">{format(it)}</td>
							<td class="num text-right">{it.runtime_ms ? formatDuration(it.runtime_ms) : '—'}</td>
							<td class="num text-right">{it.size_bytes == null ? 'Not reported' : formatBytes(it.size_bytes)}</td>
							<td class="text-muted">{formatDate(removed ? it.removed_at : (it.added_at ?? it.first_seen_at))}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
		<div class="px-pad pb-pad">
			<Pagination total={list.data.total} limit={LIMIT} {offset} onchange={(o) => (offset = o)} />
		</div>
		<p class="sr-only" aria-live="polite">{formatNumber(list.data.total)} items</p>
	{/if}
</section>
