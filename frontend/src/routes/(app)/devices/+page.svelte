<script lang="ts">
	import { untrack } from 'svelte';
	import { api } from '#lib/api.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { scope, directory } from '#lib/directory.svelte.ts';
	import { clock } from '#lib/clock.svelte.ts';
	import { formatDate, formatNumber, plural, relativeTime } from '#lib/format.ts';
	import type { Device } from '#lib/types.ts';
	import { TableSort } from '#lib/sort.svelte.ts';
	import SortHeader from '#lib/components/SortHeader.svelte';
	import SortSelect from '#lib/components/SortSelect.svelte';
	import Pagination from '#lib/components/Pagination.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import UserLink from '#lib/components/people/UserLink.svelte';
	import ProviderBadge from '#lib/components/ProviderBadge.svelte';

	const devices = new Async<{ items: Device[] }>();
	let search = $state('');

	function load() {
		void devices.get('/api/v1/devices', { server_id: scope.serverId });
	}

	$effect(() => {
		void scope.serverId;
		untrack(load);
	});

	const LIMIT = 50;
	const sort = new TableSort<Device>(
		{
			name: (d) => d.name,
			client: (d) => d.client,
			server: (d) => d.server_name,
			user: (d) => d.last_user_name,
			seen: (d) => d.last_seen_at,
			first: (d) => d.first_seen_at,
			plays: (d) => d.plays
		},
		'seen_desc'
	);
	const all = $derived(devices.data?.items ?? []);
	const filtered = $derived.by(() => {
		const q = search.trim().toLowerCase();
		if (!q) return all;
		return all.filter((d) =>
			[d.name, d.client, d.app_version, d.last_user_name, d.server_name].some((v) => v?.toLowerCase().includes(q))
		);
	});
	let offset = $state(0);
	const sorted = $derived(sort.apply(filtered));
	const rows = $derived(sorted.slice(offset, offset + LIMIT));
	$effect(() => {
		void search;
		void sort.current;
		void scope.serverId;
		offset = 0;
	});
	const providerOf = (id: number) => directory.options.find((o) => o.id === id)?.provider;
</script>

<PageHeader title="Devices" description="Client devices seen on your media servers." />

<div class="mb-4 flex flex-wrap items-center gap-3">
	<div class="relative w-full max-w-sm">
		<label for="device-search" class="sr-only">Filter devices</label>
		<Icon name="search" size={14} class="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-subtle" />
		<input
			id="device-search"
			type="search"
			class="input pl-8"
			placeholder="Filter by device, client or user"
			bind:value={search}
			autocomplete="off"
		/>
	</div>
	<SortSelect
		id="device-sort"
		sort={sort.current}
		onchange={(s) => (sort.current = s)}
		options={[
			['seen_desc', 'Last seen, newest'],
			['seen_asc', 'Last seen, oldest'],
			['plays_desc', 'Most plays'],
			['plays_asc', 'Fewest plays'],
			['name_asc', 'Name, A to Z']
		]}
	/>
	<p class="num text-sm text-muted" aria-live="polite">
		{#if devices.data}
			{formatNumber(filtered.length)}{search.trim() ? ` of ${formatNumber(all.length)}` : ''} {all.length === 1 ? 'device' : 'devices'}
		{/if}
	</p>
</div>

{#if devices.error}
	<ErrorState error={devices.error} what="devices" onretry={load} />
{:else if !devices.data}
	<div class="card space-y-2 p-pad" aria-hidden="true">
		{#each [0, 1, 2, 3, 4] as i (i)}<div class="skeleton h-8"></div>{/each}
	</div>
{:else if all.length === 0}
	<div class="card">
		<Empty icon="devices" title="No devices yet">
			Devices appear once they play something, or after Waywatch syncs device lists from servers that support it.
		</Empty>
	</div>
{:else if filtered.length === 0}
	<div class="card"><Empty icon="search" title="No matching devices">Nothing matches “{search.trim()}”.</Empty></div>
{:else}
	<div class="card hidden overflow-x-auto md:block">
		<table class="table">
			<caption class="sr-only">Devices</caption>
			<thead>
				<tr>
					<SortHeader key="name" sort={sort.current} onsort={sort.toggle}>Device</SortHeader>
					<SortHeader key="client" sort={sort.current} onsort={sort.toggle}>Client</SortHeader>
					<SortHeader key="server" sort={sort.current} onsort={sort.toggle}>Server</SortHeader>
					<SortHeader key="user" sort={sort.current} onsort={sort.toggle}>Last user</SortHeader>
					<SortHeader key="seen" sort={sort.current} onsort={sort.toggle} first="desc">Last seen</SortHeader>
					<SortHeader key="first" sort={sort.current} onsort={sort.toggle} first="desc">First seen</SortHeader>
					<SortHeader key="plays" sort={sort.current} onsort={sort.toggle} num>Plays</SortHeader>
				</tr>
			</thead>
			<tbody>
				{#each rows as d (d.id)}
					{@const prov = providerOf(d.server_id)}
					<tr>
						<th scope="row" class="font-medium text-fg">{d.name || 'Unnamed device'}</th>
						<td class="text-muted">
							{d.client || '—'}{#if d.app_version}<span class="text-subtle">{' '}{d.app_version}</span>{/if}
						</td>
						<td>
							<span class="flex items-center gap-2 text-muted">
								<span class="truncate">{d.server_name}</span>
								{#if prov}<ProviderBadge provider={prov} />{/if}
							</span>
						</td>
						<td class="text-muted">{#if d.last_user_name}<UserLink id={d.last_user_id} name={d.last_user_name} />{:else}—{/if}</td>
						<td class="whitespace-nowrap text-muted" title={d.last_seen_at ? new Date(d.last_seen_at).toLocaleString() : undefined}>
							{relativeTime(d.last_seen_at, clock.now)}
						</td>
						<td class="whitespace-nowrap text-muted">{formatDate(d.first_seen_at)}</td>
						<td class="num text-right">{formatNumber(d.plays)}</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>

	<ul class="space-y-2 md:hidden">
		{#each rows as d (d.id)}
			<li class="card card-pad">
				<p class="font-medium text-fg">{d.name || 'Unnamed device'}</p>
				<p class="text-xs text-muted">
					{d.client}{d.app_version ? ` ${d.app_version}` : ''} · {d.server_name}
				</p>
				<p class="num mt-1.5 text-xs text-muted">
					{#if d.last_user_name}<UserLink id={d.last_user_id} name={d.last_user_name} />{' · '}{/if}seen {relativeTime(d.last_seen_at, clock.now)} · {plural(d.plays, 'play')}
				</p>
			</li>
		{/each}
	</ul>
	{#if sorted.length > LIMIT}
		<div class="mt-4"><Pagination total={sorted.length} limit={LIMIT} {offset} onchange={(o) => (offset = o)} /></div>
	{/if}
{/if}
