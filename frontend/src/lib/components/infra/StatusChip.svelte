<script lang="ts">
	// Agent or probe status: shape + text, never color alone.
	import { statusTone } from '../../infra.ts';

	let { status, title }: { status: string; title?: string } = $props();
	const t = $derived(statusTone(status));
	const good = $derived(status === 'online' || status === 'ok');
	const bad = $derived(status === 'offline' || status === 'down');
</script>

<span class="inline-flex items-center gap-1.5 {t.cls}" {title}>
	<svg width="8" height="8" viewBox="0 0 8 8" aria-hidden="true">
		{#if good}
			<circle cx="4" cy="4" r="4" fill="currentColor" />
		{:else if bad}
			<path d="M1 1l6 6M7 1 1 7" stroke="currentColor" stroke-width="2" stroke-linecap="round" />
		{:else if status === 'partial'}
			<path d="M4 0a4 4 0 0 1 0 8z" fill="currentColor" /><circle cx="4" cy="4" r="3.2" fill="none" stroke="currentColor" stroke-width="1.4" />
		{:else}
			<circle cx="4" cy="4" r="3" fill="none" stroke="currentColor" stroke-width="1.6" />
		{/if}
	</svg>
	<span class="text-xs font-medium">{t.text}</span>
</span>
