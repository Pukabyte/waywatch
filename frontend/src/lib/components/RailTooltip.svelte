<script lang="ts">
	import { onMount } from 'svelte';

	// Names the icons of the collapsed sidebar. It is fixed to the viewport
	// because the rail scrolls and would clip a label placed inside it. Any
	// element under `host` with data-tip gets one on hover or keyboard focus.
	let { host }: { host: HTMLElement } = $props();
	let tip = $state<{ text: string; top: number; left: number } | null>(null);

	function show(target: EventTarget | null) {
		const el = target instanceof Element ? target.closest<HTMLElement>('[data-tip]') : null;
		if (!el?.dataset.tip) {
			tip = null;
			return;
		}
		const box = el.getBoundingClientRect();
		tip = { text: el.dataset.tip, top: box.top + box.height / 2, left: host.getBoundingClientRect().right + 6 };
	}

	onMount(() => {
		const over = (e: PointerEvent) => {
			if (e.pointerType !== 'touch') show(e.target);
		};
		const focus = (e: FocusEvent) => {
			if (e.target instanceof Element && e.target.matches(':focus-visible')) show(e.target);
		};
		const hide = () => (tip = null);
		const key = (e: KeyboardEvent) => {
			if (e.key === 'Escape') hide();
		};
		const stop = new AbortController();
		const { signal } = stop;
		host.addEventListener('pointerover', over, { signal });
		host.addEventListener('pointerleave', hide, { signal });
		host.addEventListener('focusin', focus, { signal });
		host.addEventListener('focusout', hide, { signal });
		host.addEventListener('click', hide, { signal });
		host.addEventListener('scroll', hide, { signal, capture: true, passive: true });
		window.addEventListener('keydown', key, { signal });
		return () => stop.abort();
	});
</script>

{#if tip}
	<div
		aria-hidden="true"
		data-rail-tip
		class="pointer-events-none fixed z-50 -translate-y-1/2 rounded-md border border-line-strong bg-raised px-2.5 py-1.5 text-xs font-medium whitespace-nowrap text-fg shadow-(--ww-shadow)"
		style:top="{tip.top}px"
		style:left="{tip.left}px"
	>
		{tip.text}
	</div>
{/if}
