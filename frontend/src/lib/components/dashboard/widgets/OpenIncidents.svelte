<script lang="ts">
	import { resolve } from '$app/paths';
	import { clock } from '../../../clock.svelte.ts';
	import { directory } from '../../../directory.svelte.ts';
	import { formatDuration, relativeTime } from '../../../format.ts';
	import { INCIDENT_SEVERITY, TONE_TEXT } from '../../../ops.ts';
	import type { Incident } from '../../../ops-types.ts';
	import type { WidgetProps } from '../../../dashboard/layout.ts';
	import { settingsOf } from '../../../dashboard/widgets.ts';
	import { fixedServerNote, useShared, widgetServer } from '../../../dashboard/shared.svelte.ts';
	import ErrorState from '../../ErrorState.svelte';
	import Empty from '../../Empty.svelte';
	import WidgetCard from '../WidgetCard.svelte';

	let { item, title }: WidgetProps = $props();
	const s = $derived(settingsOf(item));
	const list = useShared<{ incidents: Incident[] }>(() => ({
		path: '/api/v1/incidents',
		query: { status: 'open', limit: 50, server_id: widgetServer(s.server) }
	}));
	const all = $derived(list.data?.incidents ?? []);
	const rows = $derived(all.slice(0, Number(s.limit)));
	const servers = (inc: Incident) => inc.server_ids.map((id) => directory.name(id)).join(', ');
</script>

<WidgetCard id="w-{item.key}" {title} note={fixedServerNote(s.server)} href={resolve('incidents')} linkLabel="Incidents">
	{#if list.error}
		<div class="p-pad"><ErrorState error={list.error} what="incidents" onretry={list.retry} /></div>
	{:else if !list.data}
		<div class="space-y-2 p-pad">{#each [0, 1] as i (i)}<div class="skeleton h-10"></div>{/each}</div>
	{:else if rows.length === 0}
		<Empty icon="check-circle" title="No open incidents">Outages Waywatch detects, and incidents an administrator opens, appear here.</Empty>
	{:else}
		<ul class="divide-y divide-line">
			{#each rows as inc (inc.id)}
				{@const sev = INCIDENT_SEVERITY[inc.severity] ?? INCIDENT_SEVERITY.major}
				<li class="flex items-start gap-3 px-pad py-row">
					<span class="badge mt-0.5 {TONE_TEXT[sev.tone]}">{sev.label}</span>
					<div class="min-w-0 flex-1">
						<p class="truncate text-sm font-medium text-fg">{inc.title}</p>
						<p class="truncate text-xs text-muted">
							{servers(inc) || inc.region || (inc.origin === 'automatic' ? 'Automatic' : 'Manual')} ·
							<span class="num">started {relativeTime(inc.started_at, clock.now)}</span>
							{#if item.size !== 's'}· open for <span class="num">{formatDuration(clock.now - inc.started_at)}</span>{/if}
						</p>
					</div>
				</li>
			{/each}
		</ul>
		{#if all.length > rows.length}
			<p class="border-t border-line px-pad py-2 text-xs text-muted">
				and {all.length - rows.length} more on <a class="link" href={resolve('incidents')}>Incidents</a>
			</p>
		{/if}
	{/if}
</WidgetCard>
