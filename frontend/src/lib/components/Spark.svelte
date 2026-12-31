<script lang="ts">
	// A small trend line without axes, ending in a dot on the latest value.
	let { values, label }: { values: number[]; label: string } = $props();

	const W = 100;
	const H = 28;
	const max = $derived(Math.max(1, ...values));
	const pts = $derived(values.map((v, i) => [(i / Math.max(1, values.length - 1)) * W, H - 3 - (v / max) * (H - 6)]));
	const line = $derived('M' + pts.map(([x, y]) => `${x.toFixed(1)} ${y.toFixed(1)}`).join('L'));
</script>

<div class="relative h-7 text-accent" role="img" aria-label={label}>
	<svg viewBox="0 0 {W} {H}" preserveAspectRatio="none" class="size-full overflow-visible" aria-hidden="true">
		<path d="{line}L{W} {H}L0 {H}Z" fill="currentColor" opacity="0.12" />
		<path d={line} fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round" vector-effect="non-scaling-stroke" />
	</svg>
	<span class="absolute right-0 size-1.5 translate-x-1/2 -translate-y-1/2 rounded-full bg-current" style="top: {((pts.at(-1)?.[1] ?? H) / H) * 100}%" aria-hidden="true"></span>
</div>
