<script lang="ts">
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { can } from '#lib/session.svelte.ts';
	import { inbox } from '#lib/inbox.svelte.ts';
	import { manageState, notifyData } from '#lib/notify-data.svelte.ts';
	import Icon, { type IconName } from '#lib/components/Icon.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import RulesSection from '#lib/components/notifications/RulesSection.svelte';
	import ChannelsSection from '#lib/components/notifications/ChannelsSection.svelte';
	import DeliveryLog from '#lib/components/notifications/DeliveryLog.svelte';
	import InboxSection from '#lib/components/notifications/InboxSection.svelte';
	import PushDevicesSection from '#lib/components/notifications/PushDevicesSection.svelte';

	type TabId = 'rules' | 'channels' | 'log' | 'inbox';
	const TABS: { id: TabId; label: string; icon: IconName }[] = [
		{ id: 'rules', label: 'Rules', icon: 'bell' },
		{ id: 'channels', label: 'Channels', icon: 'send' },
		{ id: 'log', label: 'Delivery log', icon: 'history' },
		{ id: 'inbox', label: 'Inbox', icon: 'inbox' }
	];
	const active = $derived.by<TabId>(() => {
		const want = page.url.searchParams.get('tab');
		return TABS.find((t) => t.id === want)?.id ?? 'rules';
	});
	const activeLabel = $derived(TABS.find((t) => t.id === active)?.label ?? '');
	const manage = $derived(manageState());
	const allowed = $derived(can('notifications.view'));

	onMount(() => {
		if (!can('notifications.view')) return;
		notifyData.loadCatalogs();
		void notifyData.loadChannels();
		void notifyData.loadRules();
	});
</script>

<PageHeader
	title="Notifications"
	description="Send alerts about playback, server health and new users or devices to Discord, email, in-app and more."
/>

{#if !allowed}
	<Empty icon="lock" title="No permission">Viewing notifications requires the notifications.view permission.</Empty>
{:else}
	<nav aria-label="Notification sections" class="relative -mx-4 mb-gutter overflow-x-auto px-4 lg:mx-0 lg:px-0">
		<ul class="tabs flex gap-1 border-b border-line">
			{#each TABS as t (t.id)}
				{@const isActive = t.id === active}
				<li>
					<a
						href={resolve('notifications') + `?tab=${t.id}`}
						data-sveltekit-replacestate
						data-sveltekit-noscroll
						aria-current={isActive ? 'page' : undefined}
						class="-mb-px flex items-center gap-2 border-b-2 px-3 py-2 text-sm font-medium whitespace-nowrap transition-colors {isActive
							? 'border-accent text-fg'
							: 'border-transparent text-muted hover:text-fg'}"
					>
						<Icon name={t.icon} size={16} class={isActive ? 'text-accent' : 'text-subtle'} />
						{t.label}
						{#if t.id === 'inbox' && inbox.unread > 0}
							<span class="badge num text-accent">{inbox.unread}<span class="sr-only"> unread</span></span>
						{/if}
					</a>
				</li>
			{/each}
		</ul>
	</nav>

	{#if !manage.allowed && active !== 'inbox' && active !== 'log'}
		<Notice kind="info" class="mb-gutter" title="Read only">{manage.reason}</Notice>
	{/if}

	<div class="min-w-0" role="region" aria-label={activeLabel}>
		{#if active === 'rules'}
			<RulesSection {manage} />
		{:else if active === 'channels'}
			<ChannelsSection {manage} />
		{:else if active === 'log'}
			<DeliveryLog />
		{:else}
			<div class="space-y-gutter">
				<PushDevicesSection canManage={manage.allowed} />
				<InboxSection />
			</div>
		{/if}
	</div>
{/if}
