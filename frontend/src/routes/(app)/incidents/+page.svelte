<script lang="ts">
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { can } from '#lib/session.svelte.ts';
	import { directory } from '#lib/directory.svelte.ts';
	import Icon, { type IconName } from '#lib/components/Icon.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import IncidentsSection from '#lib/components/incidents/IncidentsSection.svelte';
	import IncidentDrawer from '#lib/components/incidents/IncidentDrawer.svelte';
	import UptimeSection from '#lib/components/incidents/UptimeSection.svelte';
	import MaintenanceSection from '#lib/components/incidents/MaintenanceSection.svelte';

	type TabId = 'incidents' | 'uptime' | 'maintenance';
	const TABS: { id: TabId; label: string; icon: IconName }[] = [
		{ id: 'incidents', label: 'Incidents', icon: 'flag' },
		{ id: 'uptime', label: 'Uptime', icon: 'chart' },
		{ id: 'maintenance', label: 'Maintenance', icon: 'calendar' }
	];
	const active = $derived.by<TabId>(() => {
		const want = page.url.searchParams.get('tab');
		return TABS.find((t) => t.id === want)?.id ?? 'incidents';
	});
	const allowed = $derived(can('incidents.view'));

	let drawerOpen = $state(false);
	let incidentId = $state<number | null>(null);
	let rev = $state(0);
	function openIncident(id: number) {
		incidentId = id;
		drawerOpen = true;
	}

	onMount(() => {
		if (!directory.list) void directory.load();
	});
</script>

<PageHeader
	title="Incidents"
	description="Outages detected by Waywatch or opened by an administrator, availability over time, and planned maintenance."
>
	{#if can('settings.manage')}
		<p class="mt-1 text-xs text-subtle">
			The public status page is configured in <a class="link" href={resolve('settings') + '?tab=status-page'}>Settings</a>.
		</p>
	{/if}
</PageHeader>

{#if !allowed}
	<Empty icon="lock" title="No permission">Incidents require the incidents.view permission.</Empty>
{:else}
	<nav aria-label="Incident sections" class="-mx-4 mb-gutter overflow-x-auto px-4 lg:mx-0 lg:px-0">
		<ul class="tabs flex gap-1 border-b border-line">
			{#each TABS as t (t.id)}
				{@const isActive = t.id === active}
				<li>
					<a
						href={resolve('incidents') + `?tab=${t.id}`}
						data-sveltekit-replacestate
						data-sveltekit-noscroll
						aria-current={isActive ? 'page' : undefined}
						class="-mb-px flex items-center gap-2 border-b-2 px-3 py-2 text-sm font-medium whitespace-nowrap transition-colors {isActive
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

	<div class="min-w-0" role="region" aria-label={TABS.find((t) => t.id === active)?.label}>
		{#if active === 'incidents'}
			<IncidentsSection onopen={openIncident} {rev} />
		{:else if active === 'uptime'}
			<UptimeSection onincident={openIncident} />
		{:else}
			<MaintenanceSection />
		{/if}
	</div>

	<IncidentDrawer bind:open={drawerOpen} {incidentId} onchanged={() => rev++} />
{/if}
