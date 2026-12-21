<script lang="ts">
	import { live } from '../live.svelte.ts';
	import { formatTime } from '../format.ts';

	const view = $derived.by(() => {
		switch (live.status) {
			case 'live':
				return { text: 'Live', cls: 'text-ok', tip: 'Receiving live updates from Waywatch.' };
			case 'connecting':
				return { text: 'Connecting', cls: 'text-muted', tip: 'Opening the live update stream.' };
			case 'reconnecting':
				return { text: 'Reconnecting', cls: 'text-warn', tip: 'The live stream dropped; retrying with backoff.' };
			case 'offline':
				return { text: 'Offline', cls: 'text-bad', tip: 'Your device is offline.' };
			default:
				return { text: 'Idle', cls: 'text-subtle', tip: '' };
		}
	});
	const stale = $derived(live.status !== 'live' && live.lastUpdate !== null);
</script>

<div class="flex items-center gap-2 text-xs" role="status" aria-live="polite" title={view.tip}>
	<span class="inline-flex items-center gap-1.5 font-medium {view.cls}">
		<span class="relative inline-flex size-2">
			{#if live.status === 'live'}
				<span class="absolute inset-0 animate-ping rounded-full bg-ok opacity-50 motion-reduce:hidden"></span>
				<span class="relative size-2 rounded-full bg-ok"></span>
			{:else if live.status === 'offline'}
				<span class="relative size-2 rounded-sm bg-bad"></span>
			{:else}
				<span class="relative size-2 rounded-full border-[1.5px] border-current"></span>
			{/if}
		</span>
		<span class="max-sm:sr-only">{view.text}</span>
	</span>
	{#if stale}
		<span class="hidden text-subtle sm:inline">· data as of <span class="num">{formatTime(live.lastUpdate, true)}</span></span>
	{/if}
</div>
