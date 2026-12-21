<script lang="ts">
	// Places a person or account played from (offline geolocation). Renders
	// nothing unless geolocation is available and found at least one place.
	import { untrack } from 'svelte';
	import { api } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { clock } from '../../clock.svelte.ts';
	import { formatDateTime, formatNumber, plural, relativeTime } from '../../format.ts';
	import { placeName, visiblePlaces, type SeenPlaces } from '../../geo.ts';

	let { path }: { path: string } = $props();

	const data = new Async<SeenPlaces>();
	$effect(() => {
		const p = path;
		untrack(() => void data.run((signal) => api.get<SeenPlaces>(p, { signal })));
	});
	const places = $derived(visiblePlaces(data.data));
</script>

{#if places.length > 0}
	<section class="card mb-5" aria-labelledby="places-h">
		<header class="px-pad pt-pad pb-2">
			<h2 id="places-h" class="text-sm font-semibold">Places</h2>
			<p class="text-xs text-muted">Where plays came from, by offline lookup of stored addresses.</p>
		</header>
		<ul class="divide-y divide-line">
			{#each places as pl (pl.label + (pl.country_code ?? ''))}
				<li class="flex flex-wrap items-baseline justify-between gap-2 px-pad py-2.5 text-sm">
					<span class="min-w-0 truncate text-fg">{placeName(pl)}</span>
					<span class="num text-muted" title="Last seen {formatDateTime(pl.last_seen)}">
						{formatNumber(pl.plays)} {plural(pl.plays, 'play')} · {relativeTime(pl.last_seen, clock.now)}
					</span>
				</li>
			{/each}
		</ul>
	</section>
{/if}
