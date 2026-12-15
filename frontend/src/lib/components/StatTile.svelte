<script lang="ts">
	import type { Snippet } from 'svelte';

	interface Props {
		label: string;
		value: string;
		sub?: string;
		/** Shown instead of the value when the metric cannot be measured. */
		unavailable?: string | null;
		loading?: boolean;
		children?: Snippet;
	}
	let { label, value, sub, unavailable = null, loading = false, children }: Props = $props();
</script>

<div class="card card-pad flex min-w-0 flex-col gap-1">
	<p class="eyebrow truncate">{label}</p>
	{#if loading}
		<div class="skeleton h-7 w-16"></div>
		<div class="skeleton h-3.5 w-24"></div>
	{:else if unavailable}
		<p class="text-2xl font-semibold text-subtle">—</p>
		<p class="text-xs text-subtle">{unavailable}</p>
	{:else}
		<p class="num truncate text-2xl leading-8 font-semibold text-fg">{value}</p>
		{#if sub}<p class="line-clamp-2 text-xs text-muted">{sub}</p>{/if}
		{#if children}{@render children()}{/if}
	{/if}
</div>
