<script lang="ts">
	import { untrack } from 'svelte';
	import { api } from '#lib/api.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { clock } from '#lib/clock.svelte.ts';
	import { formatDate, formatNumber, plural, relativeTime } from '#lib/format.ts';
	import {
		FILTERS,
		isTitleMatch,
		matchHelp,
		matchLabel,
		requesterHint,
		requestsQuery,
		requestTitle,
		watchState,
		type RequestEntry,
		type RequestFilter,
		type RequestsResponse
	} from '#lib/requests.ts';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import { TableSort } from '#lib/sort.svelte.ts';
	import SortHeader from '#lib/components/SortHeader.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import Notice from '#lib/components/Notice.svelte';

	let filter = $state<RequestFilter>('all');
	let days = $state(14);

	const data = new Async<RequestsResponse>();

	function load() {
		void data.get('/api/v1/requests', requestsQuery(filter, days));
	}

	$effect(() => {
		void filter;
		void days;
		untrack(load);
	});

	const d = $derived(data.data);
	const failed = $derived((d?.sources ?? []).filter((s) => !s.ok));
	const tone = { ok: 'text-ok', warn: 'text-warn', muted: 'text-muted' } as const;
	const sort = new TableSort<RequestEntry>(
		{
			title: (r) => r.title,
			who: (r) => r.requester_name,
			requested: (r) => r.requested_at,
			added: (r) => r.available_since,
			watched: (r) => r.plays
		},
		'requested_desc'
	);
</script>

<PageHeader
	title="Requests"
	description="Recent requests from Seerr, Jellyseerr or Overseerr: who asked, when it arrived and whether anyone watched it."
/>

<Notice kind="info" class="mb-4">
	Requests are matched to your library by TMDb, TVDb or IMDb id, and only then by title and year; each row says which. The
	requester is linked to a media user by name alone, so it is only ever shown as a hint. Waywatch knows about plays only
	for libraries it tracks.
</Notice>

<div class="mb-4 flex flex-wrap items-end gap-3">
	<label class="flex flex-col gap-1 text-xs text-muted">
		Show
		<select class="select" bind:value={filter}>
			{#each FILTERS as f (f.id)}<option value={f.id}>{f.label}</option>{/each}
		</select>
	</label>
	<label class="flex flex-col gap-1 text-xs text-muted">
		Days before “unwatched”
		<input class="input w-28" type="number" min="1" max="3650" bind:value={days} />
	</label>
	{#if d}
		<p class="num ml-auto text-sm text-muted" aria-live="polite">
			{plural(d.summary.total, 'request')} · {formatNumber(d.summary.in_library)} in library ·
			{formatNumber(d.summary.watched)} watched · {formatNumber(d.summary.unwatched_overdue)} unwatched for {d.unwatched_days}+ days
		</p>
	{/if}
</div>

{#each failed as s (s.id)}
	<Notice kind="bad" class="mb-3" title="{s.name} could not be read">{s.error}</Notice>
{/each}

{#if data.error}
	<ErrorState error={data.error} what="requests" onretry={load} />
{:else if !d}
	<div class="card space-y-2 p-pad" aria-hidden="true">
		{#each [0, 1, 2, 3, 4] as i (i)}<div class="skeleton h-8"></div>{/each}
	</div>
{:else if d.sources.length === 0}
	<div class="card">
		<Empty icon="link" title="No request manager connected">
			Add a Seerr, Jellyseerr or Overseerr integration under Integrations to see requests here.
		</Empty>
	</div>
{:else if d.requests.length === 0}
	<div class="card"><Empty icon="inbox" title="No requests">No requests match this view.</Empty></div>
{:else}
	<div class="card overflow-x-auto">
		<table class="table">
			<caption class="sr-only">Requests</caption>
			<thead>
				<tr>
					<SortHeader key="title" sort={sort.current} onsort={sort.toggle}>Request</SortHeader>
					<SortHeader key="who" sort={sort.current} onsort={sort.toggle}>Requested by</SortHeader>
					<SortHeader key="requested" sort={sort.current} onsort={sort.toggle} first="desc">Requested</SortHeader>
					<SortHeader key="added" sort={sort.current} onsort={sort.toggle} first="desc">In library</SortHeader>
					<SortHeader key="watched" sort={sort.current} onsort={sort.toggle} first="desc">Watched</SortHeader>
					<th scope="col">Matched by</th>
				</tr>
			</thead>
			<tbody>
				{#each sort.apply(d.requests) as r (r.integration_id + ':' + r.id)}
					{@const ws = watchState(r)}
					{@const hint = requesterHint(r)}
					<tr>
						<th scope="row" class="font-medium text-fg">
							{requestTitle(r)}
							<span class="block text-xs font-normal text-subtle">
								{r.type === 'tv' ? 'Series' : 'Movie'} · {r.status}{r.integration_name ? ` · ${r.integration_name}` : ''}
							</span>
						</th>
						<td class="text-muted">
							{r.requester_name || 'Unknown'}
							{#if hint}<span class="block text-xs text-subtle">{hint}</span>{/if}
						</td>
						<td class="whitespace-nowrap text-muted" title={new Date(r.requested_at).toLocaleString()}>
							{relativeTime(r.requested_at, clock.now)}
						</td>
						<td class="whitespace-nowrap text-muted">
							{#if r.available_since}
								{formatDate(r.available_since)}
								<span class="block text-xs text-subtle">
									{r.available_at ? 'per request manager' : 'first listed by the media server'}
								</span>
							{:else}
								{r.media_status === 'available' ? 'Available' : '—'}
							{/if}
						</td>
						<td>
							<span class={tone[ws.tone]}>{ws.label}</span>
							{#if r.viewers.length > 0}
								<span class="block text-xs text-subtle">
									{r.viewers.map((v) => `${v.name} (${v.plays})`).join(', ')}
								</span>
							{/if}
						</td>
						<td class="text-muted" title={matchHelp(r.match)}>
							{matchLabel(r.match)}
							{#if isTitleMatch(r.match)}<span class="block text-xs text-warn">not an id match</span>{/if}
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
{/if}
