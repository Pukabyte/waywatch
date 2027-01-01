<script lang="ts">
	// The Waywatch "W" ribbon, or with `wordmark` the whole name with the ribbon in it.
	// The name has light letters for dark themes and dark letters for light ones.
	import { asset } from '$app/paths';

	let { width, wordmark = false }: { width: number; wordmark?: boolean } = $props();
</script>

{#if wordmark}
	<!-- The hidden one is display: none, so it is not read out either. -->
	<img src={asset('icons/wordmark-on-dark.webp')} {width} height={Math.round((width * 276) / 1544)} alt="Waywatch" class="hidden shrink-0 dark:block" />
	<img src={asset('icons/wordmark-on-light.webp')} {width} height={Math.round((width * 276) / 1544)} alt="Waywatch" class="block shrink-0 dark:hidden" />
{:else}
	<img src={asset('icons/mark.webp')} {width} height={Math.round((width * 574) / 1058)} alt="" aria-hidden="true" class="shrink-0" />
{/if}
