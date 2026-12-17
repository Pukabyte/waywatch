<script lang="ts">
	import { resolve } from '$app/paths';
	import { formatUptime, TONE_TEXT, uptimeTone } from '../../../ops.ts';
	import type { UptimeResponse } from '../../../ops-types.ts';
	import type { WidgetProps } from '../../../dashboard/layout.ts';
	import { SETTING_LABELS, settingsOf } from '../../../dashboard/widgets.ts';
	import { fixedServerNote, useShared, widgetServer } from '../../../dashboard/shared.svelte.ts';
	import ErrorState from '../../ErrorState.svelte';
	import Empty from '../../Empty.svelte';
	import UptimeBars from '../../incidents/UptimeBars.svelte';
	import WidgetCard from '../WidgetCard.svelte';

	let { item, title }: WidgetProps = $props();
	const s = $derived(settingsOf(item));
	const win = $derived(String(s.window));
	// Every uptime widget shares one request; the period only picks a column.
	const uptime = useShared<UptimeResponse>(() => ({ path: '/api/v1/uptime', query: { days: 30 } }));
	const server = $derived(widgetServer(s.server));
	const rows = $derived((uptime.data?.servers ?? []).filter((r) => !server || r.server_id === server));
	const note = $derived(
		[fixedServerNote(s.server), `${SETTING_LABELS.window.options?.[win] ?? win}, measured from the Waywatch host.`]
			.filter(Boolean)
			.join('. ')
	);
</script>

<WidgetCard id="w-{item.key}" {title} {note} href={resolve('incidents') + '?tab=uptime'} linkLabel="Uptime">
	{#if uptime.error}
		<div class="p-pad"><ErrorState error={uptime.error} what="uptime" onretry={uptime.retry} /></div>
	{:else if !uptime.data}
		<div class="space-y-2 p-pad">{#each [0, 1] as i (i)}<div class="skeleton h-10"></div>{/each}</div>
	{:else if rows.length === 0}
		<Empty icon="servers" title="No servers to measure">Uptime is recorded for every monitored server.</Empty>
	{:else}
		<ul class="divide-y divide-line">
			{#each rows as r (r.server_id)}
				{@const pct = r.uptime?.windows?.[win]?.uptime_pct ?? null}
				<li class="px-pad py-row">
					<div class="flex items-baseline gap-2">
						<span class="min-w-0 flex-1 truncate text-sm text-fg">{r.name}</span>
						<span class="num shrink-0 text-sm font-semibold {TONE_TEXT[uptimeTone(pct)]}">{formatUptime(pct)}</span>
					</div>
					{#if item.size !== 's' && r.uptime?.days?.length}
						<div class="mt-1.5"><UptimeBars days={r.uptime.days} label="Daily uptime of {r.name}, last {r.uptime.days.length} days" /></div>
					{/if}
				</li>
			{/each}
		</ul>
	{/if}
</WidgetCard>
