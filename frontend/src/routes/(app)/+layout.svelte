<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { appPath } from '#lib/apppath.ts';
	import { can, logout, session } from '#lib/session.svelte.ts';
	import { live } from '#lib/live.svelte.ts';
	import { directory, scope, setScope } from '#lib/directory.svelte.ts';
	import { prefs, applyPrefs } from '#lib/prefs.svelte.ts';
	import { installApp } from '#lib/install.svelte.ts';
	import { providerLabel } from '#lib/format.ts';
	import type { Permission } from '#lib/types.ts';
	import Icon, { type IconName } from '#lib/components/Icon.svelte';
	import Logo from '#lib/components/Logo.svelte';
	import QuickSearch from '#lib/components/QuickSearch.svelte';
	import RailTooltip from '#lib/components/RailTooltip.svelte';
	import ConnectionIndicator from '#lib/components/ConnectionIndicator.svelte';
	import NotificationBell from '#lib/components/notifications/NotificationBell.svelte';
	import type { LayoutProps } from './$types';

	let { children }: LayoutProps = $props();

	// Listen for the browser's install prompt from the start, so Settings can use it.
	installApp.start();

	type NavPath =
		| ''
		| 'activity'
		| 'history'
		| 'analytics'
		| 'users'
		| 'libraries'
		| 'devices'
		| 'servers'
		| 'diagnostics'
		| 'incidents'
		| 'infrastructure'
		| 'notifications'
		| 'reports'
		| 'integrations'
		| 'requests'
		| 'rules'
		| 'settings';
	interface NavItem {
		path: NavPath;
		label: string;
		icon: IconName;
		perm?: Permission;
	}
	const NAV: NavItem[] = [
		{ path: '', label: 'Overview', icon: 'overview' },
		{ path: 'activity', label: 'Live Activity', icon: 'activity', perm: 'activity.view' },
		{ path: 'history', label: 'History', icon: 'history', perm: 'history.view' },
		{ path: 'analytics', label: 'Analytics', icon: 'analytics', perm: 'stats.view' },
		{ path: 'users', label: 'Users', icon: 'users', perm: 'users.view' },
		{ path: 'libraries', label: 'Libraries', icon: 'libraries', perm: 'libraries.view' },
		{ path: 'devices', label: 'Devices', icon: 'devices', perm: 'users.view' },
		{ path: 'servers', label: 'Servers', icon: 'servers', perm: 'servers.view' },
		{ path: 'diagnostics', label: 'Diagnostics', icon: 'pulse', perm: 'diagnostics.run' },
		{ path: 'incidents', label: 'Incidents', icon: 'flag', perm: 'incidents.view' },
		{ path: 'infrastructure', label: 'Infrastructure', icon: 'cpu', perm: 'infrastructure.manage' },
		{ path: 'notifications', label: 'Notifications', icon: 'bell', perm: 'notifications.view' },
		{ path: 'reports', label: 'Reports', icon: 'report', perm: 'reports.view' },
		{ path: 'integrations', label: 'Integrations', icon: 'link', perm: 'integrations.view' },
		{ path: 'requests', label: 'Requests', icon: 'inbox', perm: 'integrations.view' },
		{ path: 'rules', label: 'Rules', icon: 'zap', perm: 'rules.view' },
		{ path: 'settings', label: 'Settings', icon: 'settings' }
	];
	const nav = $derived(NAV.filter((n) => !n.perm || can(n.perm)));
	const navGroups = $derived([
		{ label: 'Watch', items: nav.filter((n) => ['', 'activity', 'history', 'analytics'].includes(n.path)) },
		{ label: 'Library & people', items: nav.filter((n) => ['users', 'libraries', 'devices', 'requests'].includes(n.path)) },
		{ label: 'Operations', items: nav.filter((n) => ['servers', 'diagnostics', 'incidents', 'infrastructure'].includes(n.path)) },
		{ label: 'Workspace', items: nav.filter((n) => ['notifications', 'reports', 'integrations', 'rules', 'settings'].includes(n.path)) }
	].filter((group) => group.items.length));

	function isActive(path: NavPath): boolean {
		const p = appPath(page.url.pathname);
		return path === '' ? p === '/' : p === `/${path}` || p.startsWith(`/${path}/`);
	}

	let mobileOpen = $state(false);
	let mobileDialog: HTMLDialogElement | undefined = $state();
	$effect(() => {
		if (!mobileDialog) return;
		if (mobileOpen && !mobileDialog.open) mobileDialog.showModal();
		else if (!mobileOpen && mobileDialog.open) mobileDialog.close();
	});
	// Close the mobile menu on navigation.
	$effect(() => {
		void page.url.pathname;
		mobileOpen = false;
	});

	let online = $state(typeof navigator === 'undefined' ? true : navigator.onLine);

	function toggleSidebar() {
		prefs.sidebarCollapsed = !prefs.sidebarCollapsed;
		applyPrefs();
	}

	let sidebar: HTMLElement | undefined = $state();

	// Fades whichever end of the menu has more to scroll to, and keeps the
	// current page's link in view when the menu is taller than the window.
	function scrollEdges(node: HTMLElement) {
		const update = () => {
			node.toggleAttribute('data-more-above', node.scrollTop > 1);
			node.toggleAttribute('data-more-below', node.scrollTop + node.clientHeight < node.scrollHeight - 1);
		};
		const sizes = new ResizeObserver(update);
		sizes.observe(node);
		if (node.firstElementChild) sizes.observe(node.firstElementChild);
		node.addEventListener('scroll', update, { passive: true });
		node.querySelector('[aria-current="page"]')?.scrollIntoView({ block: 'nearest' });
		update();
		return () => {
			sizes.disconnect();
			node.removeEventListener('scroll', update);
		};
	}

	// Pages where the global server filter applies.
	const scoped = $derived(
		['/', '/activity', '/history', '/analytics', '/users', '/libraries', '/devices'].includes(appPath(page.url.pathname))
	);

	// Reload the server directory when configuration or status changes.
	$effect(() => {
		void live.serversRev;
		if (session.principal) void directory.load();
	});

	// Drop a stale global filter if that server no longer exists.
	$effect(() => {
		const opts = directory.options;
		if (scope.serverId && (directory.list || live.loaded) && !opts.some((o) => o.id === scope.serverId)) {
			setScope(null);
		}
	});

	onMount(() => {
		if (!session.principal) {
			void goto(resolve('/login'), { replace: true });
			return;
		}
		if (can('activity.view') || can('notifications.view')) live.start();
		const on = () => (online = true);
		const off = () => (online = false);
		window.addEventListener('online', on);
		window.addEventListener('offline', off);
		return () => {
			window.removeEventListener('online', on);
			window.removeEventListener('offline', off);
			live.stop();
		};
	});
</script>

{#snippet navList(compact: boolean)}
	<div class={compact ? '' : 'space-y-5'}>
		{#each navGroups as group, i (group.label)}
			<div>
				{#if compact && i > 0}<div class="mx-auto my-2 h-px w-6 bg-line" aria-hidden="true"></div>{/if}
				{#if !compact}<p class="mb-2 px-3 text-xs font-medium text-subtle">{group.label}</p>{/if}
				<ul class="flex flex-col {compact ? 'items-center gap-0.5' : 'gap-1 lg:gap-0.5'}" aria-label={group.label}>
					{#each group.items as item (item.path)}
						{@const active = isActive(item.path)}
						<li>
							<a href={resolve(item.path)} aria-current={active ? 'page' : undefined} data-tip={compact ? item.label : undefined}
								class="group flex items-center rounded-lg text-sm font-medium transition-colors motion-reduce:transition-none {active ? 'bg-hover text-fg' : 'text-muted hover:bg-hover hover:text-fg'} {compact ? 'h-9 w-10 justify-center' : 'min-h-10 gap-3 px-3 py-1.5 lg:min-h-9'}">
								<Icon name={item.icon} size={18} class={active ? 'text-accent' : 'text-subtle group-hover:text-muted'} />
								<span class={compact ? 'sr-only' : ''}>{item.label}</span>
							</a>
						</li>
					{/each}
				</ul>
			</div>
		{/each}
	</div>
{/snippet}

{#snippet account(compact: boolean)}
	<div class="flex items-center {compact ? 'flex-col gap-1' : 'gap-2'}">
		<div data-tip={compact ? session.principal?.username : undefined} class="grid size-8 shrink-0 place-items-center rounded-full bg-raised text-xs font-semibold text-muted uppercase" aria-hidden="true">
			{session.principal?.username.slice(0, 2)}
		</div>
		{#if !compact}
			<div class="min-w-0 flex-1">
				<p class="truncate text-sm font-medium text-fg">{session.principal?.username}</p>
				<p class="truncate text-xs text-subtle capitalize">{session.principal?.role}</p>
			</div>
		{/if}
		<button type="button" class="btn btn-ghost btn-icon" onclick={logout} title={compact ? undefined : 'Sign out'} data-tip={compact ? 'Sign out' : undefined}>
			<Icon name="logout" />
			<span class="sr-only">Sign out</span>
		</button>
	</div>
{/snippet}

<a
	href="#main"
	class="sr-only z-50 rounded-md bg-accent px-3 py-2 text-accent-fg focus:not-sr-only focus:fixed focus:top-2 focus:left-2"
	>Skip to content</a
>

<div class="flex min-h-dvh">
	<!-- Desktop sidebar -->
	<aside
		bind:this={sidebar}
		class="sticky top-0 hidden h-dvh shrink-0 flex-col bg-surface border-r border-line lg:flex {prefs.sidebarCollapsed
			? 'w-16'
			: 'w-64'}"
		aria-label="Primary"
	>
		<div class="flex h-16 items-center border-b border-line px-3 {prefs.sidebarCollapsed ? 'justify-center' : 'px-4'}">
			<a href={resolve('')} class="rounded-md" aria-label="Waywatch overview">
				<Logo width={prefs.sidebarCollapsed ? 40 : 160} wordmark={!prefs.sidebarCollapsed} />
			</a>
		</div>
		<nav
			class="nav-scroll flex-1 overflow-y-auto {prefs.sidebarCollapsed ? 'nav-rail py-3' : 'px-3 py-5'}"
			aria-label="Main"
			{@attach scrollEdges}
		>
			{@render navList(prefs.sidebarCollapsed)}
		</nav>
		<div class="border-t border-line p-2 {prefs.sidebarCollapsed ? 'flex flex-col items-center gap-1' : 'space-y-2'}">
			<button
				type="button"
				class="btn btn-ghost {prefs.sidebarCollapsed ? 'btn-icon' : 'w-full justify-start'}"
				onclick={toggleSidebar}
				aria-expanded={!prefs.sidebarCollapsed}
				data-tip={prefs.sidebarCollapsed ? 'Expand sidebar' : undefined}
			>
				<Icon name="panel-left" />
				<span class={prefs.sidebarCollapsed ? 'sr-only' : ''}>{prefs.sidebarCollapsed ? 'Expand sidebar' : 'Collapse sidebar'}</span>
			</button>
			<div class={prefs.sidebarCollapsed ? '' : 'px-1 pb-1'}>{@render account(prefs.sidebarCollapsed)}</div>
		</div>
	</aside>
	{#if sidebar && prefs.sidebarCollapsed}<RailTooltip host={sidebar} />{/if}

	<!-- Mobile navigation drawer -->
	<dialog
		bind:this={mobileDialog}
		onclose={() => (mobileOpen = false)}
		onclick={(e) => e.target === mobileDialog && (mobileOpen = false)}
		class="m-0 h-dvh max-h-dvh w-72 max-w-[85vw] border-r border-line bg-surface p-0 lg:hidden"
		aria-label="Navigation"
	>
		<div class="flex h-full flex-col">
			<div class="flex h-16 items-center justify-between border-b border-line px-4">
				<Logo width={160} wordmark />
				<button type="button" class="btn btn-ghost btn-icon" onclick={() => (mobileOpen = false)}>
					<Icon name="close" /><span class="sr-only">Close menu</span>
				</button>
			</div>
			<nav class="nav-scroll flex-1 overflow-y-auto px-3 py-5" aria-label="Main">
				{@render navList(false)}
			</nav>
			<div class="border-t border-line p-3">{@render account(false)}</div>
		</div>
	</dialog>

	<div class="flex min-w-0 flex-1 flex-col">
		<header class="sticky top-0 z-30 flex h-16 items-center gap-2 border-b border-line bg-canvas/85 px-4 backdrop-blur-lg sm:gap-3 lg:px-6">
			<button
				type="button"
				class="btn btn-ghost btn-icon -ml-1 lg:hidden"
				onclick={() => (mobileOpen = true)}
				aria-expanded={mobileOpen}
			>
				<Icon name="menu" size={18} /><span class="sr-only">Open menu</span>
			</button>
			<a href={resolve('')} class="lg:hidden" aria-label="Waywatch overview"><Logo width={40} /></a>

			<QuickSearch pages={nav.map((n) => ({ key: `page-${n.path}`, label: n.label, icon: n.icon, href: resolve(n.path) }))} />

			{#if scoped && directory.options.length > 1}
				<label class="flex min-w-0 items-center gap-2">
					<span class="sr-only">Server filter</span>
					<Icon name="filter" size={14} class="hidden text-subtle sm:block" />
					<select
						class="select w-auto max-w-[7.5rem] py-1 text-xs sm:max-w-[14rem]"
						value={scope.serverId ?? ''}
						onchange={(e) => setScope(Number((e.currentTarget as HTMLSelectElement).value) || null)}
					>
						<option value="">All servers</option>
						{#each directory.options as o (o.id)}
							<option value={o.id}>{o.name} ({providerLabel(o.provider)})</option>
						{/each}
					</select>
				</label>
			{/if}

			<div class="ml-auto flex items-center gap-2 sm:gap-3">
				{#if can('activity.view')}<ConnectionIndicator />{/if}
				{#if can('notifications.view')}<NotificationBell />{/if}
			</div>
		</header>

		{#if !online}
			<div class="flex items-center gap-2 border-b border-warn/30 bg-warn-soft px-4 py-2 text-sm text-fg lg:px-6" role="status">
				<Icon name="wifi-off" class="text-warn" />
				You are offline. Showing the last data received; it will refresh when the connection returns.
			</div>
		{/if}

		<main id="main" tabindex="-1" class="mx-auto w-full max-w-[1600px] flex-1 px-4 py-5 outline-none lg:px-8 lg:py-8">
			{@render children()}
		</main>
	</div>
</div>
