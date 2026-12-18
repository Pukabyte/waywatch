<script lang="ts">
	import { providerLabel } from '../format.ts';

	let { provider, class: cls = '' }: { provider: string; class?: string } = $props();
	const colors: Record<string, string> = {
		emby: 'text-emby',
		jellyfin: 'text-jellyfin',
		plex: 'text-plex',
		silo: 'text-silo'
	};
</script>

<span class="badge {colors[provider] ?? 'text-muted'} {cls}">
	<svg width="6" height="6" viewBox="0 0 6 6" aria-hidden="true"><circle cx="3" cy="3" r="3" fill="currentColor" /></svg>
	{providerLabel(provider)}
</span>
