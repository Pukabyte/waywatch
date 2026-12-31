<script lang="ts">
	// Plays by weekday and hour. The line on top names the busiest hour, or
	// the hour under the pointer; the card's table has every number.
	import { formatNumber, plural } from '../../format.ts';
	import { DAYS, hourLabel } from '../../stats.ts';

	/** 168 values, from Monday 00:00. */
	let { values }: { values: number[] } = $props();

	const max = $derived(Math.max(...values));
	const busiest = $derived(values.indexOf(max));
	let picked = $state<number | null>(null);

	const slot = (i: number) => `${DAYS[Math.floor(i / 24)]} ${hourLabel(i % 24)}`;
	const total = (day: number) => values.slice(day * 24, day * 24 + 24).reduce((a, b) => a + b, 0);
	const shade = (v: number) => (v ? `color-mix(in srgb, var(--ww-accent) ${Math.round(14 + (v / max) * 86)}%, var(--ww-surface))` : 'var(--ww-raised)');

	function pick(e: PointerEvent) {
		const i = (e.target as HTMLElement).dataset.i;
		picked = i === undefined ? null : Number(i);
	}
</script>

<div class="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 pb-3 text-[0.8125rem] text-muted">
	<p>
		{#if picked === null}
			Busiest: <span class="font-medium text-fg">{slot(busiest)}</span>, {plural(max, 'play')}
		{:else}
			<span class="font-medium text-fg">{slot(picked)}</span>, {plural(values[picked], 'play')}
		{/if}
	</p>
	<p class="flex items-center gap-1.5 text-xs" aria-hidden="true">
		Fewer
		{#each [0, 0.25, 0.5, 0.75, 1] as share (share)}<span class="size-3 rounded-[3px]" style="background: {shade(share * max)}"></span>{/each}
		More
	</p>
</div>
<div
	class="grid grid-cols-[2rem_repeat(24,minmax(0,1fr))_2.5rem] gap-px text-xs text-subtle sm:gap-[3px]"
	role="img"
	aria-label="Heatmap of plays by weekday and hour. Busiest: {slot(busiest)} with {plural(max, 'play')}."
	onpointerover={pick}
	onpointerleave={() => (picked = null)}
>
	{#each DAYS as day, d (day)}
		<span class="self-center">{day.slice(0, 3)}</span>
		{#each { length: 24 } as _, h (h)}
			{@const i = d * 24 + h}
			<span data-i={i} class="h-6 rounded-[3px] hover:ring-2 hover:ring-fg" style="background: {shade(values[i])}"></span>
		{/each}
		<span class="num self-center text-right text-muted">{formatNumber(total(d))}</span>
	{/each}
	<span></span>
	{#each [0, 6, 12, 18] as h (h)}<span class="num col-span-6 pt-1">{hourLabel(h)}</span>{/each}
</div>
