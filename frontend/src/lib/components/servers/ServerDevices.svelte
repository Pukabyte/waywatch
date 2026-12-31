<script lang="ts">
	// The media server's own device list, read from the server on request.
	import { untrack } from 'svelte';
	import { api } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { clock } from '../../clock.svelte.ts';
	import { formatDateTime, formatNumber, plural, relativeTime } from '../../format.ts';
	import { TableSort } from '../../sort.svelte.ts';
	import type { ServerDevice, ServerDevices } from '../../server-log.ts';
	import Empty from '../Empty.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Pagination from '../Pagination.svelte';
	import SortHeader from '../SortHeader.svelte';
	import UserLink from '../people/UserLink.svelte';

	let { serverId, note = '' }: { serverId: number; note?: string } = $props();

	const res = new Async<ServerDevices>();
	function load() {
		void res.run((signal) => api.get<ServerDevices>(`/api/v1/servers/${serverId}/devices`, { signal }), { keep: true });
	}
	$effect(() => {
		void serverId;
		untrack(load);
	});

	const LIMIT = 50;
	let search = $state('');
	let offset = $state(0);
	const sort = new TableSort<ServerDevice>(
		{
			name: (d) => d.name,
			client: (d) => d.client,
			user: (d) => d.last_user_name,
			used: (d) => d.last_activity
		},
		'used_desc'
	);
	const all = $derived(res.data?.devices ?? []);
	const filtered = $derived.by(() => {
		const q = search.trim().toLowerCase();
		return q ? all.filter((d) => [d.name, d.client, d.app_version, d.last_user_name].some((v) => v?.toLowerCase().includes(q))) : all;
	});
	const sorted = $derived(sort.apply(filtered));
	const rows = $derived(sorted.slice(offset, offset + LIMIT));
	$effect(() => {
		void search;
		void sort.current;
		offset = 0;
	});
</script>

<div class="mb-3 flex flex-wrap items-center justify-between gap-2">
	<p class="text-sm text-muted" role="status">
		{#if res.data}
			{plural(res.data.total, 'device')}{#if all.length < res.data.total}, the {formatNumber(all.length)} used last are listed{/if}.
			<span class="text-subtle">Read {relativeTime(res.data.read_at, clock.now)}.</span>
		{:else if !res.error}
			Asking the server…
		{/if}
	</p>
	<div class="flex flex-wrap items-center gap-2">
		<label for="server-device-search" class="sr-only">Filter devices</label>
		<input id="server-device-search" type="search" class="input w-64" placeholder="Filter by device, app or user" bind:value={search} autocomplete="off" />
		<button type="button" class="btn btn-sm" onclick={load} disabled={res.loading}>
			<Icon name="refresh" size={14} /> {res.loading ? 'Refreshing…' : 'Refresh'}
		</button>
	</div>
</div>

{#if res.error}
	<ErrorState error={res.error} what="the devices" onretry={load} />
{:else if !res.data}
	<div class="space-y-2">{#each [0, 1, 2, 3] as i (i)}<div class="skeleton h-12"></div>{/each}</div>
{:else if all.length === 0}
	<div class="card"><Empty icon="devices" title="No devices">The server listed none.</Empty></div>
{:else if filtered.length === 0}
	<div class="card"><Empty icon="search" title="No matching devices">Nothing matches “{search.trim()}”.</Empty></div>
{:else}
	<div class="card overflow-x-auto">
		<table class="table">
			<caption class="sr-only">Devices known to the media server</caption>
			<thead>
				<tr>
					<SortHeader key="name" sort={sort.current} onsort={sort.toggle}>Device</SortHeader>
					<SortHeader key="client" sort={sort.current} onsort={sort.toggle}>App</SortHeader>
					<SortHeader key="user" sort={sort.current} onsort={sort.toggle}>Last user</SortHeader>
					<SortHeader key="used" sort={sort.current} onsort={sort.toggle} first="desc">Last used</SortHeader>
				</tr>
			</thead>
			<tbody>
				<!-- The server's ids can repeat, one device per user. -->
				{#each rows as d, i (i)}
					<tr>
						<th scope="row" class="font-medium text-fg">{d.name || 'Unnamed device'}</th>
						<td class="text-muted">{d.client || '—'}{#if d.app_version}<span class="text-subtle">{' '}{d.app_version}</span>{/if}</td>
						<td class="text-muted">{#if d.last_user_name}<UserLink id={d.media_user_id} name={d.last_user_name} />{:else}—{/if}</td>
						<td class="whitespace-nowrap text-muted" title={d.last_activity ? formatDateTime(d.last_activity) : undefined}>
							{d.last_activity ? relativeTime(d.last_activity, clock.now) : '—'}
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
	{#if sorted.length > LIMIT}
		<div class="mt-4"><Pagination total={sorted.length} limit={LIMIT} {offset} onchange={(o) => (offset = o)} /></div>
	{/if}
	{#if note}<p class="mt-3 text-xs text-subtle">{note}</p>{/if}
{/if}
