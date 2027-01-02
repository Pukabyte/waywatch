<script lang="ts">
	// Modal dialog on the native <dialog> element: showModal() makes the rest
	// of the page inert (focus stays inside) and Escape closes it.
	import type { Snippet } from 'svelte';
	import Icon from './Icon.svelte';

	interface Props {
		open: boolean;
		title: string;
		description?: string;
		size?: 'sm' | 'md' | 'lg' | 'xl';
		/** 'drawer' slides in from the right edge. */
		variant?: 'modal' | 'drawer';
		children: Snippet;
		footer?: Snippet;
		onclose?: () => void;
		/** Element to focus first (defaults to the first focusable field). */
		initialFocus?: string;
	}
	let {
		open = $bindable(),
		title,
		description,
		size = 'md',
		variant = 'modal',
		children,
		footer,
		onclose,
		initialFocus
	}: Props = $props();

	let el: HTMLDialogElement | undefined = $state();
	let returnFocus: HTMLElement | null = null;
	const id = `dlg-${Math.random().toString(36).slice(2, 9)}`;

	$effect(() => {
		if (!el) return;
		if (open && !el.open) {
			returnFocus = document.activeElement as HTMLElement | null;
			el.showModal();
			queueMicrotask(() => {
				const target =
					(initialFocus && el?.querySelector<HTMLElement>(initialFocus)) ||
					el?.querySelector<HTMLElement>(
						'[data-autofocus], input:not([type=hidden]):not([disabled]), select, textarea'
					);
				target?.focus();
			});
		} else if (!open && el.open) {
			el.close();
		}
	});

	function handleClose() {
		if (open) open = false;
		onclose?.();
		returnFocus?.focus?.();
	}

	function onBackdrop(e: MouseEvent) {
		if (e.target === el) open = false;
	}

	const widths = { sm: 'max-w-md', md: 'max-w-xl', lg: 'max-w-3xl', xl: 'max-w-6xl' };
</script>

<dialog
	bind:this={el}
	onclose={handleClose}
	onclick={onBackdrop}
	aria-labelledby="{id}-t"
	aria-describedby={description ? `${id}-d` : undefined}
	class={variant === 'drawer'
		? 'ww-drawer m-0 ml-auto h-dvh max-h-dvh w-full max-w-2xl border-l border-line bg-surface p-0 shadow-[var(--ww-shadow)]'
		: `ww-modal m-auto w-[calc(100%-2rem)] ${widths[size]} rounded-card border border-line bg-surface p-0 shadow-[var(--ww-shadow)]`}
>
	<div class="flex max-h-[inherit] flex-col {variant === 'drawer' ? 'h-full' : 'max-h-[85dvh]'}">
		<header class="flex items-start gap-3 border-b border-line bg-raised/40 px-5 py-4 sm:px-6">
			<div class="min-w-0 flex-1">
				<h2 id="{id}-t" class="text-lg font-semibold tracking-tight text-fg">{title}</h2>
				{#if description}
					<p id="{id}-d" class="mt-1 text-sm leading-6 text-muted">{description}</p>
				{/if}
			</div>
			<button type="button" class="btn btn-ghost btn-icon -mr-2" onclick={() => (open = false)}>
				<Icon name="close" />
				<span class="sr-only">Close</span>
			</button>
		</header>
		<div class="min-h-0 flex-1 overflow-y-auto px-5 py-5 sm:px-6">
			{@render children()}
		</div>
		{#if footer}
			<footer class="flex flex-wrap items-center justify-end gap-2 border-t border-line bg-raised/40 px-5 py-3 sm:px-6">
				{@render footer()}
			</footer>
		{/if}
	</div>
</dialog>

<style>
	.ww-modal[open] {
		/* Timing from Transitions.dev. */
		animation: ww-pop 250ms cubic-bezier(0.22, 1, 0.36, 1);
	}
	.ww-drawer[open] {
		animation: ww-slide 180ms ease-out;
	}
	@keyframes ww-pop {
		from {
			opacity: 0;
			transform: scale(0.96);
		}
	}
	@keyframes ww-slide {
		from {
			transform: translateX(24px);
			opacity: 0.6;
		}
	}
</style>
