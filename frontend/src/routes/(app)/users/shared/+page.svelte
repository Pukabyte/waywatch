<script lang="ts">
	import { untrack } from 'svelte';
	import { resolve } from '$app/paths';
	import { api } from '#lib/api.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { clock } from '#lib/clock.svelte.ts';
	import { formatDate, formatDateTime, formatNumber, plural, relativeTime } from '#lib/format.ts';
	import type { SharedAddress, SharedAddresses } from '#lib/people.ts';
	import Empty from '#lib/components/Empty.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import UserLink from '#lib/components/people/UserLink.svelte';

	let days = $state('30');
	const data = new Async<SharedAddresses>();
	function load() {
		void data.run((signal) => api.get<SharedAddresses>('/api/v1/users/shared-addresses', { query: { days }, signal }), { keep: true });
	}
	$effect(() => {
		void days;
		untrack(load);
	});
	const items = $derived(data.data?.items ?? []);
	const mixed = (a: SharedAddress) => a.accounts.some((u) => u.is_disabled) && a.accounts.some((u) => !u.is_disabled);
</script>

<div class="mb-3">
	<a href={resolve('users')} class="inline-flex items-center gap-1 text-sm text-muted hover:text-fg"><Icon name="chevron-left" size={14} /> Users</a>
</div>

<PageHeader title="Shared addresses" description="IP addresses more than one person played from. Could be a second account, but also family, a shared connection or a VPN." />

<div class="mb-4 flex flex-wrap items-center gap-3">
	<label for="shared-days" class="text-sm text-muted">Period</label>
	<select id="shared-days" class="select w-auto" bind:value={days}>
		<option value="7">Last 7 days</option>
		<option value="30">Last 30 days</option>
		<option value="90">Last 90 days</option>
		<option value="365">Last year</option>
	</select>
	{#if data.data?.available}
		<p class="num text-sm text-muted" aria-live="polite">
			{plural(data.data.total, 'address', 'addresses')}{#if data.data.total > items.length}, the first {formatNumber(items.length)} shown{/if}
		</p>
	{/if}
</div>

{#if data.error}
	<ErrorState error={data.error} what="shared addresses" onretry={load} />
{:else if !data.data}
	<div class="skeleton h-32" aria-hidden="true"></div>
{:else if !data.data.available}
	<div class="card"><Empty icon="eye-off" title="Addresses are hidden">Your account may not see IP addresses.</Empty></div>
{:else if items.length === 0}
	<div class="card">
		<Empty icon="users" title="No shared addresses">
			Nobody shared a public address in this period. Private addresses are left out. If every play shows a private address, your media server does not see the real one behind its
			reverse proxy.
		</Empty>
	</div>
{:else}
	<ul class="space-y-3 {data.loading ? 'opacity-70' : ''}">
		{#each items as a (a.address)}
			<li class="card">
				<div class="flex flex-wrap items-center gap-x-3 gap-y-1 px-pad pt-pad pb-2">
					<h2 class="font-mono text-sm font-semibold break-all text-fg">{a.address}</h2>
					{#if a.place}<span class="text-sm text-muted">{a.place}</span>{/if}
					{#if mixed(a)}<span class="badge text-warn">Used by a disabled account</span>{/if}
					<span class="num text-sm text-muted sm:ml-auto">{plural(a.people, 'person', 'people')}</span>
				</div>
				<ul class="divide-y divide-line border-t border-line">
					{#each a.accounts as u (u.id)}
						<li class="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 px-pad py-2 text-sm">
							<span class="min-w-0">
								<UserLink id={u.id} name={u.name} class="font-medium text-fg" />
								<span class="text-muted">· {u.server_name}</span>
								{#if u.is_disabled}<span class="badge ml-1 text-warn">Disabled</span>{/if}
								{#if u.person_name}<span class="badge ml-1 text-muted" title="Linked person"><Icon name="link" size={10} /><span class="sr-only">Linked to</span> {u.person_name}</span>{/if}
							</span>
							<span class="num text-xs text-muted">
								{plural(u.plays, 'play')} · <span title={formatDateTime(u.last_seen)}>last {relativeTime(u.last_seen, clock.now)}</span> · known since {formatDate(u.account_since)}
							</span>
						</li>
					{/each}
				</ul>
			</li>
		{/each}
	</ul>
{/if}
