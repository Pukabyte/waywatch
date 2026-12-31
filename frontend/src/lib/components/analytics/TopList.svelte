<script lang="ts">
	import type { TopItem, TopRank } from '../../types.ts';
	import { formatDuration, plural } from '../../format.ts';
	import ErrorState from '../ErrorState.svelte';
	import Poster from '../Poster.svelte';
	import { topItemKey } from '../../stats.ts';

	interface Props {
		title: string;
		note?: string;
		items: TopItem[] | null;
		loading?: boolean;
		error?: unknown;
		kind: 'movie' | 'show';
		/** What the list is ordered by; shown first under each title. */
		rank: TopRank;
		onretry?: () => void;
	}
	let { title, note, items, loading = false, error = null, kind, rank, onretry }: Props = $props();
	const figures = (it: TopItem): Record<TopRank, string> => ({
		watch_time: `${formatDuration(it.watched_ms)} watched`,
		plays: plural(it.plays, 'play'),
		viewers: plural(it.users, 'viewer')
	});
	const others = $derived((['viewers', 'plays', 'watch_time'] as const).filter((k) => k !== rank));
	const id = `tl-${Math.random().toString(36).slice(2, 8)}`;
</script>

<section class="card flex min-w-0 flex-col" aria-labelledby="{id}-t">
	<header class="px-pad pt-4">
		<h2 id="{id}-t" class="text-[0.9375rem] font-semibold tracking-tight text-fg">{title}</h2>
		{#if note}<p class="mt-0.5 text-xs text-subtle">{note}</p>{/if}
	</header>
	<div class="p-pad pt-3">
		{#if error}
			<ErrorState {error} what={title.toLowerCase()} {onretry} />
		{:else if loading && !items}
			<ul class="space-y-2" aria-hidden="true">
				{#each [0, 1, 2, 3, 4] as i (i)}
					<li class="flex items-center gap-3"><div class="skeleton h-12 w-8"></div><div class="skeleton h-4 flex-1"></div></li>
				{/each}
			</ul>
		{:else if !items || items.length === 0}
			<p class="py-6 text-center text-sm text-subtle">No {kind === 'movie' ? 'movies' : 'shows'} played in this period.</p>
		{:else}
			<ol class="divide-y divide-line">
				{#each items as it, i (topItemKey(it))}
					<li class="flex items-center gap-3 py-2">
						<span class="num w-5 shrink-0 text-right text-xs text-subtle">{i + 1}</span>
						<Poster
							serverId={it.server_id}
							itemId={it.image_item_id || it.item_id}
							width={80}
							type={kind === 'show' ? 'episode' : 'movie'}
							class="h-12 w-8 shrink-0 rounded-sm"
						/>
						<div class="min-w-0 flex-1">
							<p class="truncate text-sm font-medium text-fg">{it.series_title || it.title}</p>
							<p class="num text-xs text-muted">
								<span class="font-medium text-fg">{figures(it)[rank]}</span> · {others.map((k) => figures(it)[k].replace(' ', '\u00a0')).join(' · ')}
							</p>
						</div>
					</li>
				{/each}
			</ol>
		{/if}
	</div>
</section>
