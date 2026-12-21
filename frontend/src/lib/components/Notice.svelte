<script lang="ts">
	import type { Snippet } from 'svelte';
	import Icon, { type IconName } from './Icon.svelte';

	interface Props {
		kind?: 'info' | 'ok' | 'warn' | 'bad';
		title?: string;
		hint?: string;
		children?: Snippet;
		class?: string;
	}
	let { kind = 'info', title, hint, children, class: cls = '' }: Props = $props();

	const styles = {
		info: 'border-info/30 bg-info-soft text-info',
		ok: 'border-ok/30 bg-ok-soft text-ok',
		warn: 'border-warn/30 bg-warn-soft text-warn',
		bad: 'border-bad/30 bg-bad-soft text-bad'
	};
	const icons: Record<string, IconName> = {
		info: 'info',
		ok: 'check-circle',
		warn: 'alert',
		bad: 'x-circle'
	};
</script>

<div
	class="flex gap-3 rounded-card border px-3.5 py-3 text-sm shadow-xs {styles[kind]} {cls}"
	role={kind === 'bad' ? 'alert' : 'status'}
>
	<Icon name={icons[kind]} class="mt-0.5 shrink-0" />
	<div class="min-w-0 flex-1 text-fg">
		{#if title}<p class="font-semibold leading-5">{title}</p>{/if}
		{#if children}<div class={title ? 'mt-1 leading-6 text-muted' : 'leading-6 text-muted'}>{@render children()}</div>{/if}
		{#if hint}<p class="mt-1.5 text-muted"><span class="font-medium text-fg">Hint:</span> {hint}</p>{/if}
	</div>
</div>
