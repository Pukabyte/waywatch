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

<div class="flex flex-col items-center px-4 py-10 text-center {cls}">
	<div class="mb-3 grid size-10 place-items-center rounded-full bg-raised text-subtle">
		<Icon name={icon} size={18} />
	</div>
	<p class="font-medium text-fg">{title}</p>
	{#if children}<div class="mt-1 max-w-sm text-sm text-muted">{@render children()}</div>{/if}
	{#if action}<div class="mt-4">{@render action()}</div>{/if}
</div>
