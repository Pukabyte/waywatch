<script lang="ts">
	import { untrack } from 'svelte';
	import { api } from '#lib/api.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { scope } from '#lib/directory.svelte.ts';
	import { clock } from '#lib/clock.svelte.ts';
	import { formatNumber, humanize, relativeTime } from '#lib/format.ts';
	import type { Library, ProviderKind } from '#lib/types.ts';
	import { directory } from '#lib/directory.svelte.ts';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import Icon, { type IconName } from '#lib/components/Icon.svelte';
	import ProviderBadge from '#lib/components/ProviderBadge.svelte';

	const libs = new Async<{ items: Library[] }>();

	function load() {
		void libs.run(
			(signal) => api.get<{ items: Library[] }>('/api/v1/libraries', { query: { server_id: scope.serverId }, signal }),
			{ keep: true }
		);
	}

	$effect(() => {
		void scope.serverId;
		untrack(load);
	});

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
</script>

<PageHeader title="Libraries" description="Media libraries reported by your servers." />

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
								<th scope="col">Name</th>
								<th scope="col">Type</th>
								<th scope="col" class="text-right">Items</th>
								<th scope="col">Updated</th>
							</tr>
						</thead>
						<tbody>
							{#each g.items as l (l.id)}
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
