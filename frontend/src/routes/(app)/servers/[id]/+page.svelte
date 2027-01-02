<script lang="ts">
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { directory } from '#lib/directory.svelte.ts';
	import { live } from '#lib/live.svelte.ts';
	import { can } from '#lib/session.svelte.ts';
	import { hasCap } from '#lib/capabilities.ts';
	import { SERVER_TABS, serverTabs } from '#lib/server-log.ts';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import ProviderBadge from '#lib/components/ProviderBadge.svelte';
	import StatusDot from '#lib/components/StatusDot.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import TasksTable from '#lib/components/servers/TasksTable.svelte';
	import ServerDevices from '#lib/components/servers/ServerDevices.svelte';
	import ActivityLog from '#lib/components/servers/ActivityLog.svelte';

	onMount(() => void directory.load());

	const server = $derived(directory.list?.find((s) => String(s.id) === page.params.id));
	const tabs = $derived(serverTabs(can));
	const active = $derived(tabs.find((t) => t.id === page.url.searchParams.get('tab')) ?? tabs[0] ?? SERVER_TABS[0]);
	const cap = $derived(server?.capabilities[active.cap]);
</script>

<div class="mb-3">
	<a href={resolve('servers')} class="inline-flex items-center gap-1 text-sm text-muted hover:text-fg">
		<Icon name="chevron-left" size={14} /> Servers
	</a>
</div>

{#if server}
	<PageHeader title={server.name}>
		<div class="flex flex-wrap items-center gap-2 text-sm text-muted">
			<ProviderBadge provider={server.provider} />
			<StatusDot status={server.enabled ? (live.snapshots[server.id]?.status ?? server.status) : 'disabled'} />
			{#if server.version}<span class="text-subtle">Version {server.version}</span>{/if}
		</div>
	</PageHeader>

	<nav aria-label="Server sections" class="card mb-gutter overflow-x-auto">
		<ul class="tabs flex min-w-max gap-1 px-2 pt-1">
			{#each tabs as t (t.id)}
				{@const isActive = t.id === active.id}
				<li>
					<a
						href={resolve(`servers/${server.id}`) + `?tab=${t.id}`}
						data-sveltekit-replacestate
						data-sveltekit-noscroll
						aria-current={isActive ? 'page' : undefined}
						class="-mb-px flex items-center gap-2 border-b-2 px-3 py-2.5 text-sm font-medium whitespace-nowrap transition-colors {isActive
							? 'border-accent text-fg'
							: 'border-transparent text-muted hover:text-fg'}"
					>
						<Icon name={t.icon} size={16} class={isActive ? 'text-accent' : 'text-subtle'} />
						{t.label}
					</a>
				</li>
			{/each}
		</ul>
	</nav>

	<div class="min-w-0" role="region" aria-label={active.label}>
		{#if !server.enabled}
			<div class="card"><Empty icon="power" title="This server is disabled">Enable it on the Servers page to read this.</Empty></div>
		{:else if !hasCap(server.capabilities, active.cap)}
			<div class="card"><Empty icon={active.icon} title="Not available on this server">{cap?.note ?? ''}</Empty></div>
		{:else if active.id === 'tasks'}
			<TasksTable serverId={server.id} note={cap?.note} />
		{:else if active.id === 'devices'}
			<ServerDevices serverId={server.id} note={cap?.note} />
		{:else}
			<ActivityLog serverId={server.id} note={cap?.note} />
		{/if}
	</div>
{:else if directory.error}
	<PageHeader title="Server" />
	<ErrorState error={new Error(directory.error)} what="this server" onretry={() => directory.load()} />
{:else if directory.list}
	<PageHeader title="Server not found" />
	<div class="card"><Empty icon="servers" title="This server does not exist">It may have been deleted from Waywatch.</Empty></div>
{:else}
	<PageHeader title="Server" />
	<div class="skeleton h-40 rounded-card"></div>
{/if}
