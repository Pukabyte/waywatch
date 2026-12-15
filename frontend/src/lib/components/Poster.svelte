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

	let failed = $state(false);
	const src = $derived(imageUrl(serverId, itemId, kind, width));
	$effect(() => {
		void src;
		failed = false;
	});
	const icon: IconName = $derived(
		type === 'track' || type === 'audiobook' ? 'music' : type === 'episode' || type === 'livetv' ? 'tv' : 'film'
	);
</script>

<div class="relative overflow-hidden bg-raised {cls}">
	{#if src && !failed}
		<img
			{src}
			{alt}
			loading="lazy"
			decoding="async"
			class="absolute inset-0 size-full object-cover"
			onerror={() => (failed = true)}
		/>
	{:else}
		<div class="absolute inset-0 grid place-items-center text-subtle" aria-hidden="true">
			<Icon name={icon} size={20} />
		</div>
	{/if}
</div>
