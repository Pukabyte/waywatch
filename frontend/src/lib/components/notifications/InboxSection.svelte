<script lang="ts">
	// The signed-in account's in-app notifications, with paging and read state.
	import { onMount, tick } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { clock } from '../../clock.svelte.ts';
	import { directory } from '../../directory.svelte.ts';
	import { formatDateTime, relativeTime } from '../../format.ts';
	import { inbox } from '../../inbox.svelte.ts';
	import type { InboxItem, InboxResponse } from '../../notifications.ts';
	import { notifyData } from '../../notify-data.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import Empty from '../Empty.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import Section from '../settings/Section.svelte';
	import SeverityMark from './SeverityMark.svelte';

	const PAGE = 50;
	let unreadOnly = $state(false);
	let rows = $state<InboxItem[]>([]);
	let loading = $state(false);
	let initialError = $state<unknown>(null);
	let moreError = $state<{ message: string; hint: string } | null>(null);
	let done = $state(false);
	let loaded = $state(false);

	function fetchPage(before?: number) {
		return api.get<InboxResponse>('/api/v1/notifications/inbox', {
			query: { unread: unreadOnly, before, limit: PAGE }
		});
	}

	async function load(reset = false) {
		loading = true;
		moreError = null;
		if (reset) initialError = null;
		try {
			const before = !reset && rows.length ? rows[rows.length - 1].id : undefined;
			const res = await fetchPage(before);
			const items = res.notifications ?? [];
			rows = reset ? items : [...rows, ...items];
			done = items.length < PAGE;
			loaded = true;
		} catch (err) {
			if (reset || rows.length === 0) initialError = err;
			else moreError = errorText(err);
		} finally {
			loading = false;
		}
	}

	onMount(() => void load(true));

	// Merge new items and read state from the bell without losing loaded pages.
	let seenRev = inbox.rev;
	$effect(() => {
		const rev = inbox.rev;
		if (rev === seenRev || !loaded) return;
		seenRev = rev;
		void fetchPage().then(
			(res) => {
				const fresh = res.notifications ?? [];
				const byId = new Map(fresh.map((n) => [n.id, n]));
				const top = rows[0]?.id ?? 0;
				const newer = fresh.filter((n) => n.id > top);
				const readInBell = new Set(inbox.items.filter((n) => n.read).map((n) => n.id));
				rows = [...newer, ...rows.map((n) => byId.get(n.id) ?? n)].map((n) =>
					readInBell.has(n.id) && !n.read ? { ...n, read: true } : n
				);
			},
			() => {}
		);
	});

	async function markOne(n: InboxItem) {
		try {
			await inbox.markRead([n.id]);
			rows = rows.map((x) => (x.id === n.id ? { ...x, read: true } : x));
			// The button is gone now; keep focus on the item.
			await tick();
			document.querySelector<HTMLElement>(`[data-inbox-item="${n.id}"]`)?.focus();
		} catch (err) {
			toast(errorText(err).message, 'bad');
		}
	}

	async function markAll() {
		try {
			await inbox.markAllRead();
			rows = rows.map((x) => ({ ...x, read: true }));
			toast('All notifications marked as read.');
		} catch (err) {
			toast(errorText(err).message, 'bad');
		}
	}
</script>

<Section title="Inbox" description="In-app notifications for your account. Kept for 90 days.">
	{#snippet actions()}
		<label class="flex items-center gap-2 text-xs text-muted">
			<input type="checkbox" class="checkbox" bind:checked={unreadOnly} onchange={() => load(true)} />
			Unread only
		</label>
		<button type="button" class="btn btn-sm" onclick={markAll} disabled={inbox.unread === 0}>
			<Icon name="check" size={14} /> Mark all read
		</button>
	{/snippet}

	{#if initialError}
		<ErrorState error={initialError} what="notifications" onretry={() => load(true)} />
	{:else if loading && rows.length === 0}
		<div class="space-y-2"><div class="skeleton h-12"></div><div class="skeleton h-12"></div></div>
	{:else if rows.length === 0}
		<Empty icon="inbox" title={unreadOnly ? 'No unread notifications' : 'No notifications yet'}>
			In-app notifications appear here when a rule sends to an “In-app” channel.
		</Empty>
	{:else}
		<ul class="-mx-pad divide-y divide-line border-y border-line">
			{#each rows as n (n.id)}
				<li
					class="flex gap-3 px-pad py-3 outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-inset {n.read ? '' : 'bg-accent-soft/40'}"
					tabindex="-1"
					data-inbox-item={n.id}
				>
					<div class="mt-0.5"><SeverityMark severity={n.severity} /></div>
					<div class="min-w-0 flex-1">
						<p class="text-sm break-words {n.read ? 'text-fg' : 'font-semibold text-fg'}">
							{#if !n.read}<span class="badge mr-1 align-middle text-accent">Unread</span>{/if}{n.title}
						</p>
						{#if n.body}<p class="mt-0.5 text-sm break-words whitespace-pre-line text-muted">{n.body}</p>{/if}
						<p class="mt-1 flex flex-wrap items-center gap-1.5 text-xs text-subtle">
							<time datetime={new Date(n.ts).toISOString()} title={formatDateTime(n.ts)}>{relativeTime(n.ts, clock.now)}</time>
							· {notifyData.triggerName(n.trigger)}
							{#if n.server_id}· {directory.name(n.server_id)}{/if}
							{#if n.test}<span class="badge text-muted">Test</span>{/if}
						</p>
					</div>
					{#if !n.read}
						<button type="button" class="btn btn-ghost btn-sm self-start" onclick={() => markOne(n)}>
							<Icon name="check" size={14} /> Mark read<span class="sr-only">: {n.title}</span>
						</button>
					{/if}
				</li>
			{/each}
		</ul>
		{#if moreError}<Notice kind="bad" class="mt-3" title={moreError.message} hint={moreError.hint} />{/if}
		<div class="mt-3 flex justify-center">
			{#if done}
				<p class="text-xs text-subtle">No older notifications.</p>
			{:else}
				<button type="button" class="btn btn-sm" onclick={() => load(false)} disabled={loading}>
					{loading ? 'Loading…' : 'Load older'}
				</button>
			{/if}
		</div>
	{/if}
</Section>
