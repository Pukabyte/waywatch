<script lang="ts">
	import { untrack } from 'svelte';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, ApiError } from '#lib/api.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { can, session } from '#lib/session.svelte.ts';
	import { clock } from '#lib/clock.svelte.ts';
	import {
		formatBytes,
		formatDate,
		formatDateTime,
		formatDuration,
		formatHours,
		formatNumber, plural,
		formatPercent,
		itemTitles,
		percentOf,
		relativeTime
	} from '#lib/format.ts';
	import { toast } from '#lib/toast.svelte.ts';
	import { combinedCaption, managesPeople, managesServerAccounts, whmcsHref, type PeopleUserProfile as UserProfile } from '#lib/people.ts';
	import LabelChips from '#lib/components/people/LabelChips.svelte';
	import UserLabelsDialog from '#lib/components/people/UserLabelsDialog.svelte';
	import LinkToPersonDialog from '#lib/components/people/LinkToPersonDialog.svelte';
	import ContactDialog from '#lib/components/people/ContactDialog.svelte';
	import AccountStatusDialog from '#lib/components/people/AccountStatusDialog.svelte';
	import ConfirmDialog from '#lib/components/people/ConfirmDialog.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import StatTile from '#lib/components/StatTile.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import MethodBadge from '#lib/components/MethodBadge.svelte';
	import ProviderBadge from '#lib/components/ProviderBadge.svelte';
	import AddressesCard from '#lib/components/people/AddressesCard.svelte';
	import NeighboursCard from '#lib/components/people/NeighboursCard.svelte';
	import PlacesCard from '#lib/components/people/PlacesCard.svelte';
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
	let labelsOpen = $state(false);
	let linkOpen = $state(false);
	let statusOpen = $state(false);
	let unlinkOpen = $state(false);
	let contactOpen = $state(false);
	const email = $derived(p?.emails[0] ?? null);
	const clientHref = $derived(p ? whmcsHref(p.whmcs_link, p.user.whmcs_client_id) : null);
	const managePeople = $derived(managesPeople(session.principal));
	const manageAccount = $derived(managesServerAccounts(session.principal));
	const thisAccount = $derived(p?.person?.accounts.find((a) => a.id === p.user.id));
	const others = $derived(p?.person ? p.person.accounts.filter((a) => a.id !== p.user.id) : []);

	async function unlinkSelf() {
		if (!p?.person) return;
		await api.del(`/api/v1/people/${p.person.id}/accounts/${p.user.id}`);
		toast(`Unlinked ${p.user.name} from ${p.person.name}.`);
		load();
	}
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
			<span class="text-subtle">Active {relativeTime(p.user.last_activity_at, clock.now)} · First seen {formatDate(p.user.first_seen_at)}</span>
			{#if email}<a class="link" href="mailto:{email.address}">{email.address}</a>{/if}
			<LabelChips labels={p.user.labels} />
		</div>
		{#snippet actions()}
			{#if can('history.view')}
				<a class="btn" href={historyHref}><Icon name="history" size={14} /> All history for this user</a>
			{/if}
			{#if clientHref}
				<a class="btn" href={clientHref} target="_blank" rel="noopener noreferrer"><Icon name="external" size={14} /> WHMCS client {p.user.whmcs_client_id}</a>
			{/if}
			{#if manageAccount}
				<button type="button" class="btn" onclick={() => (contactOpen = true)}>Contact details…</button>
			{/if}
			{#if managePeople}
				<button type="button" class="btn" onclick={() => (labelsOpen = true)}>Labels…</button>
				{#if !p.person}
					<button type="button" class="btn" onclick={() => (linkOpen = true)}><Icon name="link" size={14} /> Link to person…</button>
				{/if}
			{/if}
			{#if can('history.delete')}
				<button type="button" class="btn" onclick={() => (forgetOpen = true)}>
					<Icon name="trash" size={14} /> Forget user…
				</button>
			{/if}
		{/snippet}
	</PageHeader>

	<div class="mb-5 grid grid-cols-2 gap-gutter sm:grid-cols-3 lg:grid-cols-5 max-sm:[&>:last-child:nth-child(odd)]:col-span-2">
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

	{#if p.stats.short_plays > 0}
		<p class="mb-5 text-sm text-muted">
			{formatNumber(p.stats.short_plays)} short {p.stats.short_plays === 1 ? 'attempt' : 'attempts'} not counted as {p.stats.short_plays === 1 ? 'a play' : 'plays'}.
			{#if can('history.view')}<a class="link" href={historyHref + '&short=1'}>View short attempts</a>{/if}
		</p>
	{/if}

	{#if p.person}
		<section class="card card-pad mb-5" aria-labelledby="person-h">
			<div class="flex flex-wrap items-start justify-between gap-3">
				<div>
					<h2 id="person-h" class="text-sm font-semibold">Linked person: {p.person.name}</h2>
					<p class="text-xs text-muted">
						{combinedCaption(p.person.accounts.length)}{#if session.principal?.server_scope}{' '}on the servers you can see{/if}. {thisAccount?.auto_linked ? 'Linked automatically because the name matches on another server.' : 'Linked by an administrator.'}
					</p>
				</div>
				<div class="flex flex-wrap gap-2">
					<a class="btn btn-sm" href={resolve(`users/person/${p.person.id}`)}>Person page</a>
					<a class="btn btn-sm" href={resolve('users/people')}>People</a>
					{#if can('history.view')}
						<a class="btn btn-sm" href={resolve('history') + `?person_id=${p.person.id}&person_name=${encodeURIComponent(p.person.name)}`}>Combined history</a>
					{/if}
					{#if managePeople}
						<button type="button" class="btn btn-sm" onclick={() => (unlinkOpen = true)}>Unlink this account…</button>
					{/if}
				</div>
			</div>
			<div class="mt-3 grid grid-cols-2 gap-gutter sm:grid-cols-3 max-sm:[&>:last-child:nth-child(odd)]:col-span-2">
				<StatTile label="Combined plays" value={formatNumber(p.person.plays)} sub="all linked accounts" />
				<StatTile label="Combined time" value={formatHours(p.person.watched_ms)} sub="all linked accounts" />
				<StatTile label="Linked accounts" value={formatNumber(p.person.accounts.length)} />
			</div>
			{#if others.length}
				<ul class="mt-3 divide-y divide-line text-sm">
					{#each others as a (a.id)}
						<li class="flex flex-wrap items-center justify-between gap-2 py-2">
							<span class="flex items-center gap-2">
								<a class="font-medium text-fg hover:underline" href={resolve(`users/${a.id}`)}>{a.name}</a>
								<span class="text-muted">{a.server_name}</span>
								<ProviderBadge provider={a.provider} />
							</span>
							<span class="num text-xs text-muted">{plural(a.plays, 'play')} · {formatHours(a.watched_ms)}</span>
						</li>
					{/each}
				</ul>
			{/if}
		</section>
	{/if}

	<section class="card card-pad mb-5" aria-labelledby="acct-h">
		<div class="flex flex-wrap items-start justify-between gap-3">
			<div>
				<h2 id="acct-h" class="text-sm font-semibold">Account on {p.user.server_name}</h2>
				<p class="text-sm text-muted">
					{p.user.is_disabled ? 'Disabled' : 'Enabled'}, as last reported by the server.
					{#if !p.management.available && p.management.reason}
						<span class="block text-xs text-subtle">Enable/disable unavailable: {p.management.reason}</span>
					{:else if p.management.note}
						<span class="block text-xs text-subtle">{p.management.note}</span>
					{/if}
				</p>
			</div>
			{#if manageAccount && p.management.available}
				<button type="button" class="btn {p.user.is_disabled ? '' : 'btn-danger'}" onclick={() => (statusOpen = true)}>
					<Icon name="power" size={14} />
					{p.user.is_disabled ? 'Enable account…' : 'Disable account…'}
				</button>
			{/if}
		</div>
	</section>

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
								<span class="num shrink-0 text-muted">{plural(d.plays, 'play')}</span>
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
			{#if p.clients.length === 0}
				<p class="text-sm text-subtle">No clients recorded.</p>
			{:else}
				<ul class="space-y-2.5">
					{#each p.clients as c, i (i)}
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
	</div>

	<AddressesCard path="/api/v1/users/{encodeURIComponent(id)}/addresses" name={p.user.name} />

	<NeighboursCard path="/api/v1/users/{encodeURIComponent(id)}/shared-addresses" />

	<PlacesCard path="/api/v1/users/{encodeURIComponent(id)}/locations" />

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
	{#if managePeople}
		<UserLabelsDialog bind:open={labelsOpen} userId={p.user.id} userName={p.user.name} current={p.user.labels ?? []} onsaved={load} />
		{#if !p.person}
			<LinkToPersonDialog bind:open={linkOpen} userId={p.user.id} userName={p.user.name} serverName={p.user.server_name} onlinked={load} />
		{:else}
			<ConfirmDialog
				bind:open={unlinkOpen}
				title="Unlink {p.user.name} from {p.person.name}?"
				body="This account stops counting towards {p.person.name}. The account and its history are kept."
				confirmLabel="Unlink account"
				action={unlinkSelf}
			/>
		{/if}
	{/if}
	{#if manageAccount}
		<ContactDialog
			bind:open={contactOpen}
			userId={p.user.id}
			userName={p.user.name}
			{email}
			clientId={p.user.whmcs_client_id ?? null}
			whmcs={p.whmcs_link !== ''}
			linkedClients={managePeople ? (p.person?.accounts ?? []).map((a) => a.whmcs_client_id ?? null) : []}
			onsaved={load}
		/>
	{/if}
	{#if manageAccount && p.management.available}
		<AccountStatusDialog
			bind:open={statusOpen}
			userId={p.user.id}
			userName={p.user.name}
			serverName={p.user.server_name}
			disable={!p.user.is_disabled}
			note={p.management.note}
			ondone={load}
		/>
	{/if}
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
