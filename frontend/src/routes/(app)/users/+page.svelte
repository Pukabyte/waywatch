<script lang="ts">
	import { untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, qs } from '#lib/api.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { scope } from '#lib/directory.svelte.ts';
	import { clock } from '#lib/clock.svelte.ts';
	import { formatDate, formatHours, formatNumber, relativeTime } from '#lib/format.ts';
	import type { UserList } from '#lib/types.ts';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Pagination from '#lib/components/Pagination.svelte';
	import ProviderBadge from '#lib/components/ProviderBadge.svelte';

	const LIMIT = 50;

	const q = $derived(page.url.searchParams.get('q') ?? '');
	const offset = $derived(Math.max(0, Number(page.url.searchParams.get('offset')) || 0));

	// svelte-ignore state_referenced_locally
	let search = $state(q);
	let timer: ReturnType<typeof setTimeout> | null = null;

	function setQuery(next: { q?: string; offset?: number }) {
		const nq = next.q ?? q;
		const no = next.offset ?? offset;
		void goto(resolve('users') + qs({ q: nq, offset: no || null }), { replace: true, reset: false });
	}

	function onSearch() {
		if (timer) clearTimeout(timer);
		timer = setTimeout(() => setQuery({ q: search.trim(), offset: 0 }), 300);
	}

	const users = new Async<UserList>();

	function load() {
		void users.run(
			(signal) =>
				api.get<UserList>('/api/v1/users', {
					query: { server_id: scope.serverId, q, limit: LIMIT, offset },
					signal
				}),
			{ keep: true }
		);
	}

	$effect(() => {
		void q;
		void offset;
		void scope.serverId;
		untrack(load);
	});

	const list = $derived(users.data?.items ?? []);
	const total = $derived(users.data?.total ?? 0);
</script>

<PageHeader title="Users" description="Accounts on your media servers and how much they watch." />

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
		<Empty icon="users" title={q ? 'No matching users' : 'No users yet'}>
			{q ? `Nobody matches “${q}”.` : 'Users appear once Waywatch has synced them from your media servers or seen them play something.'}
		</Empty>
	</div>
{:else}
	<!-- Desktop table -->
	<div class="card hidden overflow-x-auto md:block {users.loading ? 'opacity-70' : ''}">
		<table class="table">
			<caption class="sr-only">Media server users</caption>
			<thead>
				<tr>
					<th scope="col">Name</th>
					<th scope="col">Server</th>
					<th scope="col" class="text-right">Plays</th>
					<th scope="col" class="text-right">Watch time</th>
					<th scope="col">Last activity</th>
					<th scope="col">First seen</th>
				</tr>
			</thead>
			<tbody>
				{#each list as u (u.id)}
					<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions (the name cell holds the keyboard-accessible link) -->
					<tr class="row-link" onclick={() => goto(resolve(`users/${u.id}`))}>
						<td>
							<div class="flex items-center gap-2">
								<a class="font-medium text-fg hover:underline" href={resolve(`users/${u.id}`)} onclick={(e) => e.stopPropagation()}>{u.name}</a>
								{#if u.is_admin}<span class="badge text-info">Admin</span>{/if}
								{#if u.is_disabled}<span class="badge text-subtle">Disabled</span>{/if}
							</div>
						</td>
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
		</table>
	</div>

	<!-- Mobile cards -->
	<ul class="space-y-2 md:hidden">
		{#each list as u (u.id)}
			<li>
				<a href={resolve(`users/${u.id}`)} class="card card-pad block hover:bg-hover">
					<div class="flex items-center gap-2">
						<span class="truncate font-medium text-fg">{u.name}</span>
						{#if u.is_admin}<span class="badge text-info">Admin</span>{/if}
						{#if u.is_disabled}<span class="badge text-subtle">Disabled</span>{/if}
					</div>
					<div class="mt-1 flex items-center gap-2 text-xs text-muted">
						<span class="truncate">{u.server_name}</span>
						<ProviderBadge provider={u.provider} />
					</div>
					<p class="num mt-2 text-xs text-muted">
						{formatNumber(u.plays)} plays · {formatHours(u.watched_ms)} · active {relativeTime(u.last_activity_at, clock.now)}
					</p>
				</a>
			</li>
		{/each}
	</ul>

	<div class="mt-4">
		<Pagination {total} limit={LIMIT} {offset} onchange={(o) => setQuery({ offset: o })} />
	</div>
{/if}
