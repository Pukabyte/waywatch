<script lang="ts">
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { can } from '#lib/session.svelte.ts';
	import { SETTINGS_TABS, type SettingsTabId } from '#lib/settings-tabs.ts';
	import Icon from '#lib/components/Icon.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import AccountSection from '#lib/components/settings/AccountSection.svelte';
	import TokensSection from '#lib/components/settings/TokensSection.svelte';
	import AccountsSection from '#lib/components/settings/AccountsSection.svelte';
	import AuditSection from '#lib/components/settings/AuditSection.svelte';
	import BackupsSection from '#lib/components/settings/BackupsSection.svelte';
	import PrivacySection from '#lib/components/settings/PrivacySection.svelte';
	import MetricsSection from '#lib/components/settings/MetricsSection.svelte';
	import AppearanceSection from '#lib/components/settings/AppearanceSection.svelte';
	import BadgePackSection from '#lib/components/settings/BadgePackSection.svelte';
	import AboutSection from '#lib/components/settings/AboutSection.svelte';
	import RuleEnforcementSection from '#lib/components/settings/RuleEnforcementSection.svelte';

	import ContactsSection from '#lib/components/settings/ContactsSection.svelte';
	import PeopleSection from '#lib/components/settings/PeopleSection.svelte';
	import StatusPageSection from '#lib/components/settings/StatusPageSection.svelte';

	const tabs = $derived(SETTINGS_TABS.filter((t) => !t.perm || can(t.perm)));
	const active = $derived.by<SettingsTabId>(() => {
		const want = page.url.searchParams.get('tab');
		return tabs.find((t) => t.id === want)?.id ?? 'account';
	});
	const activeLabel = $derived(tabs.find((t) => t.id === active)?.label ?? '');
</script>

<PageHeader title="Settings" description="Your account, access, data safety and how Waywatch looks." />

<div class="grid grid-cols-1 gap-gutter lg:grid-cols-[13rem_minmax(0,1fr)]">
	<nav aria-label="Settings sections" class="-mx-4 overflow-x-auto px-4 lg:mx-0 lg:px-0">
		<ul class="flex gap-1 lg:flex-col">
			{#each tabs as t (t.id)}
				{@const isActive = t.id === active}
				<li>
					<a
						href={resolve('settings') + `?tab=${t.id}`}
						data-sveltekit-replacestate
						data-sveltekit-noscroll
						aria-current={isActive ? 'page' : undefined}
						class="flex items-center gap-2 rounded-md px-3 py-2 text-sm font-medium whitespace-nowrap transition-colors {isActive
							? 'bg-accent-soft text-fg'
							: 'text-muted hover:bg-hover hover:text-fg'}"
					>
						<Icon name={t.icon} size={16} class={isActive ? 'text-accent' : 'text-subtle'} />
						{t.label}
					</a>
				</li>
			{/each}
		</ul>
	</nav>

	<div class="min-w-0" aria-label={activeLabel} role="region">
		{#if active === 'account'}
			<AccountSection />
		{:else if active === 'tokens'}
			<TokensSection />
		{:else if active === 'accounts'}
			<AccountsSection />
		{:else if active === 'audit'}
			<AuditSection />
		{:else if active === 'backups'}
			<BackupsSection />
		{:else if active === 'privacy'}
			<PrivacySection />
		{:else if active === 'metrics'}
			<MetricsSection />
		{:else if active === 'enforcement'}
			<RuleEnforcementSection />
		{:else if active === 'people'}
			<div class="space-y-5">
				<PeopleSection />
				<ContactsSection />
			</div>
		{:else if active === 'status-page'}
			<StatusPageSection />
		{:else if active === 'appearance'}
			<div class="space-y-5">
				<AppearanceSection />
				{#if can('settings.manage')}<BadgePackSection />{/if}
			</div>
		{:else}
			<AboutSection />
		{/if}
	</div>
</div>
