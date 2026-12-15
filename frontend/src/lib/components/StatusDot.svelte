<script lang="ts">
	// Server reachability: shape + text, never color alone.
	let { status, label = true }: { status: string; label?: boolean } = $props();
	const map: Record<string, { cls: string; text: string }> = {
		online: { cls: 'text-ok', text: 'Online' },
		offline: { cls: 'text-bad', text: 'Offline' },
		disabled: { cls: 'text-subtle', text: 'Disabled' },
		unknown: { cls: 'text-warn', text: 'Unknown' }
	};
	const s = $derived(map[status] ?? map.unknown);
</script>

<span class="inline-flex items-center gap-1.5 {s.cls}" title={label ? undefined : s.text}>
	<svg width="8" height="8" viewBox="0 0 8 8" aria-hidden="true">
		{#if status === 'online'}
			<circle cx="4" cy="4" r="4" fill="currentColor" />
		{:else if status === 'offline'}
			<path d="M1 1l6 6M7 1 1 7" stroke="currentColor" stroke-width="2" stroke-linecap="round" />
		{:else}
			<circle cx="4" cy="4" r="3" fill="none" stroke="currentColor" stroke-width="1.6" />
		{/if}
	</svg>
	{#if label}<span class="text-xs font-medium">{s.text}</span>{:else}<span class="sr-only">{s.text}</span>{/if}
</span>
