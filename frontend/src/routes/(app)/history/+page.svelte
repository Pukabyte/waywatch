<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, qs, type Query } from '#lib/api.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { clock } from '#lib/clock.svelte.ts';
	import { directory, scope } from '#lib/directory.svelte.ts';
	import { live } from '#lib/live.svelte.ts';
	import { can } from '#lib/session.svelte.ts';
	import { fromDateInput } from '#lib/stats.ts';
	import {
		formatDate,
		formatDateTime,
		formatDuration,
		formatPercent,
		humanize,
		itemTitles,
		providerLabel,
		relativeTime
	} from '#lib/format.ts';
	import { isImportedSource } from '#lib/imports.ts';
	import { nextSort, parseSort, sortString, type Sort, type SortDir } from '#lib/sort.ts';
	import SortHeader from '#lib/components/SortHeader.svelte';
	import SortSelect from '#lib/components/SortSelect.svelte';
	import type { HistoryList } from '#lib/types.ts';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import PeriodPicker from '#lib/components/PeriodPicker.svelte';
	import Pagination from '#lib/components/Pagination.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import MethodBadge from '#lib/components/MethodBadge.svelte';
	import UserLink from '#lib/components/people/UserLink.svelte';
	import ProviderBadge from '#lib/components/ProviderBadge.svelte';
	import Poster from '#lib/components/Poster.svelte';
	import HistoryDetail from '#lib/components/HistoryDetail.svelte';
	import DeleteHistoryDialog from '#lib/components/privacy/DeleteHistoryDialog.svelte';

	const LIMIT = 50;
	const FILTER_KEYS = ['provider', 'user_id', 'user_name', 'person_id', 'person_name', 'label_id', 'label_name', 'type', 'method', 'outcome', 'from', 'to', 'q', 'sort', 'short'] as const;

	const sp = $derived(page.url.searchParams);
	const f = $derived({
		provider: sp.get('provider') ?? '',
		user_id: sp.get('user_id') ?? '',
		user_name: sp.get('user_name') ?? '',
		person_id: sp.get('person_id') ?? '',
		person_name: sp.get('person_name') ?? '',
		label_id: sp.get('label_id') ?? '',
		label_name: sp.get('label_name') ?? '',
		type: sp.get('type') ?? '',
		method: sp.get('method') ?? '',
		outcome: sp.get('outcome') ?? '',
		from: sp.get('from') ?? '',
		to: sp.get('to') ?? '',
		q: sp.get('q') ?? '',
		sort: sp.get('sort') ?? '',
		short: sp.get('short') === '1' ? '1' : '',
		offset: Math.max(0, Number(sp.get('offset')) || 0),
		play: Number(sp.get('play')) || null
	});

	let search = $state(page.url.searchParams.get('q') ?? '');
	let searchTimer: ReturnType<typeof setTimeout> | undefined;

	function update(changes: Record<string, string | number | null>, resetOffset = true) {
		const next = new URLSearchParams(page.url.search);
		for (const [k, v] of Object.entries(changes)) {
			if (v === null || v === '' || v === 0) next.delete(k);
			else next.set(k, String(v));
		}
		if (resetOffset && !('offset' in changes)) next.delete('offset');
		const s = next.toString();
		void goto(resolve('history') + (s ? `?${s}` : ''), { replace: true, reset: false });
	}

	function onSearch(v: string) {
		search = v;
		clearTimeout(searchTimer);
		searchTimer = setTimeout(() => update({ q: v.trim() }), 300);
	}

	/** API query from the URL filters (dates are local-day bounds). */
	function apiQuery(): Query {
		const from = fromDateInput(f.from);
		const toDay = fromDateInput(f.to);
		return {
			server_id: scope.serverId,
			provider: f.provider,
			user_id: f.user_id,
			person_id: f.person_id,
			label_id: f.label_id,
			type: f.type,
			method: f.method,
			outcome: f.outcome,
			from,
			to: toDay !== null ? toDay + 86_400_000 : null,
			q: f.q,
			sort: f.sort,
			short: f.short
		};
	}

	const list = new Async<HistoryList>();
	function load() {
		const query = { ...apiQuery(), limit: LIMIT, offset: f.offset };
		void list.get('/api/v1/history', query);
	}
	$effect(() => {
		void [f.provider, f.user_id, f.person_id, f.label_id, f.type, f.method, f.outcome, f.from, f.to, f.q, f.sort, f.short, f.offset, scope.serverId];
		load();
	});

	// Refresh the first page when a play finishes (pushed over SSE).
	let lastFeed = 0;
	$effect(() => {
		const e = live.feed[0];
		if (e && e.id !== lastFeed && e.topic === 'play.stopped') {
			lastFeed = e.id;
			if (f.offset === 0) load();
		}
	});

	const exportQuery = $derived(qs(apiQuery()));
	const checkDates = (from: string, to: string) => (from && to && from > to ? 'The start date is after the end date.' : '');
	const dateError = $derived(checkDates(f.from, f.to));
	let datesOpen = $state(false);
	const dates = $derived.by(() => {
		const [from, to] = [f.from, f.to].map((d) => formatDate(fromDateInput(d)));
		if (f.from && f.to) return f.from === f.to ? from : `${from} – ${to}`;
		return f.from ? `Since ${from}` : f.to ? `Until ${to}` : 'Any time';
	});
	const activeFilters = $derived(FILTER_KEYS.filter((k) => k !== 'sort' && k !== 'user_name' && k !== 'person_name' && k !== 'label_name' && f[k]).length);
	const providers = $derived([...new Set(directory.options.map((o) => o.provider))]);

	const sort = $derived(parseSort(f.sort, 'started_desc', ['started', 'watched']));
	/** Newest first is the default and stays out of the URL. */
	function setSort(next: Sort) {
		const v = sortString(next);
		update({ sort: v === 'started_desc' ? '' : v });
	}
	const onsort = (key: string, first: SortDir) => setSort(nextSort(sort, key, first));

	function openPlay(id: number) {
		update({ play: id }, false);
	}
	function closePlay() {
		if (page.url.searchParams.has('play')) update({ play: null }, false);
	}
	function clearFilters() {
		search = '';
		datesOpen = false;
		void goto(resolve('history'), { replace: true, reset: false });
	}
	let deleteOpen = $state(false);

	const OUTCOME_CLS: Record<string, string> = {
		completed: 'text-ok',
		abandoned: 'text-muted',
		interrupted: 'text-warn',
		estimated: 'text-info',
		unknown: 'text-subtle'
	};
</script>

<PageHeader title="History" description="Every finished play, with how it was delivered.">
	{#snippet actions()}
		<a class="btn btn-sm" href="/api/v1/history/export?format=csv{exportQuery ? '&' + exportQuery.slice(1) : ''}" download>
			<Icon name="download" size={14} /> CSV
		</a>
		<a class="btn btn-sm" href="/api/v1/history/export?format=json{exportQuery ? '&' + exportQuery.slice(1) : ''}" download>
			<Icon name="download" size={14} /> JSON
		</a>
		{#if can('history.import')}
			<a class="btn btn-sm" href={resolve('history/import')}><Icon name="plus" size={14} /> Import…</a>
		{/if}
		{#if can('history.delete')}
			<button type="button" class="btn btn-sm" onclick={() => (deleteOpen = true)}>
				<Icon name="trash" size={14} /> Delete…
			</button>
		{/if}
	{/snippet}
</PageHeader>

<form class="card card-pad mb-gutter grid grid-cols-2 gap-3 {providers.length > 1 ? 'lg:grid-cols-5 2xl:grid-cols-9' : 'lg:grid-cols-4 2xl:grid-cols-8'}" role="search" aria-label="History filters" onsubmit={(e) => e.preventDefault()}>
	<div class={providers.length > 1 ? 'col-span-2 lg:col-span-3 2xl:col-span-2' : 'col-span-2'}>
		<label class="label" for="h-q">Search</label>
		<div class="relative">
			<Icon name="search" size={14} class="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-subtle" />
			<input id="h-q" class="input pl-8" type="search" placeholder="Title, series, user or device" value={search} oninput={(e) => onSearch(e.currentTarget.value)} />
		</div>
	</div>
	{#if providers.length > 1}
		<div>
			<label class="label" for="h-prov">Platform</label>
			<select id="h-prov" class="select" value={f.provider} onchange={(e) => update({ provider: e.currentTarget.value })}>
				<option value="">All</option>
				{#each providers as p (p)}<option value={p}>{providerLabel(p)}</option>{/each}
			</select>
		</div>
	{/if}
	<div>
		<label class="label" for="h-type">Type</label>
		<select id="h-type" class="select" value={f.type} onchange={(e) => update({ type: e.currentTarget.value })}>
			<option value="">All</option>
			{#each [['movie', 'Movies'], ['episode', 'Episodes'], ['track', 'Music'], ['audiobook', 'Audiobooks'], ['video', 'Videos'], ['livetv', 'Live TV'], ['other', 'Other']] as [v, l] (v)}
				<option value={v}>{l}</option>
			{/each}
		</select>
	</div>
	<div>
		<label class="label" for="h-method">Method</label>
		<select id="h-method" class="select" value={f.method} onchange={(e) => update({ method: e.currentTarget.value })}>
			<option value="">All</option>
			<option value="direct_play">Direct play</option>
			<option value="direct_stream">Direct stream</option>
			<option value="transcode">Transcode</option>
			<option value="unknown">Unknown</option>
		</select>
	</div>
	<div>
		<label class="label" for="h-outcome">Outcome</label>
		<select id="h-outcome" class="select" value={f.outcome} onchange={(e) => update({ outcome: e.currentTarget.value })}>
			<option value="">All</option>
			{#each ['completed', 'abandoned', 'interrupted', 'estimated', 'unknown'] as o (o)}<option value={o}>{humanize(o)}</option>{/each}
		</select>
	</div>
	<div class={providers.length > 1 ? 'col-span-2 lg:col-span-1' : ''}>
		<label class="label" for="h-short">Show</label>
		<select id="h-short" class="select" value={f.short} onchange={(e) => update({ short: e.currentTarget.value })}>
			<option value="">Plays</option>
			<option value="1">Short attempts</option>
		</select>
	</div>
	<div class="col-span-2">
		<span id="h-dates-l" class="label">Dates</span>
		<button
			id="h-dates"
			type="button"
			class="select truncate text-left"
			aria-labelledby="h-dates-l h-dates"
			aria-expanded={datesOpen}
			aria-controls="h-period"
			aria-describedby={dateError ? 'h-date-err' : undefined}
			onclick={() => (datesOpen = !datesOpen)}>{dates}</button
		>
	</div>
	{#if dateError || f.user_id || f.person_id || f.label_id || activeFilters}
		<div class="col-span-2 flex flex-wrap items-center gap-2 lg:col-span-full">
			{#if dateError}<p id="h-date-err" class="text-xs text-bad">{dateError}</p>{/if}
			{#if f.user_id}
				<span class="badge text-fg">
					User: {f.user_name || `#${f.user_id}`}
					<button type="button" class="ml-0.5 text-subtle hover:text-fg" onclick={() => update({ user_id: null, user_name: null })}>
						<Icon name="close" size={11} /><span class="sr-only">Remove user filter</span>
					</button>
				</span>
			{/if}
			{#if f.person_id}
				<span class="badge text-fg">
					Person (all linked accounts): {f.person_name || `#${f.person_id}`}
					<button type="button" class="ml-0.5 text-subtle hover:text-fg" onclick={() => update({ person_id: null, person_name: null })}>
						<Icon name="close" size={11} /><span class="sr-only">Remove person filter</span>
					</button>
				</span>
			{/if}
			{#if f.label_id}
				<span class="badge text-fg">
					Label or group: {f.label_name || `#${f.label_id}`}
					<button type="button" class="ml-0.5 text-subtle hover:text-fg" onclick={() => update({ label_id: null, label_name: null })}>
						<Icon name="close" size={11} /><span class="sr-only">Remove label filter</span>
					</button>
				</span>
			{/if}
			{#if activeFilters}
				<button type="button" class="btn btn-ghost btn-sm" onclick={clearFilters}>Clear filters</button>
			{/if}
		</div>
	{/if}
</form>

{#if datesOpen}
	<div class="mb-gutter">
		<PeriodPicker
			id="h-period"
			from={f.from}
			to={f.to}
			open
			check={checkDates}
			onapply={(from, to) => ((datesOpen = false), update({ from, to }))}
			oncancel={() => (datesOpen = false)}
		/>
	</div>
{/if}

<section class="card" aria-labelledby="h-results">
	<h2 id="h-results" class="sr-only">Results</h2>
	{#if f.short}
		<p class="border-b border-line px-pad py-3 text-sm text-muted">
			These were watched for less than the minimum and are not counted as plays.
			{#if can('settings.manage')}<a class="link" href={resolve('settings') + '?tab=privacy'}>Change the minimum</a>{/if}
		</p>
	{/if}
	{#if list.error}
		<div class="p-pad"><ErrorState error={list.error} what="history" onretry={load} /></div>
	{:else if !list.data}
		<div class="space-y-2 p-pad" role="status" aria-label="Loading history">{#each [0, 1, 2, 3, 4, 5] as i (i)}<div class="skeleton h-10"></div>{/each}</div>
	{:else if list.data.items.length === 0}
		<Empty icon="history" title={activeFilters || scope.serverId ? 'No plays match these filters' : 'No history yet'}>
			{#if !activeFilters}Plays are recorded when they finish.{/if}
		</Empty>
	{:else}
		<p class="sr-only" aria-live="polite">{list.data.total} plays found</p>
		<!-- Desktop table -->
		<div class="hidden overflow-x-auto md:block {list.loading ? 'opacity-60' : ''}">
			<table class="table">
				<thead>
					<tr>
						<SortHeader key="started" {sort} {onsort} first="desc">Started</SortHeader>
						<th scope="col">Title</th>
						<th scope="col">User</th>
						<th scope="col">Server</th>
						<th scope="col">Client</th>
						<th scope="col">Method</th>
						<SortHeader key="watched" {sort} {onsort} num>Watched</SortHeader>
						<th scope="col" class="text-right">Outcome</th>
					</tr>
				</thead>
				<tbody>
					{#each list.data.items as h (h.id)}
						{@const t = itemTitles(h)}
						<tr class="row-link" onclick={() => openPlay(h.id)}>
							<td class="num whitespace-nowrap text-muted" title={formatDateTime(h.started_at)}>{relativeTime(h.started_at, clock.now)}</td>
							<td class="max-w-[18rem]">
	<div class="flex items-center gap-3">
		<Poster serverId={h.server_id} itemId={h.item_id} type={h.item_type} width={96} class="aspect-[2/3] w-8 shrink-0 rounded shadow-sm ring-1 ring-white/10" />
		<div class="min-w-0">
			<button type="button" class="block max-w-full truncate text-left font-medium text-fg hover:underline" onclick={(e) => { e.stopPropagation(); openPlay(h.id); }}>
									{t.primary}
								</button>
			{#if t.secondary}<span class="block truncate text-xs text-muted">{t.secondary}</span>{/if}
			{#if isImportedSource(h.source)}<span class="badge mt-0.5 text-info" title="Imported from {h.source.slice(7)}">Imported</span>{/if}
		</div>
	</div>
</td>
							<td class="whitespace-nowrap"><UserLink id={h.media_user_id} name={h.user_name} profile={h.profile_name} /></td>
							<td class="max-w-[10rem]"><span class="block truncate text-muted">{h.server_name}</span> <ProviderBadge provider={h.provider} class="mt-0.5" /></td>
							<td class="max-w-[12rem] truncate text-muted">{h.client}{h.device_name ? ` · ${h.device_name}` : ''}</td>
							<td><MethodBadge method={h.play_method} /></td>
							<td class="num text-right whitespace-nowrap">{formatDuration(h.watched_ms)}</td>
							<td class="text-right whitespace-nowrap">
								<span class="text-xs {OUTCOME_CLS[h.outcome ?? ''] ?? 'text-subtle'}">{h.outcome ? humanize(h.outcome) : '—'}</span>
								{#if h.completion_pct !== null}<span class="num ml-1 text-xs text-subtle">{formatPercent(h.completion_pct)}</span>{/if}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
		<!-- Mobile cards -->
		<SortSelect
			id="h-sort"
			{sort}
			onchange={setSort}
			class="px-pad pt-pad md:hidden"
			options={[
				['started_desc', 'Newest first'],
				['started_asc', 'Oldest first'],
				['watched_desc', 'Longest watched'],
				['watched_asc', 'Shortest watched']
			]}
		/>
		<ul class="divide-y divide-line md:hidden">
			{#each list.data.items as h (h.id)}
				{@const t = itemTitles(h)}
				<li>
					<button type="button" class="block w-full px-pad py-3 text-left hover:bg-hover" onclick={() => openPlay(h.id)}>
						<span class="flex items-start justify-between gap-2">
							<span class="min-w-0">
								<span class="block truncate font-medium text-fg">{t.primary}</span>
								{#if t.secondary}<span class="block truncate text-xs text-muted">{t.secondary}</span>{/if}
							</span>
							<MethodBadge method={h.play_method} />
						</span>
						{#if isImportedSource(h.source)}<span class="badge mt-1 text-info">Imported</span>{/if}
						<span class="mt-1 block text-xs text-muted">
							{h.user_name}{h.profile_name ? ` (${h.profile_name})` : ''} · {h.server_name} · <span class="num">{relativeTime(h.started_at, clock.now)}</span> · <span class="num">{formatDuration(h.watched_ms)}</span>
							{#if h.outcome} · {humanize(h.outcome)}{/if}
						</span>
					</button>
				</li>
			{/each}
		</ul>
		<div class="border-t border-line px-pad py-3">
			<Pagination total={list.data.total} limit={LIMIT} offset={f.offset} onchange={(o) => update({ offset: o }, false)} />
		</div>
	{/if}
</section>

<HistoryDetail playId={f.play} onclose={closePlay} ondeleted={() => load()} />
{#if can('history.delete')}
	<DeleteHistoryDialog
		bind:open={deleteOpen}
		serverId={scope.serverId}
		userId={f.user_id ? Number(f.user_id) : null}
		userName={f.user_name}
		from={f.from}
		to={f.to}
		ondeleted={() => load()}
	/>
{/if}
