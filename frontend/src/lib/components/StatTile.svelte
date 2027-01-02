<script lang="ts">
	import type { Snippet } from 'svelte';
	import ChangingNumber from './ChangingNumber.svelte';

	interface Props {
		label: string;
		value: string;
		sub?: string;
		/** Shown instead of the value when the metric cannot be measured. */
		unavailable?: string | null;
		/** How the value moved against the period before; "points" for a share. */
		change?: { by: number; unit: '%' | ' pts'; since: string } | null;
		loading?: boolean;
		children?: Snippet;
	}
	let { label, value, sub, unavailable = null, change = null, loading = false, children }: Props = $props();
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
		<div class="flex flex-wrap items-center justify-between gap-x-2">
			<p class="num truncate text-3xl leading-9 font-semibold tracking-tight text-fg"><ChangingNumber {value} /></p>
			{#if change}
				<!-- Not green or red: more plays or more transcodes is not good or bad by itself. -->
				<p class="num rounded-md bg-fg/6 px-1.5 py-0.5 text-xs font-medium text-muted" title="Compared with {change.since}">
					{#if change.by}
						<span aria-hidden="true">{change.by > 0 ? '▲' : '▼'}</span><span class="sr-only">{change.by > 0 ? 'up' : 'down'}</span>
						{Math.abs(change.by)}{change.unit}
					{:else}
						No change
					{/if}<span class="sr-only"> compared with {change.since}</span>
				</p>
			{/if}
		</div>
		{#if sub}<p class="line-clamp-2 min-h-4 text-xs leading-5 text-muted">{sub}</p>{/if}
		{#if children}<div class="border-t border-line pt-2">{@render children()}</div>{/if}
	{/if}
</div>
