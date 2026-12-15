<script lang="ts">
	import { untrack } from 'svelte';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, ApiError } from '#lib/api.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { can } from '#lib/session.svelte.ts';
	import { clock } from '#lib/clock.svelte.ts';
	import {
		formatBytes,
		formatDate,
		formatDateTime,
		formatDuration,
		formatHours,
		formatNumber,
		formatPercent,
		itemTitles,
		percentOf,
		relativeTime
	} from '#lib/format.ts';
	import type { UserProfile } from '#lib/types.ts';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import StatTile from '#lib/components/StatTile.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import MethodBadge from '#lib/components/MethodBadge.svelte';
	import ProviderBadge from '#lib/components/ProviderBadge.svelte';
	import Poster from '#lib/components/Poster.svelte';
	import ForgetUserDialog from '#lib/components/privacy/ForgetUserDialog.svelte';

	const id = $derived(page.params.id ?? '');
	const profile = new Async<UserProfile>();

	function load() {
		void profile.run((signal) => api.get<UserProfile>(`/api/v1/users/${encodeURIComponent(id)}`, { signal }));
	}

	$effect(() => {
		void id;
		untrack(load);
	});

	const notFound = $derived(profile.error instanceof ApiError && profile.error.status === 404 && profile.error.code === 'not_found');
	const p = $derived(profile.data);
	const maxDevice = $derived(Math.max(1, ...(p?.devices ?? []).map((d) => d.plays)));
	const maxClient = $derived(Math.max(1, ...(p?.clients ?? []).map((c) => c.plays)));
	let forgetOpen = $state(false);
	const historyHref = $derived(
		p ? resolve('history') + `?user_id=${p.user.id}&user_name=${encodeURIComponent(p.user.name)}` : resolve('history')
	);
</script>

<div class="mb-3">
	<a href={resolve('users')} class="inline-flex items-center gap-1 text-sm text-muted hover:text-fg">
		<Icon name="chevron-left" size={14} /> Users
	</a>
</div>

{#if notFound}
	<PageHeader title="User not found" />
	<div class="card">
		<Empty icon="user" title="This user does not exist">
			It may have been removed from its media server, or the server was deleted from Waywatch.
		</Empty>
	</div>
{:else if profile.error}
	<PageHeader title="User" />
	<ErrorState error={profile.error} what="this user" onretry={load} />
{:else if !p}
	<div class="space-y-4" aria-hidden="true">
		<div class="skeleton h-8 w-48"></div>
		<div class="grid grid-cols-2 gap-gutter sm:grid-cols-5">
			{#each [0, 1, 2, 3, 4] as i (i)}<div class="skeleton h-20"></div>{/each}
		</div>
	</div>
{:else}
	<PageHeader title={p.user.name}>
		<div class="mt-1.5 flex flex-wrap items-center gap-2 text-sm text-muted">
			<span>{p.user.server_name}</span>
			<ProviderBadge provider={p.user.provider} />
			{#if p.user.is_admin}<span class="badge text-info">Admin</span>{/if}
			{#if p.user.is_disabled}<span class="badge text-subtle">Disabled</span>{/if}
			<span class="text-subtle">· Active {relativeTime(p.user.last_activity_at, clock.now)} · First seen {formatDate(p.user.first_seen_at)}</span>
		</div>
		{#snippet actions()}
			{#if can('history.view')}
				<a class="btn" href={historyHref}><Icon name="history" size={14} /> All history for this user</a>
			{/if}
			{#if can('history.delete')}
				<button type="button" class="btn" onclick={() => (forgetOpen = true)}>
					<Icon name="trash" size={14} /> Forget user…
				</button>
			{/if}
		{/snippet}
	</PageHeader>

	<div class="mb-5 grid grid-cols-2 gap-gutter sm:grid-cols-3 lg:grid-cols-5">
		<StatTile label="Plays" value={formatNumber(p.stats.plays)} />
		<StatTile label="Watch time" value={formatHours(p.stats.watched_ms)} sub="excludes pauses" />
		<StatTile
			label="Transcoded"
			value={formatPercent(p.stats.transcode_pct)}
			sub="share of plays"
			unavailable={p.stats.transcode_pct === null ? 'No plays with a known method' : null}
		/>
		<StatTile
			label="Data delivered"
			value={formatBytes(p.stats.est_bytes)}
			sub="estimated from bitrate"
			unavailable={p.stats.est_bytes === null ? 'Bitrate not reported' : null}
		/>
		<StatTile
			label="Completed"
			value={formatNumber(p.stats.completed)}
			sub={p.stats.plays ? `${formatPercent(percentOf(p.stats.completed, p.stats.plays))} of plays` : ''}
		/>
	</div>

	<div class="mb-5 grid gap-gutter lg:grid-cols-2">
		<section class="card card-pad" aria-labelledby="dev-h">
			<h2 id="dev-h" class="mb-3 text-sm font-semibold">Devices</h2>
			{#if p.devices.length === 0}
				<p class="text-sm text-subtle">No devices recorded.</p>
			{:else}
				<ul class="space-y-2.5">
					{#each p.devices as d, i (i)}
						<li>
							<div class="flex items-baseline justify-between gap-3 text-sm">
								<span class="min-w-0 truncate text-fg">{d.name || 'Unnamed device'} <span class="text-subtle">· {d.client}</span></span>
								<span class="num shrink-0 text-muted">{formatNumber(d.plays)} plays</span>
							</div>
							<div class="mt-1 h-1.5 overflow-hidden rounded-full bg-raised" aria-hidden="true">
								<div class="h-full rounded-full bg-m-dp" style="width: {(d.plays / maxDevice) * 100}%"></div>
							</div>
						</li>
					{/each}
				</ul>
			{/if}
		</section>
		<section class="card card-pad" aria-labelledby="cl-h">
			<h2 id="cl-h" class="mb-3 text-sm font-semibold">Clients</h2>
			{#if p.clients.length === 0}
				<p class="text-sm text-subtle">No clients recorded.</p>
			{:else}
				<ul class="space-y-2.5">
					{#each p.clients as c, i (i)}
						<li>
							<div class="flex items-baseline justify-between gap-3 text-sm">
								<span class="min-w-0 truncate text-fg">{c.label || 'Unknown client'}</span>
								<span class="num shrink-0 text-muted">{formatNumber(c.plays)} plays</span>
							</div>
							<div class="mt-1 h-1.5 overflow-hidden rounded-full bg-raised" aria-hidden="true">
								<div class="h-full rounded-full bg-m-dp" style="width: {(c.plays / maxClient) * 100}%"></div>
							</div>
						</li>
					{/each}
				</ul>
			{/if}
		</section>
	</div>

	<section class="card" aria-labelledby="recent-h">
		<header class="flex items-center justify-between px-pad pt-pad pb-2">
			<h2 id="recent-h" class="text-sm font-semibold">Recent plays</h2>
			{#if can('history.view')}<a class="link text-sm" href={historyHref}>View all</a>{/if}
		</header>
		{#if p.recent.length === 0}
			<Empty icon="history" title="No plays yet" />
		{:else}
			<div class="overflow-x-auto">
				<table class="table">
					<caption class="sr-only">Recent plays by {p.user.name}</caption>
					<thead>
						<tr>
							<th scope="col">Title</th>
							<th scope="col">Method</th>
							<th scope="col" class="text-right">Watched</th>
							<th scope="col">Started</th>
						</tr>
					</thead>
					<tbody>
						{#each p.recent as r (r.id)}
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
	{#if can('history.delete')}
		<ForgetUserDialog
			bind:open={forgetOpen}
			userId={p.user.id}
			userName={p.user.name}
			serverName={p.user.server_name}
			onforgotten={load}
		/>
	{/if}
{/if}
