<script lang="ts">
	import { onDestroy, untrack } from 'svelte';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api } from '#lib/api.ts';
	import { can } from '#lib/session.svelte.ts';
	import { incompleteServers, noCompleteData, type StatusResponse } from '#lib/library.ts';
	import Notice from '#lib/components/Notice.svelte';
	import SyncPanel from '#lib/components/library/SyncPanel.svelte';
	import LibraryOverview from '#lib/components/library/LibraryOverview.svelte';
	import LibraryWatching from '#lib/components/library/LibraryWatching.svelte';
	import LibraryCold from '#lib/components/library/LibraryCold.svelte';
	import LibraryFormats from '#lib/components/library/LibraryFormats.svelte';
	import LibraryItems from '#lib/components/library/LibraryItems.svelte';
	import LibraryChanges from '#lib/components/library/LibraryChanges.svelte';
	import LibraryDuplicates from '#lib/components/library/LibraryDuplicates.svelte';
	import { Async } from '#lib/async.svelte.ts';
	import { scope } from '#lib/directory.svelte.ts';
	import { clock } from '#lib/clock.svelte.ts';
	import { formatNumber, humanize, relativeTime } from '#lib/format.ts';
	import type { Library, ProviderKind } from '#lib/types.ts';
	import { directory } from '#lib/directory.svelte.ts';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import { TableSort } from '#lib/sort.svelte.ts';
	import SortHeader from '#lib/components/SortHeader.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import Icon, { type IconName } from '#lib/components/Icon.svelte';
	import ProviderBadge from '#lib/components/ProviderBadge.svelte';

	type TabId = 'libraries' | 'overview' | 'watching' | 'cold' | 'formats' | 'items' | 'changes' | 'duplicates';
	const TABS: { id: TabId; label: string; icon: IconName; plays?: boolean }[] = [
		{ id: 'libraries', label: 'Libraries', icon: 'libraries' },
		{ id: 'overview', label: 'Overview', icon: 'overview' },
		{ id: 'watching', label: 'Watching', icon: 'play', plays: true },
		{ id: 'cold', label: 'Cold content', icon: 'history', plays: true },
		{ id: 'formats', label: 'Formats', icon: 'film', plays: true },
		{ id: 'items', label: 'Items', icon: 'table' },
		{ id: 'changes', label: 'Changes', icon: 'history' },
		{ id: 'duplicates', label: 'Duplicates', icon: 'copy' }
	];
	const active = $derived.by<TabId>(() => {
		const want = page.url.searchParams.get('tab');
		return TABS.find((t) => t.id === want)?.id ?? 'libraries';
	});
	const activeTab = $derived(TABS.find((t) => t.id === active) ?? TABS[0]);

	const libs = new Async<{ items: Library[] }>();
	const status = new Async<StatusResponse>();

	function load() {
		void libs.get('/api/v1/libraries', { server_id: scope.serverId });
	}
	function loadStatus() {
		void status.get('/api/v1/library/status', { server_id: scope.serverId });
	}

	$effect(() => {
		void scope.serverId;
		untrack(() => {
			load();
			loadStatus();
		});
	});

	// Refresh the sync state while a sync runs.
	const syncing = $derived(status.data?.servers.some((s) => s.syncing || s.sync.running) ?? false);
	let timer: ReturnType<typeof setInterval> | null = null;
	$effect(() => {
		if (syncing && !timer) timer = setInterval(loadStatus, 3000);
		if (!syncing && timer) {
			clearInterval(timer);
			timer = null;
		}
	});
	onDestroy(() => {
		if (timer) clearInterval(timer);
	});
	const incomplete = $derived(incompleteServers(status.data?.servers));
	const noData = $derived(noCompleteData(status.data?.servers));

	const KIND_ICON: Record<string, IconName> = {
		movies: 'film',
		tvshows: 'tv',
		music: 'music',
		books: 'libraries',
		mixed: 'libraries'
	};
	const KIND_LABEL: Record<string, string> = {
		movies: 'Movies',
		tvshows: 'TV shows',
		music: 'Music',
		books: 'Books',
		mixed: 'Mixed',
		other: 'Other'
	};

	const groups = $derived.by(() => {
		const map = new Map<number, { id: number; name: string; provider: ProviderKind | null; items: Library[] }>();
		for (const l of libs.data?.items ?? []) {
			let g = map.get(l.server_id);
			if (!g) {
				const opt = directory.options.find((o) => o.id === l.server_id);
				g = { id: l.server_id, name: l.server_name, provider: opt?.provider ?? null, items: [] };
				map.set(l.server_id, g);
			}
			g.items.push(l);
		}
		for (const g of map.values()) g.items.sort((a, b) => a.name.localeCompare(b.name));
		return [...map.values()].sort((a, b) => a.name.localeCompare(b.name));
	});
	const total = $derived(libs.data?.items.length ?? 0);
	const sort = new TableSort<Library>(
		{ name: (l) => l.name, type: (l) => KIND_LABEL[l.kind] ?? l.kind, items: (l) => l.item_count, updated: (l) => l.updated_at },
		'name_asc'
	);
</script>

<PageHeader
	title="Libraries"
	description="Media libraries reported by your servers, with per-item tracking: storage, formats, what is watched and what was added."
/>

<nav aria-label="Library sections" class="-mx-4 mb-gutter overflow-x-auto px-4 lg:mx-0 lg:px-0">
	<ul class="flex gap-1 border-b border-line">
		{#each TABS as t (t.id)}
			{@const isActive = t.id === active}
			<li>
				<a
					href={resolve('libraries') + `?tab=${t.id}`}
					data-sveltekit-replacestate
					data-sveltekit-noscroll
					aria-current={isActive ? 'page' : undefined}
					class="-mb-px flex items-center gap-2 border-b-2 px-3 py-2 text-sm font-medium whitespace-nowrap transition-colors {isActive
						? 'border-accent text-fg'
						: 'border-transparent text-muted hover:text-fg'}"
				>
					<Icon name={t.icon} size={16} class={isActive ? 'text-accent' : 'text-subtle'} />
					{t.label}
				</a>
			</li>
		{/each}
	</ul>
</nav>

{#if active !== 'libraries'}
	{#if status.error}
		<ErrorState error={status.error} what="library tracking" onretry={loadStatus} />
	{:else if status.data && noData}
		<div class="card">
			<Empty icon="libraries" title="No library has been synced yet">
				Library analytics appear after the first complete library sync of a server that can list library items. See the sync
				state on the <a class="underline" href={resolve('libraries')}>Libraries</a> tab.
			</Empty>
		</div>
	{:else if activeTab.plays && !can('stats.view')}
		<Empty icon="lock" title="No permission">This section uses playback history and requires the stats.view permission.</Empty>
	{:else if status.data}
		{#if incomplete.length > 0}
			<Notice kind="warn" class="mb-gutter" title="Incomplete data">
				<ul class="list-inside list-disc">
					{#each incomplete as x (x.name)}<li>{x.name}: {x.why}</li>{/each}
				</ul>
			</Notice>
		{/if}
		{#if active === 'overview'}
			<LibraryOverview />
		{:else if active === 'watching'}
			<LibraryWatching />
		{:else if active === 'cold'}
			<LibraryCold />
		{:else if active === 'formats'}
			<LibraryFormats />
		{:else if active === 'items'}
			<LibraryItems />
		{:else if active === 'changes'}
			<LibraryChanges />
		{:else if active === 'duplicates'}
			<LibraryDuplicates />
		{/if}
	{:else}
		<div class="card space-y-2 p-pad" aria-hidden="true">
			{#each [0, 1, 2] as i (i)}<div class="skeleton h-8"></div>{/each}
		</div>
	{/if}
{:else}
	{#if status.error}
		<div class="mb-gutter"><ErrorState error={status.error} what="library sync status" onretry={loadStatus} compact /></div>
	{:else if status.data}
		<div class="mb-gutter"><SyncPanel status={status.data} onchange={loadStatus} /></div>
	{/if}

{#if libs.error}
	<ErrorState error={libs.error} what="libraries" onretry={load} />
{:else if !libs.data}
	<div class="card space-y-2 p-pad" aria-hidden="true">
		{#each [0, 1, 2, 3] as i (i)}<div class="skeleton h-8"></div>{/each}
	</div>
{:else if total === 0}
	<div class="card">
		<Empty icon="libraries" title="No libraries yet">
			Libraries appear after Waywatch syncs them from servers that support listing libraries (see the capability matrix
			on the Servers page).
		</Empty>
	</div>
{:else}
	<p class="sr-only" aria-live="polite">{total} libraries</p>
	<div class="space-y-5">
		{#each groups as g (g.id)}
			<section class="card" aria-labelledby="lib-{g.id}">
				<header class="flex items-center gap-2 px-pad pt-pad pb-2">
					<h2 id="lib-{g.id}" class="text-sm font-semibold">{g.name}</h2>
					{#if g.provider}<ProviderBadge provider={g.provider} />{/if}
					<span class="text-xs text-subtle">· {g.items.length} {g.items.length === 1 ? 'library' : 'libraries'}</span>
				</header>
				<div class="overflow-x-auto">
					<table class="table">
						<caption class="sr-only">Libraries on {g.name}</caption>
						<thead>
							<tr>
								<SortHeader key="name" sort={sort.current} onsort={sort.toggle}>Name</SortHeader>
								<SortHeader key="type" sort={sort.current} onsort={sort.toggle}>Type</SortHeader>
								<SortHeader key="items" sort={sort.current} onsort={sort.toggle} num>Items</SortHeader>
								<SortHeader key="updated" sort={sort.current} onsort={sort.toggle} first="desc">Updated</SortHeader>
							</tr>
						</thead>
						<tbody>
							{#each sort.apply(g.items) as l (l.id)}
								<tr>
									<th scope="row" class="font-medium text-fg">
										<span class="flex items-center gap-2">
											<Icon name={KIND_ICON[l.kind] ?? 'libraries'} class="text-subtle" />
											{l.name}
										</span>
									</th>
									<td class="text-muted">{KIND_LABEL[l.kind] ?? humanize(l.kind || 'other')}</td>
									<td class="num text-right">
										{#if l.item_count === null}
											<span class="text-subtle" title="This server did not report an item count for this library.">unknown</span>
										{:else}
											{formatNumber(l.item_count)}
										{/if}
									</td>
									<td class="text-muted" title={l.updated_at ? new Date(l.updated_at).toLocaleString() : undefined}>
										{relativeTime(l.updated_at, clock.now)}
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			</section>
		{/each}
	</div>
{/if}
{/if}
