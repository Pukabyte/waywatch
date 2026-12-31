<script lang="ts">
	import type { Snippet } from 'svelte';
	import Icon, { type IconName } from './Icon.svelte';

	interface Props {
		icon?: IconName;
		title: string;
		children?: Snippet;
		action?: Snippet;
		class?: string;
	}
	let { icon = 'info', title, children, action, class: cls = '' }: Props = $props();
</script>

<div class="flex flex-col items-center rounded-card border border-dashed border-line bg-raised/40 px-4 py-10 text-center in-[.card]:border-0 in-[.card]:bg-transparent sm:px-6 {cls}">
	<div class="mb-4 grid size-11 place-items-center rounded-full border border-line bg-surface text-subtle shadow-xs">
		<Icon name={icon} size={18} />
	</div>
	<p class="text-base font-semibold text-fg">{title}</p>
	{#if children}<div class="mt-1 max-w-md text-sm leading-6 text-muted">{@render children()}</div>{/if}
	{#if action}<div class="mt-4">{@render action()}</div>{/if}
</div>
