<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { can } from '#lib/session.svelte.ts';
	import Icon, { type IconName } from '#lib/components/Icon.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import PlaybackSection from '#lib/components/diagnostics/PlaybackSection.svelte';
	import EndpointsSection from '#lib/components/diagnostics/EndpointsSection.svelte';
	import TranscodeInsightsSection from '#lib/components/diagnostics/TranscodeInsightsSection.svelte';
	import CompareSection from '#lib/components/diagnostics/CompareSection.svelte';
	import PlayDiagnosisDrawer from '#lib/components/diagnostics/PlayDiagnosisDrawer.svelte';

	type TabId = 'playback' | 'transcodes' | 'endpoints' | 'compare';
	const TABS: { id: TabId; label: string; icon: IconName }[] = [
		{ id: 'playback', label: 'Playback', icon: 'pulse' },
		{ id: 'transcodes', label: 'Transcode insights', icon: 'pulse' },
		{ id: 'endpoints', label: 'Endpoint tests', icon: 'globe' },
		{ id: 'compare', label: 'Compare', icon: 'chart' }
	];
	const active = $derived.by<TabId>(() => {
		const want = page.url.searchParams.get('tab');
		return TABS.find((t) => t.id === want)?.id ?? 'playback';
	});
	const allowed = $derived(can('diagnostics.run'));

	// ?play=<id> opens one play's diagnosis (linkable from elsewhere).
	const playParam = $derived(Number(page.url.searchParams.get('play')) || null);
	let drawerOpen = $state(false);
	let playId = $state<number | null>(null);
	$effect(() => {
		if (playParam) {
			playId = playParam;
			drawerOpen = true;
		}
	});

	function openPlay(id: number) {
		playId = id;
		drawerOpen = true;
	}
	function closed() {
		if (page.url.searchParams.has('play')) {
			const tab = page.url.searchParams.get('tab');
			void goto(resolve('diagnostics') + (tab ? `?tab=${encodeURIComponent(tab)}` : ''), { replace: true, reset: false });
		}
	}
	$effect(() => {
		if (!drawerOpen) closed();
	});
</script>

<PageHeader
	title="Diagnostics"
	description="Why playback was converted, slow or interrupted, with the evidence for each conclusion, plus bounded tests of the addresses viewers use."
/>

{#if !allowed}
	<Empty icon="lock" title="No permission">Diagnostics require the diagnostics.run permission.</Empty>
{:else}
	<nav aria-label="Diagnostics sections" class="-mx-4 mb-gutter overflow-x-auto px-4 lg:mx-0 lg:px-0">
		<ul class="tabs flex gap-1 border-b border-line">
			{#each TABS as t (t.id)}
				{@const isActive = t.id === active}
				<li>
					<a
						href={resolve('diagnostics') + `?tab=${t.id}`}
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
		{#if active === 'playback'}
			<PlaybackSection onplay={openPlay} />
		{:else if active === 'transcodes'}
			<TranscodeInsightsSection onplay={openPlay} />
		{:else if active === 'endpoints'}
			<EndpointsSection />
		{:else}
			<CompareSection />
		{/if}
	</div>

	<PlayDiagnosisDrawer bind:open={drawerOpen} {playId} />
{/if}
