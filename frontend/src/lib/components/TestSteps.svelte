<script lang="ts">
	import type { TestStep } from '../types.ts';
	import Icon from './Icon.svelte';

	let { steps }: { steps: TestStep[] } = $props();
	const names: Record<string, string> = {
		url: 'Address',
		dns: 'Name resolution',
		tls_config: 'TLS settings',
		detect: 'Platform detection',
		auth: 'Authentication',
		capabilities: 'Capabilities'
	};
</script>

<ol class="space-y-2" aria-label="Connection test steps">
	{#each steps as s, i (i)}
		<li class="flex gap-2.5 rounded-md border px-3 py-2 {s.ok ? 'border-line' : 'border-bad/40 bg-bad-soft'}">
			<span class="mt-0.5 {s.ok ? 'text-ok' : 'text-bad'}">
				<Icon name={s.ok ? 'check-circle' : 'x-circle'} label={s.ok ? 'Passed' : 'Failed'} />
			</span>
			<div class="min-w-0 flex-1 text-sm">
				<p class="font-medium text-fg">{names[s.name] ?? s.name}</p>
				<p class="break-words text-muted">{s.message}</p>
				{#if s.hint}
					<p class="mt-1 text-fg"><span class="font-medium">How to fix:</span> <span class="text-muted">{s.hint}</span></p>
				{/if}
			</div>
		</li>
	{/each}
</ol>
