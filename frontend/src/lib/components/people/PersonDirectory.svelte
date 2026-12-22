<script lang="ts">
	// The users list with one row per person: every platform account of a
	// person is shown inside its row, and unlinked accounts get a row of their own.
	import { untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, qs } from '#lib/api.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { scope } from '#lib/directory.svelte.ts';
	import { clock } from '#lib/clock.svelte.ts';
	import { formatHours, formatNumber, plural, relativeTime } from '#lib/format.ts';
	import { entryHref, entryPlatforms, splitLabels, USER_SORTS, type DirectoryEntry, type DirectoryList, type Label } from '#lib/people.ts';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import { nextSort, parseSort, sortString, type Sort, type SortDir } from '#lib/sort.ts';
	import SortHeader from '#lib/components/SortHeader.svelte';
	import SortSelect from '#lib/components/SortSelect.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Pagination from '#lib/components/Pagination.svelte';
	import ProviderBadge from '#lib/components/ProviderBadge.svelte';

	const LIMIT = 50;
	const q = $derived(page.url.searchParams.get('q') ?? '');
	const offset = $derived(Math.max(0, Number(page.url.searchParams.get('offset')) || 0));
	const labelId = $derived(page.url.searchParams.get('label_id') ?? '');

	const sort = $derived(parseSort(page.url.searchParams.get('sort'), 'activity_desc', ['activity', 'plays', 'watched', 'name']));
	const setSort = (next: Sort) => setQuery({ sort: sortString(next), offset: 0 });
	const onsort = (key: string, first: SortDir) => setSort(nextSort(sort, key, first));

	// svelte-ignore state_referenced_locally
	let search = $state(q);
	let timer: ReturnType<typeof setTimeout> | null = null;

	function setQuery(next: { q?: string; offset?: number; label_id?: string; sort?: string }) {
		void goto(
			resolve('users') + qs({
					q: next.q ?? q,
					label_id: next.label_id ?? labelId,
					sort: next.sort ?? page.url.searchParams.get('sort'),
					offset: (next.offset ?? offset) || null
				}),
			{ replace: true, reset: false }
		);
	}
	function onSearch() {
		if (timer) clearTimeout(timer);
		timer = setTimeout(() => setQuery({ q: search.trim(), offset: 0 }), 300);
	}

	const list = new Async<DirectoryList>();
	const labels = new Async<{ items: Label[] }>();
	$effect(() => {
		untrack(() => void labels.run((signal) => api.get<{ items: Label[] }>('/api/v1/labels', { signal })));
	});
	const labelOptions = $derived(splitLabels(labels.data?.items ?? []));

	function load() {
		void list.get('/api/v1/people/directory', { server_id: scope.serverId, q, label_id: labelId, sort: sortString(sort), limit: LIMIT, offset });
	}
	$effect(() => {
		void q;
		void offset;
		void labelId;
		void sort;
		void scope.serverId;
		untrack(load);
	});

	const items = $derived(list.data?.items ?? []);
	const total = $derived(list.data?.total ?? 0);
	const filtered = $derived(Boolean(q || labelId));
	const accountNames = (e: DirectoryEntry) =>
		e.accounts
			.map((a) => a.name)
			.filter((n, i, all) => all.indexOf(n) === i && n !== e.name)
			.join(', ');
</script>

<div class="mb-4 flex flex-wrap items-center gap-3">
	<div class="relative w-full max-w-sm">
		<label for="dir-search" class="sr-only">Search users</label>
		<Icon name="search" size={14} class="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-subtle" />
		<input id="dir-search" type="search" class="input pl-8" placeholder="Search by name" bind:value={search} oninput={onSearch} autocomplete="off" />
	</div>
	<div>
		<label for="dir-label" class="sr-only">Label or group</label>
		<select id="dir-label" class="select" value={labelId} onchange={(e) => setQuery({ label_id: e.currentTarget.value, offset: 0 })}>
			<option value="">All labels and groups</option>
			{#each [...labelOptions.groups, ...labelOptions.labels] as l (l.id)}<option value={String(l.id)}>{l.name}</option>{/each}
		</select>
	</div>
	<SortSelect id="dir-sort" {sort} onchange={setSort} options={USER_SORTS} />
	<p class="num text-sm text-muted" aria-live="polite">
		{#if list.data}{formatNumber(total)} {total === 1 ? 'person or account' : 'people and accounts'}{/if}
	</p>
</div>

{#if list.error}
	<ErrorState error={list.error} what="users" onretry={load} />
{:else if !list.data}
	<div class="card space-y-2 p-pad" aria-hidden="true">
		{#each [0, 1, 2, 3, 4, 5] as i (i)}<div class="skeleton h-10"></div>{/each}
	</div>
{:else if items.length === 0}
	<div class="card">
		<Empty icon="users" title={filtered ? 'No matching users' : 'No users yet'}>
			{filtered ? 'Nobody matches these filters.' : 'Users appear once Waywatch has synced them from your media servers or seen them play something.'}
		</Empty>
	</div>
{:else}
	{#snippet who(e: DirectoryEntry)}
		{@const others = accountNames(e)}
		<span class="flex flex-wrap items-center gap-2">
			<span class="truncate font-medium text-fg">{e.name}</span>
			{#if e.kind === 'person'}
				<span class="badge text-muted" title="Linked accounts"><Icon name="link" size={12} /> {plural(e.accounts.length, 'account')}</span>
			{/if}
		</span>
		{#if others}<span class="block truncate text-xs font-normal text-subtle">Also: {others}</span>{/if}
	{/snippet}
	{#snippet platforms(e: DirectoryEntry)}
		<span class="flex flex-wrap items-center gap-x-4 gap-y-1 text-muted">
			{#each entryPlatforms(e) as pl (pl.server_name)}
				<span class="inline-flex items-center gap-2"><span class="truncate">{pl.server_name}</span><ProviderBadge provider={pl.provider} /></span>
			{/each}
		</span>
	{/snippet}

	<div class="card hidden overflow-x-auto md:block {list.loading ? 'opacity-70' : ''}">
		<table class="table">
			<caption class="sr-only">People and accounts</caption>
			<thead>
				<tr>
					<SortHeader key="name" {sort} {onsort}>Name</SortHeader>
					<th scope="col">Servers</th>
					<SortHeader key="plays" {sort} {onsort} num>Plays</SortHeader>
					<SortHeader key="watched" {sort} {onsort} num>Watch time</SortHeader>
					<SortHeader key="activity" {sort} {onsort} num>Last activity</SortHeader>
				</tr>
			</thead>
			<tbody>
				{#each items as e (e.kind + ':' + (e.person_id ?? e.accounts[0]?.id))}
					<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions (the name cell holds the keyboard-accessible link) -->
					<tr class="row-link" onclick={() => goto(resolve(entryHref(e)))}>
						<td class="max-w-md"><a class="block" href={resolve(entryHref(e))} onclick={(ev) => ev.stopPropagation()}>{@render who(e)}</a></td>
						<td>{@render platforms(e)}</td>
						<td class="num text-right">{formatNumber(e.plays)}</td>
						<td class="num text-right">{formatHours(e.watched_ms)}</td>
						<td class="num text-right whitespace-nowrap text-muted" title={e.last_activity_at ? new Date(e.last_activity_at).toLocaleString() : undefined}>
							{relativeTime(e.last_activity_at, clock.now)}
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>

	<ul class="card divide-y divide-line md:hidden {list.loading ? 'opacity-70' : ''}">
		{#each items as e (e.kind + ':' + (e.person_id ?? e.accounts[0]?.id))}
			<li>
				<a href={resolve(entryHref(e))} class="block space-y-1 px-pad py-3 hover:bg-hover">
					{@render who(e)}
					<span class="block text-xs">{@render platforms(e)}</span>
					<span class="num block text-xs text-muted">
						{plural(e.plays, 'play')} · {formatHours(e.watched_ms)} · active {relativeTime(e.last_activity_at, clock.now)}
					</span>
				</a>
			</li>
		{/each}
	</ul>
	<div class="mt-4">
		<Pagination {total} limit={LIMIT} {offset} onchange={(o) => setQuery({ offset: o })} />
	</div>
{/if}
