<script lang="ts">
	// IP addresses a person or account played from. Renders nothing for
	// accounts that may not see addresses.
	import { untrack } from 'svelte';
	import { api } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { clock } from '../../clock.svelte.ts';
	import { formatDate, formatDateTime, formatNumber, plural, relativeTime } from '../../format.ts';
	import type { SeenAddresses } from '../../people.ts';
	import ErrorState from '../ErrorState.svelte';

	let { path, name }: { path: string; name: string } = $props();

	const SHORT = 8;
	const data = new Async<SeenAddresses>();
	let showAll = $state(false);

	function load() {
		const p = path;
		void data.run((signal) => api.get<SeenAddresses>(p, { signal }));
	}
	$effect(() => {
		void path;
		untrack(() => {
			showAll = false;
			data.data = null;
			load();
		});
	});
	const res = $derived(data.data);
	const items = $derived(res?.items ?? []);
	const shown = $derived(showAll ? items : items.slice(0, SHORT));
	const places = $derived(items.some((a) => a.place));
</script>

{#if data.error}
	<div class="mb-5"><ErrorState error={data.error} what="the IP addresses" onretry={load} /></div>
{:else if res?.available}
	<section class="card mb-5" aria-labelledby="addresses-h">
		<header class="px-pad pt-pad pb-2">
			<h2 id="addresses-h" class="text-sm font-semibold">IP addresses</h2>
			<p class="text-xs text-muted">Where {name} played from, most recent first.</p>
		</header>
		{#if items.length === 0}
			<p class="px-pad pb-pad text-sm text-subtle">
				No addresses recorded. The server may not report them, or the privacy settings do not keep them.
			</p>
		{:else}
			<div class="overflow-x-auto">
				<table class="table">
					<caption class="sr-only">IP addresses {name} played from</caption>
					<thead>
						<tr>
							<th scope="col">Address</th>
							{#if places}<th scope="col">Place</th>{/if}
							<th scope="col">Last device</th>
							<th scope="col" class="text-right">Plays</th>
							<th scope="col" class="hidden sm:table-cell">First seen</th>
							<th scope="col">Last seen</th>
						</tr>
					</thead>
					<tbody>
						{#each shown as a (a.address)}
							<tr>
								<td class="font-mono whitespace-nowrap text-fg">{a.address}</td>
								{#if places}<td class="text-muted">{a.place || 'Unknown'}</td>{/if}
								<td class="text-muted">
									{a.device || 'Unnamed device'}{#if a.devices > 1}{" "}<span class="whitespace-nowrap text-subtle">· {formatNumber(a.devices)} devices</span>{/if}
								</td>
								<td class="num text-right">{formatNumber(a.plays)}</td>
								<td class="hidden whitespace-nowrap text-muted sm:table-cell" title={formatDateTime(a.first_seen)}>{formatDate(a.first_seen)}</td>
								<td class="whitespace-nowrap text-muted" title={formatDateTime(a.last_seen)}>{relativeTime(a.last_seen, clock.now)}</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
			{#if items.length > SHORT}
				<div class="px-pad py-2">
					<button type="button" class="btn btn-ghost btn-sm -ml-2" onclick={() => (showAll = !showAll)} aria-expanded={showAll}>
						{showAll ? 'Show fewer' : `Show all ${plural(items.length, 'address', 'addresses')}`}
					</button>
					{#if showAll && res.total > items.length}
						<span class="text-xs text-subtle">The {formatNumber(items.length)} most recent of {formatNumber(res.total)}.</span>
					{/if}
				</div>
			{/if}
		{/if}
	</section>
{/if}
