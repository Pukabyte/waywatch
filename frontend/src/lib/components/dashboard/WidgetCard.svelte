<script lang="ts">
	// The frame of a list or chart widget: a titled card with an optional link
	// to the page that has the full picture.
	import type { Snippet } from 'svelte';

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
			<a class="shrink-0 rounded text-xs leading-6 font-medium text-muted transition-colors hover:text-fg" {href}>{linkLabel}</a>
		{/if}
	</header>
	<div class="min-w-0 flex-1">
		{@render children()}
	</div>
</section>
