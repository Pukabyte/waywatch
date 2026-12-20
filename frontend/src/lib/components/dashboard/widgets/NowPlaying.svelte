<script lang="ts">
	import { resolve } from '$app/paths';
	import { clock } from '../../../clock.svelte.ts';
	import { live, livePosition } from '../../../live.svelte.ts';
	import { directory } from '../../../directory.svelte.ts';
	import { can } from '../../../session.svelte.ts';
	import { itemTitles, progressPct, toMs } from '../../../format.ts';
	import type { WidgetProps } from '../../../dashboard/layout.ts';
	import { settingsOf } from '../../../dashboard/widgets.ts';
	import { fixedServerNote, widgetServer } from '../../../dashboard/shared.svelte.ts';
	import { liveAsOf, sessionsOn } from '../../../dashboard/live-data.ts';
	import Poster from '../../Poster.svelte';
	import MethodBadge from '../../MethodBadge.svelte';
	import Empty from '../../Empty.svelte';
	import WidgetCard from '../WidgetCard.svelte';

	let { item, title }: WidgetProps = $props();
	const s = $derived(settingsOf(item));
	const limit = $derived(Number(s.limit));
	const sessions = $derived(sessionsOn(widgetServer(s.server)));
	const note = $derived([fixedServerNote(s.server), liveAsOf()].filter(Boolean).join(' · '));
	const noServers = $derived((directory.list ?? live.servers).length === 0);
</script>

<WidgetCard id="w-{item.key}" {title} {note} href={resolve('activity')} linkLabel="Live Activity">
	{#if !live.loaded}
		<div class="space-y-2 p-pad">{#each [0, 1, 2] as i (i)}<div class="skeleton h-12"></div>{/each}</div>
	{:else if sessions.length === 0}
		<Empty icon="activity" title="Nothing is playing right now">
			{#if noServers}
				No servers are being monitored yet.
				{#if can('servers.manage')}<a class="link" href={resolve('servers')}>Add a server</a>.{/if}
			{:else}
				Streams appear here the moment they start.
			{/if}
		</Empty>
	{:else}
		<ul class="divide-y divide-line">
			{#each sessions.slice(0, limit) as x (`${x.server_id}:${x.id}`)}
				{@const t = itemTitles(x.item)}
				{@const pos = livePosition(x, toMs(live.snapshots[x.server_id]?.observed_at), clock.now)}
				{@const pct = progressPct(pos, x.item.duration_ms)}
				<li class="relative flex items-center gap-3 px-pad py-row hover:bg-raised/50">
					<Poster serverId={x.server_id} itemId={x.item.image_item_id || x.item.id} type={x.item.type} width={80} class="aspect-[2/3] w-8 shrink-0 rounded" />
					<div class="min-w-0 flex-1">
						<p class="truncate text-sm font-medium text-fg">
							<a
								class="after:absolute after:inset-0 hover:underline"
								href={resolve('activity') + '?session=' + encodeURIComponent(`${x.server_id}:${x.id}`)}
								title="Show this stream's details"
							>{t.primary}{t.secondary ? ` · ${t.secondary}` : ''}</a>
						</p>
						<p class="truncate text-xs text-muted">{x.user_name} · {x.client} · {x.server_name}</p>
						<div class="mt-1 h-1 overflow-hidden rounded-full bg-raised" aria-hidden="true">
							{#if pct !== null}<div class="h-full {x.state === 'paused' ? 'bg-subtle' : 'bg-accent'}" style="width: {pct}%"></div>{/if}
						</div>
					</div>
					<div class="hidden shrink-0 flex-col items-end gap-1 sm:flex">
						<MethodBadge method={x.method} />
						<span class="text-xs {x.state === 'paused' ? 'text-warn' : 'text-subtle'}">{x.state === 'paused' ? 'Paused' : 'Playing'}</span>
					</div>
				</li>
			{/each}
		</ul>
		{#if sessions.length > limit}
			<p class="border-t border-line px-pad py-2 text-xs text-muted">
				and {sessions.length - limit} more on <a class="link" href={resolve('activity')}>Live Activity</a>
			</p>
		{/if}
	{/if}
</WidgetCard>
