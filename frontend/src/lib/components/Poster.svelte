<script lang="ts">
	import { imageUrl } from '../api.ts';
	import Icon, { type IconName } from './Icon.svelte';

	interface Props {
		serverId: number;
		itemId?: string | null;
		kind?: 'primary' | 'backdrop' | 'thumb';
		width?: number;
		type?: string;
		class?: string;
		alt?: string;
	}
	let { serverId, itemId, kind = 'primary', width = 160, type = '', class: cls = '', alt = '' }: Props =
		$props();

	let missing = $state<Record<string, true>>({});
	// An item without a backdrop shows its poster.
	const src = $derived(
		(kind === 'backdrop' ? [kind, 'primary' as const] : [kind]).map((k) => imageUrl(serverId, itemId, k, width)).find((u) => u && !missing[u])
	);
	const icon: IconName = $derived(
		type === 'track' || type === 'audiobook' ? 'music' : type === 'episode' || type === 'livetv' ? 'tv' : 'film'
	);
</script>

<div class="relative overflow-hidden bg-raised {cls}">
	{#if src}
		<img
			{src}
			{alt}
			loading="lazy"
			decoding="async"
			class="absolute inset-0 size-full object-cover"
			onerror={() => (missing[src] = true)}
		/>
	{:else}
		<div class="absolute inset-0 grid place-items-center text-subtle" aria-hidden="true">
			<Icon name={icon} size={20} />
		</div>
	{/if}
</div>
