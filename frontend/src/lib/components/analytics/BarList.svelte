<script lang="ts">
	// Ranked values as rows: the bar lies behind its label, so names have the
	// full width and no axis is needed.
	import { formatNumber } from '../../format.ts';

	export interface BarDatum {
		label: string;
		value: number;
		/** A CSS colour; the accent when omitted. */
		color?: string;
	}
	let { rows, label }: { rows: BarDatum[]; label: string } = $props();
	const max = $derived(rows.reduce((m, r) => Math.max(m, r.value), 0));
</script>

<ul class="space-y-1" aria-label={label}>
	{#each rows as r, i (i)}
		<li class="relative isolate flex h-8 items-center gap-3 px-2.5 text-[0.8125rem]">
			<span
				class="absolute inset-y-0 left-0 -z-10 rounded transition-[width] duration-300"
				style="width: {max ? Math.max(1, (r.value / max) * 100) : 0}%; background: color-mix(in srgb, {r.color ?? 'var(--ww-accent)'} 22%, transparent)"
				aria-hidden="true"
			></span>
			<span class="min-w-0 flex-1 truncate text-fg" title={r.label}>{r.label}</span>
			<span class="num shrink-0 font-medium text-fg">{formatNumber(r.value)}</span>
		</li>
	{/each}
</ul>
