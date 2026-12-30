<script lang="ts">
	// Finds pages, servers, people and titles from anywhere (Ctrl+K or Cmd+K).
	// An ARIA combobox in a native modal dialog; every result is a real link,
	// so it can also be opened in a new tab.
	import { afterNavigate } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { api } from '../api.ts';
	import { directory } from '../directory.svelte.ts';
	import { providerLabel } from '../format.ts';
	import type { Item } from '../library.ts';
	import type { PeopleUserList, Person } from '../people.ts';
	import { closest, titleEntries, userEntries, type Entry } from '../quicksearch.ts';
	import { can } from '../session.svelte.ts';
	import { SETTINGS_TABS } from '../settings-tabs.ts';
	import Icon from './Icon.svelte';

	let { pages }: { pages: Entry[] } = $props();

	let dialog: HTMLDialogElement | undefined = $state();
	let input: HTMLInputElement | undefined = $state();
	let open = $state(false);
	let text = $state('');
	let users = $state<Entry[]>([]);
	let titles = $state<Entry[]>([]);
	let pending = $state(0);
	let failed = $state(false);
	/** Key of the highlighted result; the first one when it is not listed. */
	let chosen = $state('');
	let timer: ReturnType<typeof setTimeout> | undefined;
	let ctrl: AbortController | null = null;

	const shortcut = /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘K' : 'Ctrl K';
	const q = $derived(text.trim());

	const places = $derived<Entry[]>([
		...pages,
		...(can('users.view')
			? [
					{ key: 'people', label: 'People', detail: 'Users', icon: 'link' as const, href: resolve('users/people') },
					{ key: 'labels', label: 'Labels and groups', detail: 'Users', icon: 'users' as const, href: resolve('users/labels') }
				]
			: []),
		...(can('users.view') && can('users.view_ip')
			? [{ key: 'shared', label: 'Shared addresses', detail: 'Users', icon: 'globe' as const, href: resolve('users/shared') }]
			: []),
		...SETTINGS_TABS.filter((t) => !t.perm || can(t.perm)).map((t) => ({
			key: `settings-${t.id}`,
			label: t.label,
			detail: 'Settings',
			icon: t.icon,
			href: resolve('settings') + `?tab=${t.id}`
		})),
		{ key: 'api-docs', label: 'API reference', icon: 'table', href: resolve('api-docs') }
	]);
	const servers = $derived<Entry[]>(
		can('servers.view')
			? directory.options.map((s) => ({
					key: `server-${s.id}`,
					label: s.name,
					detail: `${providerLabel(s.provider)} server`,
					icon: 'servers',
					href: resolve('servers')
				}))
			: []
	);
	const groups = $derived(
		(q
			? [
					{ label: 'Pages', items: closest(places, q, 5, true) },
					{ label: 'Servers', items: closest(servers, q, 3) },
					{ label: 'Users', items: users },
					{ label: 'Movies and shows', items: titles },
					{
						label: 'History',
						items: can('history.view')
							? [{ key: 'history-search', label: `Search history for “${q}”`, icon: 'history' as const, href: resolve('history') + `?q=${encodeURIComponent(q)}` }]
							: []
					}
				]
			: [{ label: 'Go to', items: pages }]
		).filter((g) => g.items.length)
	);
	const flat = $derived(groups.flatMap((g) => g.items));
	const active = $derived(flat.find((e) => e.key === chosen) ?? flat[0]);
	const status = $derived(!open || !q || pending ? '' : `${flat.length} ${flat.length === 1 ? 'result' : 'results'}`);

	function stop() {
		clearTimeout(timer);
		ctrl?.abort();
		pending = 0;
	}
	$effect(() => stop);

	export function show() {
		if (!dialog || dialog.open || document.querySelector('dialog[open]')) return;
		text = '';
		users = titles = [];
		chosen = '';
		failed = false;
		open = true;
		dialog.showModal();
		input?.focus();
	}
	function close() {
		dialog?.close();
	}
	// The router clears the focus during a page change, also when this was opened meanwhile.
	afterNavigate(() => {
		if (dialog?.open) input?.focus();
	});

	/** Fills one group as soon as its own answer is in. */
	async function fill(signal: AbortSignal, get: () => Promise<Entry[]>, set: (e: Entry[]) => void) {
		pending++;
		try {
			const found = await get();
			if (!signal.aborted) set(found);
		} catch {
			if (!signal.aborted) {
				set([]);
				failed = true;
			}
		}
		if (!signal.aborted) pending--;
	}

	function run() {
		const c = new AbortController();
		ctrl = c;
		const { signal } = c;
		const term = q;
		pending = 0;
		failed = false;
		if (can('users.view')) {
			void fill(
				signal,
				async () => {
					const [people, accounts] = await Promise.all([
						api.get<{ items: Person[] }>('/api/v1/people', { query: { q: term, limit: 5 }, signal }),
						api.get<PeopleUserList>('/api/v1/users', { query: { q: term, sort: 'match', limit: 10 }, signal })
					]);
					return userEntries(people.items, accounts.items, 6, resolve('users'));
				},
				(e) => (users = e)
			);
		}
		if (can('libraries.view')) {
			void fill(
				signal,
				async () => {
					const found = await Promise.all(
						['movie', 'series'].map((type) => api.get<{ items: Item[] }>('/api/v1/library/items', { query: { q: term, type, limit: 50 }, signal }))
					);
					return titleEntries(
						found.flatMap((r) => r.items),
						term,
						6,
						(title) => resolve('libraries') + `?tab=items&q=${encodeURIComponent(title)}`
					);
				},
				(e) => (titles = e)
			);
		}
	}

	function onInput() {
		stop();
		chosen = '';
		if (!q) {
			users = titles = [];
			return;
		}
		// Counts as searching from the first key, so nothing flashes "no results".
		pending = 1;
		timer = setTimeout(run, 180);
	}

	function move(by: number) {
		if (!flat.length || !active) return;
		chosen = flat[(flat.indexOf(active) + by + flat.length) % flat.length]!.key;
		requestAnimationFrame(() => document.getElementById(`qs-${chosen}`)?.scrollIntoView({ block: 'nearest' }));
	}

	function onKey(e: KeyboardEvent) {
		if (e.isComposing) return;
		if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
			e.preventDefault();
			move(e.key === 'ArrowDown' ? 1 : -1);
		} else if (e.key === 'Enter' && active) {
			e.preventDefault();
			document.getElementById(`qs-${active.key}`)?.click();
		}
	}

	function onShortcut(e: KeyboardEvent) {
		if (e.key.toLowerCase() !== 'k' || !(e.ctrlKey || e.metaKey) || e.shiftKey || e.altKey) return;
		e.preventDefault();
		if (dialog?.open) close(); // the close event, and so `open`, come later
		else show();
	}
</script>

<svelte:window onkeydown={onShortcut} />

<button
	type="button"
	class="btn btn-ghost btn-icon order-last text-muted sm:order-none sm:w-56 sm:justify-start sm:border-line sm:bg-sunken/60 sm:px-2.5 sm:text-subtle lg:w-72"
	onclick={show}
	aria-haspopup="dialog"
	aria-keyshortcuts="Control+K Meta+K"
>
	<Icon name="search" size={15} />
	<span class="sr-only font-normal sm:not-sr-only">Search<span class="sr-only">{' '}Waywatch</span></span>
	<kbd class="ml-auto hidden rounded border border-line px-1.5 font-sans text-[0.6875rem] leading-4 text-subtle sm:block" aria-hidden="true">{shortcut}</kbd>
</button>

<dialog
	bind:this={dialog}
	class="quick mx-auto mt-[max(0.75rem,10dvh)] mb-auto w-[calc(100%-1.5rem)] max-w-xl rounded-card border border-line-strong bg-surface p-0 text-fg shadow-[var(--ww-shadow)]"
	aria-label="Search Waywatch"
	onclose={() => {
		if (dialog?.open) return; // opened again before this event arrived
		open = false;
		stop();
	}}
	onclick={(e) => e.target === dialog && close()}
>
	<div class="flex max-h-[min(34rem,78dvh)] flex-col">
		<div class="flex items-center gap-3 border-b border-line px-4">
			<Icon name="search" size={16} class="text-subtle" />
			<input
				bind:this={input}
				bind:value={text}
				type="text"
				role="combobox"
				class="min-w-0 flex-1 bg-transparent py-3.5 text-base text-fg outline-none"
				placeholder="Search pages, users and titles"
				aria-label="Search pages, users and titles"
				aria-autocomplete="list"
				aria-expanded={flat.length > 0}
				aria-controls="qs-list"
				aria-activedescendant={active ? `qs-${active.key}` : undefined}
				autocomplete="off"
				autocapitalize="none"
				spellcheck="false"
				maxlength="100"
				oninput={onInput}
				onkeydown={onKey}
			/>
			<button type="button" class="btn btn-ghost btn-icon -mr-2" onclick={close}><Icon name="close" /><span class="sr-only">Close search</span></button>
		</div>
		<p class="sr-only" role="status">{status}</p>
		<div id="qs-list" role="listbox" aria-label="Results" class="min-h-0 overflow-y-auto overscroll-contain p-2">
			{#each groups as g (g.label)}
				<div role="group" aria-label={g.label}>
					<p class="px-2.5 pt-2 pb-1 text-xs font-medium text-subtle" aria-hidden="true">{g.label}</p>
					{#each g.items as e (e.key)}
						<!-- The input keeps the focus and handles the keys. -->
						<a
							id="qs-{e.key}"
							href={e.href}
							role="option"
							tabindex="-1"
							aria-selected={e === active}
							class="flex min-h-10 items-center gap-3 rounded-md px-2.5 py-1.5 text-sm {e === active ? 'bg-accent-soft' : ''}"
							onpointermove={() => (chosen = e.key)}
							onclick={(ev) => !(ev.ctrlKey || ev.metaKey || ev.shiftKey) && close()}
						>
							<Icon name={e.icon} size={16} class={e === active ? 'text-accent' : 'text-subtle'} />
							<span class="min-w-0 flex-1 truncate font-medium text-fg">{e.label}</span>
							{#if e.detail}<span class="max-w-[50%] shrink-0 truncate text-xs text-muted">{e.detail}</span>{/if}
						</a>
					{/each}
				</div>
			{/each}
			{#if q && !flat.length && !pending}<p class="px-2.5 py-3 text-sm text-muted">Nothing found. Check the spelling or type less of the name.</p>{/if}
		</div>
		{#if q && (pending || failed)}
			<p class="border-t border-line px-4 py-2 text-xs text-muted">{pending ? 'Searching users and titles…' : 'Some results could not be loaded.'}</p>
		{/if}
	</div>
</dialog>

<style>
	.quick[open] {
		animation: quick-in 120ms ease-out;
	}
	@keyframes quick-in {
		from {
			opacity: 0;
			transform: translateY(-4px);
		}
	}
</style>
