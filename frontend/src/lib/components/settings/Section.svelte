<script lang="ts">
	import type { Snippet } from 'svelte';

	interface Props {
		title: string;
		description?: string;
		actions?: Snippet;
		children: Snippet;
	}
	let { title, description, actions, children }: Props = $props();
	const id = `sec-${Math.random().toString(36).slice(2, 8)}`;
</script>

<section class="card" aria-labelledby={id}>
	<header class="flex flex-wrap items-start justify-between gap-3 border-b border-line px-pad py-3">
		<div class="min-w-0">
			<h2 {id} class="text-sm font-semibold text-fg">{title}</h2>
			{#if description}<p class="mt-0.5 text-xs text-muted">{description}</p>{/if}
		</div>
		{#if actions}<div class="flex flex-wrap items-center gap-2">{@render actions()}</div>{/if}
	</header>
	<div class="card-pad">
		{@render children()}
	</div>
</section>
