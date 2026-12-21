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

<div class="card card-pad flex min-w-0 flex-col gap-2">
	<p class="truncate text-[0.8125rem] font-medium text-muted">{label}</p>
	{#if loading}
		<div class="skeleton h-8 w-20"></div>
		<div class="skeleton h-3.5 w-24"></div>
	{:else if unavailable}
		<p class="text-3xl font-semibold tracking-tight text-subtle">—</p>
		<p class="min-h-4 text-xs leading-5 text-subtle">{unavailable}</p>
	{:else}
		<p class="num truncate text-3xl leading-9 font-semibold tracking-tight text-fg">{value}</p>
		{#if sub}<p class="line-clamp-2 min-h-4 text-xs leading-5 text-muted">{sub}</p>{/if}
		{#if children}<div class="border-t border-line pt-2">{@render children()}</div>{/if}
	{/if}
</div>
