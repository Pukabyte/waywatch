<script lang="ts">
	// Accounts of other people that played from the same addresses, for
	// example a new account of someone who was banned. Renders nothing for
	// accounts that may not see addresses, or when there are none.
	import { untrack } from 'svelte';
	import { api } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { clock } from '../../clock.svelte.ts';
	import { formatDateTime, formatNumber, plural, relativeTime } from '../../format.ts';
	import type { Neighbour, SharedAddresses } from '../../people.ts';
	import ErrorState from '../ErrorState.svelte';
	import UserLink from './UserLink.svelte';

	let { path }: { path: string } = $props();

	const SHORT = 8;
	const data = new Async<SharedAddresses<Neighbour>>();
	let showAll = $state(false);

	function load() {
		const p = path;
		void data.run((signal) => api.get<SharedAddresses<Neighbour>>(p, { signal }));
	}
	$effect(() => {
		void path;
		untrack(() => {
			showAll = false;
			data.data = null;
			load();
		});
	});
	const items = $derived(data.data?.items ?? []);
	const shown = $derived(showAll ? items : items.slice(0, SHORT));
</script>

{#if data.error}
	<div class="mb-5"><ErrorState error={data.error} what="accounts on the same addresses" onretry={load} /></div>
{:else if items.length > 0}
	<section class="card mb-5" aria-labelledby="neighbours-h">
		<header class="px-pad pt-pad pb-2">
			<h2 id="neighbours-h" class="text-sm font-semibold">Other accounts on the same addresses</h2>
			<p class="text-xs text-muted">Could be a second account, but also family, a shared connection or a VPN.</p>
		</header>
		<div class="overflow-x-auto">
			<table class="table">
				<caption class="sr-only">Other accounts that played from the same IP addresses</caption>
				<thead>
					<tr>
						<th scope="col">Account</th>
						<th scope="col" class="hidden sm:table-cell">Server</th>
						<th scope="col" class="text-right">Shared addresses</th>
						<th scope="col">Last seen there</th>
					</tr>
				</thead>
				<tbody>
					{#each shown as a (a.id)}
						<tr>
							<td>
								<UserLink id={a.id} name={a.name} class="font-medium text-fg" />
								{#if a.is_disabled}<span class="badge ml-1 text-warn">Disabled</span>{/if}
							</td>
							<td class="hidden text-muted sm:table-cell">{a.server_name}</td>
							<td class="num text-right">{formatNumber(a.addresses)}</td>
							<td class="whitespace-nowrap text-muted" title={formatDateTime(a.last_seen)}>{relativeTime(a.last_seen, clock.now)}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
		{#if items.length > SHORT}
			<div class="px-pad py-2">
				<button type="button" class="btn btn-ghost btn-sm -ml-2" onclick={() => (showAll = !showAll)} aria-expanded={showAll}>
					{showAll ? 'Show fewer' : `Show all ${plural(items.length, 'account')}`}
				</button>
			</div>
		{/if}
	</section>
{/if}
