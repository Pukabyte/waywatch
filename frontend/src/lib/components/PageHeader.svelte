<script lang="ts">
	import type { Snippet } from 'svelte';

	interface Props {
		title: string;
		description?: string;
		actions?: Snippet;
		children?: Snippet;
	}
	let { title, description, actions, children }: Props = $props();
</script>

<svelte:head><title>{title} · Waywatch</title></svelte:head>

<header class="mb-5 flex flex-wrap items-end justify-between gap-3">
	<div class="min-w-0">
		<h1 class="text-xl font-semibold text-fg">{title}</h1>
		{#if description}<p class="mt-0.5 text-sm text-muted">{description}</p>{/if}
		{@render children?.()}
	</div>
	{#if actions}<div class="flex flex-wrap items-center gap-2">{@render actions()}</div>{/if}
</header>
