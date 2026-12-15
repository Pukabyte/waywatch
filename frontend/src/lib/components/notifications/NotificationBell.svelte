<script lang="ts">
	// Header bell: unread count, recent in-app notifications, mark read.
	// A disclosure panel: Escape or a click outside closes it and focus
	// returns to the bell.
	import { onMount, tick } from 'svelte';
	import { resolve } from '$app/paths';
	import { errorText } from '../../api.ts';
	import { clock } from '../../clock.svelte.ts';
	import { formatDateTime, relativeTime } from '../../format.ts';
	import { inbox } from '../../inbox.svelte.ts';
	import { live } from '../../live.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import SeverityMark from './SeverityMark.svelte';

	let open = $state(false);
	let root: HTMLDivElement | undefined = $state();
	let button: HTMLButtonElement | undefined = $state();
	let announcement = $state('');
	const panelId = 'ww-bell-panel';

	const count = $derived(inbox.unread);
	const countText = $derived(count > 99 ? '99+' : String(count));

	onMount(() => {
		inbox.start();
		return () => inbox.stop();
	});

	// Announce items that arrive while the page is open (not the initial load).
	let lastTop = -1;
	$effect(() => {
		const top = inbox.items[0];
		if (!inbox.loaded) return;
		if (lastTop >= 0 && top && top.id > lastTop && !top.read) {
			announcement = `New notification: ${top.title}`;
		}
		lastTop = Math.max(lastTop, top?.id ?? 0);
	});

	// Catch up on anything missed while the live stream was reconnecting.
	$effect(() => {
		void live.connections;
		inbox.syncAfterReconnect();
	});

	function toggle() {
		open = !open;
		if (open) void inbox.refresh();
	}

	async function close(returnFocus = true) {
		if (!open) return;
		open = false;
		if (returnFocus) {
			await tick();
			button?.focus();
		}
	}

	function onKeydown(e: KeyboardEvent) {
		if (e.key !== 'Escape' || !open) return;
		// Ignore Escape meant for an open dialog elsewhere on the page.
		if (document.querySelector('dialog[open]')) return;
		const inside = root?.contains(document.activeElement) || document.activeElement === document.body;
		if (inside) {
			e.preventDefault();
			void close();
		}
	}

	function onDocClick(e: MouseEvent) {
		if (open && root && !root.contains(e.target as Node)) void close(false);
	}

	let panel: HTMLDivElement | undefined = $state();

	// The mark-read buttons disappear once used; keep focus in the panel.
	async function keepFocus(selector: string) {
		await tick();
		const el = panel?.querySelector<HTMLElement>(selector) ?? panel;
		el?.focus();
	}

	async function markOne(id: number) {
		try {
			await inbox.markRead([id]);
			await keepFocus(`[data-item="${id}"]`);
		} catch (err) {
			toast(errorText(err).message, 'bad');
		}
	}

	async function markAll() {
		try {
			await inbox.markAllRead();
			toast('All notifications marked as read.');
			await keepFocus('[data-panel-title]');
		} catch (err) {
			toast(errorText(err).message, 'bad');
		}
	}
</script>

<svelte:document onclick={onDocClick} onkeydown={onKeydown} />

<div class="relative" bind:this={root}>
	<button
		bind:this={button}
		type="button"
		class="btn btn-ghost btn-icon relative"
		aria-expanded={open}
		aria-controls={panelId}
		onclick={toggle}
	>
		<Icon name="bell" size={18} />
		<span class="sr-only">Notifications{count ? `, ${count} unread` : ''}</span>
		{#if count > 0}
			<span
				class="num absolute -top-0.5 -right-0.5 grid h-4 min-w-4 place-items-center rounded-full bg-bad px-1 text-[0.625rem] leading-none font-semibold text-white"
				aria-hidden="true">{countText}</span
			>
		{/if}
	</button>

	<div class="sr-only" aria-live="polite">{announcement}</div>

	{#if open}
		<div
			bind:this={panel}
			tabindex="-1"
			id={panelId}
			class="absolute right-0 z-40 mt-2 flex outline-none max-h-[min(32rem,80dvh)] w-[min(24rem,calc(100vw-2rem))] flex-col rounded-card border border-line bg-surface shadow-[var(--ww-shadow)]"
			role="region"
			aria-label="Notifications"
		>
			<div class="flex items-center justify-between gap-2 border-b border-line px-3 py-2">
				<p class="text-sm font-semibold text-fg outline-none" tabindex="-1" data-panel-title>
					Notifications
					{#if count > 0}<span class="ml-1 text-xs font-normal text-muted">({count} unread)</span>{/if}
				</p>
				<button type="button" class="btn btn-ghost btn-sm" onclick={markAll} disabled={count === 0}>
					<Icon name="check" size={14} /> Mark all read
				</button>
			</div>

			<div class="min-h-0 flex-1 overflow-y-auto">
				{#if inbox.error && !inbox.loaded}
					<div class="p-3"><ErrorState error={inbox.error} what="notifications" compact onretry={() => inbox.refresh()} /></div>
				{:else if !inbox.loaded}
					<div class="space-y-2 p-3"><div class="skeleton h-10"></div><div class="skeleton h-10"></div></div>
				{:else if inbox.items.length === 0}
					<p class="px-3 py-8 text-center text-sm text-muted">No notifications yet.</p>
				{:else}
					<ul class="divide-y divide-line">
						{#each inbox.items as n (n.id)}
							<li class="flex gap-2.5 px-3 py-2.5 outline-none focus-visible:ring-2 focus-visible:ring-accent {n.read ? '' : 'bg-accent-soft/40'}" tabindex="-1" data-item={n.id}>
								<div class="mt-0.5"><SeverityMark severity={n.severity} /></div>
								<div class="min-w-0 flex-1">
									<p class="text-sm break-words {n.read ? 'text-muted' : 'font-medium text-fg'}">
										{#if !n.read}<span class="sr-only">Unread: </span>{/if}{n.title}
									</p>
									{#if n.body}
										<p class="mt-0.5 line-clamp-3 text-xs break-words whitespace-pre-line text-muted">{n.body}</p>
									{/if}
									<p class="mt-1 flex flex-wrap items-center gap-1.5 text-[0.6875rem] text-subtle">
										<time datetime={new Date(n.ts).toISOString()} title={formatDateTime(n.ts)}>{relativeTime(n.ts, clock.now)}</time>
										{#if n.test}<span class="badge text-muted">Test</span>{/if}
									</p>
								</div>
								{#if !n.read}
									<button type="button" class="btn btn-ghost btn-icon btn-sm self-start" onclick={() => markOne(n.id)} title="Mark as read">
										<Icon name="check" size={14} />
										<span class="sr-only">Mark “{n.title}” as read</span>
									</button>
								{/if}
							</li>
						{/each}
					</ul>
				{/if}
			</div>

			<div class="border-t border-line px-3 py-2">
				<a
					href={resolve('notifications') + '?tab=inbox'}
					class="link inline-flex items-center gap-1 text-sm"
					onclick={() => void close(false)}
				>
					Open notifications <Icon name="arrow-right" size={14} />
				</a>
			</div>
		</div>
	{/if}
</div>
