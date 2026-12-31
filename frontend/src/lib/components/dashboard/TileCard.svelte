<script lang="ts">
	// The frame of a single-number widget.
	import type { Snippet } from 'svelte';
	import Icon, { type IconName } from '../Icon.svelte';

	interface Props {
		id: string;
		title: string;
		icon?: IconName;
		loading?: boolean;
		/** Shown instead of the value when the number cannot be measured. */
		unavailable?: string | null;
		/** A fixed server or other qualifier, under the value. */
		note?: string;
		children: Snippet;
	}
	let { id, title, icon, loading = false, unavailable = null, note, children }: Props = $props();
</script>

<section class="card card-pad flex h-full min-w-0 flex-col gap-1.5" aria-labelledby="{id}-t">
	<div class="flex items-center gap-2">
		<h2 id="{id}-t" class="min-w-0 flex-1 truncate text-[0.8125rem] font-medium text-muted">{title}</h2>
		{#if icon}<Icon name={icon} size={16} class="shrink-0 text-subtle" />{/if}
	</div>
	{#if loading}
		<div class="skeleton h-9 w-16"></div>
		<div class="skeleton h-3.5 w-24"></div>
	{:else if unavailable}
		<p class="text-3xl leading-9 font-semibold text-subtle">—</p>
		<p class="text-xs text-subtle">{unavailable}</p>
	{:else}
		{@render children()}
	{/if}
	{#if note}<p class="mt-auto truncate pt-1 text-xs text-subtle">{note}</p>{/if}
</section>
