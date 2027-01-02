<script lang="ts">
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api } from '#lib/api.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { can, session } from '#lib/session.svelte.ts';
	import type { AutomatedRule, Catalog } from '#lib/rules.ts';
	import Icon, { type IconName } from '#lib/components/Icon.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import RulesSection from '#lib/components/rules/RulesSection.svelte';
	import RuleLog from '#lib/components/rules/RuleLog.svelte';

	type TabId = 'rules' | 'log';
	const TABS: { id: TabId; label: string; icon: IconName }[] = [
		{ id: 'rules', label: 'Rules', icon: 'zap' },
		{ id: 'log', label: 'Activity log', icon: 'history' }
	];
	const active = $derived.by<TabId>(() => {
		const want = page.url.searchParams.get('tab');
		return TABS.find((t) => t.id === want)?.id ?? 'rules';
	});
	const activeLabel = $derived(TABS.find((t) => t.id === active)?.label ?? '');
	const allowed = $derived(can('rules.view'));
	const manage = $derived.by(() => {
		if (!can('rules.manage')) return { allowed: false, reason: 'Changing automated rules requires the rules.manage permission.' };
		if (session.principal?.server_scope != null) {
			return {
				allowed: false,
				reason: 'Your account is restricted to specific servers, so it cannot change automated rules, which can watch every server.'
			};
		}
		return { allowed: true, reason: '' };
	});

	const catalog = new Async<Catalog>();
	const rules = new Async<AutomatedRule[]>();

	function loadCatalog() {
		return catalog.run((signal) => api.get<Catalog>('/api/v1/rules/catalog', { signal }), { keep: true });
	}
	function loadRules() {
		return rules.run(
			(signal) => api.get<{ rules: AutomatedRule[] }>('/api/v1/rules', { signal }).then((r) => r.rules ?? []),
			{ keep: true }
		);
	}
	async function reload() {
		await Promise.all([loadRules(), loadCatalog()]);
	}

	onMount(() => {
		if (!can('rules.view')) return;
		void reload();
	});

	const settings = $derived(catalog.data?.settings ?? null);
</script>

<a class="btn btn-secondary mb-4" href={resolve('/(app)/rules/api-requests')}>API request alerts</a>

<PageHeader
	title="Rules"
	description="Automated policies that watch playback and server health, then notify, message viewers or stop streams, with dry runs and tests first."
/>

{#if !allowed}
	<Empty icon="lock" title="No permission">Viewing automated rules requires the rules.view permission.</Empty>
{:else}
	<nav aria-label="Rule sections" class="-mx-4 mb-gutter overflow-x-auto px-4 lg:mx-0 lg:px-0">
		<ul class="tabs flex gap-1 border-b border-line">
			{#each TABS as t (t.id)}
				{@const isActive = t.id === active}
				<li>
					<a
						href={resolve('rules') + `?tab=${t.id}`}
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

	{#if settings}
		{#if !settings.allow_messages && !settings.allow_stops}
			<Notice kind="info" class="mb-gutter" title="Automated enforcement is off">
				Rules can notify and record what they would do, but none can message viewers or stop streams.
				{#if can('settings.manage')}
					An administrator can change this in <a class="underline" href={resolve('settings') + '?tab=enforcement'}>Settings, Rule enforcement</a>.
				{/if}
			</Notice>
		{:else}
			<Notice kind="warn" class="mb-gutter" title="Automated enforcement is allowed">
				Live rules opted in to enforcement may
				{settings.allow_messages && settings.allow_stops
					? 'message viewers and stop streams'
					: settings.allow_stops
						? 'stop streams (messaging viewers is off)'
						: 'message viewers (stopping streams is off)'}.
				{#if can('settings.manage')}
					<a class="underline" href={resolve('settings') + '?tab=enforcement'}>Change in Settings</a>.
				{/if}
			</Notice>
		{/if}
	{/if}

	{#if !manage.allowed && active === 'rules'}
		<Notice kind="info" class="mb-gutter" title="Read only">{manage.reason}</Notice>
	{/if}

	<div class="min-w-0" role="region" aria-label={activeLabel}>
		{#if active === 'rules'}
			{#if (catalog.error && !catalog.data) || (rules.error && !rules.data)}
				<ErrorState error={catalog.error ?? rules.error} what="automated rules" onretry={reload} />
			{:else if !catalog.data || !rules.data}
				<div class="space-y-2"><div class="skeleton h-10"></div><div class="skeleton h-8"></div><div class="skeleton h-8"></div></div>
			{:else}
				<RulesSection catalog={catalog.data} rules={rules.data} {manage} onchanged={reload} />
			{/if}
		{:else}
			<RuleLog rules={rules.data ?? []} />
		{/if}
	</div>
{/if}
