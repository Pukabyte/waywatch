<script lang="ts">
	import { resolve } from '$app/paths';
	import { clock } from '../../../clock.svelte.ts';
	import { inbox } from '../../../inbox.svelte.ts';
	import { relativeTime } from '../../../format.ts';
	import type { WidgetProps } from '../../../dashboard/layout.ts';
	import { settingsOf } from '../../../dashboard/widgets.ts';
	import ErrorState from '../../ErrorState.svelte';
	import Empty from '../../Empty.svelte';
	import SeverityMark from '../../notifications/SeverityMark.svelte';
	import WidgetCard from '../WidgetCard.svelte';

	let { item, title }: WidgetProps = $props();
	const s = $derived(settingsOf(item));
	const unreadOnly = $derived(s.show === 'unread');
	// The notification bell keeps this list current over the live stream.
	const rows = $derived(inbox.items.filter((n) => !unreadOnly || !n.read).slice(0, Number(s.limit)));
</script>

<WidgetCard
	id="w-{item.key}"
	{title}
	note={inbox.loaded ? `${inbox.unread} unread` : ''}
	href={resolve('notifications') + '?tab=inbox'}
	linkLabel="Inbox"
>
	{#if !inbox.loaded && inbox.error}
		<div class="p-pad"><ErrorState error={inbox.error} what="notifications" onretry={() => inbox.refresh()} /></div>
	{:else if !inbox.loaded}
		<div class="space-y-2 p-pad">{#each [0, 1, 2] as i (i)}<div class="skeleton h-9"></div>{/each}</div>
	{:else if rows.length === 0}
		<Empty icon="inbox" title={unreadOnly ? 'Nothing unread' : 'No notifications'}>
			In-app notifications from your notification rules appear here.
		</Empty>
	{:else}
		<ul class="divide-y divide-line">
			{#each rows as n (n.id)}
				<li class="flex items-start gap-2.5 px-pad py-row">
					<span class="mt-0.5"><SeverityMark severity={n.severity} /></span>
					<div class="min-w-0 flex-1">
						<p class="truncate text-sm {n.read ? 'text-muted' : 'font-medium text-fg'}">
							{n.title}{#if !n.read}<span class="sr-only"> (unread)</span>{/if}
						</p>
						<p class="text-xs text-subtle"><span class="num">{relativeTime(n.ts, clock.now)}</span>{#if n.test}{' · test'}{/if}</p>
					</div>
				</li>
			{/each}
		</ul>
	{/if}
</WidgetCard>
