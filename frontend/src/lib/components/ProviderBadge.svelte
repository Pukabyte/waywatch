<script lang="ts">
	import { providerLabel } from '../format.ts';

	let { provider, class: cls = '' }: { provider: string; class?: string } = $props();
	const colors: Record<string, string> = {
		emby: 'text-emby',
		jellyfin: 'text-jellyfin',
		plex: 'text-plex',
		silo: 'text-silo'
	};
	const label = $derived(providerLabel(provider));
</script>

<span class="inline-flex items-center gap-1.5 text-xs font-medium text-fg {cls}">
	<span
		class="grid size-[1.125rem] shrink-0 {colors[provider] ?? 'text-muted'} place-items-center rounded-[0.3125rem] shadow-[inset_0_1px_0_rgb(255_255_255/0.35),0_1px_2px_rgb(0_0_0/0.35)]"
		style="background: linear-gradient(145deg, color-mix(in srgb, currentColor 100%, white 22%), color-mix(in srgb, currentColor 100%, black 28%))"
		aria-hidden="true"
	>
		<span class="text-[0.6875rem] leading-none font-extrabold text-black/75">{label.charAt(0).toUpperCase()}</span>
	</span>
	{label}
</span>
