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

<header class="mb-6 border-b border-line pb-4 sm:mb-7 sm:flex sm:items-end sm:justify-between sm:gap-5">
	<div class="min-w-0">
		<h1 class="text-2xl font-semibold tracking-tight text-fg sm:text-3xl">{title}</h1>
		{#if description}<p class="mt-1 max-w-3xl text-sm leading-6 text-muted">{description}</p>{/if}
		{#if children}<div class="mt-3">{@render children()}</div>{/if}
	</div>
	{#if actions}
		<div class="mt-4 flex w-full flex-wrap items-center gap-2 sm:mt-0 sm:w-auto sm:justify-end">
			{@render actions()}
		</div>
	{/if}
</header>
