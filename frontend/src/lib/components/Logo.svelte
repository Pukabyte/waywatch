<script lang="ts">
	// Waywatch mark (an eye around a server rack), with an optional wordmark
	// styled like the logo: "Way" in the text colour, "watch" in the brand gradient.
	import { asset } from '$app/paths';

	let { size = 28, wordmark = false }: { size?: number; wordmark?: boolean } = $props();
</script>

<span class="inline-flex items-center gap-2">
	<img src={asset('icons/mark-128.png')} width={size} height={size} alt="" aria-hidden="true" class="shrink-0" />
	{#if wordmark}<span class="text-[0.95rem] font-semibold tracking-tight text-fg"
			>Way<span class="ww-brand-gradient">watch</span></span
		>{/if}
</span>

<style>
	.ww-brand-gradient {
		background: linear-gradient(90deg, #7b5cff 0%, #3d8bff 45%, #19e3f0 100%);
		-webkit-background-clip: text;
		background-clip: text;
		color: transparent;
	}
	@media (forced-colors: active) {
		.ww-brand-gradient {
			background: none;
			color: CanvasText;
		}
	}
</style>
