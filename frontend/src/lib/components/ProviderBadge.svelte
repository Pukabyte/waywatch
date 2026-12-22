<script lang="ts">
	import { providerLabel } from '../format.ts';
	import ServiceLogo from './ServiceLogo.svelte';

	let { provider, class: cls = '' }: { provider: string; class?: string } = $props();
</script>

<span class="inline-flex items-center gap-1.5 text-xs font-medium text-fg {cls}">
	<ServiceLogo kind={provider} size={18} />
	{providerLabel(provider)}
</span>
