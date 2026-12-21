<script lang="ts">
	import { resolve } from '$app/paths';
	import { clock } from '../../../clock.svelte.ts';
	import { formatDuration, itemTitles, relativeTime } from '../../../format.ts';
	import type { HistoryList } from '../../../types.ts';
	import type { WidgetProps } from '../../../dashboard/layout.ts';
	import { settingsOf } from '../../../dashboard/widgets.ts';
	import { fixedServerNote, useShared, widgetServer } from '../../../dashboard/shared.svelte.ts';
	import Poster from '../../Poster.svelte';
	import ErrorState from '../../ErrorState.svelte';
	import Empty from '../../Empty.svelte';
	import WidgetCard from '../WidgetCard.svelte';

	let { item, title }: WidgetProps = $props();
	const s = $derived(settingsOf(item));
	// Every "Recently watched" widget on a server shares one request for the
	// largest row count; each shows as many rows as it is set to.
	const recent = useShared<HistoryList>(() => ({
		path: '/api/v1/history',
		query: { limit: 20, server_id: widgetServer(s.server) }
	}));
	const rows = $derived((recent.data?.items ?? []).slice(0, Number(s.limit)));
</script>

<WidgetCard id="w-{item.key}" {title} note={fixedServerNote(s.server)} href={resolve('history')} linkLabel="History">
	{#if recent.error}
		<div class="p-pad"><ErrorState error={recent.error} what="recent history" onretry={recent.retry} /></div>
	{:else if !recent.data}
		<div class="space-y-2 p-pad">{#each [0, 1, 2, 3] as i (i)}<div class="skeleton h-9"></div>{/each}</div>
	{:else if rows.length === 0}
		<Empty icon="history" title="No finished plays yet">Plays are recorded when they end.</Empty>
	{:else}
		<ul class="divide-y divide-line/60">
			{#each rows as h (h.id)}
				{@const t = itemTitles(h)}
				<li>
					<a href={resolve('history') + `?play=${h.id}`} class="flex items-center gap-3.5 px-pad py-2.5 transition-colors hover:bg-hover">
						<Poster serverId={h.server_id} itemId={h.item_id} type={h.item_type} width={96} class="aspect-[2/3] w-8 shrink-0 rounded shadow-sm ring-1 ring-white/10" />
						<div class="min-w-0 flex-1">
							<p class="truncate text-sm font-medium text-fg">{t.primary}{t.secondary ? ` · ${t.secondary}` : ''}</p>
							<p class="truncate text-xs text-muted">{h.user_name} · <span class="num">{relativeTime(h.stopped_at ?? h.started_at, clock.now)}</span></p>
						</div>
						<span class="num shrink-0 text-xs text-muted">{formatDuration(h.watched_ms)}</span>
					</a>
				</li>
			{/each}
		</ul>
	{/if}
</WidgetCard>
