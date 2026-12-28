<script lang="ts">
	// One badge of a badge pack: its image, or a coloured tag with its name.
	import { theme } from '../prefs.svelte.ts';
	import type { PackBadge } from '../badges.svelte.ts';

	let { badge: b }: { badge: PackBadge } = $props();
	let failed = $state(false);
	// Packs are drawn for dark players, many in white, so a light theme needs
	// something dark behind them.
	const style = $derived(
		[
			b.fill ? `background:${b.fill}` : theme.resolved === 'light' ? 'background:#1f2937' : '',
			b.border ? `border-color:${b.border}` : '',
			b.color ? `color:${b.color}` : theme.resolved === 'light' ? 'color:#fff' : ''
		]
			.filter(Boolean)
			.join(';')
	);
</script>

<span class="inline-flex h-5.5 items-center rounded border border-transparent px-1.5 text-[0.6875rem] leading-none font-semibold whitespace-nowrap text-fg" {style} title={b.name}>
	{#if b.image && !failed}
		<img src={b.image} alt={b.name} class="h-3.5 w-auto max-w-24 object-contain" loading="lazy" onerror={() => (failed = true)} />
	{:else}
		{b.name}
	{/if}
</span>
