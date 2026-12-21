<script lang="ts">
	// The frame of a list or chart widget: a titled card with an optional link
	// to the page that has the full picture.
	import type { Snippet } from 'svelte';
	import Icon from '../Icon.svelte';

	interface Props {
		id: string;
		title: string;
		note?: string;
		href?: string;
		linkLabel?: string;
		children: Snippet;
	}
	let { id, title, note, href, linkLabel, children }: Props = $props();
</script>

<section class="card flex h-full min-w-0 flex-col overflow-hidden" aria-labelledby="{id}-t">
	<header class="flex items-start gap-2 px-pad pt-4 pb-2.5">
		<div class="min-w-0 flex-1">
			<h2 id="{id}-t" class="truncate text-[0.9375rem] font-semibold tracking-tight text-fg">{title}</h2>
			{#if note}<p class="mt-0.5 text-xs text-subtle">{note}</p>{/if}
		</div>
		{#if href && linkLabel}
			<a class="link shrink-0 text-xs" {href}>{linkLabel} <Icon name="arrow-right" size={12} class="inline" /></a>
		{/if}
	</header>
	<div class="min-w-0 flex-1">
		{@render children()}
	</div>
</section>
