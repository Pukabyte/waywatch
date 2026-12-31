<script lang="ts">
	import { resolve } from '$app/paths';
	import { directory } from '../../../directory.svelte.ts';
	import { live } from '../../../live.svelte.ts';
	import { can } from '../../../session.svelte.ts';
	import { providerLabel } from '../../../format.ts';
	import type { WidgetProps } from '../../../dashboard/layout.ts';
	import StatusDot from '../../StatusDot.svelte';
	import ErrorState from '../../ErrorState.svelte';
	import WidgetCard from '../WidgetCard.svelte';

	let { item, title }: WidgetProps = $props();
	const servers = $derived(directory.options);
	const known = $derived(directory.list !== null || live.loaded);
	const online = $derived(servers.filter((s) => s.status === 'online').length);
	// Small widgets list only the servers that need attention.
	const shown = $derived(item.size === 's' ? servers.filter((s) => s.status !== 'online') : servers);
	const message = (id: number) => live.snapshots[id]?.message ?? '';
</script>

<WidgetCard id="w-{item.key}" {title} href={resolve('servers')} linkLabel="Servers">
	{#if !known && directory.error}
		<div class="p-pad"><ErrorState error={new Error(directory.error)} what="servers" compact onretry={() => directory.load()} /></div>
	{:else if !known}
		<div class="space-y-2 p-pad"><div class="skeleton h-7 w-20"></div><div class="skeleton h-4"></div></div>
	{:else}
		<div class="px-pad pt-3">
			<p class="num text-3xl leading-9 font-semibold tracking-tight text-fg">{online} / {servers.length}</p>
			<p class="text-xs text-muted">
				{#if servers.length === 0}
					none monitored{#if can('servers.manage')}{' · '}<a class="link" href={resolve('servers') + '?add=1'}>add a server</a>{/if}
				{:else if online === servers.length}
					all online
				{:else}
					{servers.length - online} offline or unknown
				{/if}
			</p>
		</div>
		{#if shown.length}
			<ul class="mt-2 space-y-1.5 border-t border-line px-pad py-2 text-xs">
				{#each shown as s (s.id)}
					<li class="flex min-w-0 flex-wrap items-center gap-x-2">
						<StatusDot status={s.status} label={false} />
						<span class="truncate text-fg">{s.name}</span>
						{#if item.size !== 's'}<span class="text-subtle">{providerLabel(s.provider)}</span>{/if}
						{#if message(s.id)}<span class="min-w-0 basis-full truncate pl-4 text-muted">{message(s.id)}</span>{/if}
					</li>
				{/each}
			</ul>
		{:else}
			<div class="pb-pad"></div>
		{/if}
	{/if}
</WidgetCard>
