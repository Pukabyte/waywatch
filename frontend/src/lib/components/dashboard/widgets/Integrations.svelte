<script lang="ts">
	import { resolve } from '$app/paths';
	import { displayStatus, type Integration } from '../../../integrations.ts';
	import type { WidgetProps } from '../../../dashboard/layout.ts';
	import { useShared } from '../../../dashboard/shared.svelte.ts';
	import ServiceLogo from '../../ServiceLogo.svelte';
	import ErrorState from '../../ErrorState.svelte';
	import Empty from '../../Empty.svelte';
	import IntegrationStatus from '../../integrations/IntegrationStatus.svelte';
	import WidgetCard from '../WidgetCard.svelte';

	let { item, title }: WidgetProps = $props();
	const list = useShared<{ integrations: Integration[] }>(() => ({ path: '/api/v1/integrations' }));
	const RANK: Record<string, number> = { error: 0, warning: 1, unknown: 2, pending: 3, ok: 4, disabled: 5 };
	// Problems first.
	const rows = $derived(
		[...(list.data?.integrations ?? [])].sort(
			(a, b) => RANK[displayStatus(a)] - RANK[displayStatus(b)] || a.name.localeCompare(b.name)
		)
	);
	const healthy = $derived(rows.filter((r) => displayStatus(r) === 'ok').length);
	const enabled = $derived(rows.filter((r) => r.enabled).length);
</script>

<WidgetCard
	id="w-{item.key}"
	{title}
	note={list.data && rows.length ? `${healthy} of ${enabled} enabled integrations healthy.` : ''}
	href={resolve('integrations')}
	linkLabel="Integrations"
>
	{#if list.error}
		<div class="p-pad"><ErrorState error={list.error} what="integrations" onretry={list.retry} /></div>
	{:else if !list.data}
		<div class="space-y-2 p-pad">{#each [0, 1] as i (i)}<div class="skeleton h-8"></div>{/each}</div>
	{:else if rows.length === 0}
		<Empty icon="link" title="No integrations">Connect services such as Sonarr, Radarr or a download client under Integrations.</Empty>
	{:else}
		<ul class="divide-y divide-line">
			{#each rows as it (it.id)}
				<li class="flex min-w-0 flex-wrap items-center gap-x-2 px-pad py-row">
					<ServiceLogo kind={it.kind} />
					<span class="min-w-0 flex-1 truncate text-sm text-fg">{it.name}</span>
					<IntegrationStatus status={displayStatus(it)} />
					{#if item.size !== 's' && it.enabled && it.state.message && displayStatus(it) !== 'ok'}
						<p class="basis-full truncate text-xs text-muted">{it.state.message}</p>
					{/if}
				</li>
			{/each}
		</ul>
	{/if}
</WidgetCard>
