<script lang="ts">
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { can } from '#lib/session.svelte.ts';
	import Icon, { type IconName } from '#lib/components/Icon.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import AgentsSection from '#lib/components/infra/AgentsSection.svelte';
	import ProbesSection from '#lib/components/infra/ProbesSection.svelte';

	type TabId = 'agents' | 'probes';
	const TABS: { id: TabId; label: string; icon: IconName }[] = [
		{ id: 'agents', label: 'Agents', icon: 'cpu' },
		{ id: 'probes', label: 'Probes', icon: 'signal' }
	];
	const active = $derived<TabId>(page.url.searchParams.get('tab') === 'probes' ? 'probes' : 'agents');
	const allowed = $derived(can('infrastructure.manage'));
</script>

<PageHeader
	title="Infrastructure"
	description="Host metrics from monitoring agents, and checks run from each probe location."
/>

{#if !allowed}
	<Empty icon="lock" title="No permission">Infrastructure requires the infrastructure.manage permission.</Empty>
{:else}
	<nav aria-label="Infrastructure sections" class="-mx-4 mb-gutter overflow-x-auto px-4 lg:mx-0 lg:px-0">
		<ul class="flex gap-1 border-b border-line">
			{#each TABS as t (t.id)}
				{@const isActive = t.id === active}
				<li>
					<a
						href={resolve('infrastructure') + `?tab=${t.id}`}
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

	<div class="min-w-0" role="region" aria-label={active === 'agents' ? 'Agents' : 'Probes'}>
		{#if active === 'agents'}
			<AgentsSection />
		{:else}
			<ProbesSection />
		{/if}
	</div>
{/if}
