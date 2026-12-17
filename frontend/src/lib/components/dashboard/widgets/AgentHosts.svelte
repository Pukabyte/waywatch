<script lang="ts">
	import { resolve } from '$app/paths';
	import { clock } from '../../../clock.svelte.ts';
	import { relativeTime } from '../../../format.ts';
	import { formatMetric, summarize, type AgentWithLatest } from '../../../infra.ts';
	import type { WidgetProps } from '../../../dashboard/layout.ts';
	import { useShared } from '../../../dashboard/shared.svelte.ts';
	import ErrorState from '../../ErrorState.svelte';
	import Empty from '../../Empty.svelte';
	import StatusChip from '../../infra/StatusChip.svelte';
	import WidgetCard from '../WidgetCard.svelte';

	let { item, title }: WidgetProps = $props();
	const agents = useShared<{ agents: AgentWithLatest[] }>(() => ({ path: '/api/v1/agents' }));
	// Hosts that report metrics; revoked agents are history.
	const hosts = $derived(
		(agents.data?.agents ?? []).filter((a) => a.status !== 'revoked' && (a.roles ?? []).includes('metrics'))
	);
	const wide = $derived(item.size !== 's');
</script>

<WidgetCard id="w-{item.key}" {title} href={resolve('infrastructure')} linkLabel="Infrastructure">
	{#if agents.error}
		<div class="p-pad"><ErrorState error={agents.error} what="monitoring agents" onretry={agents.retry} /></div>
	{:else if !agents.data}
		<div class="space-y-2 p-pad">{#each [0, 1] as i (i)}<div class="skeleton h-10"></div>{/each}</div>
	{:else if hosts.length === 0}
		<Empty icon="cpu" title="No monitored hosts">
			Install the Waywatch agent on a media server host to see its CPU, memory, disk and GPU use.
		</Empty>
	{:else}
		<ul class="divide-y divide-line">
			{#each hosts as a (a.id)}
				{@const m = summarize(a.latest)}
				{@const fresh = a.status === 'online'}
				<li class="px-pad py-row">
					<div class="flex items-center gap-2">
						<span class="min-w-0 flex-1 truncate text-sm font-medium text-fg">{a.name}</span>
						<StatusChip status={a.status} />
					</div>
					<dl class="mt-1 grid gap-x-3 gap-y-0.5 text-xs {wide ? 'grid-cols-4' : 'grid-cols-2'} {fresh ? '' : 'opacity-70'}">
						{#each [['CPU', m.cpu, ''], ['Memory', m.mem, ''], ['Disk', m.disk?.value, m.disk?.label ?? ''], ['GPU', m.gpu?.value, m.gpu?.label ?? '']] as const as [label, v, detail] (label)}
							<div class="flex min-w-0 items-baseline gap-1" title={detail || undefined}>
								<dt class="text-subtle">{label}</dt>
								<dd class="num truncate text-fg">{formatMetric(v, 'percent')}</dd>
							</div>
						{/each}
					</dl>
					{#if !fresh && a.last_seen_at}
						<p class="mt-0.5 text-xs text-subtle">Last report <span class="num">{relativeTime(a.last_seen_at, clock.now)}</span></p>
					{/if}
				</li>
			{/each}
		</ul>
	{/if}
</WidgetCard>
