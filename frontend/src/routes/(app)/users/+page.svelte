<script lang="ts">
	import { untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, qs } from '#lib/api.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { scope } from '#lib/directory.svelte.ts';
	import { clock } from '#lib/clock.svelte.ts';
	import { can } from '#lib/session.svelte.ts';
	import { formatDate, formatHours, formatNumber, plural, relativeTime } from '#lib/format.ts';
	import type { PeopleUser, PeopleUserList, Label } from '#lib/people.ts';
	import { groupByPerson, splitLabels } from '#lib/people.ts';
	import { nextSort, parseSort, sortString, type Sort, type SortDir } from '#lib/sort.ts';
	import { USER_SORTS } from '#lib/people.ts';
	import SortHeader from '#lib/components/SortHeader.svelte';
	import SortSelect from '#lib/components/SortSelect.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Pagination from '#lib/components/Pagination.svelte';
	import ProviderBadge from '#lib/components/ProviderBadge.svelte';
	import PersonDirectory from '#lib/components/people/PersonDirectory.svelte';
	import LabelChips from '#lib/components/people/LabelChips.svelte';

	const LIMIT = 50;

	const q = $derived(page.url.searchParams.get('q') ?? '');
	const offset = $derived(Math.max(0, Number(page.url.searchParams.get('offset')) || 0));
	const labelId = $derived(page.url.searchParams.get('label_id') ?? '');
	const linked = $derived(page.url.searchParams.get('linked') ?? '');
	// The default view has one row per person; ?view=accounts is the account-level table.
	const accountsView = $derived(page.url.searchParams.get('view') === 'accounts');
	const grouped = $derived(page.url.searchParams.get('group') === 'person');

	const sort = $derived(parseSort(page.url.searchParams.get('sort'), 'activity_desc', ['activity', 'plays', 'watched', 'name', 'first_seen']));
	const setSort = (next: Sort) => setQuery({ sort: sortString(next), offset: 0 });
	const onsort = (key: string, first: SortDir) => setSort(nextSort(sort, key, first));

	// svelte-ignore state_referenced_locally
	let search = $state(q);
	let timer: ReturnType<typeof setTimeout> | null = null;

	function setQuery(next: { q?: string; offset?: number; label_id?: string; linked?: string; group?: boolean; sort?: string }) {
		const nq = next.q ?? q;
		const no = next.offset ?? offset;
		void goto(
			resolve('users') +
				qs({
					q: nq,
					label_id: next.label_id ?? labelId,
					linked: next.linked ?? linked,
					group: (next.group ?? grouped) ? 'person' : null,
					view: 'accounts',
					sort: next.sort ?? page.url.searchParams.get('sort'),
					offset: no || null
				}),
			{ replace: true, reset: false }
		);
	}

	function onSearch() {
		if (timer) clearTimeout(timer);
		timer = setTimeout(() => setQuery({ q: search.trim(), offset: 0 }), 300);
	}

	const users = new Async<PeopleUserList>();
	const labels = new Async<{ items: Label[] }>();
	$effect(() => {
		untrack(() => void labels.run((signal) => api.get<{ items: Label[] }>('/api/v1/labels', { signal })));
	});
	const labelOptions = $derived(splitLabels(labels.data?.items ?? []));

	function load() {
		void users.get('/api/v1/users', { server_id: scope.serverId, q, label_id: labelId, linked, sort: sortString(sort), limit: LIMIT, offset });
	}

	$effect(() => {
		void q;
		void offset;
		void labelId;
		void linked;
		void sort;
		void scope.serverId;
		untrack(load);
	});

	const list = $derived(users.data?.items ?? []);
	const total = $derived(users.data?.total ?? 0);
	const groups = $derived(grouped ? groupByPerson(list) : [{ person: null, users: list }]);
	const filtered = $derived(Boolean(q || labelId || linked));
</script>

{#snippet nameCell(u: PeopleUser)}
	<div class="flex flex-wrap items-center gap-2">
		<a class="font-medium text-fg hover:underline" href={resolve(`users/${u.id}`)} onclick={(e) => e.stopPropagation()}>{u.name}</a>
		{#if u.is_admin}<span class="badge text-info">Admin</span>{/if}
		{#if u.is_disabled}<span class="badge text-subtle">Disabled</span>{/if}
		{#if u.person_name && !grouped}<span class="badge text-muted" title="Linked person"><Icon name="link" size={10} /><span class="sr-only">Linked to</span> {u.person_name}</span>{/if}
		<LabelChips labels={u.labels} />
	</div>
{/snippet}

<PageHeader title="Users" description="One row per person across your media servers, and how much they watch.">
	{#snippet actions()}
		<a class="btn" href={accountsView ? resolve('users') : resolve('users') + '?view=accounts'}>
			{accountsView ? 'Show people' : 'Show every account'}
		</a>
		<a class="btn" href={resolve('users/people')}><Icon name="link" size={14} /> People</a>
		{#if can('users.view_ip')}<a class="btn" href={resolve('users/shared')}>Shared addresses</a>{/if}
		<a class="btn" href={resolve('users/labels')}>Labels and groups</a>
	{/snippet}
</PageHeader>

{#if !accountsView}
	<PersonDirectory />
{:else}
<div class="mb-4 flex flex-wrap items-center gap-3">
	<div class="relative w-full max-w-sm">
		<label for="user-search" class="sr-only">Search users</label>
		<Icon name="search" size={14} class="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-subtle" />
		<input
			id="user-search"
			type="search"
			class="input pl-8"
			placeholder="Search by name"
			bind:value={search}
			oninput={onSearch}
			autocomplete="off"
		/>
	</div>
	<div>
		<label for="user-label" class="sr-only">Label or group</label>
		<select id="user-label" class="select" value={labelId} onchange={(e) => setQuery({ label_id: e.currentTarget.value, offset: 0 })}>
			<option value="">All labels and groups</option>
			{#if labelOptions.groups.length}
				<optgroup label="Groups">
					{#each labelOptions.groups as l (l.id)}<option value={String(l.id)}>{l.name}</option>{/each}
				</optgroup>
			{/if}
			{#if labelOptions.labels.length}
				<optgroup label="Labels">
					{#each labelOptions.labels as l (l.id)}<option value={String(l.id)}>{l.name}</option>{/each}
				</optgroup>
			{/if}
		</select>
	</div>
	<div>
		<label for="user-linked" class="sr-only">Linked to a person</label>
		<select id="user-linked" class="select" value={linked} onchange={(e) => setQuery({ linked: e.currentTarget.value, offset: 0 })}>
			<option value="">Linked and not linked</option>
			<option value="1">Linked to a person</option>
			<option value="0">Not linked</option>
		</select>
	</div>
	<SortSelect id="user-sort" {sort} onchange={setSort} options={USER_SORTS} />
	<label class="flex items-center gap-2 text-sm text-muted">
		<input type="checkbox" class="checkbox" checked={grouped} onchange={(e) => setQuery({ group: e.currentTarget.checked })} />
		Group by person
	</label>
	<p class="num text-sm text-muted" aria-live="polite">
		{#if users.data}{formatNumber(total)} {total === 1 ? 'user' : 'users'}{/if}
	</p>
</div>

{#if users.error}
	<ErrorState error={users.error} what="users" onretry={load} />
{:else if !users.data}
	<div class="card space-y-2 p-pad" aria-hidden="true">
		{#each [0, 1, 2, 3, 4, 5] as i (i)}<div class="skeleton h-8"></div>{/each}
	</div>
{:else if list.length === 0}
	<div class="card">
		<Empty icon="users" title={filtered ? 'No matching users' : 'No users yet'}>
			{filtered ? 'Nobody matches these filters.' : 'Users appear once Waywatch has synced them from your media servers or seen them play something.'}
		</Empty>
	</div>
{:else}
	<!-- Desktop table -->
	<div class="card hidden overflow-x-auto md:block {users.loading ? 'opacity-70' : ''}">
		<table class="table">
			<caption class="sr-only">Media server users</caption>
			<thead>
				<tr>
					<SortHeader key="name" {sort} {onsort}>Name</SortHeader>
					<th scope="col">Server</th>
					<SortHeader key="plays" {sort} {onsort} num>Plays</SortHeader>
					<SortHeader key="watched" {sort} {onsort} num>Watch time</SortHeader>
					<SortHeader key="activity" {sort} {onsort} first="desc">Last activity</SortHeader>
					<SortHeader key="first_seen" {sort} {onsort} first="desc">First seen</SortHeader>
				</tr>
			</thead>
			{#each groups as g (g.person?.id ?? 0)}
			<tbody>
				{#if grouped}
					<tr>
						<th scope="colgroup" colspan="6" class="bg-raised text-left text-xs font-semibold text-muted">
							{#if g.person}<Icon name="link" size={11} /> {g.person.name}{:else}Not linked to a person{/if}
						</th>
					</tr>
				{/if}
				{#each g.users as u (u.id)}
					<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions (the name cell holds the keyboard-accessible link) -->
					<tr class="row-link" onclick={() => goto(resolve(`users/${u.id}`))}>
						<td>{@render nameCell(u)}</td>
						<td>
							<div class="flex items-center gap-2 text-muted">
								<span class="truncate">{u.server_name}</span>
								<ProviderBadge provider={u.provider} />
							</div>
						</td>
						<td class="num text-right">{formatNumber(u.plays)}</td>
						<td class="num text-right">{formatHours(u.watched_ms)}</td>
						<td class="text-muted" title={u.last_activity_at ? new Date(u.last_activity_at).toLocaleString() : undefined}>
							{relativeTime(u.last_activity_at, clock.now)}
						</td>
						<td class="text-muted">{formatDate(u.first_seen_at)}</td>
					</tr>
				{/each}
			</tbody>
			{/each}
		</table>
	</div>

	<!-- Mobile cards -->
	{#each groups as g (g.person?.id ?? 0)}
	{#if grouped}
		<h2 class="mt-3 mb-1 text-xs font-semibold text-muted md:hidden">{g.person ? g.person.name : 'Not linked to a person'}</h2>
	{/if}
	<ul class="space-y-2 md:hidden">
		{#each g.users as u (u.id)}
			<li>
				<a href={resolve(`users/${u.id}`)} class="card card-pad block hover:bg-hover">
					<div class="flex items-center gap-2">
						<span class="truncate font-medium text-fg">{u.name}</span>
						{#if u.is_admin}<span class="badge text-info">Admin</span>{/if}
						{#if u.is_disabled}<span class="badge text-subtle">Disabled</span>{/if}
						<LabelChips labels={u.labels} />
					</div>
					<div class="mt-1 flex items-center gap-2 text-xs text-muted">
						<span class="truncate">{u.server_name}</span>
						<ProviderBadge provider={u.provider} />
					</div>
					<p class="num mt-2 text-xs text-muted">
						{plural(u.plays, 'play')} · {formatHours(u.watched_ms)} · active {relativeTime(u.last_activity_at, clock.now)}
					</p>
				</a>
			</li>
		{/each}
	</ul>
	{/each}
	{#if grouped}<p class="mt-2 text-xs text-subtle">Grouped within this page. Combined totals per person are on the People page.</p>{/if}

	<div class="mt-4">
		<Pagination {total} limit={LIMIT} {offset} onchange={(o) => setQuery({ offset: o })} />
	</div>
{/if}
{/if}
