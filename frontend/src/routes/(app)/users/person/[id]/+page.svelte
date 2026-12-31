<script lang="ts">
	// One page per person: combined history, totals, devices and clients,
	// a per-server breakdown and recent plays over every linked account the
	// caller may see (docs/users.md).
	import { untrack } from 'svelte';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, ApiError } from '#lib/api.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { can, session } from '#lib/session.svelte.ts';
	import { clock } from '#lib/clock.svelte.ts';
	import {
		formatDate,
		formatDateTime,
		formatDuration,
		formatHours,
		formatNumber,
		formatPercent,
		humanize,
		itemTitles,
		percentOf,
		plural,
		relativeTime
	} from '#lib/format.ts';
	import { combinedCaption, genreCoverage, whmcsClients, whmcsHref, type PersonProfile } from '#lib/people.ts';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import StatTile from '#lib/components/StatTile.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import MethodBadge from '#lib/components/MethodBadge.svelte';
	import ProviderBadge from '#lib/components/ProviderBadge.svelte';
	import UserLink from '#lib/components/people/UserLink.svelte';
	import AddressesCard from '#lib/components/people/AddressesCard.svelte';
	import NeighboursCard from '#lib/components/people/NeighboursCard.svelte';
	import PlacesCard from '#lib/components/people/PlacesCard.svelte';
	import Poster from '#lib/components/Poster.svelte';

	const id = $derived(page.params.id ?? '');
	const data = new Async<PersonProfile>();

	function load() {
		void data.run((signal) => api.get<PersonProfile>(`/api/v1/people/${encodeURIComponent(id)}/profile`, { signal }));
	}
	$effect(() => {
		void id;
		untrack(load);
	});

	const notFound = $derived(data.error instanceof ApiError && data.error.status === 404);
	const pr = $derived(data.data?.profile);
	const person = $derived(pr?.person);
	const emails = $derived([...new Set((data.data?.emails ?? []).map((e) => e.address))]);
	const clients = $derived(data.data?.whmcs_link && person ? whmcsClients(person.accounts) : []);
	const recent = $derived(data.data?.recent ?? []);
	const scoped = $derived(session.principal?.server_scope != null);
	const maxDevice = $derived(Math.max(1, ...(pr?.devices ?? []).map((d) => d.plays)));
	const maxClient = $derived(Math.max(1, ...(pr?.clients ?? []).map((c) => c.plays)));
	const maxType = $derived(Math.max(1, ...(pr?.types ?? []).map((c) => c.plays)));
	const maxGenre = $derived(Math.max(1, ...(pr?.genres ?? []).map((c) => c.plays)));
	const maxServer = $derived(Math.max(1, ...(pr?.servers ?? []).map((s) => s.watched_ms)));
	const coverage = $derived(pr ? genreCoverage(pr.genre_plays, pr.totals.plays) : null);
	const historyHref = $derived(
		person ? resolve('history') + `?person_id=${person.id}&person_name=${encodeURIComponent(person.name)}` : resolve('history')
	);
</script>

<div class="mb-3">
	<a href={resolve('users')} class="inline-flex items-center gap-1 text-sm text-muted hover:text-fg">
		<Icon name="chevron-left" size={14} /> Users
	</a>
</div>

{#if notFound}
	<PageHeader title="Person not found" />
	<div class="card"><Empty icon="user" title="This person does not exist">They may have been deleted, or none of their accounts are on servers you can see.</Empty></div>
{:else if data.error}
	<PageHeader title="Person" />
	<ErrorState error={data.error} what="this person" onretry={load} />
{:else if !pr || !person}
	<div class="space-y-4" aria-hidden="true">
		<div class="skeleton h-8 w-48"></div>
		<div class="grid grid-cols-2 gap-gutter sm:grid-cols-5">
			{#each [0, 1, 2, 3, 4] as i (i)}<div class="skeleton h-20"></div>{/each}
		</div>
	</div>
{:else}
	<PageHeader title={person.name}>
		<div class="mt-1.5 flex flex-wrap items-center gap-2 text-sm text-muted">
			<span>{combinedCaption(person.accounts.length)}{#if scoped}{' '}on the servers you can see{/if}</span>
			{#each pr.servers as s (s.server_id)}
				<span class="inline-flex items-center gap-1"><span>{s.server_name}</span><ProviderBadge provider={s.provider} /></span>
			{/each}
			<span class="text-subtle">Last seen {relativeTime(person.last_activity_at, clock.now)}{#if pr.totals.first_play_at}{' · '}First play {formatDate(pr.totals.first_play_at)}{/if}</span>
			{#each emails as address (address)}<a class="link" href="mailto:{address}">{address}</a>{/each}
		</div>
		{#snippet actions()}
			{#if can('history.view')}
				<a class="btn" href={historyHref}><Icon name="history" size={14} /> Combined history</a>
			{/if}
			{#each clients as c (c)}
				<a class="btn" href={whmcsHref(data.data?.whmcs_link ?? '', c)} target="_blank" rel="noopener noreferrer"><Icon name="external" size={14} /> WHMCS client {c}</a>
			{/each}
			<a class="btn" href={resolve('users/people')}><Icon name="link" size={14} /> Manage links</a>
		{/snippet}
	</PageHeader>

	<div class="mb-5 grid grid-cols-2 gap-gutter sm:grid-cols-3 lg:grid-cols-5 max-sm:[&>:last-child:nth-child(odd)]:col-span-2">
		<StatTile label="Total time watched" value={formatHours(pr.totals.watched_ms)} sub="excludes pauses" />
		<StatTile label="Plays" value={formatNumber(pr.totals.plays)} sub="all linked accounts" />
		<StatTile
			label="Completed"
			value={formatNumber(pr.totals.completed)}
			sub={pr.totals.plays ? `${formatPercent(percentOf(pr.totals.completed, pr.totals.plays))} of plays` : ''}
		/>
		<StatTile
			label="Transcoded"
			value={formatPercent(pr.totals.transcode_pct)}
			sub="share of plays"
			unavailable={pr.totals.transcode_pct === null ? 'No plays with a known method' : null}
		/>
		<StatTile label="Last seen" value={relativeTime(person.last_activity_at, clock.now)} sub={person.last_activity_at ? formatDateTime(person.last_activity_at) : ''} />
	</div>

	<section class="card mb-5" aria-labelledby="acc-h">
		<header class="px-pad pt-pad pb-2">
			<h2 id="acc-h" class="text-sm font-semibold">Accounts and servers</h2>
			<p class="text-xs text-muted">Watch time per server, and the account used there.</p>
		</header>
		<ul class="divide-y divide-line">
			{#each pr.servers as s (s.server_id)}
				<li class="px-pad py-3">
					<div class="flex flex-wrap items-baseline justify-between gap-2 text-sm">
						<span class="flex items-center gap-2">
							<span class="font-medium text-fg">{s.server_name}</span>
							<ProviderBadge provider={s.provider} />
						</span>
						<span class="num text-muted">{plural(s.plays, 'play')} · {formatHours(s.watched_ms)} · {relativeTime(s.last_activity_at, clock.now)}</span>
					</div>
					<div class="mt-1 h-1.5 overflow-hidden rounded-full bg-raised" aria-hidden="true">
						<div class="h-full rounded-full bg-accent" style="width: {(s.watched_ms / maxServer) * 100}%"></div>
					</div>
					<p class="mt-1.5 text-xs text-muted">
						{#each person.accounts.filter((a) => a.server_id === s.server_id) as a, i (a.id)}{#if i}{', '}{/if}<a class="text-fg hover:underline" href={resolve(`users/${a.id}`)}>{a.name}</a>{#if a.auto_linked}<span class="text-subtle">{' '}(linked automatically)</span>{/if}{/each}
					</p>
				</li>
			{/each}
		</ul>
	</section>

	<div class="mb-5 grid gap-gutter lg:grid-cols-2">
		<section class="card card-pad" aria-labelledby="dev-h">
			<h2 id="dev-h" class="mb-3 text-sm font-semibold">Devices</h2>
			{#if pr.devices.length === 0}
				<p class="text-sm text-subtle">No devices recorded.</p>
			{:else}
				<ul class="space-y-2.5">
					{#each pr.devices as d, i (i)}
						<li>
							<div class="flex items-baseline justify-between gap-3 text-sm">
								<span class="min-w-0 truncate text-fg">{d.name || 'Unnamed device'} <span class="text-subtle">· {d.client || 'Unknown client'}</span></span>
								<span class="num shrink-0 text-muted" title="Last used {formatDateTime(d.last_at)}">{plural(d.plays, 'play')}</span>
							</div>
							<div class="mt-1 h-1.5 overflow-hidden rounded-full bg-raised" aria-hidden="true">
								<div class="h-full rounded-full bg-accent" style="width: {(d.plays / maxDevice) * 100}%"></div>
							</div>
						</li>
					{/each}
				</ul>
			{/if}
		</section>
		<section class="card card-pad" aria-labelledby="cl-h">
			<h2 id="cl-h" class="mb-3 text-sm font-semibold">Clients</h2>
			{#if pr.clients.length === 0}
				<p class="text-sm text-subtle">No clients recorded.</p>
			{:else}
				<ul class="space-y-2.5">
					{#each pr.clients as c, i (i)}
						<li>
							<div class="flex items-baseline justify-between gap-3 text-sm">
								<span class="min-w-0 truncate text-fg">{c.label || 'Unknown client'}</span>
								<span class="num shrink-0 text-muted">{plural(c.plays, 'play')}</span>
							</div>
							<div class="mt-1 h-1.5 overflow-hidden rounded-full bg-raised" aria-hidden="true">
								<div class="h-full rounded-full bg-accent" style="width: {(c.plays / maxClient) * 100}%"></div>
							</div>
						</li>
					{/each}
				</ul>
			{/if}
		</section>
		<section class="card card-pad" aria-labelledby="ty-h">
			<h2 id="ty-h" class="mb-3 text-sm font-semibold">What they watch</h2>
			{#if pr.types.length === 0}
				<p class="text-sm text-subtle">No plays yet.</p>
			{:else}
				<ul class="space-y-2.5">
					{#each pr.types as c, i (i)}
						<li>
							<div class="flex items-baseline justify-between gap-3 text-sm">
								<span class="min-w-0 truncate text-fg">{humanize(c.label) || 'Unknown'}</span>
								<span class="num shrink-0 text-muted">{plural(c.plays, 'play')} · {formatHours(c.watched_ms)}</span>
							</div>
							<div class="mt-1 h-1.5 overflow-hidden rounded-full bg-raised" aria-hidden="true">
								<div class="h-full rounded-full bg-accent" style="width: {(c.plays / maxType) * 100}%"></div>
							</div>
						</li>
					{/each}
				</ul>
			{/if}
		</section>
		<section class="card card-pad" aria-labelledby="ge-h">
			<h2 id="ge-h" class="mb-3 text-sm font-semibold">Favourite genres</h2>
			{#if pr.genres.length === 0}
				<p class="text-sm text-subtle">
					Genres come from the library catalogue. None are known for this person's plays yet: sync the libraries, or the servers
					do not report genres.
				</p>
			{:else}
				<ul class="space-y-2.5">
					{#each pr.genres as c, i (i)}
						<li>
							<div class="flex items-baseline justify-between gap-3 text-sm">
								<span class="min-w-0 truncate text-fg">{c.label}</span>
								<span class="num shrink-0 text-muted">{plural(c.plays, 'play')}</span>
							</div>
							<div class="mt-1 h-1.5 overflow-hidden rounded-full bg-raised" aria-hidden="true">
								<div class="h-full rounded-full bg-accent" style="width: {(c.plays / maxGenre) * 100}%"></div>
							</div>
						</li>
					{/each}
				</ul>
				{#if coverage !== null}
					<p class="mt-3 text-xs text-subtle">Based on the {coverage}% of plays that match a catalogued item with genres.</p>
				{/if}
			{/if}
		</section>
	</div>

	<AddressesCard path="/api/v1/people/{encodeURIComponent(id)}/addresses" name={person.name} />

	<NeighboursCard path="/api/v1/people/{encodeURIComponent(id)}/shared-addresses" />

	<PlacesCard path="/api/v1/people/{encodeURIComponent(id)}/locations" />

	<section class="card" aria-labelledby="recent-h">
		<header class="flex items-center justify-between px-pad pt-pad pb-2">
			<h2 id="recent-h" class="text-sm font-semibold">Recent plays</h2>
			{#if can('history.view')}<a class="link text-sm" href={historyHref}>View all</a>{/if}
		</header>
		{#if recent.length === 0}
			<Empty icon="history" title="No plays yet" />
		{:else}
			<div class="overflow-x-auto">
				<table class="table">
					<caption class="sr-only">Recent plays by {person.name}</caption>
					<thead>
						<tr>
							<th scope="col">Title</th>
							<th scope="col">Account</th>
							<th scope="col">Method</th>
							<th scope="col" class="text-right">Watched</th>
							<th scope="col">Started</th>
						</tr>
					</thead>
					<tbody>
						{#each recent as r (r.id)}
							{@const t = itemTitles(r)}
							<tr>
								<td>
									<a class="flex items-center gap-3 hover:underline" href={resolve('history') + `?play=${r.id}`}>
										<Poster serverId={r.server_id} itemId={r.item_id} width={80} type={r.item_type} class="h-10 w-7 shrink-0 rounded-sm" />
										<span class="min-w-0">
											<span class="block truncate font-medium text-fg">{t.primary}</span>
											{#if t.secondary}<span class="block truncate text-xs text-muted">{t.secondary}</span>{/if}
										</span>
									</a>
								</td>
								<td class="text-muted"><UserLink id={r.media_user_id} name={r.user_name} profile={r.profile_name} /> <span class="text-subtle">· {r.server_name}</span></td>
								<td><MethodBadge method={r.play_method} /></td>
								<td class="num text-right">{formatDuration(r.watched_ms)}</td>
								<td class="whitespace-nowrap text-muted" title={formatDateTime(r.started_at)}>{relativeTime(r.started_at, clock.now)}</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/if}
	</section>
{/if}
