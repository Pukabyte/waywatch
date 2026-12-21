<script lang="ts">
	// Where plays came from, from the administrator's local geolocation
	// database. Renders nothing unless geolocation is configured and allowed
	// for this account, so the page is unchanged by default.
	import { onMount, untrack } from 'svelte';
	import { api, type Query } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { chartColors } from '../../charts.ts';
	import { formatNumber } from '../../format.ts';
	import {
		graticulePath,
		mapBubbles,
		MAP_HEIGHT,
		MAP_WIDTH,
		type GeoReport,
		type GeoStatus
	} from '../../geo.ts';
	import ChartCard from '../ChartCard.svelte';
	import ErrorState from '../ErrorState.svelte';
	import { hbarOption } from './options.ts';

	interface Props {
		from: number;
		to: number;
		serverId?: number | null;
	}
	let { from, to, serverId = null }: Props = $props();

	const status = new Async<GeoStatus>();
	const report = new Async<GeoReport>();
	const enabled = $derived(status.data?.available === true);

	onMount(() => {
		void status.run((signal) => api.get<GeoStatus>('/api/v1/geo/status', { signal }));
	});

	function load() {
		const query: Query = { from, to, server_id: serverId };
		void report.run((signal) => api.get<GeoReport>('/api/v1/stats/locations', { query, signal }), { keep: true });
	}

	$effect(() => {
		void from;
		void to;
		void serverId;
		if (enabled) untrack(load);
	});

	const r = $derived(report.data && report.data.available ? report.data : null);
	const countries = $derived(r?.countries ?? []);
	const cityRows = $derived(r?.cities_list ?? []);
	const bubbles = $derived(mapBubbles(cityRows));
	const grid = graticulePath();

	const countryOption = $derived.by(() => {
		const list = countries.slice(0, 10);
		if (list.length === 0) return null;
		return hbarOption(
			chartColors(),
			list.map((c) => ({ label: c.label, value: c.plays })),
			{ name: 'Plays' }
		);
	});
	const countryTable = $derived({
		columns: ['Country', 'Plays', 'Users'],
		rows: countries.map((c) => [c.label, formatNumber(c.plays), formatNumber(c.users)])
	});
</script>

{#if enabled}
	<ChartCard
		title="Countries"
		note="Plays by the country of the viewer's address, looked up in your local geolocation database. Nothing is sent anywhere. {r && r.unlocated > 0
			? `${formatNumber(r.unlocated)} plays could not be located (no address kept, or not in the database).`
			: ''}"
		option={countryOption}
		label="Bar chart of plays by country"
		loading={report.loading}
		error={report.error}
		empty={!report.loading && countries.length === 0}
		emptyText="No located plays in this period."
		table={countryTable}
		onretry={load}
		height={280}
	/>
	{#if status.data?.cities}
		<section class="card flex min-w-0 flex-col" aria-labelledby="loc-cities">
			<header class="px-pad pt-pad">
				<h2 id="loc-cities" class="text-sm font-semibold text-fg">Cities</h2>
				<p class="mt-0.5 text-xs text-subtle">
					Approximate positions from the database; the map has no borders and uses no map service.
				</p>
			</header>
			<div class="min-w-0 flex-1 p-pad pt-3">
				{#if report.error}
					<ErrorState error={report.error} what="the city list" onretry={load} />
				{:else if report.loading && !r}
					<div class="skeleton w-full" style="height: 280px"></div>
				{:else if cityRows.length === 0}
					<div class="grid h-24 place-items-center text-sm text-subtle">No located cities in this period.</div>
				{:else}
					<svg
						viewBox="0 0 {MAP_WIDTH} {MAP_HEIGHT}"
						class="mb-3 w-full rounded-md bg-sunken text-line"
						role="img"
						aria-label="World map with a bubble for each of the {cityRows.length} most active cities, sized by plays. The list below has the same data."
					>
						<path d={grid} fill="none" stroke="currentColor" stroke-width="0.4" />
						<path d="M0 90H{MAP_WIDTH}" fill="none" stroke="currentColor" stroke-width="0.8" />
						{#each bubbles as b (b.label)}
							<circle cx={b.x} cy={b.y} r={b.r} class="fill-accent/40 stroke-accent" stroke-width="0.6">
								<title>{b.label}: {formatNumber(b.plays)} plays</title>
							</circle>
						{/each}
					</svg>
					<ol class="max-h-56 space-y-1 overflow-auto text-sm">
						{#each cityRows.slice(0, 15) as c, i (c.label + i)}
							<li class="flex justify-between gap-3">
								<span class="min-w-0 truncate text-fg">{c.label}</span>
								<span class="num shrink-0 text-muted">{formatNumber(c.plays)} plays · {formatNumber(c.users)} users</span>
							</li>
						{/each}
					</ol>
				{/if}
			</div>
		</section>
	{/if}
{/if}
