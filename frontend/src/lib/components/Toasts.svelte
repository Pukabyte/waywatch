<script lang="ts">
	import { flip } from 'svelte/animate';
	import { fly } from 'svelte/transition';
	import { reduceMotion } from '../prefs.svelte.ts';
	import { dismissToast, toasts } from '../toast.svelte.ts';
	import Icon from './Icon.svelte';

	// Not CSS, so the reduced-motion rules in app.css do not reach it.
	const ms = (n: number) => (reduceMotion() ? 0 : n);
</script>

<div class="pointer-events-none fixed inset-x-0 bottom-4 z-50 flex flex-col items-center gap-2 px-4 sm:items-end" aria-live="polite" role="status">
	{#each toasts as t (t.id)}
		<div
			in:fly={{ y: 12, duration: ms(220) }}
			out:fly={{ y: 6, duration: ms(140) }}
			animate:flip={{ duration: ms(200) }}
			class="pointer-events-auto flex max-w-sm items-start gap-2 rounded-md border border-line bg-raised px-3 py-2 text-sm shadow-[var(--ww-shadow)]"
		>
			<Icon
				name={t.kind === 'ok' ? 'check-circle' : t.kind === 'bad' ? 'x-circle' : 'info'}
				class="mt-0.5 {t.kind === 'ok' ? 'text-ok' : t.kind === 'bad' ? 'text-bad' : 'text-info'}"
			/>
			<p class="flex-1 text-fg">{t.text}</p>
			<button type="button" class="text-subtle hover:text-fg" onclick={() => dismissToast(t.id)}>
				<Icon name="close" size={14} /><span class="sr-only">Dismiss</span>
			</button>
		</div>
	{/each}
</div>
