<script lang="ts">
	// Integration health: shape + text, never colour alone.
	import { STATUS_TEXT, type DisplayStatus } from '../../integrations.ts';

	let { status }: { status: DisplayStatus } = $props();
	const cls: Record<DisplayStatus, string> = {
		ok: 'text-ok',
		warning: 'text-warn',
		error: 'text-bad',
		unknown: 'text-subtle',
		disabled: 'text-subtle',
		pending: 'text-subtle'
	};
</script>

<span class="inline-flex items-center gap-1.5 {cls[status]}">
	<svg width="9" height="9" viewBox="0 0 8 8" aria-hidden="true">
		{#if status === 'ok'}
			<circle cx="4" cy="4" r="4" fill="currentColor" />
		{:else if status === 'warning'}
			<path d="M4 .5 7.6 7.5H.4z" fill="currentColor" />
		{:else if status === 'error'}
			<path d="M1 1l6 6M7 1 1 7" stroke="currentColor" stroke-width="2" stroke-linecap="round" />
		{:else}
			<circle cx="4" cy="4" r="3" fill="none" stroke="currentColor" stroke-width="1.6" />
		{/if}
	</svg>
	<span class="text-xs font-medium">{STATUS_TEXT[status]}</span>
</span>
